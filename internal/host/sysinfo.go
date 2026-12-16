package host

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// SystemInfo 是主机静态信息与容量信息。
type SystemInfo struct {
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	Kernel       string `json:"kernel"`
	Arch         string `json:"arch"`
	CPUModel     string `json:"cpuModel"`
	CPUCores     int    `json:"cpuCores"`
	BootTime     string `json:"bootTime"`
	Uptime       string `json:"uptime"`
	UptimeSec    int64  `json:"uptimeSec"`
	MemTotal     uint64 `json:"memTotal"`
	MemAvailable uint64 `json:"memAvailable"`
	SwapTotal    uint64 `json:"swapTotal"`
	SwapFree     uint64 `json:"swapFree"`
	DiskTotal    uint64 `json:"diskTotal"`
	DiskFree     uint64 `json:"diskFree"`
	DiskUsed     uint64 `json:"diskUsed"`
	Time         string `json:"time"`
	Timezone     string `json:"timezone"`
}

// Sample 是一次硬件占用采样。
type Sample struct {
	Time          time.Time `json:"time"`
	CPUPercent    float64   `json:"cpuPercent"`
	MemPercent    float64   `json:"memPercent"`
	SwapPercent   float64   `json:"swapPercent"`
	Load1         float64   `json:"load1"`
	Load5         float64   `json:"load5"`
	Load15        float64   `json:"load15"`
	LoadPercent   float64   `json:"loadPercent"`
	DiskPercent   float64   `json:"diskPercent"`
	NetRxKBps     float64   `json:"netRxKBps"`
	NetTxKBps     float64   `json:"netTxKBps"`
	DiskReadKBps  float64   `json:"diskReadKBps"`
	DiskWriteKBps float64   `json:"diskWriteKBps"`
}

type cpuTimes struct {
	total uint64
	idle  uint64
}

type netCounters struct {
	rx uint64
	tx uint64
}

type diskCounters struct {
	read  uint64
	write uint64
}

// Sampler 维护上一次采样值，计算 CPU、网络、磁盘 IO 的增量速率。
// 并发安全，可被 HTTP 处理与后台采集同时调用。
type Sampler struct {
	mu        sync.Mutex
	prevCPU   cpuTimes
	prevNet   netCounters
	prevDisk  diskCounters
	prevTime  time.Time
	last      Sample
	hasSample bool
}

// NewSampler 创建采样器。
func NewSampler() *Sampler { return &Sampler{} }

// Sample 读取当前占用；首次调用时速率类指标为 0。
func (s *Sampler) Sample() Sample {
	now := time.Now()
	cpu := readCPUTimes()
	netRx, netTx := readNetBytes()
	diskR, diskW := readDiskBytes()
	memTotal, memAvail, swapTotal, swapFree := readMem()
	load1, load5, load15 := readLoad()
	diskPct := diskUsedPercent("/")

	s.mu.Lock()
	defer s.mu.Unlock()

	out := Sample{
		Time:        now,
		MemPercent:  percent(memTotal-memAvail, memTotal),
		SwapPercent: percent(swapTotal-swapFree, swapTotal),
		Load1:       load1, Load5: load5, Load15: load15,
		LoadPercent: percent(uint64(load1*100), uint64(runtime.NumCPU()*100)),
		DiskPercent: diskPct,
	}
	if s.hasSample && now.After(s.prevTime) {
		elapsed := now.Sub(s.prevTime).Seconds()
		if elapsed > 0 {
			out.CPUPercent = cpuPercent(s.prevCPU, cpu)
			out.NetRxKBps = float64(netRx-s.prevNet.rx) / 1024 / elapsed
			out.NetTxKBps = float64(netTx-s.prevNet.tx) / 1024 / elapsed
			out.DiskReadKBps = float64(diskR-s.prevDisk.read) / 1024 / elapsed
			out.DiskWriteKBps = float64(diskW-s.prevDisk.write) / 1024 / elapsed
		}
	} else {
		// 首次采样时给 CPU 一个不依赖历史的值：总量中非 idle 的比例。
		if cpu.total > 0 {
			out.CPUPercent = float64(cpu.total-cpu.idle) / float64(cpu.total) * 100
		}
	}
	if out.NetRxKBps < 0 {
		out.NetRxKBps = 0
	}
	if out.NetTxKBps < 0 {
		out.NetTxKBps = 0
	}
	if out.DiskReadKBps < 0 {
		out.DiskReadKBps = 0
	}
	if out.DiskWriteKBps < 0 {
		out.DiskWriteKBps = 0
	}
	out.CPUPercent = clampPercent(out.CPUPercent)
	out.MemPercent = clampPercent(out.MemPercent)
	out.SwapPercent = clampPercent(out.SwapPercent)
	out.LoadPercent = clampPercent(out.LoadPercent)
	out.DiskPercent = clampPercent(out.DiskPercent)
	s.prevCPU, s.prevNet, s.prevDisk, s.prevTime = cpu, netCounters{rx: netRx, tx: netTx}, diskCounters{read: diskR, write: diskW}, now
	s.last, s.hasSample = out, true
	return out
}

