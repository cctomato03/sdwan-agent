package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixture(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func useRoot(t *testing.T, dir string) {
	t.Helper()
	old := root
	SetRoot(dir)
	t.Cleanup(func() { SetRoot(old) })
}

// TestSamplerRates 用两次采样的差值验证 CPU / 网络 / 磁盘速率计算。
func TestSamplerRates(t *testing.T) {
	dir := t.TempDir()
	useRoot(t, dir)
	writeFixture(t, dir, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	writeFixture(t, dir, "proc/net/dev", "Inter-|   Receive                                                |  Transmit\n"+
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"+
		"    eth0:  1024       1    0    0    0     0          0         0   2048       1    0    0    0     0       0          0\n")
	writeFixture(t, dir, "proc/diskstats", "   8       0 sda 10 0 100 0 10 0 200 0 0 0 0\n")
	writeFixture(t, dir, "proc/meminfo", "MemTotal: 1000 kB\nMemAvailable: 250 kB\nSwapTotal: 100 kB\nSwapFree: 50 kB\n")
	writeFixture(t, dir, "proc/loadavg", "1.00 0.50 0.25 1/100 1\n")
	writeFixture(t, dir, "proc/uptime", "3600.00 0\n")

	s := NewSampler()
	first := s.Sample()
	if first.MemPercent < 74.9 || first.MemPercent > 75.1 {
		t.Fatalf("内存占用应约 75%%，实际 %v", first.MemPercent)
	}
	if first.SwapPercent < 49.9 || first.SwapPercent > 50.1 {
		t.Fatalf("swap 占用应约 50%%，实际 %v", first.SwapPercent)
	}
	if first.Load1 != 1.0 {
		t.Fatalf("负载解析错误: %v", first.Load1)
	}
	// 第二次：CPU 周期 +100（其中 50 idle），网络 +102400 字节（100KB），磁盘 +512 扇区（256KB）
	time.Sleep(20 * time.Millisecond)
	writeFixture(t, dir, "proc/stat", "cpu  150 0 100 850 0 0 0 0 0 0\n")
	writeFixture(t, dir, "proc/net/dev", " face |bytes packets\n    eth0:  103424       2    0    0    0     0          0         0   206848       2    0    0    0     0       0          0\n")
	writeFixture(t, dir, "proc/diskstats", "   8       0 sda 10 0 100 0 10 0 712 0 0 0 0\n")
	second := s.Sample()
	if second.CPUPercent < 49.9 || second.CPUPercent > 50.1 {
		t.Fatalf("CPU 占用应约 50%%，实际 %v", second.CPUPercent)
	}
	if second.NetRxKBps <= 0 || second.NetTxKBps <= 0 {
		t.Fatalf("网络速率应为正数: %+v", second)
	}
	if second.DiskWriteKBps <= 0 {
		t.Fatalf("磁盘写速率应为正数: %+v", second)
	}
}

// TestInfoFromFixture 校验静态信息解析与格式化。
func TestInfoFromFixture(t *testing.T) {
	dir := t.TempDir()
	useRoot(t, dir)
	writeFixture(t, dir, "etc/os-release", `PRETTY_NAME="Ubuntu 22.04.5 LTS"`+"\n")
	writeFixture(t, dir, "proc/sys/kernel/osrelease", "5.15.0-91-generic\n")
	writeFixture(t, dir, "proc/cpuinfo", "processor\t: 0\nmodel name\t: Test CPU\n")
	writeFixture(t, dir, "proc/uptime", "90061.00 0\n")
	writeFixture(t, dir, "proc/meminfo", "MemTotal: 2048 kB\nMemAvailable: 1024 kB\n")
	info := Info()
	if info.OS != "Ubuntu 22.04.5 LTS" || info.Kernel != "5.15.0-91-generic" || info.CPUModel != "Test CPU" {
		t.Fatalf("静态信息解析错误: %+v", info)
	}
	if info.Uptime != "1 天 1 小时 1 分" {
		t.Fatalf("运行时长格式错误: %s", info.Uptime)
	}
	if info.MemTotal != 2048*1024 {
		t.Fatalf("内存容量解析错误: %d", info.MemTotal)
	}
}

// TestNetplanViewAndManagedFile 校验 netplan 解析与托管文件写入。
func TestNetplanViewAndManagedFile(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	m, err := NewManager(stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.netplanDir = filepath.Join(dir, "netplan")
	writeFixture(t, dir, "netplan/01-netcfg.yaml", `network:
  version: 2
  renderer: networkd
  ethernets:
    eth0:
      dhcp4: false
      addresses: [10.0.0.2/24]
      routes:
        - to: 10.20.0.0/16
          via: 10.0.0.1
`)
	view, err := m.NetplanView()
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Ethernets) != 1 || view.Ethernets[0].Name != "eth0" || view.Version != 2 {
		t.Fatalf("解析 netplan 失败: %+v", view)
	}
	if err := m.UpdateInterface("ethernet", "eth1", map[string]any{"dhcp4": true}); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(m.netplanDir, managedNetplanFile)
	raw, err := os.ReadFile(managed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "eth1") {
		t.Fatalf("托管文件未包含新接口: %s", raw)
	}
	// 托管文件中写入的路由应被识别为受管路由。
	if err := m.persistRoute(RouteRequest{Destination: "10.30.0.0/16", Gateway: "10.0.0.1", Interface: "eth0"}, nil); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(filepath.Join(stateDir, "local", "netplan-backup"))
	if len(files) == 0 {
		t.Fatal("修改前应备份原 netplan 文件")
	}
	if err := os.Remove(filepath.Join(m.netplanDir, managedNetplanFile)); err != nil {
		t.Fatal(err)
	}
	if err := m.persistRoute(RouteRequest{}, &Route{Destination: "10.30.0.0/16", Gateway: "10.0.0.1", Interface: "eth0", Table: "main"}); err != nil {
		t.Fatal(err)
	}
}

// TestAuditAndAlerts 校验审计记录查询、监控与告警持久化。
func TestAuditAndAlerts(t *testing.T) {
	m, err := NewManager(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.RecordAudit(AuditEvent{Type: string(AuditLogin), Result: "success", IP: "10.0.0.1", Message: "PIN 登录"})
	m.RecordAudit(AuditEvent{Type: string(AuditOperation), Action: "system.hostname", Detail: "node-1"})
	m.RecordAudit(AuditEvent{Type: string(AuditTraffic), RxKBps: 12.5, TxKBps: 3.2})

	rows, total := m.QueryAudit("", "", "", "", 1, 20)
	if total != 3 || len(rows) != 3 {
		t.Fatalf("审计记录数错误: total=%d rows=%d", total, len(rows))
	}
	rows, total = m.QueryAudit(string(AuditLogin), "", "", "PIN", 1, 20)
	if total != 1 || rows[0].IP != "10.0.0.1" {
		t.Fatalf("按类型/关键字过滤失败: %+v", rows)
	}

	cfg := DefaultAlertConfig()
	cfg.CPU.Threshold = 50
	if err := m.SetAlertConfig(cfg); err != nil {
		t.Fatal(err)
	}
	s := Sample{Time: time.Now(), CPUPercent: 80, MemPercent: 10, DiskPercent: 10}
	m.evaluateAlerts(s, cfg)
	m.evaluateAlerts(s, cfg) // 同一次越限只记一条
	recs, total := m.AlertRecords("cpu", "", "", 1, 10)
	if total != 1 || len(recs) != 1 || recs[0].Type != "cpu" {
		t.Fatalf("告警记录应为 1 条: %+v total=%d", recs, total)
	}

	mon := MonitorConfig{Enabled: true, RetentionDays: 3, IntervalMinutes: 1}
	if err := m.SetMonitorConfig(mon); err != nil {
		t.Fatal(err)
	}
	if loaded := m.store.Count("monitor"); loaded != 0 {
		t.Fatalf("尚未采集不应有监控数据: %d", loaded)
	}
	if err := m.store.Append("monitor", MonitorPoint{Time: time.Now(), CPUPercent: 12}); err != nil {
		t.Fatal(err)
	}
	points := m.MonitorData("", "")
	if len(points) != 1 || points[0].CPUPercent != 12 {
		t.Fatalf("监控数据查询失败: %+v", points)
	}
}

// TestToolArgsValidation 校验排查工具参数白名单。
func TestToolArgsValidation(t *testing.T) {
	if _, err := buildToolCommand("tcpdump", []string{"-w", "/tmp/a.pcap"}); err == nil {
		t.Fatal("tcpdump 写文件应被拒绝")
	}
	if _, err := buildToolCommand("rm", []string{"-rf", "/"}); err == nil {
		t.Fatal("非白名单工具应被拒绝")
	}
	cmd, err := buildToolCommand("ping", []string{"10.0.0.1"})
	if err != nil || cmd[0] != "ping" || cmd[len(cmd)-1] != "10.0.0.1" {
		t.Fatalf("ping 参数构造错误: %v %v", cmd, err)
	}
}

// TestAlertRecordsPaging 告警记录分页：总条数正确、分页切片不重叠、越界返回空页。
func TestAlertRecordsPaging(t *testing.T) {
	m, err := NewManager(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < 25; i++ {
		_ = m.store.Append("alerts", AlertRecord{
			ID: newID(), Time: now.Add(-time.Duration(i) * time.Minute),
			Type: "cpu", Level: "warning", Value: float64(i), Threshold: 90,
			Message: "test",
		})
	}
	page1, total := m.AlertRecords("", "", "", 1, 10)
	if total != 25 || len(page1) != 10 {
		t.Fatalf("第 1 页应有 10 条、总数 25: got len=%d total=%d", len(page1), total)
	}
	page2, _ := m.AlertRecords("", "", "", 2, 10)
	page3, _ := m.AlertRecords("", "", "", 3, 10)
	if len(page2) != 10 || len(page3) != 5 {
		t.Fatalf("第 2/3 页条数不对: %d %d", len(page2), len(page3))
	}
	// 倒序且不重叠
	if page1[9].Time.Before(page2[0].Time) {
		t.Fatal("分页应按时间倒序连续")
	}
	seen := map[string]bool{}
	for _, r := range append(append(page1, page2...), page3...) {
		if seen[r.ID] {
			t.Fatalf("分页出现重复记录: %s", r.ID)
		}
		seen[r.ID] = true
	}
	if len(seen) != 25 {
		t.Fatalf("三页应覆盖全部 25 条，实际 %d", len(seen))
	}
	// 越界页返回空
	if empty, tot := m.AlertRecords("", "", "", 9, 10); len(empty) != 0 || tot != 25 {
		t.Fatalf("越界页应为空且总数不变: %d %d", len(empty), tot)
	}
	// 类型筛选与分页组合
	cpuPage, cpuTotal := m.AlertRecords("cpu", "", "", 1, 5)
	if cpuTotal != 25 || len(cpuPage) != 5 {
		t.Fatalf("按类型筛选后分页异常: %d %d", len(cpuPage), cpuTotal)
	}
	if net, netTotal := m.AlertRecords("network", "", "", 1, 5); len(net) != 0 || netTotal != 0 {
		t.Fatalf("未匹配类型应返回空: %d %d", len(net), netTotal)
	}
}
