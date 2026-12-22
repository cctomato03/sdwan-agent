package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/cctomato03/sdwan-agent/internal/nebula"
	"github.com/cctomato03/sdwan-agent/pkg/errs"
)

const (
	// minHeartbeatInterval 心跳间隔下限，避免误配 0/1s 打爆控制器。
	minHeartbeatInterval = 5 * time.Second
	// defaultHeartbeatInterval 未配置时的心跳间隔。
	defaultHeartbeatInterval = 15 * time.Second
	// tokenInvalidBackoff 令牌失效后的长退避：不再高频重试，等待人工处理。
	tokenInvalidBackoff = 60 * time.Second
	// blockedBackoff 节点被阻断/吊销后的初始退避。
	blockedBackoff = 30 * time.Second
	// maxBackoff 退避上限。
	maxBackoff = 5 * time.Minute
	// ackErrorLimit 回执错误信息最大字节数（控制器侧也有同样约束）。
	ackErrorLimit = 512
)

// Config 是 Agent 运行时配置。
//
// 与 internal/config.AgentConfig 解耦，便于测试与嵌入式复用；cmd/agent
// 负责把 yaml 配置转换成该结构。
type Config struct {
	ControllerURL string
	EnrollToken   string
	SN            string
	DataDir       string
	NebulaBin     string
	StateDir      string
	// PublicIP 是节点对控制器可见的地址，写入入网申请与心跳；
	// 用于控制面生成 Nebula 灯塔静态发现表。为空时按控制器出接口自动探测。
	PublicIP           string
	ManageNebula       bool
	InsecureSkipVerify bool

	// Interface 主用物理网卡；BackupInterface 备用物理网卡（4G/5G/WiFi）。
	// 两者任一非空时启用链路探测与主备切换（指标 32）。
	Interface       string
	BackupInterface string
	// NetwatchInterval 链路探测周期，默认 10s。
	NetwatchInterval time.Duration

	HeartbeatInterval time.Duration
	AgentVersion      string

	// DeviceIDFile 不可变设备标识文件（默认 /etc/sdwan/device-id 或 StateDir/device-id）。
	DeviceIDFile string
	// SetupPath 本地 Web 保存的控制器/令牌配置（优先于 yaml）。
	SetupPath string
	// WebListen 本地管理界面监听地址；为空表示不启用。
	WebListen string
	// WebPINFile 本地管理界面 PIN 文件。
	WebPINFile string

	Logger *slog.Logger
	// LogBuffer 可选：本地管理界面展示的最近日志。
	LogBuffer *LogBuffer
}

// normalized 返回补齐默认值并校验后的副本。
func (c Config) normalized() (Config, error) {
	c.ControllerURL = strings.TrimSpace(c.ControllerURL)
	c.EnrollToken = strings.TrimSpace(c.EnrollToken)
	c.SN = strings.TrimSpace(c.SN)
	c.DataDir = strings.TrimSpace(c.DataDir)
	c.NebulaBin = strings.TrimSpace(c.NebulaBin)
	c.StateDir = strings.TrimSpace(c.StateDir)
	c.PublicIP = strings.TrimSpace(c.PublicIP)
	c.AgentVersion = strings.TrimSpace(c.AgentVersion)
	c.Interface = strings.TrimSpace(c.Interface)
	c.BackupInterface = strings.TrimSpace(c.BackupInterface)
	if c.NetwatchInterval <= 0 {
		c.NetwatchInterval = defaultNetwatchInterval
	}

	if c.ControllerURL == "" {
		return c, fmt.Errorf("控制器地址不能为空（sdwan.agent.controller_url）")
	}
	if c.DataDir == "" {
		return c, fmt.Errorf("数据目录不能为空（sdwan.agent.data_dir）")
	}
	if !filepath.IsAbs(c.DataDir) {
		return c, fmt.Errorf("数据目录必须是绝对路径: %s", c.DataDir)
	}
	c.DataDir = filepath.Clean(c.DataDir)
	if c.DataDir == "/" {
		return c, fmt.Errorf("数据目录不能是根目录")
	}
	if c.StateDir == "" {
		c.StateDir = filepath.Join(c.DataDir, "state")
	} else {
		if !filepath.IsAbs(c.StateDir) {
			return c, fmt.Errorf("状态目录必须是绝对路径: %s", c.StateDir)
		}
		c.StateDir = filepath.Clean(c.StateDir)
	}
	if c.DeviceIDFile == "" {
		if _, err := os.Stat("/etc/sdwan/device-id"); err == nil {
			c.DeviceIDFile = "/etc/sdwan/device-id"
		} else {
			c.DeviceIDFile = filepath.Join(c.StateDir, "device-id")
		}
	}
	if c.SetupPath == "" {
		c.SetupPath = filepath.Join(c.StateDir, "setup.json")
	}
	if c.WebPINFile == "" {
		c.WebPINFile = filepath.Join(c.StateDir, "web-pin")
	}
	if c.HeartbeatInterval <= 0 {
		c.HeartbeatInterval = defaultHeartbeatInterval
	}
	if c.HeartbeatInterval < minHeartbeatInterval {
		c.HeartbeatInterval = minHeartbeatInterval
	}
	if c.SN == "" {
		sn, err := machineSN()
		if err != nil {
			return c, err
		}
		c.SN = sn
	}
	if c.AgentVersion == "" {
		c.AgentVersion = "dev"
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c, nil
}

// machineSN 从 /etc/machine-id 读取稳定节点标识。
func machineSN() (string, error) {
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if sn := strings.TrimSpace(string(raw)); sn != "" {
			return sn, nil
		}
	}
	return "", fmt.Errorf("无法读取 machine-id，请通过 -sn 或 sdwan.agent.sn 指定节点序列号")
}

