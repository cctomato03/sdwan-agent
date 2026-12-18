package agent

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DeviceIDPattern 设备唯一标识允许的字符：字母数字与短横线，8-64 位。
var DeviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// hardwareIDRoot 允许测试注入硬件标识根目录。
var hardwareIDRoot = "/"

// SetHardwareIDRoot 修改硬件标识读取根目录（仅测试使用）。
func SetHardwareIDRoot(root string) {
	if !strings.HasSuffix(root, "/") {
		root += "/"
	}
	hardwareIDRoot = root
}

// deviceIDLockSuffix 仅用于「人工指定标识」的显式锁定文件（仓储预分配）。
//
// 设备标识默认完全由平台身份实时派生（见 ResolveDeviceID），不依赖持久化文件；
// 只有安装脚本用 --device-id 做仓储预分配时才写入 .locked 覆盖文件。
const deviceIDLockSuffix = ".locked"

// virtualSerialFile 是虚拟化环境（容器 / 无 SMBIOS 的虚拟机）的「虚拟机器序列号」。
//
// 物理设备的标识来自固件（DMI），与操作系统镜像无关；容器与部分虚拟机不暴露
// 独立固件标识（读到的是宿主机 DMI），因此退化为由平台在首次启动时生成一个
// 虚拟序列号，存放在数据目录（不属于操作系统镜像，故镜像克隆/刷机不会复制）。
const virtualSerialFile = "machine-serial"

// DeviceIDSource 设备标识取值来源。
const (
	SourceHardware = "hardware" // 物理机：固件 DMI/磁盘序列号派生
	SourcePlatform = "platform" // 虚拟化环境：平台虚拟序列号派生
	SourceLocked   = "locked"   // 人工指定（仓储预分配）
	SourceCached   = "cached"   // 解析失败时回退到启动期结果
)

// DeviceIDInfo 是设备标识解析结果（供本地平台与公开接口展示）。
type DeviceIDInfo struct {
	// ID 最终设备唯一标识。
	ID string `json:"id"`
	// Source 取值来源：hardware | platform | locked | cached。
	Source string `json:"source"`
	// Hardware 参与派生的硬件信息摘要（已脱敏）。
	Hardware []string `json:"hardware,omitempty"`
}

// IsVirtualized 判断当前是否运行在无法提供独立固件标识的虚拟化环境中。
//
// 容器内读取 /sys/class/dmi/id/product_uuid 得到的是宿主机（或虚拟机宿主）的值，
// 同一宿主上的多个容器完全一致，不能用于区分设备，因此这类环境改用平台序列号。
func IsVirtualized() bool {
	// 常见容器标记
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(filepath.Join(hardwareIDRoot, strings.TrimPrefix(p, "/"))); err == nil {
			return true
		}
	}
	// cgroup v1: /proc/1/cgroup 含 docker/kubepods/lxc；v2 需看 mountinfo
	if raw, err := os.ReadFile(filepath.Join(hardwareIDRoot, "proc/1/cgroup")); err == nil {
		for _, key := range []string{"docker", "kubepods", "lxc", "containerd", "podman"} {
			if strings.Contains(string(raw), key) {
				return true
			}
		}
	}
	// 环境变量标记（Kubernetes 常用）
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" || os.Getenv("container") != "" {
		return true
	}
	return false
}

