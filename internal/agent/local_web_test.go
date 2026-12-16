package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
