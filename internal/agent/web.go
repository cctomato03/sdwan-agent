package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed webui/index.html
var webIndexHTML []byte

//go:embed all:webdist
var webDistFS embed.FS

// WebServer 设备本地管理界面（默认 0.0.0.0:8181）。
//
// 设备出厂预装后，现场人员通过浏览器连接设备，输入 PIN 后可查看设备标识、授权/
// 项目信息，并填写控制器地址与入网令牌。保存后 Agent 自动重启并申请授权。
type WebServer struct {
	agent   *Agent
	listen  string
	pin     string
	log     *slog.Logger
	mu      sync.Mutex
	session map[string]time.Time
	fails   map[string]*failState
	// restart 供测试注入；默认 exec 自身。
	restart func()
}

type failState struct {
	count int
	until time.Time
}

// NewWebServer 创建本地管理服务；listen 为空或 pin 文件不可用时返回 nil。
func NewWebServer(a *Agent, listen string) (*WebServer, error) {
	listen = strings.TrimSpace(listen)
	if listen == "" {
		return nil, nil
	}
	pin, err := loadOrCreatePIN(a.cfg.WebPINFile)
	if err != nil {
		return nil, err
	}
	w := &WebServer{
		agent: a, listen: listen, pin: pin, log: a.log,
		session: make(map[string]time.Time), fails: make(map[string]*failState),
	}
	w.restart = w.restartSelf
	return w, nil
}

// Start 启动 HTTP 服务，ctx 取消时优雅关停。
func (w *WebServer) Start(ctx context.Context) {
	if w == nil {
		return
	}
	mux := http.NewServeMux()
	// 新版 Vue 界面：/app/ 前缀托管 web/dist 构建产物（hash 路由）。
	if dist, err := fs.Sub(webDistFS, "webdist"); err == nil {
		mux.Handle("/app/", w.spaHandler(dist))
	}
	// 旧版单页：保留 / 兼容已有现场使用习惯。
	mux.HandleFunc("/", w.handleIndex)
	mux.HandleFunc("/api/login", w.handleLogin)
	mux.HandleFunc("/api/logout", w.handleLogout)
	mux.HandleFunc("/api/status", w.auth(w.handleStatus))
	mux.HandleFunc("/api/config", w.auth(w.handleConfig))
	mux.HandleFunc("/api/restart", w.auth(w.handleRestart))
	mux.HandleFunc("/api/device", w.auth(w.handleDevice))
	mux.HandleFunc("/api/logs", w.auth(w.handleLogs))
	mux.HandleFunc("/api/version", w.auth(w.handleVersion))
	mux.HandleFunc("/api/pin", w.auth(w.handleChangePIN))
	srv := &http.Server{Addr: w.listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	go func() {
		w.log.Info("设备本地管理界面已启动", "listen", w.listen, "pinFile", w.agent.cfg.WebPINFile)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			w.log.Error("设备本地管理界面异常退出", "err", err)
		}
	}()
}

func (w *WebServer) handleIndex(rw http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(rw, r)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	_, _ = rw.Write(webIndexHTML)
}

func (w *WebServer) handleLogin(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(rw, http.StatusMethodNotAllowed, map[string]any{"code": "error", "message": "method not allowed"})
		return
	}
	ip := clientIP(r)
	if !w.allowAttempt(ip) {
		writeJSON(rw, http.StatusTooManyRequests, map[string]any{"code": "error", "message": "尝试次数过多，请 1 分钟后再试"})
		return
	}
	var req struct {
		PIN string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]any{"code": "error", "message": "请求格式错误"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.PIN)), []byte(w.pin)) != 1 {
		w.markFail(ip)
		writeJSON(rw, http.StatusUnauthorized, map[string]any{"code": "error", "message": "PIN 不正确"})
		return
	}
	token := randomToken(24)
	w.mu.Lock()
	w.session[token] = time.Now().Add(12 * time.Hour)
	w.mu.Unlock()
	w.clearFail(ip)
	http.SetCookie(rw, &http.Cookie{
		Name: "sdwan_device_session", Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600,
	})
	writeJSON(rw, http.StatusOK, map[string]any{"code": "ok"})
}

func (w *WebServer) handleLogout(rw http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("sdwan_device_session"); err == nil {
		w.mu.Lock()
		delete(w.session, c.Value)
		w.mu.Unlock()
	}
	http.SetCookie(rw, &http.Cookie{Name: "sdwan_device_session", Value: "", Path: "/", MaxAge: -1})
	writeJSON(rw, http.StatusOK, map[string]any{"code": "ok"})
}