// ResolveDeviceID 解析设备唯一标识与来源。
//
// 优先级：
//  1. 人工指定：<deviceIDFile>.locked 存在时以其内容为准（仓储预分配）；
//  2. 物理机：按固件信息实时派生（DMI 产品 UUID → 主板/整机序列号 → 系统盘序列号）；
//  3. 虚拟化环境（容器/无独立 SMBIOS 的虚拟机）：使用平台虚拟序列号
//     （首次启动生成并落在数据目录，随后稳定）。
//
// 标识每次调用都重新解析，不缓存、不依赖镜像内的文件，因此：
//   - 同一台设备重装/刷机后标识不变；
//   - 用同一系统镜像刷到不同设备时，各设备标识各不相同；
//   - 更换主板（物理机）才会得到新标识，符合「核心硬件变化」语义。
func ResolveDeviceID(deviceIDFile, dataDir string) (DeviceIDInfo, error) {
	deviceIDFile = strings.TrimSpace(deviceIDFile)
	if deviceIDFile != "" {
		lockPath := deviceIDFile + deviceIDLockSuffix
		if raw, err := os.ReadFile(lockPath); err == nil {
			id := strings.TrimSpace(string(raw))
			if !DeviceIDPattern.MatchString(id) {
				return DeviceIDInfo{}, fmt.Errorf("指定设备标识 %s 内容非法（需 8-64 位字母数字/短横线）", lockPath)
			}
			return DeviceIDInfo{ID: id, Source: SourceLocked}, nil
		} else if !os.IsNotExist(err) {
			return DeviceIDInfo{}, fmt.Errorf("读取指定设备标识失败: %w", err)
		}
	}

	if IsVirtualized() {
		serial, err := ensureVirtualSerial(dataDir)
		if err != nil {
			return DeviceIDInfo{}, err
		}
		parts := []string{"machine:" + serial}
		return DeviceIDInfo{
			ID:       deriveFromParts(parts),
			Source:   SourcePlatform,
			Hardware: redactHardware(parts),
		}, nil
	}

	parts := hardwareIdentity()
	if len(parts) == 0 {
		// 物理机但读不到任何固件信息（极少数精简环境）：退化为平台序列号，
		// 避免同一镜像刷机后标识相同。
		serial, err := ensureVirtualSerial(dataDir)
		if err != nil {
			return DeviceIDInfo{}, err
		}
		parts = []string{"machine:" + serial}
		return DeviceIDInfo{
			ID:       deriveFromParts(parts),
			Source:   SourcePlatform,
			Hardware: redactHardware(parts),
		}, nil
	}
	return DeviceIDInfo{ID: deriveFromParts(parts), Source: SourceHardware, Hardware: redactHardware(parts)}, nil
}

// ensureVirtualSerial 读取/生成平台虚拟序列号（仅虚拟化环境使用）。
//
// 存放于状态目录（默认 <data_dir>/state，随设备保留），不属于操作系统镜像，
// 因此刷机/克隆镜像不会带走它；同一台设备重启、容器重建后保持一致。
// 依次尝试 状态目录 → 数据目录，均不存在时在状态目录生成 128 bit 随机串。
func ensureVirtualSerial(dataDir string) (string, error) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return "", fmt.Errorf("数据目录为空，无法生成平台序列号")
	}
	candidates := []string{
		filepath.Join(dataDir, "state", virtualSerialFile),
		filepath.Join(dataDir, virtualSerialFile),
	}
	for _, path := range candidates {
		raw, err := os.ReadFile(path)
		if err == nil {
			if s := strings.TrimSpace(string(raw)); s != "" {
				return s, nil
			}
			continue
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("读取平台序列号失败: %w", err)
		}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成平台序列号失败: %w", err)
	}
	serial := "virt-" + hex.EncodeToString(buf)
	// 优先写入状态目录（随设备持久化）
	for _, path := range candidates {
		if err := writeFileAtomic(path, []byte(serial+"\n"), 0o444); err == nil {
			return serial, nil
		}
	}
	return "", fmt.Errorf("写入平台序列号失败")
}

// DeriveDeviceID 按当前平台身份派生设备标识（测试与工具使用）。
func DeriveDeviceID() string {
	if IsVirtualized() {
		serial, err := ensureVirtualSerial(os.TempDir())
		if err != nil {
			return randomDeviceID()
		}
		return deriveFromParts([]string{"machine:" + serial})
	}
	parts := hardwareIdentity()
	if len(parts) == 0 {
		return randomDeviceID()
	}
	return deriveFromParts(parts)
}

