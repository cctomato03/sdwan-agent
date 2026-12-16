package host

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// SystemSettings 是本机时间、时区、NTP、主机名与 DNS 设置。
type SystemSettings struct {
	Time       string   `json:"time"`
	Timezone   string   `json:"timezone"`
	NTPEnabled bool     `json:"ntpEnabled"`
	NTPServers []string `json:"ntpServers"`
	Hostname   string   `json:"hostname"`
	DNS        []string `json:"dns"`
	DNSFile    string   `json:"dnsFile"`
	CanSetTime bool     `json:"canSetTime"`
}

// SystemSettings 读取当前设置。
func (m *Manager) SystemSettings() SystemSettings {
	hostname, _ := os.Hostname()
	tz := readTimezone()
	s := SystemSettings{
		Time: time.Now().Format("2006-01-02 15:04:05"), Timezone: tz,
		Hostname: hostname, DNS: readDNS(),
		DNSFile: "/etc/resolv.conf",
	}
	s.NTPEnabled = readNTPEnabled()
	s.NTPServers = readNTPServers()
	if enabled, servers := m.storedNTP(); enabled || len(servers) > 0 {
		if enabled {
			s.NTPEnabled = true
		}
		if len(s.NTPServers) == 0 {
			s.NTPServers = servers
		}
	}
	// 非 root 或容器内缺少 CAP_SYS_TIME 时仍展示，但标记为不可修改。
	s.CanSetTime = os.Geteuid() == 0
	return s
}

func readTimezone() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		return tz
	}
	if raw, err := os.ReadFile("/etc/timezone"); err == nil {
		if tz := strings.TrimSpace(string(raw)); tz != "" {
			return tz
		}
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(link, "zoneinfo/"); i >= 0 {
			return link[i+len("zoneinfo/"):]
		}
	}
	name, _ := time.Now().Zone()
	return name
}

func readNTPEnabled() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "timedatectl", "show", "-p", "NTP", "--value").Output()
	if err == nil {
		return strings.TrimSpace(string(out)) == "yes"
	}
	return false
}

func (m *Manager) storedNTP() (bool, []string) {
	var cfg struct {
		Enabled bool     `json:"enabled"`
		Servers []string `json:"servers"`
	}
	_ = m.store.LoadJSON("ntp", &cfg)
	return cfg.Enabled, cfg.Servers
}

func readNTPServers() []string {
	var out []string
	if raw, err := os.ReadFile("/etc/systemd/timesyncd.conf"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "NTP=") {
				for _, s := range strings.Fields(strings.TrimPrefix(line, "NTP=")) {
					out = append(out, s)
				}
			}
		}
	}
	if len(out) == 0 {
		if raw, err := os.ReadFile("/etc/chrony/chrony.conf"); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				fields := strings.Fields(line)
				if len(fields) >= 2 && fields[0] == "server" {
					out = append(out, fields[1])
				}
			}
		}
	}
	return out
}

func readDNS() []string {
	raw, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			out = append(out, fields[1])
		}
	}
	return out
}

// SetTime 修改系统时间。
func (m *Manager) SetTime(value string) error {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(value), time.Local)
	if err != nil {
		return fmt.Errorf("时间格式应为 YYYY-MM-DD HH:MM:SS")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "date", "-s", t.Format("2006-01-02 15:04:05")).CombinedOutput()
	if err != nil {
		return fmt.Errorf("修改系统时间失败: %s", strings.TrimSpace(string(raw)))
	}
	m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.time", Result: "success", Detail: "设置系统时间 " + value})
	return nil
}

// SetTimezone 修改时区。
func (m *Manager) SetTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" || strings.Contains(tz, "..") || strings.HasPrefix(tz, "/") {
		return fmt.Errorf("时区名称非法")
	}
	if _, err := os.Stat(filepath.Join("/usr/share/zoneinfo", tz)); err != nil {
		return fmt.Errorf("时区 %s 不存在", tz)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if raw, err := exec.CommandContext(ctx, "timedatectl", "set-timezone", tz).CombinedOutput(); err == nil {
		m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.timezone", Result: "success", Detail: tz})
		return nil
	} else {
		// 容器/精简系统（无 systemd）回退：写 /etc/timezone 并重建 /etc/localtime。
		_ = raw
		if err := os.WriteFile("/etc/timezone", []byte(tz+"\n"), 0o644); err != nil {
			return fmt.Errorf("写入 /etc/timezone 失败: %w", err)
		}
		_ = os.Remove("/etc/localtime")
		if err := os.Symlink(filepath.Join("/usr/share/zoneinfo", tz), "/etc/localtime"); err != nil {
			return fmt.Errorf("设置 /etc/localtime 失败: %w", err)
		}
		m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.timezone", Result: "success", Detail: tz})
		return nil
	}
}