// detectPublicIP 通过一次 UDP dial 得到访问控制器时使用的本地地址。
//
// UDP 是连接无关的，Dial 不会发送任何报文；仅由内核选路决定源地址。
// 该地址对控制器而言就是本节点的可达地址，用于灯塔静态发现表。
// 控制器地址非法、DNS 解析失败或得到未指定地址时返回空串。
func detectPublicIP(controllerURL string) string {
	u, err := url.Parse(strings.TrimSpace(controllerURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	conn, err := net.DialTimeout("udp", net.JoinHostPort(host, port), 2*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP == nil || addr.IP.IsUnspecified() {
		return ""
	}
	return addr.IP.String()
}

// Agent 是节点侧运行时。所有网络/进程状态只在 Run 的单个 goroutine 内修改，
// 因此不需要额外的锁；Manager 自身保证并发安全。
type Agent struct {
	cfg      Config
	log      *slog.Logger
	logBuf   *LogBuffer
	client   *Client
	state    *State
	deviceID string
	statusMu sync.RWMutex
	status   AgentStatus

	mgr     *nebula.Manager
	applied map[uint64]nebula.InstanceSpec
	// noConfig 记录“控制器尚无配置”的网络版本，避免每个心跳都徒劳拉取。
	noConfig map[uint64]int64
	firstRun bool
	// netwatch 主备链路探测（指标 32）；未配置接口时为 nil。
	netwatch *Netwatch
	// credsRefreshed 幂等标记：本轮（自首次未成功下发配置以来）已通过刷新凭据
	// 触发过一次证书重签，配置拉取成功前只重签一次，避免每轮心跳都重签。
	credsRefreshed bool

	// activeLink 原子保存 netwatch 探测出的当前链路状态（指标 32）。
	// 由 netwatch goroutine 写入、心跳 goroutine 读取，故用 atomic。
	activeLink atomic.Value // LinkState

	// 测试注入点：默认使用可被 ctx 打断的真实等待。
	sleep func(context.Context, time.Duration) error
}

// New 创建 Agent。不会发起任何网络请求。
func New(cfg Config) (*Agent, error) {
	norm, err := cfg.normalized()
	if err != nil {
		return nil, err
	}
	client, err := NewClient(norm.ControllerURL, norm.InsecureSkipVerify)
	if err != nil {
		return nil, err
	}
	state, err := LoadState(norm.StateDir)
	if err != nil {
		return nil, err
	}
	// 设备标识按平台身份实时解析（物理机读固件、容器用平台序列号），
	// 不依赖操作系统镜像内的文件，见 ResolveDeviceID。
	deviceResolved, err := ResolveDeviceID(norm.DeviceIDFile, norm.DataDir)
	if err != nil {
		return nil, err
	}
	deviceID := deviceResolved.ID
	if norm.DeviceIDFile != "" {
		_ = writeFileAtomic(norm.DeviceIDFile, []byte(deviceID+"\n"), 0o444)
	}
	if state.AgentToken != "" {
		client.SetToken(state.AgentToken)
	}
	logBuf := norm.LogBuffer
	if logBuf == nil {
		logBuf = NewLogBuffer(500)
	}
	a := &Agent{
		cfg:      norm,
		log:      norm.Logger,
		logBuf:   logBuf,
		client:   client,
		state:    state,
		deviceID: deviceID,
		status: AgentStatus{
			Phase:      "starting",
			Message:    "设备尚未入网",
			Enrollment: "not_enrolled",
			DeviceID:   deviceID,
			Networks:   []NetworkStatus{},
		},
		applied:  make(map[uint64]nebula.InstanceSpec),
		noConfig: make(map[uint64]int64),
		firstRun: true,
		sleep:    sleepCtx,
	}
	if state.NodeID != 0 && state.AgentToken != "" {
		a.status.Phase = "waiting"
		a.status.Message = "已完成入网，等待控制器连接"
		a.status.Enrollment = "claimed"
		a.status.NodeID = state.NodeID
	}
	// 设备本地管理界面保存的控制器/令牌优先于 yaml（出库现场配置）。
	if setup, err := LoadSetup(norm.SetupPath); err != nil {
		a.log.Warn("读取本地 setup 配置失败，使用 yaml 配置", "error", err)
	} else if setup != nil && setup.ControllerURL != "" {
		if err := a.applySetup(setup); err != nil {
			return nil, err
		}
	}
	// 已入网节点重启：若状态文件记录了管理通道 mTLS 地址，按本机 mgmt 证书恢复。
	if state.MgmtURL != "" {
		if err := a.enableMTLS(state.MgmtURL, state.ControllerCA); err != nil {
			a.log.Warn("恢复管理通道 mTLS 失败，暂用 HTTP", "error", err)
		} else {
			a.log.Info("管理通道 mTLS 已启用", "url", state.MgmtURL)
		}
	}
	if norm.ManageNebula {
		if norm.NebulaBin == "" {
			a.log.Warn("manage_nebula=true 但未配置 nebula_bin，实例启动将失败")
		}
		a.mgr = nebula.NewManager(norm.NebulaBin, norm.DataDir)
	}
	// 主备链路探测（指标 32）：配置了主/备接口才启用。
	if norm.Interface != "" || norm.BackupInterface != "" {
		a.netwatch = NewNetwatch(norm.Interface, norm.BackupInterface, norm.NetwatchInterval,
			func(st LinkState) {
				a.activeLink.Store(st)
				if st.Healthy {
					a.log.Info("链路状态更新",
						"iface", st.Interface, "address", st.Address,
						"backup", st.Backup, "reason", st.Reason)
				} else {
					a.log.Warn("主备链路均不可用", "iface", st.Interface, "reason", st.Reason)
				}
			})
	}
	return a, nil
}

// applySetup 用本地 setup 覆盖控制器地址与入网令牌（并重建 HTTP 客户端）。
func (a *Agent) applySetup(s *Setup) error {
	client, err := NewClient(s.ControllerURL, a.cfg.InsecureSkipVerify)
	if err != nil {
		return fmt.Errorf("本地 setup 中的控制器地址非法: %w", err)
	}
	if a.state.AgentToken != "" {
		client.SetToken(a.state.AgentToken)
	}
	a.client = client
	a.cfg.ControllerURL = s.ControllerURL
	if strings.TrimSpace(s.EnrollToken) != "" {
		a.cfg.EnrollToken = strings.TrimSpace(s.EnrollToken)
	}
	a.log.Info("已应用本地设备配置", "controller", s.ControllerURL)
	return nil
}

// DeviceIDInfo 实时解析设备标识与来源（每次调用都重新读取当前硬件）。
//
// 本地平台与公开接口都通过它获取 device-id，避免依赖可能被镜像克隆带走的缓存文件。
func (a *Agent) DeviceIDInfo() DeviceIDInfo {
	info, err := ResolveDeviceID(a.cfg.DeviceIDFile, a.cfg.DataDir)
	if err != nil || info.ID == "" {
		// 解析失败时回退到启动期结果，保证界面仍可用。
		return DeviceIDInfo{ID: a.deviceID, Source: SourceCached}
	}
	return info
}

// State 返回当前状态副本（供诊断/测试，不暴露内部可变引用）。
func (a *Agent) State() State {
	out := *a.state
	out.AppliedVersions = make(map[string]int64, len(a.state.AppliedVersions))
	for k, v := range a.state.AppliedVersions {
		out.AppliedVersions[k] = v
	}
	return out
}

// Run 启动 Agent 主循环，直到 ctx 取消。
//
// 心跳与配置同步在同一个 goroutine 内串行执行：先心跳，再按需拉取/落盘，
// 最后等待下一个心跳周期。这保证 Manager.Apply 永远不会并发执行。
func (a *Agent) Run(ctx context.Context) error {
	defer a.stopAll()

	// 节点公网地址用于控制面生成 Nebula 灯塔静态发现表。未显式配置时按
	// 控制器出接口自动探测（UDP dial 不发送任何报文）；失败则留空，
	// 由管理员在控制面补录，不影响入网与心跳。
	if a.cfg.PublicIP == "" {
		if ip := detectPublicIP(a.cfg.ControllerURL); ip != "" {
			a.cfg.PublicIP = ip
			a.log.Info("自动探测节点地址", "publicIp", ip)
		} else {
			a.log.Warn("无法自动探测节点地址，请通过 -public-ip 或 sdwan.agent.public_ip 显式配置")
		}
	}

	// 主备链路探测（指标 32）：后台 goroutine 周期探测，状态变化时回调更新
	// activeLink，心跳上报当前活跃地址；链路切换不阻塞主循环。
	if a.netwatch != nil {
		go a.netwatch.Start(ctx)
		a.log.Info("链路探测已启动",
			"primary", a.netwatch.primary, "backup", a.netwatch.backup,
			"interval", a.netwatch.interval.String())
	}

	a.statusMu.Lock()
	a.status.Phase = "starting"
	a.status.Message = "Agent 正在启动"
	a.status.Enrollment = "not_enrolled"
	a.status.NodeID = 0
	a.status.DeviceID = a.deviceID
	a.status.Networks = []NetworkStatus{}
	if a.state.NodeID != 0 && a.state.AgentToken != "" {
		a.status.Message = "已完成入网，正在连接控制器"
		a.status.Enrollment = "claimed"
		a.status.NodeID = a.state.NodeID
	}
	a.statusMu.Unlock()
	if err := a.ensureToken(ctx); err != nil {
		a.setStatus("error", err.Error())
		return err
	}
	a.log.Info("Agent 启动",
		"tenantId", a.state.TenantID,
		"nodeId", a.state.NodeID,
		"sn", a.state.SN,
		"heartbeat", a.cfg.HeartbeatInterval.String(),
		"manageNebula", a.cfg.ManageNebula,
		"token", RedactToken(a.state.AgentToken),
	)

	var errBackoff time.Duration
	var blockedWait time.Duration
	for {
		if ctx.Err() != nil {
			return nil
		}
		err := a.cycle(ctx)
		var wait time.Duration
		switch {
		case err == nil:
			errBackoff = 0
			blockedWait = 0
			wait = a.cfg.HeartbeatInterval
		case isNodeUnavailable(err):
			a.log.Warn("节点不可用（被阻断或吊销），停止所有 Nebula 实例并退避", "error", err)
			a.stopAll()
			blockedWait = nextBlockedBackoff(blockedWait)
			wait = blockedWait
		case IsTokenInvalid(err):
			a.log.Error("Agent 令牌无效，长时间退避后重试；请在控制面重新签发令牌或重新入网",
				"error", err, "token", RedactToken(a.state.AgentToken), "retryIn", tokenInvalidBackoff)
			wait = tokenInvalidBackoff
		case IsTransient(err):
			errBackoff = nextBackoff(errBackoff)
			a.log.Warn("与控制器通信失败，退避重试", "error", err, "retryIn", errBackoff)
			wait = errBackoff
		default:
			// 非重试类业务错误（如配置参数不合法）：按心跳周期重试，避免热循环。
			a.log.Error("同步失败", "error", err)
			wait = a.cfg.HeartbeatInterval
		}
		if err := a.sleep(ctx, wait); err != nil {
			return nil
		}
	}
}

// submitEnrollment 提交 ZTP 入网申请。
//
// 旧版控制器没有该接口（404/405）：视为不支持提交，直接进入领取流程，
// 保持向后兼容。入网令牌不可用类错误直接返回；网络抖动与“未就绪”
// 按指数退避重试，绝不降级认证。
func (a *Agent) submitEnrollment(ctx context.Context) error {
	hostname, _ := os.Hostname()
	req := &enrollSubmitReq{
		Token:      a.cfg.EnrollToken,
		SN:         a.cfg.SN,
		DeviceID:   a.deviceID,
		Hostname:   hostname,
		Arch:       runtime.GOARCH,
		OS:         runtime.GOOS,
		DeviceType: "sdwan-node",
		PublicIP:   a.cfg.PublicIP,
	}
	var backoff time.Duration
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := a.client.Submit(ctx, req)
		if err == nil {
			a.log.Info("已提交入网申请，等待控制面审批", "sn", a.cfg.SN,
				"publicIp", a.cfg.PublicIP)
			return nil
		}
		var ae *APIError
		if errors.As(err, &ae) && (ae.Status == 404 || ae.Status == 405) {
			a.log.Warn("控制器不支持入网提交接口，直接尝试领取", "status", ae.Status)
			return nil
		}
		switch {
		case IsTokenInvalid(err), IsCode(err, errs.ErrEnrollTokenInvalid.Code),
			IsCode(err, errs.ErrEnrollTokenUsed.Code), IsCode(err, errs.ErrEnrollStageInvalid.Code),
			IsCode(err, errs.ErrEnrollClaimed.Code):
			return fmt.Errorf("入网申请失败（入网令牌不可用）: %w", err)
		case !IsTransient(err) && !IsCode(err, errs.ErrEnrollNotReady.Code):
			return fmt.Errorf("入网申请失败: %w", err)
		}
		backoff = nextBackoff(backoff)
		a.log.Warn("入网申请未完成，退避重试", "error", err, "retryIn", backoff)
		if err := a.sleep(ctx, backoff); err != nil {
			return ctx.Err()
		}
	}
}

// ensureToken 保证内存/磁盘中已有长期令牌；没有则执行一次性入网领取。
func (a *Agent) ensureToken(ctx context.Context) error {
	if a.state.AgentToken != "" {
		a.client.SetToken(a.state.AgentToken)
		a.log.Info("使用已持久化的 Agent 令牌", "tenantId", a.state.TenantID,
			"nodeId", a.state.NodeID, "token", RedactToken(a.state.AgentToken))
		return nil
	}
	if a.cfg.EnrollToken == "" {
		return fmt.Errorf("节点尚未入网，且未提供入网令牌（-token 或 sdwan.agent.enroll_token）")
	}

	// ZTP 上电注册：先提交入网申请（管理员审批前控制器返回“未就绪”），
	// 再滚动领取。控制器对同一「令牌 + SN」幂等，重复提交不会多消耗令牌。
	if err := a.submitEnrollment(ctx); err != nil {
		return err
	}

	var backoff time.Duration
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res, err := a.client.Claim(ctx, &enrollClaimReq{Token: a.cfg.EnrollToken, SN: a.cfg.SN, DeviceID: a.deviceID})
		if err == nil {
			if res.AgentToken == "" || res.TenantID == 0 || res.NodeID == 0 {
				return fmt.Errorf("入网响应缺少 tenantId/nodeId/agentToken")
			}
			a.state.TenantID = res.TenantID
			a.state.NodeID = res.NodeID
			a.state.SN = res.SN
			if a.state.SN == "" {
				a.state.SN = a.cfg.SN
			}
			a.state.AgentToken = res.AgentToken
			a.state.TokenExpiresAt = res.TokenExpires
			a.state.MgmtURL = res.MgmtURL
			a.state.ControllerCA = res.ControllerCA
			a.client.SetToken(res.AgentToken)
			// 令牌是后续所有请求的唯一凭据，必须确认已安全落盘；否则本次
			// 一次性入网令牌可能已耗尽，重启后节点将无法再入网。
			if err := SaveState(a.cfg.StateDir, a.state); err != nil {
				return fmt.Errorf("保存入网状态失败: %w", err)
			}
			if res.Mgmt != nil {
				if err := a.writeMgmt(res.Mgmt); err != nil {
					a.log.Error("写入管理通道证书失败", "error", err)
				}
				if res.MgmtURL != "" {
					if err := a.enableMTLS(res.MgmtURL, res.ControllerCA); err != nil {
						a.log.Warn("启用管理通道 mTLS 失败，暂用 HTTP", "error", err)
					} else {
						a.log.Info("管理通道 mTLS 已启用", "url", res.MgmtURL)
					}
				}
			}
			a.statusMu.Lock()
			a.status.Phase = "enrolling"
			a.status.Message = "已领取凭据，正在建立隧道"
			a.status.Enrollment = "claimed"
			a.status.NodeID = res.NodeID
			a.statusMu.Unlock()
			a.log.Info("入网成功", "tenantId", res.TenantID, "nodeId", res.NodeID,
				"sn", a.state.SN, "token", RedactToken(res.AgentToken))
			return nil
		}

		switch {
		case IsTokenInvalid(err), IsCode(err, errs.ErrEnrollTokenInvalid.Code),
			IsCode(err, errs.ErrEnrollTokenUsed.Code), IsCode(err, errs.ErrEnrollStageInvalid.Code),
			IsCode(err, errs.ErrEnrollClaimed.Code):
			return fmt.Errorf("入网失败（入网令牌不可用）: %w", err)
		case !IsTransient(err) && !IsCode(err, errs.ErrEnrollNotReady.Code):
			return fmt.Errorf("入网失败: %w", err)
		}
		backoff = nextBackoff(backoff)
		a.setEnrollmentStatus("waiting", "等待管理员审批入网", "pending_approval")
		a.log.Warn("入网尚未完成，退避重试", "error", err, "retryIn", backoff)
		if err := a.sleep(ctx, backoff); err != nil {
			return ctx.Err()
		}
	}
}

// cycle 执行一次“心跳 → 配置同步”。返回的错误用于驱动外层退避。
func (a *Agent) cycle(ctx context.Context) error {
	// 上报地址优先用 netwatch 探测出的活跃链路地址（指标 32）：主链路故障切备用后，
	// 控制面据此更新节点 public_ip，供灯塔静态发现表与对端感知。
	reportIP := a.cfg.PublicIP
	if st, ok := a.activeLink.Load().(LinkState); ok && st.Address != "" {
		reportIP = st.Address
	}
	hb, err := a.client.Heartbeat(ctx, a.state.AgentToken, &heartbeatReq{
		DeviceID:     a.deviceID,
		AgentVersion: a.cfg.AgentVersion,
		Health:       a.health(),
		PublicIP:     reportIP,
	})
	if err != nil {
		return err
	}
	switch hb.NodeStatus {
	case "blocked", "revoked":
		a.setStatus("blocked", "节点状态为 "+hb.NodeStatus)
		return fmt.Errorf("节点状态为 %s", hb.NodeStatus)
	}
	a.updateStatusAfterCycle(hb, reportIP)
	err = a.syncConfigs(ctx, hb.Networks)
	a.firstRun = false
	return err
}

// health 计算上报给控制器的健康度：任一托管实例 failed → 50，否则 100。
// 不托管 Nebula（如测试环境）时返回 nil，控制器不会覆盖已有健康度。
func (a *Agent) health() *int {
	if a.mgr == nil {
		return nil
	}
	states := a.mgr.States()
	if len(states) == 0 {
		return nil
	}
	score := 100
	for _, st := range states {
		if st.State == nebula.StateFailed {
			score = 50
			break
		}
	}
	return &score
}

// syncConfigs 按心跳返回的网络列表拉取并应用配置。
func (a *Agent) syncConfigs(ctx context.Context, networks []heartbeatNetwork) error {
	var (
		firstErr error
		pulls    []*agentConfigResult
	)
	for _, n := range networks {
		if n.NetworkID == 0 || !a.needPull(n) {
			continue
		}
		res, err := a.client.PullConfig(ctx, a.state.AgentToken, &agentConfigReq{
			NetworkID: n.NetworkID,
			RootDir:   a.cfg.DataDir,
		})
		if err != nil {
			if IsCode(err, errs.ErrConfigDeliveryNotFound.Code) {
				// 控制器尚未生成该网络的配置：这是正常状态，不记为失败。
				a.noConfig[n.NetworkID] = n.ConfigVersion
				a.log.Debug("控制器尚无该网络的配置", "networkId", n.NetworkID, "configVersion", n.ConfigVersion)
				continue
			}
			a.log.Error("拉取网络配置失败", "networkId", n.NetworkID, "error", err)
			if IsTokenInvalid(err) {
				return err
			}
			if firstErr == nil && IsTransient(err) {
				firstErr = err
			}
			continue
		}
		pulls = append(pulls, res)
	}
	if len(pulls) == 0 {
		// 首次下发即失败（如数据面证书网段过期 code=70208）：主动刷新一次凭据，
		// 由控制面按当前网络/子网重签证书并推进配置版本，下一轮心跳即可成功下发。
		if !a.credsRefreshed && firstErr == nil {
			a.credsRefreshed = true
			if _, rerr := a.client.RefreshCredentials(ctx, a.state.AgentToken); rerr != nil {
				a.log.Warn("配置拉取失败后刷新凭据失败", "error", rerr)
				if IsTokenInvalid(rerr) {
					return rerr
				}
			}
		}
		return firstErr
	}

	// 配置已成功拉取，凭据自愈标记复位，下次出现需要重签的错误时仍可再触发一次。
	a.credsRefreshed = false
	// 每轮同步只刷新一次证书：控制面一次返回全部网络材料，避免 N 次请求。
	creds, err := a.client.RefreshCredentials(ctx, a.state.AgentToken)
	if err != nil {
		a.log.Error("刷新证书失败", "error", err)
		for _, res := range pulls {
			a.ack(ctx, res, false, "刷新证书失败: "+err.Error())
		}
		if IsTokenInvalid(err) || IsTransient(err) {
			return err
		}
		return nil
	}
	if creds.TenantID != 0 && a.state.TenantID != 0 && creds.TenantID != a.state.TenantID {
		a.log.Error("证书响应的 tenantId 与本地状态不一致，拒绝使用",
			"got", creds.TenantID, "want", a.state.TenantID)
		return fmt.Errorf("证书响应 tenantId 不一致")
	}
	if creds.Mgmt != nil {
		if err := a.writeMgmt(creds.Mgmt); err != nil {
			a.log.Error("写入管理通道证书失败", "error", err)
		}
	}
	byNetwork := make(map[uint64]nodeCredential, len(creds.Credentials))
	for _, c := range creds.Credentials {
		if c.Kind == "nebula" && c.NetworkID != 0 {
			byNetwork[c.NetworkID] = c
		}
	}

	if a.cfg.ManageNebula {
		return a.applyManaged(ctx, networks, pulls, byNetwork)
	}
	return a.applyOnDisk(ctx, pulls, byNetwork, firstErr)
}

// applyOnDisk 处理 manage_nebula=false：只落盘证书与配置，不启动进程。
func (a *Agent) applyOnDisk(ctx context.Context, pulls []*agentConfigResult, creds map[uint64]nodeCredential, firstErr error) error {
	for _, res := range pulls {
		cred, ok := creds[res.NetworkID]
		if !ok {
			a.ack(ctx, res, false, "未找到该网络的数据面证书")
			a.log.Error("配置缺少数据面证书", "networkId", res.NetworkID)
			continue
		}
		spec, err := buildInstanceSpec(a.state.TenantID, a.state.NodeID, res, cred)
		if err != nil {
			a.ack(ctx, res, false, "解析配置失败: "+err.Error())
			a.log.Error("解析配置失败", "networkId", res.NetworkID, "error", err)
			continue
		}
		if err := nebula.PrepareInstance(a.cfg.DataDir, spec); err != nil {
			a.ack(ctx, res, false, "落盘配置失败: "+err.Error())
			a.log.Error("落盘配置失败", "networkId", res.NetworkID, "error", err)
			continue
		}
		a.recordApplied(res)
		a.ack(ctx, res, true, "")
		a.log.Info("网络配置已落盘", "networkId", res.NetworkID, "version", res.Version)
	}
	return firstErr
}

// applyManaged 处理 manage_nebula=true：全量 Apply，多退少补。
func (a *Agent) applyManaged(ctx context.Context, networks []heartbeatNetwork, pulls []*agentConfigResult, creds map[uint64]nodeCredential) error {
	// 用本轮新拉取的材料更新缓存；未变化的网络沿用上次缓存。
	for _, res := range pulls {
		cred, ok := creds[res.NetworkID]
		if !ok {
			a.ack(ctx, res, false, "未找到该网络的数据面证书")
			a.log.Error("配置缺少数据面证书", "networkId", res.NetworkID)
			continue
		}
		spec, err := buildInstanceSpec(a.state.TenantID, a.state.NodeID, res, cred)
		if err != nil {
			a.ack(ctx, res, false, "解析配置失败: "+err.Error())
			a.log.Error("解析配置失败", "networkId", res.NetworkID, "error", err)
			continue
		}
		a.applied[res.NetworkID] = spec
	}

	// 只淘汰“心跳中已不存在”的网络对应的实例：心跳仍列出的网络即使本轮
	// 拉取失败也保留旧实例，避免一次网络抖动把所有隧道都停掉。
	active := make(map[uint64]struct{}, len(networks))
	for _, n := range networks {
		if n.NetworkID != 0 {
			active[n.NetworkID] = struct{}{}
		}
	}
	for id := range a.applied {
		if _, ok := active[id]; !ok {
			delete(a.applied, id)
		}
	}

	specs := make([]nebula.InstanceSpec, 0, len(a.applied))
	for _, spec := range a.applied {
		specs = append(specs, spec)
	}
	res, err := a.mgr.Apply(ctx, specs)
	if err != nil {
		a.log.Error("应用 Nebula 实例集合失败", "error", err)
		for _, p := range pulls {
			a.ack(ctx, p, false, "应用配置失败: "+err.Error())
		}
		// 进程管理失败属于节点侧故障，不是控制面不可达：不触发网络退避。
		return nil
	}
	if len(res.Errors) > 0 {
		msg := strings.Join(res.Errors, "; ")
		a.log.Error("部分 Nebula 实例应用失败", "errors", msg, "started", res.Started,
			"restarted", res.Restarted, "stopped", res.Stopped, "unchanged", res.Unchanged)
		for _, p := range pulls {
			a.ack(ctx, p, false, "应用配置失败: "+msg)
		}
		// 配置已成功解析但进程启动失败：属于节点侧故障，下一轮继续尝试。
		return nil
	}

	for _, p := range pulls {
		a.recordApplied(p)
		a.ack(ctx, p, true, "")
	}
	a.log.Info("Nebula 实例集合已同步", "started", res.Started, "restarted", res.Restarted,
		"stopped", res.Stopped, "unchanged", res.Unchanged)
	return nil
}

// needPull 判断是否需要拉取该网络的最新配置。
func (a *Agent) needPull(n heartbeatNetwork) bool {
	if v, ok := a.noConfig[n.NetworkID]; ok && v == n.ConfigVersion {
		return false
	}
	if a.firstRun {
		return true
	}
	if a.state.AppliedVersions[versionKey(n.NetworkID)] < n.ConfigVersion {
		return true
	}
	if a.cfg.ManageNebula {
		if _, ok := a.applied[n.NetworkID]; !ok {
			return true
		}
		return false
	}
	// 非托管模式没有内存缓存：以磁盘上的配置文件为准，文件被清理时自动恢复。
	return !a.instanceOnDisk(n.NetworkID)
}

// instanceOnDisk 检查实例配置文件是否已存在。
func (a *Agent) instanceOnDisk(networkID uint64) bool {
	if a.state.TenantID == 0 || a.state.NodeID == 0 {
		return false
	}
	path := filepath.Join(a.cfg.DataDir,
		strconv.FormatUint(a.state.TenantID, 10),
		strconv.FormatUint(a.state.NodeID, 10),
		strconv.FormatUint(networkID, 10),
		"config.yaml")
	_, err := os.Stat(path)
	return err == nil
}

// buildInstanceSpec 把控制面下发的 payload 与证书材料转换成 Nebula 实例。
func buildInstanceSpec(tenantID, nodeID uint64, res *agentConfigResult, cred nodeCredential) (nebula.InstanceSpec, error) {
	if strings.TrimSpace(res.Payload) == "" {
		return nebula.InstanceSpec{}, fmt.Errorf("配置 payload 为空")
	}
	var spec nebula.ConfigSpec
	if err := yaml.Unmarshal([]byte(res.Payload), &spec); err != nil {
		return nebula.InstanceSpec{}, fmt.Errorf("payload 不是合法的 Nebula 配置: %w", err)
	}
	return nebula.InstanceSpec{
		TenantID:  tenantID,
		NodeID:    nodeID,
		NetworkID: res.NetworkID,
		Config:    spec,
		CAPEM:     cred.CAPEM,
		CertPEM:   cred.CertPEM,
		KeyPEM:    cred.KeyPEM,
	}, nil
}

// recordApplied 记录已应用版本并落盘（落盘失败不影响本次成功回执）。
func (a *Agent) recordApplied(res *agentConfigResult) {
	a.state.AppliedVersions[versionKey(res.NetworkID)] = res.Version
	delete(a.noConfig, res.NetworkID)
	if err := SaveState(a.cfg.StateDir, a.state); err != nil {
		a.log.Error("保存 Agent 状态失败", "error", err)
	}
}

// ack 发送配置回执；失败只记录日志，等待下一轮心跳后重试拉取。
func (a *Agent) ack(ctx context.Context, res *agentConfigResult, success bool, msg string) {
	req := &configAckReq{
		DeliveryID: res.DeliveryID,
		Version:    res.Version,
		Success:    success,
	}
	if !success {
		req.Error = truncateUTF8(msg, ackErrorLimit)
	}
	if err := a.client.AckConfig(ctx, a.state.AgentToken, req); err != nil {
		a.log.Error("发送配置回执失败", "networkId", res.NetworkID,
			"version", res.Version, "success", success, "error", err)
	}
}

// enableMTLS 使用本机 mgmt 证书把 /agent/* 切换到 HTTPS（指标 12）。
func (a *Agent) enableMTLS(mgmtURL, controllerCA string) error {
	dir := filepath.Join(a.cfg.StateDir, "mgmt")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建管理通道目录失败: %w", err)
	}
	caPath := filepath.Join(dir, "controller-ca.crt")
	if strings.TrimSpace(controllerCA) != "" {
		if err := writeFileIfChanged(caPath, []byte(controllerCA), 0o600); err != nil {
			return fmt.Errorf("写入控制器 CA 失败: %w", err)
		}
	}
	return a.client.EnableMTLS(mgmtURL,
		filepath.Join(dir, "host.crt"),
		filepath.Join(dir, "host.key"),
		caPath)
}

