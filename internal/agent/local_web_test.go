package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func doJSON(t *testing.T, method, url, token string, body any, out any) int {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, url, reader)
	req.Header.Set("Content-Type", "application/json")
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

// TestHostOverviewAndHardware 主机概览与硬件历史接口。
func TestHostOverviewAndHardware(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, web.pin)

	var overview struct {
		Code int `json:"code"`
		Data struct {
			Info struct {
				Hostname string `json:"hostname"`
				CPUCores int    `json:"cpuCores"`
				MemTotal uint64 `json:"memTotal"`
			} `json:"info"`
			Current struct {
				CPUPercent float64 `json:"cpuPercent"`
			} `json:"current"`
			History []map[string]any `json:"history"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/agent/host/overview", token, &overview); code != http.StatusOK || overview.Code != 0 {
		t.Fatalf("主机概览应成功，实际 %d %+v", code, overview)
	}
	if overview.Data.Info.Hostname == "" || overview.Data.Info.CPUCores <= 0 || overview.Data.Info.MemTotal == 0 {
		t.Fatalf("主机概览信息不完整: %+v", overview.Data.Info)
	}
	if len(overview.Data.History) == 0 {
		t.Fatal("主机概览应包含实时历史点")
	}

	var hw struct {
		Data struct {
			History []map[string]any `json:"history"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/agent/host/hardware?minutes=5", token, &hw); code != http.StatusOK || len(hw.Data.History) == 0 {
		t.Fatalf("硬件历史接口异常: %d %+v", code, hw)
	}
	if code := getJSON(t, srv.URL+"/api/v1/agent/host/hardware", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("未登录访问应 401，实际 %d", code)
	}
}

// TestMonitorConfigAndAlerts 监控参数、告警配置与记录接口。
func TestMonitorConfigAndAlerts(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, web.pin)

	if code := doJSON(t, http.MethodPut, srv.URL+"/api/v1/agent/host/monitor/config", token,
		map[string]any{"enabled": true, "retentionDays": 3, "intervalMinutes": 1}, nil); code != http.StatusOK {
		t.Fatalf("保存监控参数失败: %d", code)
	}
	if code := doJSON(t, http.MethodPut, srv.URL+"/api/v1/agent/host/monitor/config", token,
		map[string]any{"enabled": true, "retentionDays": 3, "intervalMinutes": 0}, nil); code != http.StatusBadRequest {
		t.Fatalf("采集间隔 0 应 400，实际 %d", code)
	}
	var mon struct {
		Data struct {
			RetentionDays   int `json:"retentionDays"`
			IntervalMinutes int `json:"intervalMinutes"`
		} `json:"data"`
	}
	getJSON(t, srv.URL+"/api/v1/agent/host/monitor/config", token, &mon)
	if mon.Data.RetentionDays != 3 || mon.Data.IntervalMinutes != 1 {
		t.Fatalf("监控参数未持久化: %+v", mon.Data)
	}

	alertCfg := map[string]any{
		"cpu":     map[string]any{"enabled": true, "threshold": 1},
		"memory":  map[string]any{"enabled": true, "threshold": 1},
		"disk":    map[string]any{"enabled": true, "threshold": 1},
		"network": map[string]any{"enabled": false, "threshold": 1024},
	}
	if code := doJSON(t, http.MethodPut, srv.URL+"/api/v1/agent/host/alerts/config", token, alertCfg, nil); code != http.StatusOK {
		t.Fatalf("保存告警配置失败: %d", code)
	}
	// 阈值 1% 必然越限，触发一次采样后应产生告警记录。
	web.local.SampleNow()
	var records struct {
		Data struct {
			List []map[string]any `json:"list"`
		} `json:"data"`
	}
	getJSON(t, srv.URL+"/api/v1/agent/host/alerts/records?type=cpu", token, &records)
	if len(records.Data.List) == 0 {
		t.Fatal("超过阈值应产生 CPU 告警记录")
	}
}

// TestAuditLogs 访问/登录/操作日志采集。
func TestAuditLogs(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, web.pin)
	getJSON(t, srv.URL+"/api/v1/agent/host/settings", token, nil)
	doJSON(t, http.MethodPut, srv.URL+"/api/v1/agent/host/alerts/config", token,
		map[string]any{"cpu": map[string]any{"enabled": true, "threshold": 10}}, nil)

	var access struct {
		Data struct {
			List []struct {
				Path   string `json:"path"`
				Status int    `json:"status"`
			} `json:"list"`
			Total int `json:"total"`
		} `json:"data"`
	}
	getJSON(t, srv.URL+"/api/v1/agent/host/audit?type=access&page=1&pageSize=50", token, &access)
	if access.Data.Total == 0 {
		t.Fatal("访问日志应有记录")
	}
	var loginLogs struct {
		Data struct {
			List []struct {
				Result  string `json:"result"`
				Message string `json:"message"`
			} `json:"list"`
		} `json:"data"`
	}
	getJSON(t, srv.URL+"/api/v1/agent/host/audit?type=login", token, &loginLogs)
	if len(loginLogs.Data.List) == 0 || loginLogs.Data.List[0].Result != "success" {
		t.Fatalf("登录日志应包含成功记录: %+v", loginLogs.Data.List)
	}
	var opLogs struct {
		Data struct {
			List []struct {
				Action string `json:"action"`
			} `json:"list"`
		} `json:"data"`
	}
	getJSON(t, srv.URL+"/api/v1/agent/host/audit?type=operation", token, &opLogs)
	if len(opLogs.Data.List) == 0 || opLogs.Data.List[0].Action != "alert.config" {
		t.Fatalf("操作日志应记录告警配置变更: %+v", opLogs.Data.List)
	}
}

