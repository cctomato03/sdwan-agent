// Package host 采集主机（终端盒子）的系统信息、硬件占用、网络速率与
// netplan 网络配置，供设备本地管理平台展示与配置。
//
// 只依赖 /proc、/sys 与系统命令，不引入 cgo；所有采集入口都可以在测试中
// 注入根目录或替换命令执行函数。
package host

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// root 是 /proc、/sys 的根目录；测试中可指向 fixture。
var root = "/"

// SetRoot 修改伪文件系统根目录（仅测试使用）。
func SetRoot(r string) {
	if !strings.HasSuffix(r, "/") {
		r += "/"
	}
	root = r
}

func procPath(name string) string { return filepath.Join(root, "proc", name) }
func sysPath(name string) string  { return filepath.Join(root, "sys", name) }

// readFile 读取伪文件系统文件，失败返回空串。
func readFile(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}

// parseUint 解析无符号整数，失败返回 0。
func parseUint(s string) uint64 {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// parseFloat 解析浮点数，失败返回 0。
func parseFloat(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

// formatSeconds 把秒数格式化为“X 天 Y 小时 Z 分”。
func formatSeconds(sec float64) string {
	if sec <= 0 {
		return "-"
	}
	d := time.Duration(sec) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return strconv.Itoa(days) + " 天 " + strconv.Itoa(hours) + " 小时 " + strconv.Itoa(mins) + " 分"
	}
	if hours > 0 {
		return strconv.Itoa(hours) + " 小时 " + strconv.Itoa(mins) + " 分"
	}
	return strconv.Itoa(mins) + " 分"
}