// writeMgmt 把管理通道证书写入 StateDir/mgmt（0600），绝不作为 Nebula 实例。
func (a *Agent) writeMgmt(c *nodeCredential) error {
	dir := filepath.Join(a.cfg.StateDir, "mgmt")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建管理通道目录失败: %w", err)
	}
	files := []struct {
		name string
		data string
	}{
		{"ca.crt", c.CAPEM},
		{"host.crt", c.CertPEM},
		{"host.key", c.KeyPEM},
	}
	for _, f := range files {
		if strings.TrimSpace(f.data) == "" {
			continue
		}
		if err := writeFileIfChanged(filepath.Join(dir, f.name), []byte(f.data), 0o600); err != nil {
			return fmt.Errorf("写入 %s 失败: %w", f.name, err)
		}
	}
	return nil
}

// writeFileIfChanged 内容变化时才原子替换，避免无意义的权限/时间戳抖动。
func writeFileIfChanged(path string, data []byte, perm os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().Perm() == perm {
			return nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// stopAll 停止所有托管实例；Run 退出时务必调用。
func (a *Agent) stopAll() {
	if a.mgr != nil {
		a.mgr.StopAll()
	}
}

// isNodeUnavailable 判断错误是否为节点被阻断/吊销。
func isNodeUnavailable(err error) bool {
	return IsCode(err, errs.ErrNodeBlocked.Code) || IsCode(err, errs.ErrEnrollStageInvalid.Code)
}

// nextBackoff 指数退避：2s → 4s → ... → 5min。
func nextBackoff(cur time.Duration) time.Duration {
	if cur <= 0 {
		return 2 * time.Second
	}
	next := cur * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

// nextBlockedBackoff 节点不可用时的退避上限同样是 5min。
func nextBlockedBackoff(cur time.Duration) time.Duration {
	if cur <= 0 {
		return blockedBackoff
	}
	next := cur * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

// sleepCtx 可被 ctx 打断的等待。
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// truncateUTF8 按字节截断，同时保证结果是合法 UTF-8（避免 JSON 中出现替换字符）。
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	// 从尾部逐字节回退到最近的 rune 边界。
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// ResetEnrollment 清除入网凭据并停止所有数据面实例（回滚到未注册状态）。
//
// 清理内容：Agent 长期令牌、节点 ID、已应用配置版本、管理通道 mTLS 地址/CA、
// 以及按虚拟网络存储的证书目录。设备标识（device-id）保持不变，重装/回滚均不变。
func (a *Agent) ResetEnrollment() error {
	a.stopAll()
	if a.mgr != nil {
		// 删除每个网络实例目录（含证书/私钥），保留状态目录本身
		for _, dir := range a.instanceDirs() {
			if err := os.RemoveAll(dir); err != nil {
				a.log.Warn("删除实例目录失败", "dir", dir, "error", err)
			}
		}
	}
	a.applied = make(map[uint64]nebula.InstanceSpec)
	a.noConfig = make(map[uint64]int64)
	a.statusMu.Lock()
	a.status = AgentStatus{
		Phase: "unregistered", Message: "设备未注册", Enrollment: "not_enrolled",
		DeviceID: a.deviceID, Networks: []NetworkStatus{},
	}
	a.statusMu.Unlock()

	st := &State{SN: a.state.SN, AppliedVersions: map[string]int64{}}
	if err := SaveState(a.cfg.StateDir, st); err != nil {
		return err
	}
	a.state = st
	a.client.SetToken("")
	a.cfg.EnrollToken = ""
	return nil
}

// instanceDirs 返回数据目录下各虚拟网络实例目录。
func (a *Agent) instanceDirs() []string {
	if a.cfg.DataDir == "" {
		return nil
	}
	var out []string
	root := a.cfg.DataDir
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	for _, tenant := range entries {
		if !tenant.IsDir() {
			continue
		}
		tenantPath := filepath.Join(root, tenant.Name())
		nodes, err := os.ReadDir(tenantPath)
		if err != nil {
			continue
		}
		for _, node := range nodes {
			if !node.IsDir() {
				continue
			}
			nodePath := filepath.Join(tenantPath, node.Name())
			nets, err := os.ReadDir(nodePath)
			if err != nil {
				continue
			}
			for _, n := range nets {
				if n.IsDir() {
					out = append(out, filepath.Join(nodePath, n.Name()))
				}
			}
		}
	}
	return out
}
