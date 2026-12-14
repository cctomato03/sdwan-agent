package agent

import (
	"context"
	"sync"
	"testing"
	"time"
)

// TestNetwatchFailoverToBackup 验证主链路故障时自动切换到备用链路（指标 32）。
func TestNetwatchFailoverToBackup(t *testing.T) {
	state := map[string]bool{
		"wlan0": false, // 主链路故障
		"wwan0": true,  // 备用链路健康
	}
	nw := NewNetwatch("wlan0", "wwan0", time.Second, nil).
		WithProbe(func(iface string) (string, bool) {
			if state[iface] {
				return "10.0.0." + iface[len(iface)-1:], true
			}
			return "", false
		})

	st := nw.detect()
	if st.Interface != "wwan0" {
		t.Fatalf("Interface = %q, want wwan0", st.Interface)
	}
	if !st.Healthy {
		t.Error("Healthy = false, want true")
	}
	if !st.Backup {
		t.Error("Backup = false, want true")
	}
	if st.Address == "" {
		t.Error("Address 为空")
	}
}

// TestNetwatchRecoverToPrimary 验证主链路恢复后自动回切主链路。
func TestNetwatchRecoverToPrimary(t *testing.T) {
	state := map[string]bool{
		"eth0":  true, // 主链路恢复
		"wwan0": true, // 备用链路也健康
	}
	nw := NewNetwatch("eth0", "wwan0", time.Second, nil).
		WithProbe(func(iface string) (string, bool) {
			if state[iface] {
				return "192.168.1.1", true
			}
			return "", false
		})

	st := nw.detect()
	if st.Interface != "eth0" {
		t.Fatalf("主链路健康时 Interface = %q, want eth0", st.Interface)
	}
	if st.Backup {
		t.Error("Backup = true, want false（主链路健康时不使用备用）")
	}
}

// TestNetwatchAllDown 验证主备链路都故障时进入不健康状态。
func TestNetwatchAllDown(t *testing.T) {
	nw := NewNetwatch("eth0", "wwan0", time.Second, nil).
		WithProbe(func(string) (string, bool) {
			return "", false
		})

	st := nw.detect()
	if st.Healthy {
		t.Error("Healthy = true, want false（双链路均故障）")
	}
	if st.Interface != "" {
		t.Errorf("Interface = %q, want 空", st.Interface)
	}
	if st.Address != "" {
		t.Errorf("Address = %q, want 空", st.Address)
	}
}

// TestNetwatchOnChangeCallback 验证状态变化时触发 onChange 回调。
func TestNetwatchOnChangeCallback(t *testing.T) {
	state := map[string]bool{
		"eth0":  false, // 主链路故障
		"wwan0": true,  // 备用链路健康
	}
	var mu sync.Mutex
	var changes []LinkState
	onChange := func(st LinkState) {
		mu.Lock()
		defer mu.Unlock()
		changes = append(changes, st)
	}
	nw := NewNetwatch("eth0", "wwan0", time.Second, onChange).
		WithProbe(func(iface string) (string, bool) {
			if state[iface] {
				return "10.0.0.1", true
			}
			return "", false
		})

	st := nw.detect()
	mu.Lock()
	defer mu.Unlock()
	if len(changes) == 0 {
		t.Fatal("onChange 未触发")
	}
	if changes[0].Interface != st.Interface {
		t.Errorf("onChange Interface = %q, want %q", changes[0].Interface, st.Interface)
	}
}

// TestNetwatchDisabled 验证主备接口都为空时不启用探测。
func TestNetwatchDisabled(t *testing.T) {
	nw := NewNetwatch("", "", time.Second, nil)
	if nw.enabled() {
		t.Error("enabled() = true, want false")
	}
	st := nw.detect()
	if st.Healthy {
		t.Error("Healthy = true, want false（未配置接口）")
	}
}

// TestNetwatchStartLoop 验证 Start 循环在 ctx 取消后退出。
func TestNetwatchStartLoop(t *testing.T) {
	probeCalls := 0
	var mu sync.Mutex
	nw := NewNetwatch("eth0", "", 50*time.Millisecond, nil).
		WithProbe(func(iface string) (string, bool) {
			mu.Lock()
			defer mu.Unlock()
			probeCalls++
			return "192.168.1.1", true
		})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	nw.Start(ctx)
	mu.Lock()
	defer mu.Unlock()
	if probeCalls < 2 {
		t.Fatalf("探测次数 = %d, want >= 2", probeCalls)
	}
}
