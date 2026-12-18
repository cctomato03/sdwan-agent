package host

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// MonitorConfig 是系统监控采集参数。
type MonitorConfig struct {
	Enabled         bool `json:"enabled"`
	RetentionDays   int  `json:"retentionDays"`
	IntervalMinutes int  `json:"intervalMinutes"`
}

// DefaultMonitorConfig 返回默认监控参数（开启、保留 7 天、5 分钟一条）。
func DefaultMonitorConfig() MonitorConfig {
	return MonitorConfig{Enabled: true, RetentionDays: 7, IntervalMinutes: 5}
}

// MonitorPoint 是系统监控的一次采集点。
type MonitorPoint struct {
	Time          time.Time `json:"time"`
	CPUPercent    float64   `json:"cpuPercent"`
	MemPercent    float64   `json:"memPercent"`
	DiskPercent   float64   `json:"diskPercent"`
	Load1         float64   `json:"load1"`
	DiskReadKBps  float64   `json:"diskReadKBps"`
	DiskWriteKBps float64   `json:"diskWriteKBps"`
	NetRxKBps     float64   `json:"netRxKBps"`
	NetTxKBps     float64   `json:"netTxKBps"`
}

// AlertRule 是单个告警项的配置。
type AlertRule struct {
	Enabled   bool    `json:"enabled"`
	Threshold float64 `json:"threshold"`
}

// AlertConfig 是运行告警配置。
type AlertConfig struct {
	CPU     AlertRule `json:"cpu"`
	Memory  AlertRule `json:"memory"`
	Disk    AlertRule `json:"disk"`
	Network AlertRule `json:"network"`
}

// DefaultAlertConfig 返回默认告警阈值。
func DefaultAlertConfig() AlertConfig {
	return AlertConfig{
		CPU:     AlertRule{Enabled: true, Threshold: 90},
		Memory:  AlertRule{Enabled: true, Threshold: 90},
		Disk:    AlertRule{Enabled: true, Threshold: 90},
		Network: AlertRule{Enabled: false, Threshold: 10240},
	}
}

// AlertRecord 是一条告警记录。
type AlertRecord struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Type      string    `json:"type"`
	Level     string    `json:"level"`
	Value     float64   `json:"value"`
	Threshold float64   `json:"threshold"`
	Message   string    `json:"message"`
}

// SystemLog 是系统日志采集源返回的一条日志。
type SystemLog struct {
	Time    time.Time
	Level   string
	Message string
	Attrs   string
}

// Manager 管理本地监控、审计与告警。所有导出方法并发安全。
type Manager struct {
	store      *Store
	sampler    *Sampler
	log        *slog.Logger
	netplanDir string
	netplanBin string

	mu             sync.Mutex
	monitorCfg     MonitorConfig
	alertCfg       AlertConfig
	alertStates    map[string]bool
	realtime       []Sample
	monitorLast    time.Time
	lastSysLog     time.Time
	lastAuditPrune time.Time
	systemLogSrc   func(limit int) []SystemLog

	startOnce sync.Once
}

// NewManager 创建本地管理服务；stateDir 下使用 local/ 子目录。
func NewManager(stateDir string, logger *slog.Logger) (*Manager, error) {
	store, err := NewStore(filepath.Join(stateDir, "local"))
	if err != nil {
		return nil, err
	}
	m := &Manager{
		store: store, sampler: NewSampler(), log: logger,
		netplanDir:  "/etc/netplan",
		monitorCfg:  DefaultMonitorConfig(),
		alertCfg:    DefaultAlertConfig(),
		alertStates: make(map[string]bool),
	}
	if bin, err := exec.LookPath("netplan"); err == nil {
		m.netplanBin = bin
	}
	if err := store.LoadJSON("monitor", &m.monitorCfg); err != nil {
		return nil, err
	}
	if err := store.LoadJSON("alerts", &m.alertCfg); err != nil {
		return nil, err
	}
	normalizeMonitor(&m.monitorCfg)
	normalizeAlerts(&m.alertCfg)
	return m, nil
}

