package agent

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// spaHandler 托管 Vue 构建产物（/app/ 前缀），非静态路径回退到 index.html。
func (w *WebServer) spaHandler(dist fs.FS) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/app")
		p = strings.TrimPrefix(p, "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(dist, p); err == nil && !st.IsDir() {
			f, err := dist.Open(p)
			if err != nil {
				http.NotFound(rw, r)
				return
			}
			defer func() { _ = f.Close() }()
			if strings.HasPrefix(p, "assets/") {
				rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				rw.Header().Set("Cache-Control", "no-cache")
			}
			http.ServeContent(rw, r, path.Base(p), st.ModTime(), f.(io.ReadSeeker))
			return
		}
		// hash 路由回退：任何未知路径都返回 index.html。
		raw, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.NotFound(rw, r)
			return
		}
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-cache")
		_, _ = rw.Write(raw)
	})
}

// handleLogs 返回内存环形缓冲中的最近日志。
func (w *WebServer) handleLogs(rw http.ResponseWriter, r *http.Request) {
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	writeJSON(rw, http.StatusOK, map[string]any{"code": "ok", "lines": w.agent.logBuf.List(limit)})
}

// handleVersion 返回 Agent / Nebula / 协议版本。
func (w *WebServer) handleVersion(rw http.ResponseWriter, r *http.Request) {
	writeJSON(rw, http.StatusOK, map[string]any{
		"code":            "ok",
		"agentVersion":    w.agent.cfg.AgentVersion,
		"nebulaVersion":   nebulaVersion(w.agent.cfg.NebulaBin),
		"protocolVersion": protocolVersion(),
		"goVersion":       runtime.Version(),
	})
}

// handleDevice 返回盒子系统信息与网卡列表。
func (w *WebServer) handleDevice(rw http.ResponseWriter, r *http.Request) {
	hostname, _ := os.Hostname()
	writeJSON(rw, http.StatusOK, map[string]any{
		"code":       "ok",
		"hostname":   hostname,
		"os":         osPrettyName(),
		"arch":       runtime.GOARCH,
		"kernel":     kernelVersion(),
		"uptime":     uptime(),
		"deviceId":   w.agent.deviceID,
		"interfaces": listInterfaces(),
	})
}

// handleChangePIN 修改本地页 PIN（需要原 PIN）。
func (w *WebServer) handleChangePIN(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(rw, http.StatusMethodNotAllowed, map[string]any{"code": "error", "message": "method not allowed"})
		return
	}
	var req struct {
		OldPIN string `json:"oldPin"`
		NewPIN string `json:"newPin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]any{"code": "error", "message": "请求格式错误"})
		return
	}
	newPIN := strings.TrimSpace(req.NewPIN)
	if len(newPIN) != 6 || !isDigits(newPIN) {
		writeJSON(rw, http.StatusBadRequest, map[string]any{"code": "error", "message": "新 PIN 必须是 6 位数字"})
		return
	}
	w.mu.Lock()
	current := w.pin
	w.mu.Unlock()
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.OldPIN)), []byte(current)) != 1 {
		writeJSON(rw, http.StatusUnauthorized, map[string]any{"code": "error", "message": "原 PIN 不正确"})
		return
	}
	if err := writePINFile(w.agent.cfg.WebPINFile, newPIN); err != nil {
		writeJSON(rw, http.StatusInternalServerError, map[string]any{"code": "error", "message": "保存 PIN 失败: " + err.Error()})
		return
	}
	w.mu.Lock()
	w.pin = newPIN
	w.mu.Unlock()
	w.log.Info("设备本地 PIN 已修改")
	writeJSON(rw, http.StatusOK, map[string]any{"code": "ok", "message": "PIN 已修改"})
}

func writePINFile(file, pin string) error {
	if file == "" {
		return fmt.Errorf("未配置 PIN 文件路径")
	}
	if err := os.MkdirAll(path.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(pin+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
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
		ctx, cancel := contextWithTimeout(2 * time.Second)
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
