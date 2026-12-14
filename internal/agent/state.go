package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// stateFileName 是 Agent 唯一的状态文件名。
const stateFileName = "state.json"

// State 是跨重启持久化的 Agent 状态。
//
// 长期令牌必须落盘，否则节点每次重启都会重新入网；同时记录已应用配置
// 版本，避免每次心跳都重复拉取同一份配置。
type State struct {
	TenantID        uint64           `json:"tenantId,string"`
	NodeID          uint64           `json:"nodeId,string"`
	SN              string           `json:"sn"`
	AgentToken      string           `json:"agentToken"`
	TokenExpiresAt  *time.Time       `json:"tokenExpiresAt,omitempty"`
	AppliedVersions map[string]int64 `json:"appliedVersions,omitempty"`
	// MgmtURL 管理通道地址（控制面启用 mTLS 时下发，如 https://controller:8443）。
	MgmtURL string `json:"mgmtUrl,omitempty"`
	// ControllerCA 校验控制器服务端证书的 CA（PEM，启用 mTLS 时下发）。
	ControllerCA string `json:"controllerCa,omitempty"`
}

// StatePath 返回状态文件路径。
func StatePath(dir string) string { return filepath.Join(dir, stateFileName) }

// LoadState 读取状态；文件不存在时返回空状态，便于首次入网。
func LoadState(dir string) (*State, error) {
	path := StatePath(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{AppliedVersions: map[string]int64{}}, nil
		}
		return nil, fmt.Errorf("读取 Agent 状态 %s 失败: %w", path, err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("解析 Agent 状态 %s 失败（文件可能损坏）: %w", path, err)
	}
	if st.AppliedVersions == nil {
		st.AppliedVersions = map[string]int64{}
	}
	// 曾经以更宽松权限落盘的文件，这里尽力收紧到 0600。
	if info, statErr := os.Stat(path); statErr == nil && info.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(path, 0o600)
	}
	return &st, nil
}

// SaveState 原子写入状态（临时文件 + fsync + rename + 目录 fsync）。
//
// 状态文件包含长期令牌，因此目录 0700、文件 0600；任何一步失败都返回错误，
// 由调用方决定是否重试。rename 前的 fsync 保证断电后不会读到半截 JSON。
func SaveState(dir string, st *State) error {
	if st == nil {
		return fmt.Errorf("Agent 状态为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建状态目录 %s 失败: %w", dir, err)
	}
	// 目录已存在时 MkdirAll 不会改权限，这里尽量收紧。
	if info, err := os.Stat(dir); err == nil && info.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(dir, 0o700)
	}

	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 Agent 状态失败: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时状态文件失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("设置状态文件权限失败: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return fmt.Errorf("写入状态文件失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("同步状态文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("关闭状态文件失败: %w", err)
	}
	if err := os.Rename(tmpName, StatePath(dir)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("替换状态文件失败: %w", err)
	}
	// 目录 fsync 尽力而为：某些文件系统不支持，失败不影响数据正确性。
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// versionKey 把网络 ID 转成状态文件中的键。
func versionKey(networkID uint64) string { return strconv.FormatUint(networkID, 10) }

// RedactToken 返回可安全写入日志的令牌摘要。
//
// 日志中永远不能出现完整令牌；保留少量前缀便于人工核对是哪一枚令牌。
func RedactToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return "<empty>"
	}
	if len(token) <= 8 {
		return "***"
	}
	return token[:4] + "..."
}