// TestNetworkStatusAndTools 网络状态与排查工具白名单。
func TestNetworkStatusAndTools(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, web.pin)

	var status struct {
		Data struct {
			Command string `json:"command"`
			Output  string `json:"output"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/agent/host/network-status", token, &status); code != http.StatusOK || status.Data.Output == "" {
		t.Fatalf("网络状态接口异常: %d %+v", code, status)
	}

	var bad struct {
		Code int `json:"code"`
		Data struct {
			Error string `json:"error"`
		} `json:"data"`
	}
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/agent/host/tools/run", token,
		map[string]any{"tool": "bash", "args": []string{"-c", "id"}}, &bad); code != http.StatusOK || bad.Data.Error == "" {
		t.Fatalf("非白名单工具应返回错误说明: %d %+v", code, bad)
	}
	var tcp struct {
		Data struct {
			Error string `json:"error"`
		} `json:"data"`
	}
	doJSON(t, http.MethodPost, srv.URL+"/api/v1/agent/host/tools/run", token,
		map[string]any{"tool": "tcpdump", "args": []string{"-w", "/tmp/x.pcap"}}, &tcp)
	if tcp.Data.Error == "" {
		t.Fatal("tcpdump 写文件应被拒绝")
	}
}

// TestSystemSettings 本机设置读取与参数校验。
func TestSystemSettings(t *testing.T) {
	web, _ := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, web.pin)

	var settings struct {
		Data struct {
			Hostname string   `json:"hostname"`
			DNS      []string `json:"dns"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/agent/host/settings", token, &settings); code != http.StatusOK || settings.Data.Hostname == "" {
		t.Fatalf("读取本机设置失败: %d %+v", code, settings)
	}
	if code := doJSON(t, http.MethodPut, srv.URL+"/api/v1/agent/host/settings/env-placeholder", token, nil, nil); code != http.StatusNotFound {
		t.Fatalf("未知接口应 404，实际 %d", code)
	}
}

