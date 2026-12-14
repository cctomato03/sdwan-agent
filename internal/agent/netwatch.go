package agent

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// LinkState 描述当前活跃链路的探测结论（指标 32：有线 + 4G/5G 双出口主备）。
type LinkState struct {
	// Interface 当前活跃的物理接口名。
	Interface string
	// Address 该接口上探测到的 IPv4 地址；为空表示不可用。
	Address string
	// Healthy 链路是否健康（接口 UP 且有可用地址）。
	Healthy bool
	// Backup 是否正在使用备用链路（主链路故障时的切换结果）。
	Backup bool
	// Reason 状态变化的简述，用于日志与上报留痕。
	Reason string
}

// linkProbe 返回指定接口名上的 IPv4 地址与是否健康。
// 可注入替换以便单测；默认实现查询真实网络栈。
type linkProbe func(iface string) (addr string, healthy bool)

// 默认探测：接口必须存在且 UP，并至少有一个非回环 IPv4 地址。
func defaultLinkProbe(iface string) (string, bool) {
	if iface == "" {
		return "", false
	}
	inf, err := net.InterfaceByName(iface)
	if err != nil || inf == nil {
		return "", false
	}
	if inf.Flags&net.FlagUp == 0 {
		return "", false
	}
	addrs, err := inf.Addrs()
	if err != nil {
		return "", false
	}
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP == nil {
			continue
		}
		ip4 := ipn.IP.To4()
		if ip4 == nil || ip4.IsLoopback() || ip4.IsUnspecified() {
			continue
		}
		return ip4.String(), true
	}
	return "", false
}

// Netwatch 周期探测主链路，故障时切换到备用链路，恢复后回切主链路。
//
// 每个探测周期调用一次 probe（默认查真实网络栈）；状态变化时通过 onChange
// 回调通知 Agent（用于更新上报地址并触发 Nebula 实例重新应用）。
type Netwatch struct {
	primary  string
	backup   string
	interval time.Duration
	probe    linkProbe
	onChange func(LinkState)
	log      interface{ Info(string, ...any) }

	mu    sync.Mutex
	state LinkState
}

// NewNetwatch 创建链路探测器。primary 为主用接口（指标 32 主链路），
// backup 为备用接口（4G/5G/WiFi）。两者都为空表示不启用探测。
func NewNetwatch(primary, backup string, interval time.Duration, onChange func(LinkState)) *Netwatch {
	if interval <= 0 {
		interval = defaultNetwatchInterval
	}
	return &Netwatch{
		primary:  primary,
		backup:   backup,
		interval: interval,
		probe:    defaultLinkProbe,
		onChange: onChange,
	}
}

const defaultNetwatchInterval = 10 * time.Second

// WithProbe 注入探测函数（单测用）。
func (n *Netwatch) WithProbe(p linkProbe) *Netwatch {
	n.probe = p
	return n
}

// State 返回当前链路状态快照。
func (n *Netwatch) State() LinkState {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.state
}

// enabled 是否至少配置了一个接口。
func (n *Netwatch) enabled() bool {
	return n.primary != "" || n.backup != ""
}

// detect 执行一次探测：主链路优先，故障时切备用。
// 状态发生变化时调用 onChange 并更新内部状态。
func (n *Netwatch) detect() LinkState {
	next := LinkState{Reason: "主备链路均不可用"}

	if addr, ok := n.probe(n.primary); ok {
		next = LinkState{Interface: n.primary, Address: addr, Healthy: true, Backup: false,
			Reason: "主链路健康"}
	} else if addr, ok := n.probe(n.backup); ok {
		next = LinkState{Interface: n.backup, Address: addr, Healthy: true, Backup: true,
			Reason: "主链路故障，已切换备用链路"}
	}

	prev := n.State()
	if next.Interface != prev.Interface || next.Healthy != prev.Healthy {
		next.Reason = fmt.Sprintf("%s（前一状态: iface=%s healthy=%v）",
			next.Reason, prev.Interface, prev.Healthy)
	}
	n.mu.Lock()
	n.state = next
	n.mu.Unlock()
	if n.onChange != nil {
		n.onChange(next)
	}
	return next
}

// Start 启动探测循环，直到 ctx 取消。立即探测一次，之后按 interval 周期探测。
func (n *Netwatch) Start(ctx context.Context) {
	if !n.enabled() {
		return
	}
	n.detect()
	ticker := time.NewTicker(n.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.detect()
		}
	}
}
