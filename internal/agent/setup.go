package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Setup 是设备本地管理界面保存的连接配置（优先于 yaml 中的 controller_url/enroll_token）。
type Setup struct {
	ControllerURL string `json:"controllerUrl"`
	EnrollToken   string `json:"enrollToken,omitempty"`
}

// LoadSetup 读取本地 setup.json；不存在返回 (nil,nil)。
func LoadSetup(path string) (*Setup, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取设备 setup 配置失败: %w", err)
	}
	var s Setup
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("解析设备 setup 配置失败: %w", err)
	}
	s.ControllerURL = strings.TrimSpace(s.ControllerURL)
	s.EnrollToken = strings.TrimSpace(s.EnrollToken)
	return &s, nil
}

// SaveSetup 原子写入 setup.json（0600）。
func SaveSetup(path string, s *Setup) error {
	if s == nil {
		return fmt.Errorf("setup 不能为空")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("创建设置目录失败: %w", err)
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".setup-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// ClearSetup 删除本地连接配置（回滚到未注册时使用）；不存在时返回 nil。
func ClearSetup(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