// SetSystemLogSource 注入系统日志来源（Agent 日志缓冲）。
func (m *Manager) SetSystemLogSource(fn func(limit int) []SystemLog) {
	m.mu.Lock()
	m.systemLogSrc = fn
	m.mu.Unlock()
}

// Start 启动实时采样与监控采集循环，ctx 取消时退出。
func (m *Manager) Start(ctx context.Context) {
	m.startOnce.Do(func() {
		go m.loop(ctx, 2*time.Second, m.tickRealtime)
		go m.loop(ctx, 30*time.Second, m.tickMonitor)
		go m.loop(ctx, 60*time.Second, m.tickSystemLog)
	})
}

func (m *Manager) loop(ctx context.Context, interval time.Duration, fn func()) {
	t := time.NewTicker(interval)
	defer t.Stop()
	fn()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
		}
	}
}

// SampleNow 立即执行一次实时采样并评估告警（供接口测试与手动刷新使用）。
func (m *Manager) SampleNow() Sample {
	m.tickRealtime()
	return m.sampler.Last()
}

func (m *Manager) tickRealtime() {
	s := m.sampler.Sample()
	m.mu.Lock()
	m.realtime = append(m.realtime, s)
	if len(m.realtime) > 120 {
		copy(m.realtime, m.realtime[len(m.realtime)-120:])
		m.realtime = m.realtime[:120]
	}
	cfg := m.alertCfg
	m.mu.Unlock()
	m.evaluateAlerts(s, cfg)
}

func (m *Manager) tickMonitor() {
	m.mu.Lock()
	cfg := m.monitorCfg
	due := cfg.Enabled && (m.monitorLast.IsZero() || time.Since(m.monitorLast) >= time.Duration(cfg.IntervalMinutes)*time.Minute)
	m.mu.Unlock()
	if !due {
		return
	}
	s := m.sampler.Last()
	p := MonitorPoint{
		Time: s.Time, CPUPercent: s.CPUPercent, MemPercent: s.MemPercent,
		DiskPercent: s.DiskPercent, Load1: s.Load1,
		DiskReadKBps: s.DiskReadKBps, DiskWriteKBps: s.DiskWriteKBps,
		NetRxKBps: s.NetRxKBps, NetTxKBps: s.NetTxKBps,
	}
	if err := m.store.Append("monitor", p); err != nil && m.log != nil {
		m.log.Warn("写入监控采样失败", "error", err)
	}
	m.mu.Lock()
	m.monitorLast = time.Now()
	m.mu.Unlock()
	_ = m.store.Prune("monitor", cfg.RetentionDays)
}

func (m *Manager) tickSystemLog() {
	// 流量日志按分钟采样，独立于系统监控开关，保证日志审计始终有流量记录。
	m.recordTraffic(m.sampler.Last())
	m.pruneAuditIfDue()
	m.mu.Lock()
	src := m.systemLogSrc
	last := m.lastSysLog
	m.mu.Unlock()
	if src == nil {
		return
	}
	lines := src(200)
	newest := last
	for _, line := range lines {
		if !line.Time.After(last) {
			continue
		}
		ev := AuditEvent{
			ID: newID(), Time: line.Time, Type: string(AuditSystem),
			Level: line.Level, Source: "agent", Message: line.Message, Detail: line.Attrs,
		}
		m.RecordAudit(ev)
		if line.Time.After(newest) {
			newest = line.Time
		}
	}
	if newest.After(last) {
		m.mu.Lock()
		m.lastSysLog = newest
		m.mu.Unlock()
	}
}

const auditRetentionDays = 7

// pruneAuditIfDue 每小时清理一次超过保留期的审计与告警记录，避免设备存储被日志占满。
func (m *Manager) pruneAuditIfDue() {
	m.mu.Lock()
	due := m.lastAuditPrune.IsZero() || time.Since(m.lastAuditPrune) >= time.Hour
	if due {
		m.lastAuditPrune = time.Now()
	}
	m.mu.Unlock()
	if !due {
		return
	}
	for _, typ := range []string{"access", "operation", "login", "system", "traffic"} {
		_ = m.store.Prune("audit_"+typ, auditRetentionDays)
	}
	_ = m.store.Prune("alerts", 30)
}

