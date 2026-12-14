// Package config 加载节点 Agent 的本地配置。
//
// 节点侧只持有 sdwan.agent.* 字段，不要求也不读取数据库、JWT 等控制面凭据。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// AgentConfig 节点侧配置（对应 yaml 的 sdwan.agent）。
type AgentConfig struct {
	// ControllerURL 控制器地址（https://host:port）。
	ControllerURL string `mapstructure:"controller_url"`
	// EnrollToken 首次入网令牌（也可通过本地 Web 写入 setup.json）。
	EnrollToken string `mapstructure:"enroll_token"`
	// DataDir Agent 数据目录。
	DataDir string `mapstructure:"data_dir"`
	// NebulaBin Nebula 可执行文件路径。
	NebulaBin string `mapstructure:"nebula_bin"`
	// Interface 主用物理网卡；为空自动探测默认路由网卡。
	Interface string `mapstructure:"interface"`
	// PublicIP 节点对控制器可见的地址；为空自动探测。
	PublicIP string `mapstructure:"public_ip"`
	// BackupInterface 备用物理网卡（4G/WiFi 等）。
	BackupInterface string `mapstructure:"backup_interface"`
	// NetwatchInterval 主备链路探测周期（默认 10s）。
	NetwatchInterval time.Duration `mapstructure:"netwatch_interval"`
	// ManageNebula 是否由 Agent 启动/托管 Nebula 进程。
	ManageNebula bool `mapstructure:"manage_nebula"`
	// InsecureSkipVerify 仅测试用：跳过控制器 TLS 校验。
	InsecureSkipVerify bool `mapstructure:"insecure_skip_verify"`
	// HeartbeatInterval 心跳间隔。
	HeartbeatInterval time.Duration `mapstructure:"heartbeat_interval"`
	// StateDir 证书/密钥状态目录。
	StateDir string `mapstructure:"state_dir"`
	// DeviceIDFile 不可变设备标识文件（默认 /etc/sdwan/device-id）。
	DeviceIDFile string `mapstructure:"device_id_file"`
	// SetupPath 设备本地 Web 保存的连接配置（默认 <state_dir>/setup.json）。
	SetupPath string `mapstructure:"setup_path"`
	// WebListen 设备本地管理界面监听地址（默认 0.0.0.0:8181）。
	WebListen string `mapstructure:"web_listen"`
	// WebPINFile 设备本地管理界面 PIN 文件（默认 /etc/sdwan/web-pin）。
	WebPINFile string `mapstructure:"web_pin_file"`
}

// LoadAgent 只加载节点 Agent 所需的配置，不校验控制面必填项。
func LoadAgent(path string) (*AgentConfig, error) {
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	applyEnvOverrides(v)

	var holder struct {
		SDWAN struct {
			DataDir   string      `mapstructure:"data_dir"`
			NebulaBin string      `mapstructure:"nebula_bin"`
			PublicURL string      `mapstructure:"public_url"`
			Agent     AgentConfig `mapstructure:"agent"`
		} `mapstructure:"sdwan"`
	}
	if err := v.Unmarshal(&holder); err != nil {
		return nil, fmt.Errorf("解析配置失败: %w", err)
	}

	cfg := holder.SDWAN.Agent
	if cfg.WebListen == "" {
		cfg.WebListen = "0.0.0.0:8181"
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 15 * time.Second
	}
	if cfg.DataDir == "" {
		cfg.DataDir = holder.SDWAN.DataDir
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "./data/sdwan"
	}
	if !filepath.IsAbs(cfg.DataDir) {
		abs, err := filepath.Abs(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("解析 Agent 数据目录失败: %w", err)
		}
		cfg.DataDir = abs
	}
	if cfg.StateDir != "" && !filepath.IsAbs(cfg.StateDir) {
		abs, err := filepath.Abs(cfg.StateDir)
		if err != nil {
			return nil, fmt.Errorf("解析 Agent 状态目录失败: %w", err)
		}
		cfg.StateDir = abs
	}
	if cfg.NebulaBin == "" {
		cfg.NebulaBin = holder.SDWAN.NebulaBin
	}
	if cfg.ControllerURL == "" {
		cfg.ControllerURL = holder.SDWAN.PublicURL
	}
	return &cfg, nil
}

// envPrefix 环境变量前缀（层级分隔符为 __）。
const envPrefix = "APP__"

func applyEnvOverrides(v *viper.Viper) {
	for _, kv := range os.Environ() {
		i := strings.Index(kv, "=")
		if i <= 0 {
			continue
		}
		name, val := kv[:i], kv[i+1:]
		if !strings.HasPrefix(name, envPrefix) {
			continue
		}
		key := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(name, envPrefix), "__", "."))
		if key == "" {
			continue
		}
		if _, ok := v.Get(key).([]string); ok {
			parts := strings.Split(val, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if p = strings.TrimSpace(p); p != "" {
					out = append(out, p)
				}
			}
			v.Set(key, out)
			continue
		}
		v.Set(key, val)
	}
}
