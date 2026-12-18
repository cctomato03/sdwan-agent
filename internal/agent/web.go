package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/cctomato03/sdwan-agent/internal/host"
)

//go:embed all:webdist
var webDistFS embed.FS

// WebServer 设备本地管理平台（默认 0.0.0.0:8181）。
//
// 前端复用 Web Basic（Web Admin Pro）脚手架，后端按脚手架约定提供
// /api/v1/auth/*、/api/v1/public/* 与 /api/v1/agent/* 接口。
// 设备侧不依赖 MySQL/Redis：认证使用 PIN + JWT，菜单为固定设备页面。
type WebServer struct {
	agent  *Agent
	listen string
	pin    string
	log    *slog.Logger
	secret []byte
	mu     sync.Mutex
	fails  map[string]*failState
	// restart 供测试注入；默认 exec 自身。
	restart func()
	engine  *gin.Engine
	local   *host.Manager
	// reg 是现场注册状态（未注册时只能访问注册页接口）。
	reg *Registration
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
		fails: make(map[string]*failState),
	}
	w.restart = w.restartSelf
	w.secret = loadOrCreateJWTSecret(a.cfg.StateDir)
	reg, err := LoadRegistration(a.cfg.StateDir)
	if err != nil {
		return nil, err
	}
	w.reg = reg
	local, err := host.NewManager(a.cfg.StateDir, a.log)
	if err != nil {
		return nil, err
	}
	w.local = local
	if a.logBuf != nil {
		local.SetSystemLogSource(func(limit int) []host.SystemLog {
			lines := a.logBuf.List(limit)
			out := make([]host.SystemLog, 0, len(lines))
			for _, line := range lines {
				out = append(out, host.SystemLog{Time: line.Time, Level: line.Level, Message: line.Message, Attrs: line.Attrs})
			}
			return out
		})
	}
	local.ApplyDNS()
	w.engine = w.buildEngine()
	return w, nil
}

// Start 启动 HTTP 服务，ctx 取消时优雅关停。
func (w *WebServer) Start(ctx context.Context) {
	if w == nil {
		return
	}
	srv := &http.Server{Addr: w.listen, Handler: w.engine, ReadHeaderTimeout: 10 * time.Second}
	if w.local != nil {
		w.local.Start(ctx)
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	go func() {
		w.log.Info("设备本地管理平台已启动", "listen", w.listen, "pinFile", w.agent.cfg.WebPINFile)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			w.log.Error("设备本地管理平台异常退出", "err", err)
		}
	}()
}

func (w *WebServer) buildEngine() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(w.accessLogMiddleware())

	api := r.Group("/api/v1")
	{
		api.GET("/auth/captcha", w.handleCaptcha)
		api.POST("/auth/login", w.handleLogin)
		api.POST("/auth/refresh", w.handleRefresh)
		api.POST("/auth/logout", w.handleLogout)
		api.GET("/public/device-id", w.handlePublicDeviceID)
		api.GET("/public/registration", w.handlePublicRegistration)
		api.POST("/public/registration", w.handlePublicRegister)
		api.GET("/public/site-config", w.handleSiteConfig)
		api.GET("/public/password-policy", w.handlePasswordPolicy)
		api.GET("/system/configs/public", w.handlePublicConfig)

		auth := api.Group("", w.authRequired(), w.registrationRequired())
		{
			auth.GET("/auth/userinfo", w.handleUserInfo)
			auth.GET("/auth/routes", w.handleRoutes)

			auth.GET("/agent/status", w.handleStatus)
			auth.POST("/agent/config", w.handleConfig)
			auth.POST("/agent/restart", w.handleRestart)
			auth.GET("/agent/device", w.handleDevice)
			auth.GET("/agent/logs", w.handleLogs)
			auth.GET("/agent/version", w.handleVersion)
			auth.POST("/agent/pin", w.handleChangePIN)

			w.registerHostRoutes(auth)

			// 脚手架空布局会轮询通知中心；设备侧固定返回空数据。
			auth.GET("/my/summary", w.handleEmptySummary)
			auth.GET("/my/todos", w.handleEmptyPage)
			auth.GET("/my/notices", w.handleEmptyPage)
			auth.GET("/messages", w.handleEmptyPage)
			auth.PUT("/messages/read-all", func(c *gin.Context) { ok(c, gin.H{"updated": 0}) })
		}
	}

	r.NoRoute(w.serveSPA)
	return r
}

