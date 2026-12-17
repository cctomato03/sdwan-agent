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

// device-id 旁边记录派生时的硬件指纹，用于识别“系统镜像被克隆到另一台设备”。
const (
	deviceIDSourceSuffix = ".source"
	deviceIDLockSuffix   = ".locked"
	// deviceIDFingerprintTag 指纹算法版本，调整派生规则时递增。
	deviceIDFingerprintTag = "sdwan-hwid-v1"
)

// LoadOrCreateDeviceID 读取不可变设备标识；不存在或与当前硬件不符时按核心硬件派生。
//
// 标识来源（保证重装操作系统后不变）：BIOS/DMI 产品 UUID → 主板序列号 →
// 系统盘序列号 → /etc/machine-id（兜底，重装会变）。只要核心硬件不变，
// 派生结果就一致；仅更换主板或系统盘才会得到新标识。
//
// 批量克隆场景：出厂系统镜像里会带着镜像制作机的 device-id。这里额外记录
// 派生时的硬件指纹（device-id.source），启动时若指纹与当前硬件不符，说明该
// 标识来自另一台设备，会按当前硬件重新派生并覆盖，避免整批设备共用同一标识。
//
// 显式指定：存在 device-id.locked 时视为「人工指定」，永不因硬件指纹不符而覆盖
// （安装脚本 --device-id 或仓储预分配时使用）。
func LoadOrCreateDeviceID(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("设备标识文件路径不能为空")
	}
	lockPath := path + deviceIDLockSuffix
	sourcePath := path + deviceIDSourceSuffix
	fingerprint := HardwareFingerprint()

	raw, readErr := os.ReadFile(path)
	if readErr == nil {
		id := strings.TrimSpace(string(raw))
		if !DeviceIDPattern.MatchString(id) {
			return "", fmt.Errorf("设备标识文件 %s 内容非法（需 8-64 位字母数字/短横线）", path)
		}
		locked := fileExists(lockPath)
		if locked {
			return id, nil
		}
		stored := strings.TrimSpace(readFileString(sourcePath))
		switch {
		case stored == "":
			// 老版本/未记录指纹：补记当前硬件指纹，保留原标识（不追溯更换）。
			if err := writeFileAtomic(sourcePath, []byte(fingerprint+"\n"), 0o444); err != nil {
				return id, nil
			}
			return id, nil
		case stored == fingerprint:
			return id, nil
		default:
			// 指纹不一致：系统镜像被克隆到另一台设备，按当前硬件重新派生。
			newID := DeriveDeviceID()
			if err := saveDeviceID(path, newID, fingerprint); err != nil {
				return "", err
			}
			return newID, nil
		}
	}
	if readErr != nil && !os.IsNotExist(readErr) {
		return "", fmt.Errorf("读取设备标识失败: %w", readErr)
	}

	id := DeriveDeviceID()
	if err := saveDeviceID(path, id, fingerprint); err != nil {
		return "", err
	}
	return id, nil
}

// saveDeviceID 原子写入设备标识与硬件指纹（标识文件 0444，指纹 0444）。
func saveDeviceID(path, id, fingerprint string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建设备标识目录失败: %w", err)
	}
	if err := writeFileAtomic(path, []byte(id+"\n"), 0o444); err != nil {
		return fmt.Errorf("写入设备标识失败: %w", err)
	}
	if err := writeFileAtomic(path+deviceIDSourceSuffix, []byte(fingerprint+"\n"), 0o444); err != nil {
		return fmt.Errorf("写入设备指纹失败: %w", err)
	}
	return nil
}

// writeFileAtomic 以临时文件 + rename 的方式原子写入。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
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

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// HardwareFingerprint 返回当前核心硬件的指纹（与设备标识派生同源）。
//
// 无可用硬件信息时返回空串：此时无法判断镜像是否被克隆，保留原标识。
func HardwareFingerprint() string {
	parts := hardwareIdentity()
	if len(parts) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(deviceIDFingerprintTag + "|" + strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:16])
}

// DeriveDeviceID 按核心硬件派生设备标识（UUID v4 形式，便于人工识别与复制）。
//
// 派生是确定性的：同一硬件重复调用得到同一标识；不同硬件得到不同标识。
func DeriveDeviceID() string {
	parts := hardwareIdentity()
	if len(parts) == 0 {
		// 极端兜底：随机生成（无法保证重装不变，仅避免无法启动）。
		return randomDeviceID()
	}
	sum := sha256.Sum256([]byte("sdwan-device-id-v1|" + strings.Join(parts, "|")))
	h := hex.EncodeToString(sum[:16])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// hardwareIdentity 返回参与设备标识派生的硬件信息（按优先级去重）。
func hardwareIdentity() []string {
	var parts []string
	add := func(tag, value string) {
		value = normalizeHardwareValue(value)
		if value == "" {
			return
		}
		parts = append(parts, tag+":"+value)
	}

	dmiUUID := readSysValue("class/dmi/id/product_uuid")
	boardSerial := readSysValue("class/dmi/id/board_serial")
	productSerial := readSysValue("class/dmi/id/product_serial")
	diskSerial := readDiskSerial()
	machineID := readSysValue("etc/machine-id")

	// 主板/DMI 标识优先级最高：重装系统不变，且唯一对应一台设备。
	add("dmi", dmiUUID)
	if len(parts) == 0 {
		add("board", boardSerial)
	}
	if len(parts) == 0 {
		add("product", productSerial)
	}
	// 系统盘序列号作为补充：更换主板后仍能保持部分辨识度。
	add("disk", diskSerial)
	// machine-id 在重装系统后会变化，只在没有任何硬件标识时兜底。
	if len(parts) == 0 {
		add("machine", machineID)
	}
	if len(parts) == 0 {
		if hostname, err := os.Hostname(); err == nil {
			add("host", hostname)
		}
	}
	return parts
}

// normalizeHardwareValue 过滤占位/无效的硬件字段。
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
	// 全 0/全 F 的占位 UUID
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
	// /dev/disk/by-id 中的 ata-*/scsi-*/nvme-* 名称包含序列号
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
