package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cctomato03/sdwan-agent/internal/protocol"
)

// handleStatus 返回设备身份、连接阶段、授权与已下发网络。
func (w *WebServer) handleStatus(c *gin.Context) {
	st := w.agent.Status()
	hostname, _ := os.Hostname()
	ok(c, gin.H{
		"deviceId": st.DeviceID, "sn": w.agent.cfg.SN, "hostname": hostname,
		"controllerUrl":  w.agent.cfg.ControllerURL,
		"enrollTokenSet": strings.TrimSpace(w.agent.cfg.EnrollToken) != "",
		"phase":          st.Phase, "message": st.Message, "enrollment": st.Enrollment,
		"nodeId": st.NodeID, "nodeStatus": st.NodeStatus,
		"lastHeartbeat": st.LastHeartbeat, "networks": st.Networks,
		"authorization": st.Authorization,
	})
}

// handleConfig 保存控制器地址与入网令牌，保存后重启 Agent。
func (w *WebServer) handleConfig(c *gin.Context) {
	var req struct {
		ControllerURL string `json:"controllerUrl"`
		EnrollToken   string `json:"enrollToken"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	rawURL := strings.TrimSpace(req.ControllerURL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fail(c, http.StatusBadRequest, "控制器地址必须以 http:// 或 https:// 开头并包含主机名")
		return
	}
	token := strings.TrimSpace(req.EnrollToken)
	old, _ := LoadSetup(w.agent.cfg.SetupPath)
	if token == "" {
		if old != nil {
			token = old.EnrollToken
		}
		if token == "" {
			token = strings.TrimSpace(w.agent.cfg.EnrollToken)
		}
	}
	if token == "" {
		fail(c, http.StatusBadRequest, "首次配置必须填写入网令牌")
		return
	}
	if err := SaveSetup(w.agent.cfg.SetupPath, &Setup{ControllerURL: strings.TrimRight(rawURL, "/"), EnrollToken: token}); err != nil {
		fail(c, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}
	ok(c, gin.H{"message": "已保存，正在重启 Agent"})
	w.scheduleRestart()
}

func (w *WebServer) handleRestart(c *gin.Context) {
	ok(c, gin.H{"message": "正在重启"})
	w.scheduleRestart()
}

func (w *WebServer) scheduleRestart() {
	go func() {
		time.Sleep(300 * time.Millisecond)
		if w.restart != nil {
			w.restart()
		} else {
			w.restartSelf()
		}
	}()
}

// handleDevice 返回盒子系统信息与网卡列表。
func (w *WebServer) handleDevice(c *gin.Context) {
	hostname, _ := os.Hostname()
	ok(c, gin.H{
		"hostname":   hostname,
		"os":         osPrettyName(),
		"arch":       runtime.GOARCH,
		"kernel":     kernelVersion(),
		"uptime":     uptime(),
		"deviceId":   w.agent.deviceID,
		"interfaces": listInterfaces(),
	})
}

// handleLogs 返回内存环形缓冲中的最近日志。
func (w *WebServer) handleLogs(c *gin.Context) {
	limit := 200
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	ok(c, gin.H{"lines": w.agent.logBuf.List(limit)})
}

// handleVersion 返回 Agent / Nebula / 协议版本。
func (w *WebServer) handleVersion(c *gin.Context) {
	ok(c, gin.H{
		"agentVersion":    w.agent.cfg.AgentVersion,
		"nebulaVersion":   nebulaVersion(w.agent.cfg.NebulaBin),
		"protocolVersion": protocol.ProtocolVersion,
		"goVersion":       runtime.Version(),
	})
}

// handleChangePIN 修改本地 PIN（需要原 PIN）。
func (w *WebServer) handleChangePIN(c *gin.Context) {
	var req struct {
		OldPIN string `json:"oldPin"`
		NewPIN string `json:"newPin"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	newPIN := strings.TrimSpace(req.NewPIN)
	if len(newPIN) != 6 || !isDigits(newPIN) {
		fail(c, http.StatusBadRequest, "新 PIN 必须是 6 位数字")
		return
	}
	w.mu.Lock()
	current := w.pin
	w.mu.Unlock()
	if strings.TrimSpace(req.OldPIN) != current {
		unauthorized(c, "原 PIN 不正确")
		return
	}
	if err := writePINFile(w.agent.cfg.WebPINFile, newPIN); err != nil {
		fail(c, http.StatusInternalServerError, "保存 PIN 失败: "+err.Error())
		return
	}
	w.mu.Lock()
	w.pin = newPIN
	w.mu.Unlock()
	w.log.Info("设备本地 PIN 已修改")
	ok(c, gin.H{"message": "PIN 已修改"})
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// --- 系统信息（Linux 优先，非 Linux 回退为占位） ---

func osPrettyName() string {
	raw, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

func kernelVersion() string {
	raw, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return "-"
	}
	return strings.TrimSpace(string(raw))
}

func uptime() string {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "-"
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return "-"
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "-"
	}
	d := time.Duration(sec) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%d 天 %d 小时 %d 分", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%d 小时 %d 分", hours, mins)
	}
	return fmt.Sprintf("%d 分", mins)
}

func listInterfaces() []map[string]any {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(ifaces))
	for _, ifc := range ifaces {
		addrs, _ := ifc.Addrs()
		list := make([]string, 0, len(addrs))
		for _, a := range addrs {
			list = append(list, a.String())
		}
		out = append(out, map[string]any{
			"name": ifc.Name, "up": ifc.Flags&net.FlagUp != 0,
			"loopback": ifc.Flags&net.FlagLoopback != 0, "addresses": list,
		})
	}
	return out
}

var (
	nebulaVerOnce sync.Once
	nebulaVer     string
)

func nebulaVersion(bin string) string {
	nebulaVerOnce.Do(func() {
		if bin == "" {
			nebulaVer = "-"
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, bin, "-version").CombinedOutput()
		if err != nil {
			nebulaVer = "-"
			return
		}
		s := strings.TrimSpace(string(out))
		if i := strings.LastIndex(s, " "); i >= 0 {
			s = s[i+1:]
		}
		nebulaVer = s
	})
	return nebulaVer
}