// SetNTP 开启/关闭 NTP 并配置服务器。
func (m *Manager) SetNTP(enabled bool, servers []string) error {
	for _, s := range servers {
		if strings.TrimSpace(s) == "" {
			continue
		}
		if net.ParseIP(strings.TrimSpace(s)) == nil && !validHostname(strings.TrimSpace(s)) {
			return fmt.Errorf("NTP 服务器地址非法: %s", s)
		}
	}
	content := "[Time]\nNTP=" + strings.Join(servers, " ") + "\n"
	if err := os.WriteFile("/etc/systemd/timesyncd.conf", []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入 timesyncd 配置失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	value := "false"
	if enabled {
		value = "true"
	}
	raw, _ := exec.CommandContext(ctx, "timedatectl", "set-ntp", value).CombinedOutput()
	_ = raw
	// 容器/精简系统无 systemd 时 timedatectl 会失败，但配置已写入；记录到本地存储，
	// 重启进入 systemd 后 timesyncd 会按配置文件生效。
	if err := m.store.SaveJSON("ntp", map[string]any{"enabled": enabled, "servers": servers}); err != nil {
		return err
	}
	m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.ntp", Result: "success",
		Detail: fmt.Sprintf("enabled=%v servers=%s", enabled, strings.Join(servers, ","))})
	return nil
}

// SetHostname 修改主机名。
func (m *Manager) SetHostname(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 63 || !validHostname(name) {
		return fmt.Errorf("主机名只能包含字母、数字、点和中划线，且不超过 63 个字符")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if raw, err := exec.CommandContext(ctx, "hostnamectl", "set-hostname", name).CombinedOutput(); err == nil {
		m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.hostname", Result: "success", Detail: name})
		return nil
	} else if !strings.Contains(string(raw), "bus") && !strings.Contains(string(raw), "not found") && !os.IsPermission(err) {
		return fmt.Errorf("修改主机名失败: %s", strings.TrimSpace(string(raw)))
	}
	old, _ := os.ReadFile("/etc/hostname")
	if err := os.WriteFile("/etc/hostname", []byte(name+"\n"), 0o644); err != nil {
		return fmt.Errorf("写入 /etc/hostname 失败: %w", err)
	}
	if err := exec.CommandContext(ctx, "hostname", name).Run(); err != nil {
		// 容器内无 CAP_SYS_ADMIN 时回滚，避免配置文件与运行值不一致。
		_ = os.WriteFile("/etc/hostname", old, 0o644)
		return fmt.Errorf("当前环境无权修改运行中的主机名（需 root/CAP_SYS_ADMIN）: %w", err)
	}
	m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.hostname", Result: "success", Detail: name})
	return nil
}

// SetDNS 配置全局 DNS。
func (m *Manager) SetDNS(servers []string) error {
	for _, s := range servers {
		if net.ParseIP(strings.TrimSpace(s)) == nil {
			return fmt.Errorf("DNS 地址非法: %s", s)
		}
	}
	if err := writeResolvConf(servers); err != nil {
		return fmt.Errorf("写入 /etc/resolv.conf 失败: %w", err)
	}
	if err := m.store.SaveJSON("dns", map[string]any{"servers": servers}); err != nil {
		return err
	}
	m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "system.dns", Result: "success", Detail: strings.Join(servers, ",")})
	return nil
}

func validHostname(name string) bool {
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// ApplyDNS 在启动时恢复已保存的全局 DNS。
func (m *Manager) ApplyDNS() {
	var cfg struct {
		Servers []string `json:"servers"`
	}
	if err := m.store.LoadJSON("dns", &cfg); err != nil || len(cfg.Servers) == 0 {
		return
	}
	_ = writeResolvConf(cfg.Servers)
}

// writeResolvConf 写入 DNS。容器中 /etc/resolv.conf 可能是 bind mount，
// rename 会返回 device or resource busy，此时回退为原地截断写入。
func writeResolvConf(servers []string) error {
	var b strings.Builder
	b.WriteString("# 由 SD-WAN 设备本地管理平台生成\n")
	for _, s := range servers {
		b.WriteString("nameserver " + strings.TrimSpace(s) + "\n")
	}
	data := []byte(b.String())
	if err := writeFileAtomic("/etc/resolv.conf", data, 0o644); err != nil {
		return os.WriteFile("/etc/resolv.conf", data, 0o644)
	}
	return nil
}