// ------------------------------- 认证 --------------------------------------

type webClaims struct {
	UserID   string `json:"uid"`
	Username string `json:"username"`
	IsSuper  bool   `json:"isSuper"`
	Kind     string `json:"kind"`
	jwt.RegisteredClaims
}

const (
	tokenAccess  = "access"
	tokenRefresh = "refresh"
	accessTTL    = 12 * time.Hour
	refreshTTL   = 7 * 24 * time.Hour
)

func (w *WebServer) issueTokens() (string, string, int64, error) {
	now := time.Now()
	access := webClaims{
		UserID: "1", Username: "admin", IsSuper: true, Kind: tokenAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "sdwan-agent", Subject: "1",
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(accessTTL)),
		},
	}
	refresh := webClaims{
		UserID: "1", Username: "admin", IsSuper: true, Kind: tokenRefresh,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "sdwan-agent", Subject: "1",
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(refreshTTL)),
		},
	}
	a, err := jwt.NewWithClaims(jwt.SigningMethodHS256, access).SignedString(w.secret)
	if err != nil {
		return "", "", 0, err
	}
	r, err := jwt.NewWithClaims(jwt.SigningMethodHS256, refresh).SignedString(w.secret)
	if err != nil {
		return "", "", 0, err
	}
	return a, r, int64(accessTTL.Seconds()), nil
}

func (w *WebServer) parseToken(raw, kind string) (*webClaims, error) {
	claims := &webClaims{}
	tok, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return w.secret, nil
	})
	if err != nil || !tok.Valid || claims.Kind != kind {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}

func (w *WebServer) authRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer"))
		if raw == "" {
			unauthorized(c, "请先登录")
			return
		}
		if _, err := w.parseToken(raw, tokenAccess); err != nil {
			unauthorized(c, "登录已过期")
			return
		}
		c.Next()
	}
}

