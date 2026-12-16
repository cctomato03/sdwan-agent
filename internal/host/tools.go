package host

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ToolResult 是一次排查命令的执行结果。
type ToolResult struct {
	Tool       string `json:"tool"`
	Command    string `json:"command"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exitCode"`
	DurationMS int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated"`
	Error      string `json:"error,omitempty"`
}

// NetworkStatus 是 ifconfig/ip addr 的原始输出。
type NetworkStatus struct {
	Command string `json:"command"`
	Output  string `json:"output"`
	Time    string `json:"time"`
}

const toolOutputLimit = 64 * 1024

// RunTool 执行白名单内的排查命令。命令参数不经过 shell。
func (m *Manager) RunTool(tool string, args []string, timeoutSec int) ToolResult {
	start := time.Now()
	tool = strings.TrimSpace(tool)
	if timeoutSec <= 0 || timeoutSec > 30 {
		timeoutSec = 10
	}
	command, err := buildToolCommand(tool, args)
	if err != nil {
		return ToolResult{Tool: tool, Error: err.Error(), ExitCode: -1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, command[0], command[1:]...).CombinedOutput()
	res := ToolResult{Tool: tool, Command: strings.Join(command, " "), Output: string(raw), DurationMS: time.Since(start).Milliseconds()}
	if len(raw) > toolOutputLimit {
		res.Output = string(raw[:toolOutputLimit]) + "\n... 输出已截断 ..."
		res.Truncated = true
	}
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			res.Error = fmt.Sprintf("命令超时（%d 秒）", timeoutSec)
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
			res.Error = err.Error()
		} else {
			res.Error = err.Error()
			res.ExitCode = -1
		}
	}
	m.RecordAudit(AuditEvent{ID: newID(), Type: string(AuditOperation), Action: "tool." + tool,
		Result: "success", Detail: res.Command})
	return res
}

func buildToolCommand(tool string, args []string) ([]string, error) {
	for _, a := range args {
		if strings.ContainsAny(a, "\x00\n\r") || len(a) > 512 {
			return nil, fmt.Errorf("参数包含非法字符")
		}
	}
	switch tool {
	case "ping":
		if len(args) == 0 {
			return nil, fmt.Errorf("请输入目标地址")
		}
		return append([]string{"ping", "-c", "4", "-W", "2"}, args...), nil
	case "traceroute":
		if len(args) == 0 {
			return nil, fmt.Errorf("请输入目标地址")
		}
		if _, err := exec.LookPath("traceroute"); err != nil {
			if _, err := exec.LookPath("tracepath"); err != nil {
				return nil, fmt.Errorf("系统未安装 traceroute/tracepath")
			}
			return append([]string{"tracepath"}, args...), nil
		}
		return append([]string{"traceroute", "-m", "20", "-w", "2"}, args...), nil
	case "tcpdump":
		if len(args) == 0 {
			args = []string{"-i", "any", "-c", "20"}
		}
		for _, a := range args {
			if a == "-w" || a == "-r" || a == "-F" || a == "-z" || strings.HasPrefix(a, "-w") {
				return nil, fmt.Errorf("tcpdump 不允许写文件或读取过滤文件")
			}
		}
		return append([]string{"tcpdump", "-nn"}, args...), nil
	case "netstat":
		if _, err := exec.LookPath("netstat"); err == nil {
			if len(args) == 0 {
				args = []string{"-tunap"}
			}
			return append([]string{"netstat"}, args...), nil
		}
		if len(args) == 0 {
			args = []string{"-tunap"}
		}
		return append([]string{"ss"}, args...), nil
	default:
		return nil, fmt.Errorf("不支持的排查工具: %s", tool)
	}
}

// NetworkStatus 返回 ifconfig 原始输出；系统没有 ifconfig 时回退 ip addr。
func (m *Manager) NetworkStatus() NetworkStatus {
	command := "ifconfig"
	if _, err := exec.LookPath("ifconfig"); err != nil {
		command = "ip addr"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var raw []byte
	var err error
	if command == "ifconfig" {
		raw, err = exec.CommandContext(ctx, "ifconfig").CombinedOutput()
	} else {
		raw, err = exec.CommandContext(ctx, "ip", "addr").CombinedOutput()
	}
	out := string(raw)
	if err != nil && out == "" {
		out = err.Error()
	}
	return NetworkStatus{Command: command, Output: out, Time: time.Now().Format("2006-01-02 15:04:05")}
}