// Last 返回最近一次采样（没有时现场采样一次）。
func (s *Sampler) Last() Sample {
	s.mu.Lock()
	if s.hasSample {
		v := s.last
		s.mu.Unlock()
		return v
	}
	s.mu.Unlock()
	return s.Sample()
}

// Info 采集静态系统信息。
func Info() SystemInfo {
	hostname, _ := os.Hostname()
	osName := "linux"
	if raw := readFile(filepath.Join(root, "etc/os-release")); raw != "" {
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				osName = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
				break
			}
		}
	}
	kernel := strings.TrimSpace(readFile(procPath("sys/kernel/osrelease")))
	if kernel == "" {
		kernel = "-"
	}
	uptimeSec := readUptimeSec()
	boot := time.Now().Add(-time.Duration(uptimeSec) * time.Second)
	memTotal, memAvail, swapTotal, swapFree := readMem()
	diskTotal, diskFree := diskUsage("/")
	tz, _ := time.Now().Zone()
	return SystemInfo{
		Hostname: hostname, OS: osName, Kernel: kernel, Arch: runtime.GOARCH,
		CPUModel: readCPUModel(), CPUCores: runtime.NumCPU(),
		BootTime: boot.Format("2006-01-02 15:04:05"),
		Uptime:   formatSeconds(float64(uptimeSec)), UptimeSec: uptimeSec,
		MemTotal: memTotal, MemAvailable: memAvail, SwapTotal: swapTotal, SwapFree: swapFree,
		DiskTotal: diskTotal, DiskFree: diskFree, DiskUsed: diskTotal - diskFree,
		Time: time.Now().Format("2006-01-02 15:04:05"), Timezone: tz,
	}
}

func readCPUTimes() cpuTimes {
	f, err := os.Open(procPath("stat"))
	if err != nil {
		return cpuTimes{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return cpuTimes{}
		}
		var total uint64
		for _, v := range fields[1:] {
			total += parseUint(v)
		}
		idle := parseUint(fields[4])
		if len(fields) > 5 {
			idle += parseUint(fields[5]) // iowait
		}
		return cpuTimes{total: total, idle: idle}
	}
	return cpuTimes{}
}

func cpuPercent(prev, cur cpuTimes) float64 {
	if cur.total <= prev.total {
		return 0
	}
	dt := cur.total - prev.total
	di := cur.idle - prev.idle
	if di > dt {
		di = dt
	}
	return float64(dt-di) / float64(dt) * 100
}

func readMem() (total, available, swapTotal, swapFree uint64) {
	f, err := os.Open(procPath("meminfo"))
	if err != nil {
		return 0, 0, 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v := parseUint(fields[1]) * 1024
		switch strings.TrimSuffix(fields[0], ":") {
		case "MemTotal":
			total = v
		case "MemAvailable":
			available = v
		case "SwapTotal":
			swapTotal = v
		case "SwapFree":
			swapFree = v
		}
	}
	return
}

func readLoad() (l1, l5, l15 float64) {
	raw := strings.Fields(readFile(procPath("loadavg")))
	if len(raw) >= 3 {
		l1, l5, l15 = parseFloat(raw[0]), parseFloat(raw[1]), parseFloat(raw[2])
	}
	return
}

func readUptimeSec() int64 {
	raw := strings.Fields(readFile(procPath("uptime")))
	if len(raw) == 0 {
		return 0
	}
	return int64(parseFloat(raw[0]))
}

func readNetBytes() (rx, tx uint64) {
	f, err := os.Open(procPath("net/dev"))
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(line[:i])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(line[i+1:])
		if len(fields) < 9 {
			continue
		}
		rx += parseUint(fields[0])
		tx += parseUint(fields[8])
	}
	return
}

func readDiskBytes() (read, write uint64) {
	f, err := os.Open(procPath("diskstats"))
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		name := fields[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "dm-") {
			continue
		}
		// 只统计整盘，跳过分区（sdX1、nvme0n1p1、vda1 等）。
		if isPartition(name) {
			continue
		}
		read += parseUint(fields[5]) * 512
		write += parseUint(fields[9]) * 512
	}
	return
}

func isPartition(name string) bool {
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		return strings.Contains(name, "p") && name[len(name)-1] >= '0' && name[len(name)-1] <= '9'
	}
	if len(name) == 0 {
		return false
	}
	last := name[len(name)-1]
	return last >= '0' && last <= '9'
}

func diskUsage(path string) (total, free uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	bs := uint64(st.Bsize)
	return st.Blocks * bs, st.Bavail * bs
}

func diskUsedPercent(path string) float64 {
	total, free := diskUsage(path)
	if total == 0 {
		return 0
	}
	return float64(total-free) / float64(total) * 100
}

func readCPUModel() string {
	f, err := os.Open(procPath("cpuinfo"))
	if err != nil {
		return "-"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Model") {
			if i := strings.Index(line, ":"); i >= 0 {
				return strings.TrimSpace(line[i+1:])
			}
		}
	}
	return "-"
}

func percent(part, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(part) / float64(total) * 100
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
