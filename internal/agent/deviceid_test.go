package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hwRoot 准备隔离的硬件根目录并写入 DMI UUID；virtual 控制是否模拟容器环境。
func hwRoot(t *testing.T, uuid string) string {
	t.Helper()
	root := t.TempDir()
	SetHardwareIDRoot(root)
	t.Cleanup(func() { SetHardwareIDRoot("/") })
	if uuid != "" {
		p := filepath.Join(root, "class/dmi/id/product_uuid")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(uuid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// markVirtual 在硬件根目录放置容器标记，使 IsVirtualized 返回 true。
func markVirtual(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, ".dockerenv"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDeviceIDPhysicalUsesFirmware 物理机按固件标识派生，与操作系统镜像无关。
func TestDeviceIDPhysicalUsesFirmware(t *testing.T) {
	root := hwRoot(t, "4C4C4544-0044-3010-8048-B6C04F4E4A32")
	dataDir := filepath.Join(root, "var/lib/sdwan")
	cache := filepath.Join(root, "etc/sdwan/device-id")

	info, err := ResolveDeviceID(cache, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Source != SourceHardware || !DeviceIDPattern.MatchString(info.ID) {
		t.Fatalf("物理机应来自固件派生: %+v", info)
	}
	// 删除任何缓存文件后再解析：结果不变（证明不依赖文件）
	_ = os.Remove(cache)
	again, err := ResolveDeviceID(cache, dataDir)
	if err != nil || again.ID != info.ID {
		t.Fatalf("物理机解析应稳定: %+v (%v)", again, err)
	}
}

// TestDeviceIDSameImageDifferentMachines 同一镜像刷到不同机器：标识各不相同。
func TestDeviceIDSameImageDifferentMachines(t *testing.T) {
	root := hwRoot(t, "4C4C4544-0044-3010-8048-B6C04F4E4A32")
	dataDir := filepath.Join(root, "var/lib/sdwan")
	cache := filepath.Join(root, "etc/sdwan/device-id")
	// 模拟镜像里已经带着上一台设备的缓存
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("stale-image-id-0001\n"), 0o444); err != nil {
		t.Fatal(err)
	}

	a, _ := ResolveDeviceID(cache, dataDir)

	// 另一台机器：固件不同（镜像里的缓存文件仍在）
	root2 := hwRoot(t, "11111111-2222-3333-4444-555555555555")
	dataDir2 := filepath.Join(root2, "var/lib/sdwan")
	cache2 := filepath.Join(root2, "etc/sdwan/device-id")
	if err := os.MkdirAll(filepath.Dir(cache2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache2, []byte("stale-image-id-0001\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	b, _ := ResolveDeviceID(cache2, dataDir2)

	if a.ID == b.ID || a.ID == "stale-image-id-0001" || b.ID == "stale-image-id-0001" {
		t.Fatalf("不同设备必须得到不同标识，且不受镜像残留文件影响: %s / %s", a.ID, b.ID)
	}
}

// TestDeviceIDStableAcrossReinstall 重装系统（machine-id 变化）不影响物理机标识。
func TestDeviceIDStableAcrossReinstall(t *testing.T) {
	root := hwRoot(t, "4C4C4544-0044-3010-8048-B6C04F4E4A32")
	dataDir := filepath.Join(root, "var/lib/sdwan")
	write := func(rel, v string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/machine-id", "0123456789abcdef0123456789abcdef")
	a, _ := ResolveDeviceID("", dataDir)
	write("etc/machine-id", "fedcba9876543210fedcba9876543210")
	b, _ := ResolveDeviceID("", dataDir)
	if a.ID != b.ID {
		t.Fatalf("重装系统标识必须不变: %s != %s", a.ID, b.ID)
	}
}

// TestDeviceIDVirtualUsesPlatformSerial 容器/虚拟机使用平台序列号，各实例互不相同。
func TestDeviceIDVirtualUsesPlatformSerial(t *testing.T) {
	root := hwRoot(t, "host-dmi-uuid")
	markVirtual(t, root)
	dataDir := filepath.Join(root, "var/lib/sdwan")
	cache := filepath.Join(root, "etc/sdwan/device-id")

	a, err := ResolveDeviceID(cache, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Source != SourcePlatform {
		t.Fatalf("容器环境应使用平台序列号: %+v", a)
	}
	// 重复解析稳定
	if again, _ := ResolveDeviceID(cache, dataDir); again.ID != a.ID {
		t.Fatalf("平台序列号解析应稳定: %s != %s", again.ID, a.ID)
	}
	// 删除 device-id 缓存不影响（序列号在数据目录）
	_ = os.Remove(cache)
	if again, _ := ResolveDeviceID(cache, dataDir); again.ID != a.ID {
		t.Fatalf("删除缓存后应稳定: %s != %s", again.ID, a.ID)
	}
	// 另一个容器（不同数据目录）得到不同标识，即使宿主 DMI 相同
	otherData := filepath.Join(root, "var/lib/sdwan2")
	b, _ := ResolveDeviceID("", otherData)
	if b.ID == a.ID {
		t.Fatal("同宿主的不同容器必须得到不同标识")
	}
}

// TestDeviceIDLockedOverride 人工指定标识（仓储预分配）优先。
func TestDeviceIDLockedOverride(t *testing.T) {
	root := hwRoot(t, "4C4C4544-0044-3010-8048-B6C04F4E4A32")
	cache := filepath.Join(root, "etc/sdwan/device-id")
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache+deviceIDLockSuffix, []byte("manual-device-id-0001\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	info, err := ResolveDeviceID(cache, filepath.Join(root, "data"))
	if err != nil || info.ID != "manual-device-id-0001" || info.Source != SourceLocked {
		t.Fatalf("人工指定标识应生效: %+v %v", info, err)
	}
}

// TestDeviceIDInfoRedacted 硬件摘要脱敏，不泄露完整序列号。
func TestDeviceIDInfoRedacted(t *testing.T) {
	root := hwRoot(t, "4C4C4544-0044-3010-8048-B6C04F4E4A32")
	info, err := ResolveDeviceID("", filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Hardware) == 0 {
		t.Fatal("应返回硬件来源摘要")
	}
	for _, h := range info.Hardware {
		if !strings.Contains(h, "*") {
			t.Fatalf("硬件摘要应脱敏: %s", h)
		}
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

// TestVirtualSerialPersistsAcrossRestart 平台序列号存于状态目录，容器重建后标识不变。
func TestVirtualSerialPersistsAcrossRestart(t *testing.T) {
	root := hwRoot(t, "host-dmi-uuid")
	markVirtual(t, root)
	dataDir := filepath.Join(root, "var/lib/sdwan")
	if err := os.MkdirAll(filepath.Join(dataDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	a, err := ResolveDeviceID("", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	// 序列号应落在 state 目录
	if _, err := os.Stat(filepath.Join(dataDir, "state", virtualSerialFile)); err != nil {
		t.Fatalf("平台序列号应写入状态目录: %v", err)
	}
	// 模拟容器重建：/var/lib/sdwan 下非 state 内容丢失
	entries, _ := os.ReadDir(dataDir)
	for _, e := range entries {
		if e.Name() != "state" {
			_ = os.RemoveAll(filepath.Join(dataDir, e.Name()))
		}
	}
	b, err := ResolveDeviceID("", dataDir)
	if err != nil || b.ID != a.ID {
		t.Fatalf("容器重建后标识应保持: %s != %s (%v)", a.ID, b.ID, err)
	}
}