func deriveFromParts(parts []string) string {
	if len(parts) == 0 {
		return randomDeviceID()
	}
	sum := sha256.Sum256([]byte("sdwan-device-id-v1|" + strings.Join(parts, "|")))
	h := hex.EncodeToString(sum[:16])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// hardwareIdentity 返回物理机的固件/磁盘标识（按优先级）。
//
// 仅在非虚拟化环境使用：这些值由固件与磁盘提供，与操作系统镜像无关。
func hardwareIdentity() []string {
	var parts []string
	add := func(tag, value string) {
		if v := normalizeHardwareValue(value); v != "" {
			parts = append(parts, tag+":"+v)
		}
	}
	add("dmi", readSysValue("class/dmi/id/product_uuid"))
	if len(parts) == 0 {
		add("board", readSysValue("class/dmi/id/board_serial"))
	}
	if len(parts) == 0 {
		add("product", readSysValue("class/dmi/id/product_serial"))
	}
	if len(parts) == 0 {
		add("chassis", readSysValue("class/dmi/id/chassis_serial"))
	}
	// 系统盘序列号：换主板后仍能保持辨识度（与上面的固件值组合参与派生）。
	if disk := readDiskSerial(); disk != "" {
		add("disk", disk)
	}
	return parts
}

// HardwareFingerprint 返回当前平台身份指纹（排障用）。
func HardwareFingerprint() string {
	info, err := ResolveDeviceID("", "")
	if err != nil || info.ID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("sdwan-hwid-v1|" + info.ID))
	return hex.EncodeToString(sum[:16])
}

// redactHardware 轻度脱敏：仅保留类型与首尾各 2 位。
func redactHardware(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		i := strings.Index(p, ":")
		if i < 0 {
			out = append(out, p)
			continue
		}
		tag, val := p[:i], p[i+1:]
		if len(val) <= 6 {
			out = append(out, tag+":****")
		} else {
			out = append(out, tag+":"+val[:2]+"****"+val[len(val)-2:])
		}
	}
	return out
}

func normalizeHardwareValue(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, "\x00")
	if v == "" {
		return ""
	}
	lower := strings.ToLower(v)
	switch lower {
	case "none", "not specified", "not applicable", "to be filled by o.e.m.",
		"default string", "system serial number", "invalid", "0", "unknown":
		return ""
	}
	if strings.Trim(v, "0") == "" || strings.Trim(strings.ToLower(v), "f") == "" {
		return ""
	}
	return v
}

func readSysValue(rel string) string {
	paths := []string{filepath.Join(hardwareIDRoot, rel), filepath.Join("/", rel)}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if v := normalizeHardwareValue(string(raw)); v != "" {
			return v
		}
	}
	return ""
}

// readDiskSerial 返回第一个物理磁盘的序列号。
func readDiskSerial() string {
	entries, err := os.ReadDir(filepath.Join(hardwareIDRoot, "sys/block"))
	if err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") ||
				strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "zram") ||
				strings.HasPrefix(name, "sr") {
				continue
			}
			base := filepath.Join(hardwareIDRoot, "sys/block", name)
			for _, rel := range []string{"device/serial", "serial", "device/wwid", "wwid"} {
				if v := normalizeHardwareValue(readFileString(filepath.Join(base, rel))); v != "" {
					return v
				}
			}
		}
	}
	byID := filepath.Join(hardwareIDRoot, "dev/disk/by-id")
	entries, err = os.ReadDir(byID)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "ata-") && !strings.HasPrefix(name, "scsi-") &&
			!strings.HasPrefix(name, "nvme-") {
			continue
		}
		if strings.Contains(name, "-part") {
			continue
		}
		if i := strings.Index(name, "_"); i >= 0 && i+1 < len(name) {
			return normalizeHardwareValue(name[i+1:])
		}
		return normalizeHardwareValue(name)
	}
	return ""
}

func readFileString(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}

// writeFileAtomic 以临时文件 + rename 的方式原子写入。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func randomDeviceID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", os.Getpid())
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	h := hex.EncodeToString(buf)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
