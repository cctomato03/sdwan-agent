package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testPIN 是测试使用的强密码（满足强密码策略）。
const testPIN = "Sdwan#2026Aa"

// newTestWeb 构造本地管理平台（不启动监听，直接打 httptest）。
//
// 默认已完成现场注册，便于验证注册后的功能；注册闸门用例使用 newUnregisteredWeb。
func newTestWeb(t *testing.T) (*WebServer, *Agent) {
	t.Helper()
	web, a := newUnregisteredWeb(t)
	now := time.Now()
	if err := SaveRegistration(a.cfg.StateDir, &Registration{
		Registered: true, ControllerURL: "http://127.0.0.1:1", RegisteredAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	web.reg = &Registration{Registered: true, ControllerURL: "http://127.0.0.1:1", RegisteredAt: &now}
	a.statusMu.Lock()
	a.status.Phase = "waiting"
	a.status.Message = "等待管理员审批入网"
	a.statusMu.Unlock()
	return web, a
}

// newUnregisteredWeb 构造未完成现场注册的本地管理平台。
func newUnregisteredWeb(t *testing.T) (*WebServer, *Agent) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "web-pin"), []byte(testPIN+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := (Config{
		ControllerURL: "http://127.0.0.1:1", DataDir: dir, SN: "SN-WEB",
		StateDir:     dir,
		DeviceIDFile: filepath.Join(dir, "device-id"), SetupPath: filepath.Join(dir, "setup.json"),
		WebPINFile: filepath.Join(dir, "web-pin"),
	}).normalized()
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	web, err := NewWebServer(a, "127.0.0.1:0")
	if err != nil || web == nil {
		t.Fatalf("创建本地 Web 失败: %v", err)
	}
	web.restart = func() {}
	return web, a
}

// login 走脚手架登录接口，返回 access token。
func login(t *testing.T, web *WebServer, pin string) (string, int) {
	t.Helper()
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	body := `{"username":"admin","password":"` + pin + `"}`
	resp, err := http.Post(srv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode
	}
	var out struct {
		Code int `json:"code"`
		Data struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Data.AccessToken == "" {
		t.Fatalf("登录响应缺少 accessToken: %v", err)
	}
	return out.Data.AccessToken, resp.StatusCode
}

func getJSON(t *testing.T, url, token string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

// TestWebServerLoginAndStatus 本地管理平台：PIN 登录、状态读取、未登录拒绝、错误 PIN。
func TestWebServerLoginAndStatus(t *testing.T) {
	web, a := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()

	if code := getJSON(t, srv.URL+"/api/v1/agent/status", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实际 %d", code)
	}
	if _, code := login(t, web, "Wrong#Pass9X"); code != http.StatusUnauthorized {
		t.Fatalf("错误 PIN 应 401，实际 %d", code)
	}
	token, _ := login(t, web, web.pin)

	var out struct {
		Code int `json:"code"`
		Data struct {
			DeviceID string `json:"deviceId"`
			Phase    string `json:"phase"`
			SN       string `json:"sn"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/agent/status", token, &out); code != http.StatusOK {
		t.Fatalf("登录后状态应 200，实际 %d", code)
	}
	if out.Data.DeviceID != a.deviceID || out.Data.Phase != "waiting" || out.Data.SN != "SN-WEB" {
		t.Fatalf("状态内容不正确: %+v", out.Data)
	}
}

// TestWebServerRoutesAndSiteConfig 脚手架约定的路由与站点配置。
func TestWebServerRoutesAndSiteConfig(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()

	var site struct {
		Data struct {
			SiteName string `json:"siteName"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/public/site-config", "", &site); code != http.StatusOK || site.Data.SiteName == "" {
		t.Fatalf("站点配置异常: code=%d %+v", code, site.Data)
	}

	token, _ := login(t, web, web.pin)
	type routeNode struct {
		Path      string      `json:"path"`
		Component string      `json:"component"`
		Children  []routeNode `json:"children"`
	}
	var routes struct {
		Data []routeNode `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/auth/routes", token, &routes); code != http.StatusOK {
		t.Fatalf("路由接口应 200，实际 %d", code)
	}
	seen := map[string]string{}
	var walk func([]routeNode)
	walk = func(nodes []routeNode) {
		for _, r := range nodes {
			if r.Component != "" {
				seen[r.Path] = r.Component
			}
			walk(r.Children)
		}
	}
	walk(routes.Data)
	for _, want := range []string{"/overview", "/connection", "/device", "/logs", "/about",
		"overview", "hardware", "monitor", "audit", "interfaces", "routes", "bridges", "system", "alerts", "tools", "status"} {
		if seen[want] == "" {
			t.Fatalf("缺少路由 %s，实际 %v", want, seen)
		}
	}
	for path, comp := range seen {
		if comp != "/index/index" && !strings.HasPrefix(comp, "/agent/") {
			t.Fatalf("路由 %s 组件路径应为 /agent/* 或 /index/index，实际 %s", path, comp)
		}
	}

	var user struct {
		Data struct {
			User struct {
				Roles []string `json:"roles"`
			} `json:"user"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/auth/userinfo", token, &user); code != http.StatusOK || len(user.Data.User.Roles) == 0 {
		t.Fatalf("用户信息异常: code=%d", code)
	}
}

// TestWebServerConfigSave 保存控制器地址与入网令牌。
func TestWebServerConfigSave(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, web.pin)

	post := func(body string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/agent/config", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(`{"controllerUrl":"ftp://x","enrollToken":"t"}`); code != http.StatusBadRequest {
		t.Fatalf("非法控制器地址应 400，实际 %d", code)
	}
	if code := post(`{"controllerUrl":"http://ctl:8080","enrollToken":"tok-1"}`); code != http.StatusOK {
		t.Fatalf("保存配置应成功，实际 %d", code)
	}
	s, _ := LoadSetup(web.agent.cfg.SetupPath)
	if s == nil || s.ControllerURL != "http://ctl:8080" || s.EnrollToken != "tok-1" {
		t.Fatalf("setup 未写入: %+v", s)
	}
}

// TestWebServerRefreshAndPin 刷新令牌与修改 PIN。
func TestWebServerRefreshAndPin(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/api/v1/auth/login", "application/json",
		strings.NewReader(`{"username":"admin","password":"`+web.pin+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	var loginOut struct {
		Data struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginOut)
	resp.Body.Close()

	resp, err = http.Post(srv.URL+"/api/v1/auth/refresh", "application/json",
		strings.NewReader(`{"refreshToken":"`+loginOut.Data.RefreshToken+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("刷新令牌应 200，实际 %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 强密码策略：≥8 位且至少三类字符
	newPIN := "NewPass#2026"
	if newPIN == web.pin {
		newPIN = "OtherPass#77"
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/agent/pin",
		strings.NewReader(`{"oldPin":"`+web.pin+`","newPin":"`+newPIN+`"}`))
	req.Header.Set("Authorization", "Bearer "+loginOut.Data.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("修改 PIN 应成功，实际 %d", resp.StatusCode)
	}
	resp.Body.Close()
	raw, _ := readPIN(web.agent.cfg.WebPINFile)
	if raw != newPIN {
		t.Fatalf("PIN 文件未更新: %q", raw)
	}
}

func readPIN(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}