func (w *WebServer) handleLogin(c *gin.Context) {
	if !w.isRegistered() {
		fail(c, http.StatusForbidden, "设备尚未完成注册，请先在注册页填写控制器地址与入网令牌")
		return
	}
	ip := clientIP(c.Request)
	if !w.allowAttempt(ip) {
		w.recordLogin(ip, "", "blocked", "尝试次数过多")
		fail(c, http.StatusTooManyRequests, "尝试次数过多，请 1 分钟后再试")
		return
	}
	pin := strings.TrimSpace(c.Query("pin"))
	if pin == "" {
		pin = strings.TrimSpace(c.Query("password"))
	}
	if pin == "" {
		var body struct {
			PIN      string `json:"pin"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			if body.PIN != "" {
				pin = body.PIN
			} else {
				pin = body.Password
			}
		}
	}
	if pin == "" {
		fail(c, http.StatusBadRequest, "请输入设备 PIN")
		return
	}
	w.mu.Lock()
	current := w.pin
	w.mu.Unlock()
	if subtle.ConstantTimeCompare([]byte(pin), []byte(current)) != 1 {
		w.markFail(ip)
		w.recordLogin(ip, "admin", "failed", "PIN 不正确")
		unauthorized(c, "PIN 不正确")
		return
	}
	access, refresh, expires, err := w.issueTokens()
	if err != nil {
		fail(c, http.StatusInternalServerError, "签发登录令牌失败")
		return
	}
	w.clearFail(ip)
	w.recordLogin(ip, "admin", "success", "本地平台登录成功")
	ok(c, gin.H{"accessToken": access, "refreshToken": refresh, "expiresIn": expires})
}

func (w *WebServer) handleRefresh(c *gin.Context) {
	var body struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.RefreshToken) == "" {
		unauthorized(c, "缺少刷新令牌")
		return
	}
	if _, err := w.parseToken(body.RefreshToken, tokenRefresh); err != nil {
		unauthorized(c, "刷新令牌已过期")
		return
	}
	access, refresh, expires, err := w.issueTokens()
	if err != nil {
		fail(c, http.StatusInternalServerError, "刷新登录令牌失败")
		return
	}
	ok(c, gin.H{"accessToken": access, "refreshToken": refresh, "expiresIn": expires})
}

func (w *WebServer) handleLogout(c *gin.Context) {
	w.recordLogin(clientIP(c.Request), "admin", "success", "退出登录")
	ok(c, nil)
}

// recordLogin 写入登录日志。
func (w *WebServer) recordLogin(ip, actor, result, message string) {
	if w.local == nil {
		return
	}
	ev := host.NewAuditEvent(host.AuditLogin)
	ev.IP, ev.Actor, ev.Result, ev.Message = ip, actor, result, message
	w.local.RecordAudit(ev)
}

func (w *WebServer) handleCaptcha(c *gin.Context) {
	ok(c, gin.H{"enabled": false, "captchaId": "", "image": ""})
}

func (w *WebServer) handleUserInfo(c *gin.Context) {
	ok(c, gin.H{
		"user": gin.H{
			"userId": "1", "tenantId": "1", "username": "admin", "nickname": "设备管理员",
			"deptId": "0", "deptName": "本地设备", "avatar": "", "email": "", "mobile": "",
			"sex": 0, "isSuper": true, "dataScope": 1, "roles": []string{"R_SUPER"},
		},
		"permissions": []string{"*"},
		"menus":       []any{},
	})
}

func (w *WebServer) handleRoutes(c *gin.Context) {
	ok(c, []gin.H{
		{"id": "1", "parentId": "0", "path": "/overview", "name": "AgentOverview",
			"component": "/agent/overview", "meta": gin.H{"title": "设备概况", "icon": "ri:computer-line", "sort": 1}},
		{"id": "2", "parentId": "0", "path": "/connection", "name": "AgentConnection",
			"component": "/agent/connection", "meta": gin.H{"title": "连接控制面", "icon": "ri:links-line", "sort": 2}},
		{"id": "3", "parentId": "0", "path": "/device", "name": "AgentDevice",
			"component": "/agent/device", "meta": gin.H{"title": "本地设备", "icon": "ri:hard-drive-2-line", "sort": 3}},
		{"id": "4", "parentId": "0", "path": "/logs", "name": "AgentLogs",
			"component": "/agent/logs", "meta": gin.H{"title": "运行日志", "icon": "ri:file-list-3-line", "sort": 4}},
		{"id": "5", "parentId": "0", "path": "/about", "name": "AgentAbout",
			"component": "/agent/about", "meta": gin.H{"title": "关于", "icon": "ri:information-line", "sort": 5}},

		{"id": "10", "parentId": "0", "path": "/host", "name": "AgentHost", "component": "/index/index",
			"meta": gin.H{"title": "主机管理", "icon": "ri:server-line", "sort": 10}, "children": []gin.H{
				{"id": "11", "parentId": "10", "path": "overview", "name": "AgentHostOverview",
					"component": "/agent/host/overview", "meta": gin.H{"title": "系统概览", "icon": "ri:dashboard-3-line", "sort": 1}},
				{"id": "12", "parentId": "10", "path": "hardware", "name": "AgentHostHardware",
					"component": "/agent/host/hardware", "meta": gin.H{"title": "硬件状态", "icon": "ri:cpu-line", "sort": 2}},
				{"id": "13", "parentId": "10", "path": "monitor", "name": "AgentHostMonitor",
					"component": "/agent/host/monitor", "meta": gin.H{"title": "系统监控", "icon": "ri:line-chart-line", "sort": 3}},
				{"id": "14", "parentId": "10", "path": "audit", "name": "AgentHostAudit",
					"component": "/agent/host/audit", "meta": gin.H{"title": "日志审计", "icon": "ri:file-shield-2-line", "sort": 4}},
			}},
		{"id": "20", "parentId": "0", "path": "/network", "name": "AgentNetwork", "component": "/index/index",
			"meta": gin.H{"title": "网络管理", "icon": "ri:router-line", "sort": 20}, "children": []gin.H{
				{"id": "21", "parentId": "20", "path": "interfaces", "name": "AgentNetworkInterfaces",
					"component": "/agent/network/interfaces", "meta": gin.H{"title": "接口配置", "icon": "ri:equalizer-2-line", "sort": 1}},
				{"id": "22", "parentId": "20", "path": "routes", "name": "AgentNetworkRoutes",
					"component": "/agent/network/routes", "meta": gin.H{"title": "静态路由", "icon": "ri:route-line", "sort": 2}},
				{"id": "23", "parentId": "20", "path": "bridges", "name": "AgentNetworkBridges",
					"component": "/agent/network/bridges", "meta": gin.H{"title": "桥接口配置", "icon": "ri:git-merge-line", "sort": 3}},
			}},
		{"id": "30", "parentId": "0", "path": "/settings", "name": "AgentSettings", "component": "/index/index",
			"meta": gin.H{"title": "设备管理", "icon": "ri:settings-4-line", "sort": 30}, "children": []gin.H{
				{"id": "31", "parentId": "30", "path": "system", "name": "AgentSettingsSystem",
					"component": "/agent/settings/system", "meta": gin.H{"title": "本机设置", "icon": "ri:time-line", "sort": 1}},
				{"id": "32", "parentId": "30", "path": "alerts", "name": "AgentSettingsAlerts",
					"component": "/agent/settings/alerts", "meta": gin.H{"title": "运行告警", "icon": "ri:alarm-warning-line", "sort": 2}},
				{"id": "33", "parentId": "30", "path": "tools", "name": "AgentSettingsTools",
					"component": "/agent/settings/tools", "meta": gin.H{"title": "排查工具", "icon": "ri:terminal-box-line", "sort": 3}},
				{"id": "34", "parentId": "30", "path": "status", "name": "AgentSettingsStatus",
					"component": "/agent/settings/status", "meta": gin.H{"title": "网络状态", "icon": "ri:wifi-line", "sort": 4}},
			}},
	})
}

// ---------------------------- 脚手架公开配置 --------------------------------

func (w *WebServer) handleSiteConfig(c *gin.Context) {
	ok(c, gin.H{
		"siteName": "SD-WAN 设备助手", "siteLogo": "", "loginBg": "",
		"loginDesc":       "设备本地管理平台",
		"loginSubTitle":   "输入设备管理口令登录；首次上电请先完成设备注册",
		"registerEnabled": false,
	})
}

func (w *WebServer) handlePasswordPolicy(c *gin.Context) {
	ok(c, gin.H{
		"minLength": 8, "requireUpper": true, "requireLower": true, "requireDigit": true,
		"requireSpecial": true, "minKinds": 3,
		"description": "设备管理口令至少 8 位，需包含大写、小写、数字、特殊字符中的至少三类",
	})
}

func (w *WebServer) handlePublicConfig(c *gin.Context) {
	ok(c, gin.H{"sys.login.slider": "false", "sys.login.captcha": "false"})
}

func (w *WebServer) handleEmptySummary(c *gin.Context) {
	ok(c, gin.H{"unreadMessages": 0, "pendingTodos": 0, "overdueTodos": 0, "unreadNotices": 0})
}

func (w *WebServer) handleEmptyPage(c *gin.Context) {
	ok(c, gin.H{"list": []any{}, "total": 0, "page": 1, "pageSize": 10})
}

// ------------------------------ 登录限流 -----------------------------------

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

func (w *WebServer) restartSelf() {
	if err := syscall.Exec(os.Args[0], os.Args, os.Environ()); err != nil {
		w.log.Error("重启 Agent 失败，请手动重启服务", "err", err)
	}
}

// ------------------------------- 工具 --------------------------------------

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func fail(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"code": status, "message": message, "data": nil})
}

func unauthorized(c *gin.Context, message string) {
	c.JSON(http.StatusUnauthorized, gin.H{"code": 20001, "message": message, "data": nil})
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
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// loadOrCreatePIN 读取本地平台登录口令；不存在时生成强密码并落盘。
//
// 口令规则见 ValidateStrongPassword：≥8 位且至少包含三类字符。
// 安装脚本可通过 --pin 指定初始口令（同样受强密码规则约束）。
func loadOrCreatePIN(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		pin := strings.TrimSpace(string(raw))
		if err := ValidateStrongPassword(pin); err != nil {
			return "", fmt.Errorf("口令文件 %s 不满足强密码策略（%v）；请用安装脚本或管理界面重新设置", path, err)
		}
		return pin, nil
	}
	if !os.IsNotExist(err) {
		return "", fmt.Errorf("读取口令失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	pin, err := GenerateStrongPassword(16)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(pin+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("写入口令失败: %w", err)
	}
	return pin, nil
}

// GenerateStrongPassword 生成满足强密码规则的口令（含大小写、数字、特殊字符）。
func GenerateStrongPassword(n int) (string, error) {
	if n < 8 {
		n = 8
	}
	const upper = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	const lower = "abcdefghijkmnopqrstuvwxyz"
	const digit = "23456789"
	const special = "@#$%&*+-=?"
	all := upper + lower + digit + special
	buf := make([]byte, n)
	// 先保证四类字符各至少一个
	picks := []string{upper, lower, digit, special}
	for i, set := range picks {
		buf[i] = set[randIndex(len(set))]
	}
	for i := len(picks); i < n; i++ {
		buf[i] = all[randIndex(len(all))]
	}
	// 打乱
	for i := len(buf) - 1; i > 0; i-- {
		j := randIndex(i + 1)
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf), nil
}

func randIndex(n int) int {
	if n <= 0 {
		return 0
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return int(time.Now().UnixNano()) % n
	}
	v := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if v < 0 {
		v = -v
	}
	return v % n
}

func writePINFile(file, pin string) error {
	if file == "" {
		return fmt.Errorf("未配置 PIN 文件路径")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(pin+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// loadOrCreateJWTSecret 持久化本地登录密钥，重启后已登录会话仍然有效。
func loadOrCreateJWTSecret(stateDir string) []byte {
	if stateDir == "" {
		stateDir = "."
	}
	path := filepath.Join(stateDir, "web-jwt.key")
	if raw, err := os.ReadFile(path); err == nil && len(raw) >= 32 {
		return raw
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return []byte(randomToken(32))
	}
	_ = os.MkdirAll(stateDir, 0o700)
	_ = os.WriteFile(path, buf, 0o600)
	return buf
}

// serveSPA 托管 Web Basic 构建产物，未命中的非 API 路径回退 index.html。
func (w *WebServer) serveSPA(c *gin.Context) {
	if strings.HasPrefix(c.Request.URL.Path, "/api/") {
		fail(c, http.StatusNotFound, "接口不存在")
		return
	}
	dist, err := fs.Sub(webDistFS, "webdist")
	if err != nil {
		c.String(http.StatusNotFound, "前端产物未就绪")
		return
	}
	p := strings.TrimPrefix(c.Request.URL.Path, "/")
	if p != "" {
		if st, err := fs.Stat(dist, p); err == nil && !st.IsDir() {
			if strings.HasPrefix(p, "assets/") {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServer(http.FS(dist)).ServeHTTP(c.Writer, c.Request)
			return
		}
	}
	index, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		c.String(http.StatusNotFound, "index.html 不存在")
		return
	}
	// index.html 不做缓存，设备升级后浏览器即可加载新的资源清单与页面。
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Data(http.StatusOK, "text/html; charset=utf-8", index)
}
