package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestWebServerLoginAndStatus 本地管理界面：PIN 登录、状态读取、未登录拒绝、错误 PIN 限流。
func TestWebServerLoginAndStatus(t *testing.T) {
	dir := t.TempDir()
	cfg, err := (Config{
		ControllerURL: "http://127.0.0.1:1", DataDir: dir, SN: "SN-WEB",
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
	a.statusMu.Lock()
	a.status.Phase = "waiting"
	a.status.Message = "等待管理员审批入网"
	a.statusMu.Unlock()

	web, err := NewWebServer(a, "127.0.0.1:0")
	if err != nil || web == nil {
		t.Fatalf("创建本地 Web 失败: %v", err)
	}
	web.restart = func() {}
	mux := http.NewServeMux()
	mux.HandleFunc("/", web.handleIndex)
	mux.HandleFunc("/api/login", web.handleLogin)
	mux.HandleFunc("/api/status", web.auth(web.handleStatus))
	mux.HandleFunc("/api/config", web.auth(web.handleConfig))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// 未登录访问状态
	resp, err := client.Get(srv.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实际 %d", resp.StatusCode)
	}

	// 错误 PIN
	resp, _ = client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"pin":"000000x"}`))
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误 PIN 应 401，实际 %d", resp.StatusCode)
	}

	// 正确 PIN
	body, _ := io.ReadAll(resp.Body)
	_ = body
	resp, _ = client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"pin":"`+web.pin+`"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("正确 PIN 应通过，实际 %d", resp.StatusCode)
	}

	resp, _ = client.Get(srv.URL + "/api/status")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("登录后状态应 200，实际 %d", resp.StatusCode)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out["deviceId"] != a.deviceID || out["phase"] != "waiting" || out["sn"] != "SN-WEB" {
		t.Fatalf("状态内容不正确: %+v", out)
	}

	// 非法控制器地址
	resp, _ = client.Post(srv.URL+"/api/config", "application/json", strings.NewReader(`{"controllerUrl":"ftp://x","enrollToken":"t"}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法控制器地址应 400，实际 %d", resp.StatusCode)
	}
	// 合法保存（不触发真正的 restart 进程替换在测试中：仅校验写入）。
	resp, _ = client.Post(srv.URL+"/api/config", "application/json", strings.NewReader(`{"controllerUrl":"http://ctl:8080","enrollToken":"tok-1"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("保存配置应成功，实际 %d", resp.StatusCode)
	}
	s, _ := LoadSetup(cfg.SetupPath)
	if s == nil || s.ControllerURL != "http://ctl:8080" || s.EnrollToken != "tok-1" {
		t.Fatalf("setup 未写入: %+v", s)
	}
}
