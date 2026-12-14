package agent

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DeviceIDPattern 设备唯一标识允许的字符：字母数字与短横线，8-64 位。
var DeviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// LoadOrCreateDeviceID 读取不可变设备标识；不存在时生成并落盘。
//
// 设备标识在出厂安装时写入 /etc/sdwan/device-id，之后永不改变；文件存在但内容
// 非法时直接报错，避免静默换号破坏库存与授权对账。
func LoadOrCreateDeviceID(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("设备标识文件路径不能为空")
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(raw))
		if !DeviceIDPattern.MatchString(id) {
			return "", fmt.Errorf("设备标识文件 %s 内容非法（需 8-64 位字母数字/短横线）", path)
		}
		return id, nil
	}
	if !os.IsNotExist(err) {
		return "", fmt.Errorf("读取设备标识失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("创建设备标识目录失败: %w", err)
	}
	id, err := newDeviceID()
	if err != nil {
		return "", err
	}
	// 先写临时文件再原子替换，避免中途断电留下半截标识。
	tmp, err := os.CreateTemp(filepath.Dir(path), ".device-id-*")
	if err != nil {
		return "", fmt.Errorf("创建设备标识临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(id + "\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("写入设备标识失败: %w", err)
	}
	if err := tmp.Chmod(0o444); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("设置设备标识权限失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("保存设备标识失败: %w", err)
	}
	return id, nil
}

func newDeviceID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成设备标识失败: %w", err)
	}
	// RFC 4122 v4 形式，便于人工识别与复制
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	h := hex.EncodeToString(buf)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32], nil
}