// TestRegistrationGate 未注册时只开放注册页接口，其余接口 403。
func TestRegistrationGate(t *testing.T) {
	web, _ := newUnregisteredWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()

	var reg struct {
		Code int `json:"code"`
		Data struct {
			Registered bool   `json:"registered"`
			DeviceID   string `json:"deviceId"`
			Hostname   string `json:"hostname"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/public/registration", "", &reg); code != http.StatusOK {
		t.Fatalf("注册状态接口应 200，实际 %d", code)
	}
	if reg.Data.Registered || reg.Data.DeviceID == "" || reg.Data.Hostname == "" {
		t.Fatalf("未注册时应返回注册状态与 device-id: %+v", reg.Data)
	}
	// 未注册时登录、业务接口都应被拒绝
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/auth/login", "",
		map[string]any{"pin": testPIN}, nil); code != http.StatusForbidden {
		t.Fatalf("未注册登录应 403，实际 %d", code)
	}
	if code := getJSON(t, srv.URL+"/api/v1/public/site-config", "", nil); code != http.StatusOK {
		t.Fatalf("站点配置应始终可用，实际 %d", code)
	}
	if code := doJSON(t, http.MethodGet, srv.URL+"/api/v1/agent/status", "", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("未登录访问应 401，实际 %d", code)
	}

	// 注册参数校验
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/public/registration", "",
		map[string]any{"controllerUrl": "ftp://x", "enrollToken": "0123456789abcdef"}, nil); code != http.StatusBadRequest {
		t.Fatalf("非法控制器地址应 400，实际 %d", code)
	}
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/public/registration", "",
		map[string]any{"controllerUrl": "http://ctl:8090", "enrollToken": ""}, nil); code != http.StatusBadRequest {
		t.Fatalf("空令牌应 400，实际 %d", code)
	}

	// 正常注册
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/public/registration", "",
		map[string]any{"controllerUrl": "http://ctl:8090", "enrollToken": "0123456789abcdef0123456789abcdef"}, nil); code != http.StatusOK {
		t.Fatalf("注册应 200，实际 %d", code)
	}
	if !web.isRegistered() {
		t.Fatal("注册后状态应为已注册")
	}
	setup, err := LoadSetup(web.agent.cfg.SetupPath)
	if err != nil || setup == nil || setup.ControllerURL != "http://ctl:8090" {
		t.Fatalf("注册后应写入 setup.json: %+v %v", setup, err)
	}
	// 重复注册被拒绝
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/public/registration", "",
		map[string]any{"controllerUrl": "http://ctl:8090", "enrollToken": "0123456789abcdef0123456789abcdef"}, nil); code != http.StatusConflict {
		t.Fatalf("重复注册应 409，实际 %d", code)
	}
	// 注册后可正常登录
	if _, code := login(t, web, testPIN); code != http.StatusOK {
		t.Fatalf("注册后登录应 200，实际 %d", code)
	}
}

// TestPersistedEnrollmentUnlocksLocalUI verifies that YAML/bootstrap-enrolled
// agents can use the local UI without submitting the local registration form.
func TestPersistedEnrollmentUnlocksLocalUI(t *testing.T) {
	web, unregisteredAgent := newUnregisteredWeb(t)
	cfg := unregisteredAgent.cfg
	if err := SaveState(cfg.StateDir, &State{
		TenantID:        1,
		NodeID:          42,
		SN:              cfg.SN,
		AgentToken:      "persisted-agent-token",
		AppliedVersions: map[string]int64{},
	}); err != nil {
		t.Fatal(err)
	}

	agent, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	web, err = NewWebServer(agent, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("创建已入网设备的本地 Web 失败: %v", err)
	}
	web.restart = func() {}
	if !web.isRegistered() {
		t.Fatal("已有控制面节点身份的设备应可使用本地管理界面")
	}

	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	var reg struct {
		Data struct {
			Registered    bool   `json:"registered"`
			ControllerURL string `json:"controllerUrl"`
		} `json:"data"`
	}
	if code := getJSON(t, srv.URL+"/api/v1/public/registration", "", &reg); code != http.StatusOK {
		t.Fatalf("读取已入网状态应成功，实际 %d", code)
	}
	if !reg.Data.Registered || reg.Data.ControllerURL != cfg.ControllerURL {
		t.Fatalf("已入网设备应显示控制器状态: %+v", reg.Data)
	}
	if _, code := login(t, web, testPIN); code != http.StatusOK {
		t.Fatalf("已入网设备应允许管理员登录，实际 %d", code)
	}
}

// TestRollback 一键回滚：清除注册状态与凭据，回到未注册闸门。
func TestRollback(t *testing.T) {
	web, a := newTestWeb(t)
	srv := httptest.NewServer(web.engine)
	defer srv.Close()
	token, _ := login(t, web, testPIN)

	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/agent/rollback", token,
		map[string]any{"password": testPIN, "confirm": "NO"}, nil); code != http.StatusBadRequest {
		t.Fatalf("确认串错误应 400，实际 %d", code)
	}
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/agent/rollback", token,
		map[string]any{"password": "Wrong#Pass9X", "confirm": "ROLLBACK"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("口令错误应 401，实际 %d", code)
	}
	if code := doJSON(t, http.MethodPost, srv.URL+"/api/v1/agent/rollback", token,
		map[string]any{"password": testPIN, "confirm": "ROLLBACK"}, nil); code != http.StatusOK {
		t.Fatalf("回滚应 200，实际 %d", code)
	}
	if web.isRegistered() {
		t.Fatal("回滚后应为未注册")
	}
	if setup, _ := LoadSetup(a.cfg.SetupPath); setup != nil {
		t.Fatalf("回滚后应清除 setup.json: %+v", setup)
	}
	if a.State().AgentToken != "" || a.State().NodeID != 0 {
		t.Fatal("回滚后应清除入网凭据")
	}
	deviceID := a.deviceID
	if deviceID == "" {
		t.Fatal("回滚不应改变设备标识")
	}
	// 回滚后登录被拒绝
	if _, code := login(t, web, testPIN); code != http.StatusForbidden {
		t.Fatalf("回滚后登录应 403，实际 %d", code)
	}
}

// TestStrongPasswordPolicy 强密码规则与自动生成。
func TestStrongPasswordPolicy(t *testing.T) {
	// 6 位数字、纯小写、纯大写、两类字符、过短、含空格都应被拒绝
	bad := []string{"123456", "abcdefgh", "ABCDEFGH", "abcdefg1", "Ab1!", "Abcdefg1 "}
	for _, p := range bad {
		if err := ValidateStrongPassword(p); err == nil {
			t.Fatalf("弱口令应被拒绝: %q", p)
		}
	}
	for _, p := range []string{"Sdwan#2026Aa", "Abcdefg1", "P@ssw0rd123"} {
		if err := ValidateStrongPassword(p); err != nil {
			t.Fatalf("强口令应通过: %q (%v)", p, err)
		}
	}
	for i := 0; i < 20; i++ {
		p, err := GenerateStrongPassword(16)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateStrongPassword(p); err != nil {
			t.Fatalf("生成口令不满足策略: %q (%v)", p, err)
		}
	}
}

// TestPINFileRejectsWeakExisting 已存在的弱口令文件应报错提示重新设置。
func TestPINFileRejectsWeakExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "web-pin")
	if err := os.WriteFile(path, []byte("135791\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreatePIN(path); err == nil {
		t.Fatal("6 位数字旧口令应被拒绝")
	}
}