func (w *WebServer) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("sdwan_device_session")
		if err != nil {
			writeJSON(rw, http.StatusUnauthorized, map[string]any{"code": "error", "message": "请先登录"})
			return
		}
		w.mu.Lock()
		exp, ok := w.session[c.Value]
		if ok && time.Now().After(exp) {
			delete(w.session, c.Value)
			ok = false
		}
		w.mu.Unlock()
		if !ok {
			writeJSON(rw, http.StatusUnauthorized, map[string]any{"code": "error", "message": "登录已过期"})
			return
		}
		next(rw, r)
	}
}

func (w *WebServer) handleStatus(rw http.ResponseWriter, r *http.Request) {
	st := w.agent.Status()
	hostname, _ := os.Hostname()
	writeJSON(rw, http.StatusOK, map[string]any{
		"code":     "ok",
		"deviceId": st.DeviceID, "sn": w.agent.cfg.SN, "hostname": hostname,
		"controllerUrl":  w.agent.cfg.ControllerURL,
		"enrollTokenSet": strings.TrimSpace(w.agent.cfg.EnrollToken) != "",
		"phase":          st.Phase, "message": st.Message, "enrollment": st.Enrollment,
		"nodeId": st.NodeID, "nodeStatus": st.NodeStatus,
		"lastHeartbeat": st.LastHeartbeat, "networks": st.Networks,
		"authorization": st.Authorization,
	})
}

func (w *WebServer) handleConfig(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(rw, http.StatusMethodNotAllowed, map[string]any{"code": "error", "message": "method not allowed"})
		return
	}
	var req struct {
		ControllerURL string `json:"controllerUrl"`
		EnrollToken   string `json:"enrollToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(rw, http.StatusBadRequest, map[string]any{"code": "error", "message": "请求格式错误"})
		return
	}
	rawURL := strings.TrimSpace(req.ControllerURL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeJSON(rw, http.StatusBadRequest, map[string]any{"code": "error", "message": "控制器地址必须以 http:// 或 https:// 开头并包含主机名"})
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
		writeJSON(rw, http.StatusBadRequest, map[string]any{"code": "error", "message": "首次配置必须填写入网令牌"})
		return
	}
	if err := SaveSetup(w.agent.cfg.SetupPath, &Setup{ControllerURL: strings.TrimRight(rawURL, "/"), EnrollToken: token}); err != nil {
		writeJSON(rw, http.StatusInternalServerError, map[string]any{"code": "error", "message": "保存配置失败: " + err.Error()})
		return
	}
	writeJSON(rw, http.StatusOK, map[string]any{"code": "ok", "message": "已保存，正在重启 Agent"})
	go func() {
		time.Sleep(300 * time.Millisecond)
		if w.restart != nil {
			w.restart()
		} else {
			w.restartSelf()
		}
	}()
}

func (w *WebServer) handleRestart(rw http.ResponseWriter, r *http.Request) {
	writeJSON(rw, http.StatusOK, map[string]any{"code": "ok", "message": "正在重启"})
	go func() {
		time.Sleep(300 * time.Millisecond)
		if w.restart != nil {
			w.restart()
		} else {
			w.restartSelf()
		}
	}()
}

func (w *WebServer) restartSelf() {
	if err := syscall.Exec(os.Args[0], os.Args, os.Environ()); err != nil {
		w.log.Error("重启 Agent 失败，请手动重启服务", "err", err)
	}
}

func (w *WebServer) allowAttempt(ip string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	f := w.fails[ip]
	if f == nil {
		return true
	}
	if time.Now().Before(f.until) && f.count >= 5 {
		return false
	}
	if time.Now().After(f.until) {
		delete(w.fails, ip)
	}
	return true
}

func (w *WebServer) markFail(ip string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f := w.fails[ip]
	if f == nil {
		f = &failState{}
		w.fails[ip] = f
	}
	f.count++
	if f.count >= 5 {
		f.until = time.Now().Add(time.Minute)
	}
}

func (w *WebServer) clearFail(ip string) {
	w.mu.Lock()
	delete(w.fails, ip)
	w.mu.Unlock()
}

func writeJSON(rw http.ResponseWriter, status int, body any) {
	rw.Header().Set("Content-Type", "application/json; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(body)
}

func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func randomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func loadOrCreatePIN(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		pin := strings.TrimSpace(string(raw))
		if len(pin) >= 4 {
			return pin, nil
		}
		return "", fmt.Errorf("PIN 文件 %s 内容非法", path)
	}
	if !os.IsNotExist(err) {
		return "", fmt.Errorf("读取 PIN 失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	pin := fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	if err := os.WriteFile(path, []byte(pin+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("写入 PIN 失败: %w", err)
	}
	return pin, nil
}
