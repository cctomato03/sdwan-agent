package agent

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Registration 是本机的注册状态（"这台设备是否已在项目中完成现场注册"）。
//
// 与 Agent 的入网状态（NodeID/AgentToken/证书）不同：注册只表示现场人员已在
// 本地 Web 填好控制面地址与入网令牌；入网审批仍由控制面完成。
//
// 注册状态落盘在状态目录 registry.json（0600），删除该文件即回到未注册状态。
type Registration struct {
	Registered    bool       `json:"registered"`
	ControllerURL string     `json:"controllerUrl,omitempty"`
	TokenHint     string     `json:"tokenHint,omitempty"`
	RegisteredAt  *time.Time `json:"registeredAt,omitempty"`
	RegisteredBy  string     `json:"registeredBy,omitempty"`
}

const registrationFileName = "registry.json"

// RegistrationPath 返回注册状态文件路径。
func RegistrationPath(stateDir string) string {
	return filepath.Join(stateDir, registrationFileName)
}

// LoadRegistration 读取注册状态；不存在时返回未注册。
func LoadRegistration(stateDir string) (*Registration, error) {
	raw, err := os.ReadFile(RegistrationPath(stateDir))
	if err != nil {
		if os.IsNotExist(err) {
			return &Registration{}, nil
		}
		return nil, fmt.Errorf("读取注册状态失败: %w", err)
	}
	var r Registration
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("解析注册状态失败: %w", err)
	}
	return &r, nil
}

// SaveRegistration 原子写入注册状态（0600）。
func SaveRegistration(stateDir string, r *Registration) error {
	if r == nil {
		return fmt.Errorf("注册状态不能为空")
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".registry-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, RegistrationPath(stateDir))
}

// ClearRegistration 删除注册状态文件，回到未注册。
func ClearRegistration(stateDir string) error {
	err := os.Remove(RegistrationPath(stateDir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// StrongPasswordPattern 本地平台登录口令（PIN）的强密码规则：
// 8-64 位，至少包含大写字母、小写字母、数字、特殊字符中的三类。
var StrongPasswordPattern = regexp.MustCompile(`^[\x21-\x7e]{8,64}$`)

// ValidateStrongPassword 校验强口令，返回错误说明。
//
// 设备本地管理平台不再使用 6 位数字 PIN，默认要求强密码：
// 长度 ≥8，且至少 3 类字符（大写/小写/数字/特殊字符）。
func ValidateStrongPassword(pwd string) error {
	if pwd != strings.TrimSpace(pwd) {
		return fmt.Errorf("口令首尾不能有空白字符")
	}
	if len(pwd) < 8 {
		return fmt.Errorf("口令至少 8 位")
	}
	if len(pwd) > 64 {
		return fmt.Errorf("口令不能超过 64 位")
	}
	if !StrongPasswordPattern.MatchString(pwd) {
		return fmt.Errorf("口令只能包含可见 ASCII 字符（不含空格）")
	}
	var upper, lower, digit, special bool
	for _, c := range pwd {
		switch {
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= '0' && c <= '9':
			digit = true
		default:
			special = true
		}
	}
	kinds := 0
	for _, ok := range []bool{upper, lower, digit, special} {
		if ok {
			kinds++
		}
	}
	if kinds < 3 {
		return fmt.Errorf("口令需包含大写字母、小写字母、数字、特殊字符中的至少三类")
	}
	return nil
}

// equalSecret 常量时间比较，避免时序侧信道。
func equalSecret(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
