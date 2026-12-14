package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeYAML(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// 相对 data_dir / state_dir 必须解析成绝对路径：Agent 重启后 cwd 可能变化。
func TestLoadAgentResolvesRelativeDirs(t *testing.T) {
	p := writeYAML(t, `
sdwan:
  agent:
    controller_url: http://controller:8090
    data_dir: ./relative/data
    state_dir: ./relative/state
`)
	cfg, err := LoadAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(cfg.DataDir) || !filepath.IsAbs(cfg.StateDir) {
		t.Fatalf("目录未解析为绝对路径: data=%q state=%q", cfg.DataDir, cfg.StateDir)
	}
}

// 未配置 agent 层时继承 sdwan 顶层值并补齐默认值。
func TestLoadAgentDefaultsAndInheritance(t *testing.T) {
	p := writeYAML(t, `
sdwan:
  data_dir: /var/lib/sdwan
  nebula_bin: /opt/sdwan/nebula
  public_url: http://ctl.example.com:8080
  agent:
    heartbeat_interval: 0s
`)
	cfg, err := LoadAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != "/var/lib/sdwan" {
		t.Fatalf("data_dir 未继承顶层: %q", cfg.DataDir)
	}
	if cfg.NebulaBin != "/opt/sdwan/nebula" {
		t.Fatalf("nebula_bin 未继承顶层: %q", cfg.NebulaBin)
	}
	if cfg.ControllerURL != "http://ctl.example.com:8080" {
		t.Fatalf("controller_url 未回落到 public_url: %q", cfg.ControllerURL)
	}
	if cfg.WebListen != "0.0.0.0:8181" {
		t.Fatalf("web_listen 默认值错误: %q", cfg.WebListen)
	}
	if cfg.HeartbeatInterval.Seconds() != 15 {
		t.Fatalf("heartbeat_interval 默认值错误: %v", cfg.HeartbeatInterval)
	}
}

// APP__ 环境变量优先级最高（容器/现场覆盖配置）。
func TestLoadAgentEnvOverride(t *testing.T) {
	p := writeYAML(t, `
sdwan:
  agent:
    controller_url: http://yaml.example.com
    data_dir: /var/lib/sdwan
`)
	t.Setenv("APP__SDWAN__AGENT__CONTROLLER_URL", "http://env.example.com")
	cfg, err := LoadAgent(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ControllerURL != "http://env.example.com" {
		t.Fatalf("环境变量未覆盖: %q", cfg.ControllerURL)
	}
}