func (m *Manager) recordTraffic(s Sample) {
	if s.NetRxKBps == 0 && s.NetTxKBps == 0 {
		return
	}
	ev := AuditEvent{
		ID: newID(), Time: s.Time, Type: string(AuditTraffic),
		Interface: "all", RxKBps: s.NetRxKBps, TxKBps: s.NetTxKBps,
		Message: "网络流量采样",
	}
	m.RecordAudit(ev)
}

// Overview 返回主机概览。
type Overview struct {
	Info    SystemInfo    `json:"info"`
	Current Sample        `json:"current"`
	History []Sample      `json:"history"`
	Monitor MonitorConfig `json:"monitor"`
	Alerts  AlertConfig   `json:"alerts"`
}

// Overview 采集并返回主机概览。
func (m *Manager) Overview() Overview {
	cur := m.sampler.Sample()
	m.mu.Lock()
	history := append([]Sample(nil), m.realtime...)
	cfg := m.monitorCfg
	alerts := m.alertCfg
	m.mu.Unlock()
	if len(history) == 0 || !history[len(history)-1].Time.Equal(cur.Time) {
		history = append(history, cur)
	}
	return Overview{Info: Info(), Current: cur, History: history, Monitor: cfg, Alerts: alerts}
}

// HardwareHistory 返回实时硬件占用历史；minutes 为回看分钟数（默认 10）。
func (m *Manager) HardwareHistory(minutes int) []Sample {
	if minutes <= 0 || minutes > 120 {
		minutes = 10
	}
	cutoff := time.Now().Add(-time.Duration(minutes) * time.Minute)
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Sample, 0, len(m.realtime))
	for _, s := range m.realtime {
		if s.Time.After(cutoff) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		out = append(out, m.sampler.Last())
	}
	return out
}

// GetMonitorConfig 返回监控配置。
func (m *Manager) GetMonitorConfig() MonitorConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.monitorCfg
}

// SetMonitorConfig 保存监控配置。
func (m *Manager) SetMonitorConfig(cfg MonitorConfig) error {
	normalizeMonitor(&cfg)
	m.mu.Lock()
	m.monitorCfg = cfg
	m.mu.Unlock()
	return m.store.SaveJSON("monitor", cfg)
}

