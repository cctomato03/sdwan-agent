package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadOrCreateDeviceID 设备标识首次生成后保持稳定，非法内容报错。
func TestLoadOrCreateDeviceID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-id")
	id1, err := LoadOrCreateDeviceID(path)
	if err != nil {
		t.Fatalf("生成设备标识失败: %v", err)
	}
	if !DeviceIDPattern.MatchString(id1) {
		t.Fatalf("设备标识格式不正确: %s", id1)
	}
	id2, err := LoadOrCreateDeviceID(path)
	if err != nil || id2 != id1 {
		t.Fatalf("设备标识应保持不变: %s != %s (err=%v)", id1, id2, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("设备标识文件应为只读: %v %v", info.Mode(), err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("bad id!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateDeviceID(path); err == nil {
		t.Fatal("非法设备标识应报错而不是静默换号")
	}
}

// TestSetupRoundTrip 本地连接配置原子写入与读取。
func TestSetupRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup.json")
	if s, err := LoadSetup(path); err != nil || s != nil {
		t.Fatalf("不存在时应返回 nil: %v %v", s, err)
	}
	if err := SaveSetup(path, &Setup{ControllerURL: "http://c:8080", EnrollToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSetup(path)
	if err != nil || s == nil || s.ControllerURL != "http://c:8080" || s.EnrollToken != "tok" {
		t.Fatalf("读取 setup 不一致: %+v %v", s, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("setup 权限应为 0600: %v", info.Mode())
	}
}
