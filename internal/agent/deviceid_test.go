package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadOrCreateDeviceID 设备标识首次生成后保持稳定，非法内容报错。
func TestLoadOrCreateDeviceID(t *testing.T) {
	dir := t.TempDir()
	SetHardwareIDRoot(dir)
	t.Cleanup(func() { SetHardwareIDRoot("/") })
	// 给一个固定硬件源，避免依赖宿主机
	p := filepath.Join(dir, "class/dmi/id/product_uuid")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("4C4C4544-0044-3010-8048-B6C04F4E4A32\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "device-id")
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

// TestDeriveDeviceIDStableAcrossReinstall 同一硬件重复派生一致，硬件变化后改变。
func TestDeriveDeviceIDStableAcrossReinstall(t *testing.T) {
	root := t.TempDir()
	SetHardwareIDRoot(root)
	t.Cleanup(func() { SetHardwareIDRoot("/") })

	write := func(rel, v string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("class/dmi/id/product_uuid", "4C4C4544-0044-3010-8048-B6C04F4E4A32")

	id1 := DeriveDeviceID()
	id2 := DeriveDeviceID()
	if id1 != id2 {
		t.Fatalf("同一硬件派生结果必须一致: %s != %s", id1, id2)
	}
	if !DeviceIDPattern.MatchString(id1) {
		t.Fatalf("派生标识格式不正确: %s", id1)
	}
	// 模拟重装系统：/etc/machine-id 变化不影响标识
	write("etc/machine-id", "0123456789abcdef0123456789abcdef")
	if got := DeriveDeviceID(); got != id1 {
		t.Fatalf("重装系统（machine-id 变化）后标识必须不变: %s != %s", got, id1)
	}
	// 核心硬件（DMI UUID）变化 → 新标识
	write("class/dmi/id/product_uuid", "11111111-2222-3333-4444-555555555555")
	if got := DeriveDeviceID(); got == id1 {
		t.Fatal("核心硬件变化后标识应改变")
	}
}

// TestDeriveDeviceIDPlaceholders 占位硬件字段不参与派生。
func TestDeriveDeviceIDPlaceholders(t *testing.T) {
	root := t.TempDir()
	SetHardwareIDRoot(root)
	t.Cleanup(func() { SetHardwareIDRoot("/") })
	p := filepath.Join(root, "class/dmi/id/product_uuid")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("00000000-0000-0000-0000-000000000000"), 0o644); err != nil {
		t.Fatal(err)
	}
	q := filepath.Join(root, "etc/machine-id")
	if err := os.MkdirAll(filepath.Dir(q), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := DeriveDeviceID()
	if !DeviceIDPattern.MatchString(id) {
		t.Fatalf("占位 UUID 应回落到 machine-id，实际 %s", id)
	}
}

// TestDeviceIDClonedImageRejected 克隆的系统镜像（device-id 与硬件指纹不符）应重新派生。
func TestDeviceIDClonedImageRejected(t *testing.T) {
	dir := t.TempDir()
	SetHardwareIDRoot(dir)
	t.Cleanup(func() { SetHardwareIDRoot("/") })

	writeHW := func(uuid string) {
		p := filepath.Join(dir, "class/dmi/id/product_uuid")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(uuid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeHW("4C4C4544-0044-3010-8048-B6C04F4E4A32")
	path := filepath.Join(dir, "device-id")
	idA, err := LoadOrCreateDeviceID(path)
	if err != nil {
		t.Fatal(err)
	}
	// 同一硬件：保持
	if got, _ := LoadOrCreateDeviceID(path); got != idA {
		t.Fatalf("同一硬件标识应稳定: %s != %s", got, idA)
	}
	// 模拟镜像克隆到另一台设备（硬件 UUID 变了，但 device-id 文件仍是旧的）
	writeHW("11111111-2222-3333-4444-555555555555")
	idB, err := LoadOrCreateDeviceID(path)
	if err != nil {
		t.Fatal(err)
	}
	if idB == idA {
		t.Fatal("克隆镜像在新硬件上必须重新派生设备标识，避免整批设备共号")
	}
	// 重新派生后应稳定
	if got, _ := LoadOrCreateDeviceID(path); got != idB {
		t.Fatalf("重新派生后应稳定: %s != %s", got, idB)
	}
	// locked：人工指定标识，不因硬件指纹不同而覆盖（只读文件需先放开写权限）
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("manual-device-id-0001\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+deviceIDLockSuffix, []byte("manual\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	writeHW("22222222-3333-4444-5555-666666666666")
	if got, _ := LoadOrCreateDeviceID(path); got != "manual-device-id-0001" {
		t.Fatalf("locked 标识不应被覆盖: %s", got)
	}
}