// MonitorData 返回时间段内的监控数据。
func (m *Manager) MonitorData(start, end string) []MonitorPoint {
	rows := m.store.Query("monitor", 20000)
	out := make([]MonitorPoint, 0, len(rows))
	for _, row := range rows {
		p := mapToMonitor(row)
		if !inRange(p.Time, start, end) {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func mapToMonitor(m map[string]any) MonitorPoint {
	p := MonitorPoint{
		CPUPercent: num(m["cpuPercent"]), MemPercent: num(m["memPercent"]),
		DiskPercent: num(m["diskPercent"]), Load1: num(m["load1"]),
		DiskReadKBps: num(m["diskReadKBps"]), DiskWriteKBps: num(m["diskWriteKBps"]),
		NetRxKBps: num(m["netRxKBps"]), NetTxKBps: num(m["netTxKBps"]),
	}
	if t, err := time.Parse(time.RFC3339Nano, str(m["time"])); err == nil {
		p.Time = t
	}
	return p
}

// GetAlertConfig 返回告警配置。
func (m *Manager) GetAlertConfig() AlertConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.alertCfg
}

// SetAlertConfig 保存告警配置。
func (m *Manager) SetAlertConfig(cfg AlertConfig) error {
	normalizeAlerts(&cfg)
	m.mu.Lock()
	m.alertCfg = cfg
	m.mu.Unlock()
	return m.store.SaveJSON("alerts", cfg)
}

// AlertRecords 分页返回告警记录（按时间倒序）。
//
// 返回当前页记录与满足筛选条件的总条数，供前端分页展示。
// page 从 1 开始；pageSize 默认 20，上限 200；limit 为兼容旧调用方的可选上限。
func (m *Manager) AlertRecords(typ, start, end string, page, pageSize int) ([]AlertRecord, int) {
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	if page <= 0 {
		page = 1
	}
	// 读取足够多的原始记录再做筛选（告警量受保留期限制，最多 5000 条）
	rows := m.store.Query("alerts", 5000)
	out := make([]AlertRecord, 0, len(rows))
	for _, row := range rows {
		r := AlertRecord{
			ID: str(row["id"]), Type: str(row["type"]), Level: str(row["level"]),
			Value: num(row["value"]), Threshold: num(row["threshold"]), Message: str(row["message"]),
		}
		if t, err := time.Parse(time.RFC3339Nano, str(row["time"])); err == nil {
			r.Time = t
		}
		if typ != "" && typ != "all" && r.Type != typ {
			continue
		}
		if !inRange(r.Time, start, end) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	total := len(out)
	startIdx := (page - 1) * pageSize
	if startIdx >= total {
		return []AlertRecord{}, total
	}
	endIdx := startIdx + pageSize
	if endIdx > total {
		endIdx = total
	}
	return out[startIdx:endIdx], total
}

func (m *Manager) evaluateAlerts(s Sample, cfg AlertConfig) {
	type check struct {
		name  string
		value float64
		rule  AlertRule
	}
	checks := []check{
		{"cpu", s.CPUPercent, cfg.CPU},
		{"memory", s.MemPercent, cfg.Memory},
		{"disk", s.DiskPercent, cfg.Disk},
		{"network", math.Max(s.NetRxKBps, s.NetTxKBps), cfg.Network},
	}
	for _, c := range checks {
		if !c.rule.Enabled {
			m.mu.Lock()
			m.alertStates[c.name] = false
			m.mu.Unlock()
			continue
		}
		active := c.value >= c.rule.Threshold
		m.mu.Lock()
		was := m.alertStates[c.name]
		if active && !was {
			m.alertStates[c.name] = true
		} else if !active {
			m.alertStates[c.name] = false
		}
		m.mu.Unlock()
		if active && !was {
			rec := AlertRecord{
				ID: newID(), Time: s.Time, Type: c.name, Level: "warning",
				Value: round2(c.value), Threshold: c.rule.Threshold,
				Message: alertMessage(c.name, c.value, c.rule.Threshold),
			}
			_ = m.store.Append("alerts", rec)
			m.RecordAudit(AuditEvent{
				ID: newID(), Time: s.Time, Type: string(AuditOperation),
				Level: "WARN", Action: "alert", Result: "triggered",
				Detail: rec.Message,
			})
			if m.log != nil {
				m.log.Warn("运行告警触发", "type", c.name, "value", c.value, "threshold", c.rule.Threshold)
			}
		}
	}
}

func alertMessage(typ string, value, threshold float64) string {
	unit := "%"
	if typ == "network" {
		unit = " KB/s"
	}
	label := map[string]string{"cpu": "CPU", "memory": "内存", "disk": "磁盘", "network": "网络"}[typ]
	return label + "使用率超过阈值：" + formatFloat(value) + unit + " ≥ " + formatFloat(threshold) + unit
}

func formatFloat(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.2f", v)
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

func normalizeMonitor(c *MonitorConfig) {
	if c.RetentionDays <= 0 {
		c.RetentionDays = 7
	}
	if c.RetentionDays > 365 {
		c.RetentionDays = 365
	}
	if c.IntervalMinutes <= 0 {
		c.IntervalMinutes = 5
	}
	if c.IntervalMinutes > 1440 {
		c.IntervalMinutes = 1440
	}
}

func normalizeAlerts(c *AlertConfig) {
	if c.CPU.Threshold <= 0 {
		c.CPU.Threshold = 90
	}
	if c.Memory.Threshold <= 0 {
		c.Memory.Threshold = 90
	}
	if c.Disk.Threshold <= 0 {
		c.Disk.Threshold = 90
	}
	if c.Network.Threshold <= 0 {
		c.Network.Threshold = 10240
	}
}
