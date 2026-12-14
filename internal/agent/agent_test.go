package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cctomato03/sdwan-agent/pkg/errs"
)

// isWindows 标记测试运行平台：Windows 无 POSIX 文件权限语义。
var isWindows = os.PathSeparator == '\\'

// testPayload 是一份能通过 nebula.ConfigSpec 校验的最小配置。
const testPayload = `lighthouse:
  hosts:
    - 10.0.0.1
logging:
  level: info
listen:
  host: 0.0.0.0
  port: 4242
tun:
  disabled: false
`

const (
	testAgentToken = "agent-token-abcdef0123456789"
	testSN         = "SN-AGENT-TEST"
	// testPublicIP 是显式配置的节点可达地址，验证提交与心跳都会上报。
	testPublicIP = "192.0.2.10"
)

// writeEnvelope 写出控制器统一响应体。
func writeEnvelope(t *testing.T, w http.ResponseWriter, status, code int, data any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	env := map[string]any{"code": code, "message": "test", "data": data}
	if data == nil {
		env["data"] = nil
	}
	if err := json.NewEncoder(w).Encode(env); err != nil {
		t.Errorf("写响应失败: %v", err)
	}
}

// requireToken 校验 Agent 令牌头。
func requireToken(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Get("X-Agent-Token"); got != testAgentToken {
		t.Errorf("X-Agent-Token 异常: %q", got)
	}
}

// TestAgentEnrollAndConfigSync 覆盖完整主流程：
// 一次性入网 → 落盘 0600 → 心跳 → 版本变化 → 拉取 → 证书刷新 →
// 配置落盘 → 回执正确版本。
func TestAgentEnrollAndConfigSync(t *testing.T) {
	dataDir := t.TempDir()
	stateDir := filepath.Join(dataDir, "state")

	var (
		submitCalls  atomic.Int32
		enrollCalls  atomic.Int32
		heartbeats   atomic.Int32
		configCalls  atomic.Int32
		refreshCalls atomic.Int32
		ackMu        sync.Mutex
		ackReqs      []configAckReq
		cancelOnce   sync.Once
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mux := http.NewServeMux()
	// ZTP 提交必须发生在领取之前，且携带足够的设备画像。
	mux.HandleFunc(pathEnrollSubmit, func(w http.ResponseWriter, r *http.Request) {
		submitCalls.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("入网提交方法异常: %s", r.Method)
		}
		var req enrollSubmitReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析入网提交失败: %v", err)
		}
		if req.Token != "enroll-secret" || req.SN != testSN {
			t.Errorf("入网提交参数异常: %+v", req)
		}
		if req.DeviceType != "sdwan-node" || req.Arch == "" || req.OS == "" {
			t.Errorf("入网提交设备画像不完整: %+v", req)
		}
		if req.PublicIP != testPublicIP {
			t.Errorf("入网提交 PublicIP 异常: %q", req.PublicIP)
		}
		// 提交必须自带防重放字段，签名由控制器按 canonical 独立校验。
		if req.Nonce == "" || req.Signature == "" || req.Timestamp <= 0 {
			t.Errorf("入网提交缺少防重放字段: %+v", req)
		}
		writeEnvelope(t, w, http.StatusOK, 0, nil)
	})
	mux.HandleFunc(pathEnrollClaim, func(w http.ResponseWriter, r *http.Request) {
		enrollCalls.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("入网方法异常: %s", r.Method)
		}
		var req enrollClaimReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析入网请求失败: %v", err)
		}
		if req.Token != "enroll-secret" || req.SN != testSN {
			t.Errorf("入网参数异常: %+v", req)
		}
		writeEnvelope(t, w, http.StatusOK, 0, enrollClaimResult{
			TenantID:     1,
			NodeID:       11,
			SN:           testSN,
			Stage:        "ready",
			AgentToken:   testAgentToken,
			TokenExpires: ptrTime(time.Now().Add(24 * time.Hour)),
			Mgmt: &nodeCredential{
				Kind: "mgmt", CertPEM: "MGMT-CERT", KeyPEM: "MGMT-KEY", CAPEM: "MGMT-CA",
			},
		})
	})
	mux.HandleFunc(pathHeartbeat, func(w http.ResponseWriter, r *http.Request) {
		heartbeats.Add(1)
		requireToken(t, r)
		var req heartbeatReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析心跳失败: %v", err)
		}
		if req.AgentVersion != "test" {
			t.Errorf("AgentVersion 异常: %q", req.AgentVersion)
		}
		if req.PublicIP != testPublicIP {
			t.Errorf("心跳 PublicIP 异常: %q", req.PublicIP)
		}
		writeEnvelope(t, w, http.StatusOK, 0, heartbeatResult{
			NodeID:     11,
			NodeStatus: "online",
			Networks:   []heartbeatNetwork{{NetworkID: 5, ConfigVersion: 3, VirtualIP: "10.0.0.2", Role: "member"}},
		})
	})
	mux.HandleFunc(pathPullConfig, func(w http.ResponseWriter, r *http.Request) {
		configCalls.Add(1)
		requireToken(t, r)
		var req agentConfigReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析配置请求失败: %v", err)
		}
		if req.NetworkID != 5 || req.RootDir != dataDir {
			t.Errorf("配置请求参数异常: %+v", req)
		}
		writeEnvelope(t, w, http.StatusOK, 0, agentConfigResult{
			NodeID:     11,
			NetworkID:  5,
			DeliveryID: 7,
			Version:    3,
			Payload:    testPayload,
			Unchanged:  false,
			Status:     "pending",
		})
	})
	mux.HandleFunc(pathRefreshCred, func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		t.Logf("refresh #%d", refreshCalls.Load())
		requireToken(t, r)
		writeEnvelope(t, w, http.StatusOK, 0, credentialResult{
			TenantID: 1,
			NodeID:   11,
			SN:       testSN,
			Credentials: []nodeCredential{{
				NetworkID: 5, NodeID: 11, Kind: "nebula",
				CAPEM: "CA-PEM", CertPEM: "CERT-PEM", KeyPEM: "KEY-PEM",
			}},
		})
	})
	mux.HandleFunc(pathAckConfig, func(w http.ResponseWriter, r *http.Request) {
		var req configAckReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析回执失败: %v", err)
		}
		ackMu.Lock()
		ackReqs = append(ackReqs, req)
		ackMu.Unlock()
		writeEnvelope(t, w, http.StatusOK, 0, nil)
		// 回执完成后结束主循环，避免测试等待真实心跳间隔。
		cancelOnce.Do(cancel)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	a, err := New(Config{
		ControllerURL:     srv.URL,
		EnrollToken:       "enroll-secret",
		SN:                testSN,
		DataDir:           dataDir,
		PublicIP:          testPublicIP,
		ManageNebula:      false,
		HeartbeatInterval: time.Hour,
		AgentVersion:      "test",
		Logger:            logger,
	})
	if err != nil {
		t.Fatalf("创建 Agent 失败: %v", err)
	}
	if err := a.Run(ctx); err != nil {
		t.Fatalf("Agent 运行失败: %v", err)
	}

	if submitCalls.Load() != 1 {
		t.Fatalf("入网提交次数异常: %d", submitCalls.Load())
	}
	if enrollCalls.Load() != 1 || heartbeats.Load() != 1 || configCalls.Load() != 1 || refreshCalls.Load() != 1 {
		t.Fatalf("调用次数异常: enroll=%d heartbeat=%d config=%d refresh=%d",
			enrollCalls.Load(), heartbeats.Load(), configCalls.Load(), refreshCalls.Load())
	}
	ackMu.Lock()
	if len(ackReqs) != 1 {
		t.Fatalf("回执数量异常: %d", len(ackReqs))
	}
	ack := ackReqs[0]
	ackMu.Unlock()
	if ack.DeliveryID != 7 || ack.Version != 3 || !ack.Success || ack.Error != "" {
		t.Fatalf("回执内容异常: %+v", ack)
	}

	// 状态文件：租户/节点/令牌/已应用版本齐全，权限 0600。
	statePath := StatePath(stateDir)
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("状态文件不存在: %v", err)
	}
	if !isWindows {
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("状态文件权限应为 0600，实际 %o", info.Mode().Perm())
		}
	}
	state, err := LoadState(stateDir)
	if err != nil {
		t.Fatalf("读取状态失败: %v", err)
	}
	if state.TenantID != 1 || state.NodeID != 11 || state.AgentToken != testAgentToken {
		t.Fatalf("状态内容异常: tenant=%d node=%d token=%q", state.TenantID, state.NodeID, state.AgentToken)
	}
	if state.AppliedVersions["5"] != 3 {
		t.Fatalf("已应用版本异常: %+v", state.AppliedVersions)
	}

	// 实例文件：目录 0700、私钥 0600、证书/配置 0644。
	instDir := filepath.Join(dataDir, "1", "11", "5")
	dirInfo, err := os.Stat(instDir)
	if err != nil {
		t.Fatalf("实例目录不存在: %v", err)
	}
	if !isWindows {
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("实例目录权限应为 0700，实际 %o", dirInfo.Mode().Perm())
		}
	}
	for name, wantPerm := range map[string]os.FileMode{
		"ca.crt": 0o644, "host.crt": 0o644, "config.yaml": 0o644, "host.key": 0o600,
	} {
		fi, err := os.Stat(filepath.Join(instDir, name))
		if err != nil {
			t.Fatalf("实例文件 %s 不存在: %v", name, err)
		}
		if !isWindows && fi.Mode().Perm() != wantPerm {
			t.Fatalf("实例文件 %s 权限应为 %o，实际 %o", name, wantPerm, fi.Mode().Perm())
		}
	}
	if raw, err := os.ReadFile(filepath.Join(instDir, "host.key")); err != nil || string(raw) != "KEY-PEM" {
		t.Fatalf("私钥内容异常: %q err=%v", raw, err)
	}
	cfgRaw, err := os.ReadFile(filepath.Join(instDir, "config.yaml"))
	if err != nil {
		t.Fatalf("读取实例配置失败: %v", err)
	}
	if !strings.Contains(string(cfgRaw), "port: 4242") {
		t.Fatalf("实例配置未按控制器 payload 渲染: %s", cfgRaw)
	}

	// 管理通道证书落在 StateDir/mgmt。
	if raw, err := os.ReadFile(filepath.Join(stateDir, "mgmt", "host.key")); err != nil || string(raw) != "MGMT-KEY" {
		t.Fatalf("管理通道私钥异常: %q err=%v", raw, err)
	}

	// 安全：日志中绝不能出现完整令牌。
	logs := logBuf.String()
	if strings.Contains(logs, testAgentToken) {
		t.Fatalf("日志泄露了完整 Agent 令牌: %s", logs)
	}
	if !strings.Contains(logs, "agen...") {
		t.Fatalf("日志未输出脱敏令牌: %s", logs)
	}
}

// TestSubmitEnrollmentFallback 验证入网提交的两种失败语义：
// 旧版控制器（404/405）优雅降级，令牌不可用类错误则必须硬失败。
func TestSubmitEnrollmentFallback(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	newAgent := func(t *testing.T, status, code int) *Agent {
		t.Helper()
		mux := http.NewServeMux()
		mux.HandleFunc(pathEnrollSubmit, func(w http.ResponseWriter, r *http.Request) {
			writeEnvelope(t, w, status, code, nil)
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		a, err := New(Config{
			ControllerURL:     srv.URL,
			EnrollToken:       "enroll-secret",
			SN:                testSN,
			DataDir:           t.TempDir(),
			ManageNebula:      false,
			HeartbeatInterval: time.Hour,
			Logger:            logger,
		})
		if err != nil {
			t.Fatalf("创建 Agent 失败: %v", err)
		}
		return a
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 旧版控制器没有提交接口：降级为直接领取，不阻断上线。
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		a := newAgent(t, status, 0)
		if err := a.submitEnrollment(ctx); err != nil {
			t.Fatalf("HTTP %d 应优雅降级，实际报错: %v", status, err)
		}
	}

	// 令牌不可用必须硬失败，绝不降级认证。
	a := newAgent(t, http.StatusOK, errs.ErrEnrollTokenInvalid.Code)
	if err := a.submitEnrollment(ctx); err == nil {
		t.Fatal("令牌无效时提交应返回错误")
	}
}

// TestAgentTokenInvalid 验证 401/70110 被视为令牌失效，且不会重新入网。
func TestAgentTokenInvalid(t *testing.T) {
	dataDir := t.TempDir()
	stateDir := filepath.Join(dataDir, "state")
	if err := SaveState(stateDir, &State{TenantID: 1, NodeID: 11, SN: testSN, AgentToken: testAgentToken}); err != nil {
		t.Fatalf("预置状态失败: %v", err)
	}

	var (
		enrollCalls atomic.Int32
		heartbeats  atomic.Int32
		cancelOnce  sync.Once
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mux := http.NewServeMux()
	mux.HandleFunc(pathEnrollClaim, func(w http.ResponseWriter, r *http.Request) {
		enrollCalls.Add(1)
		writeEnvelope(t, w, http.StatusOK, 0, enrollClaimResult{TenantID: 1, NodeID: 11, AgentToken: "other"})
	})
	mux.HandleFunc(pathHeartbeat, func(w http.ResponseWriter, r *http.Request) {
		heartbeats.Add(1)
		writeEnvelope(t, w, http.StatusUnauthorized, 70110, nil)
		cancelOnce.Do(cancel)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a, err := New(Config{
		ControllerURL:     srv.URL,
		SN:                testSN,
		DataDir:           dataDir,
		HeartbeatInterval: time.Hour,
		Logger:            slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatalf("创建 Agent 失败: %v", err)
	}
	if err := a.Run(ctx); err != nil {
		t.Fatalf("Agent 应正常退出: %v", err)
	}
	if enrollCalls.Load() != 0 {
		t.Fatalf("令牌失效时不应重新入网，实际调用 %d 次", enrollCalls.Load())
	}
	if heartbeats.Load() != 1 {
		t.Fatalf("心跳次数异常: %d", heartbeats.Load())
	}
}

// TestAgentConfigNotFound 验证 70605 不是错误，也不会发送失败回执或热循环。
func TestAgentConfigNotFound(t *testing.T) {
	dataDir := t.TempDir()
	stateDir := filepath.Join(dataDir, "state")
	if err := SaveState(stateDir, &State{TenantID: 1, NodeID: 11, SN: testSN, AgentToken: testAgentToken}); err != nil {
		t.Fatalf("预置状态失败: %v", err)
	}

	var (
		configCalls atomic.Int32
		acks        atomic.Int32
		cancelOnce  sync.Once
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mux := http.NewServeMux()
	mux.HandleFunc(pathHeartbeat, func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, http.StatusOK, 0, heartbeatResult{
			NodeID:     11,
			NodeStatus: "online",
			Networks:   []heartbeatNetwork{{NetworkID: 6, ConfigVersion: 1}},
		})
	})
	mux.HandleFunc(pathPullConfig, func(w http.ResponseWriter, r *http.Request) {
		configCalls.Add(1)
		writeEnvelope(t, w, http.StatusInternalServerError, 70605, nil)
		cancelOnce.Do(cancel)
	})
	mux.HandleFunc(pathAckConfig, func(w http.ResponseWriter, r *http.Request) {
		acks.Add(1)
		writeEnvelope(t, w, http.StatusOK, 0, nil)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a, err := New(Config{
		ControllerURL:     srv.URL,
		SN:                testSN,
		DataDir:           dataDir,
		HeartbeatInterval: time.Hour,
		Logger:            slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatalf("创建 Agent 失败: %v", err)
	}
	if err := a.Run(ctx); err != nil {
		t.Fatalf("Agent 应正常退出: %v", err)
	}
	if configCalls.Load() != 1 {
		t.Fatalf("70605 后不应重复拉取，实际 %d 次", configCalls.Load())
	}
	if acks.Load() != 0 {
		t.Fatalf("70605 不应发送回执，实际 %d 次", acks.Load())
	}
}

// TestAgentNodeUnavailable 验证 70103（阻断）与 70106（吊销/软删除）都会让
// Agent 停止托管实例并退避，而不是当作普通错误热循环。
func TestAgentNodeUnavailable(t *testing.T) {
	cases := []struct {
		name       string
		httpStatus int
		code       int
	}{
		{name: "阻断节点", httpStatus: http.StatusBadRequest, code: int(errs.ErrNodeBlocked.Code)},
		{name: "吊销节点", httpStatus: http.StatusBadRequest, code: int(errs.ErrEnrollStageInvalid.Code)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			stateDir := filepath.Join(dataDir, "state")
			if err := SaveState(stateDir, &State{TenantID: 1, NodeID: 11, SN: testSN, AgentToken: testAgentToken}); err != nil {
				t.Fatalf("预置状态失败: %v", err)
			}

			var (
				heartbeats atomic.Int32
				cancelOnce sync.Once
			)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			mux := http.NewServeMux()
			mux.HandleFunc(pathHeartbeat, func(w http.ResponseWriter, r *http.Request) {
				heartbeats.Add(1)
				writeEnvelope(t, w, tc.httpStatus, tc.code, nil)
				cancelOnce.Do(cancel)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			a, err := New(Config{
				ControllerURL:     srv.URL,
				SN:                testSN,
				DataDir:           dataDir,
				HeartbeatInterval: time.Hour,
				Logger:            slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
			})
			if err != nil {
				t.Fatalf("创建 Agent 失败: %v", err)
			}
			if err := a.Run(ctx); err != nil {
				t.Fatalf("Agent 应正常退出: %v", err)
			}
			if heartbeats.Load() != 1 {
				t.Fatalf("节点不可用后应退避而不是热循环，心跳 %d 次", heartbeats.Load())
			}
		})
	}
}

func TestRedactToken(t *testing.T) {
	cases := map[string]string{
		"":                    "<empty>",
		"short":               "***",
		"123456789":           "1234...",
		"agent-token-abcdef0": "agen...",
	}
	for in, want := range cases {
		if got := RedactToken(in); got != want {
			t.Fatalf("RedactToken(%q)=%q，期望 %q", in, got, want)
		}
	}
}

func TestTruncateUTF8(t *testing.T) {
	if got := truncateUTF8("abcdef", 10); got != "abcdef" {
		t.Fatalf("未超长时不应截断: %q", got)
	}
	// "中" 占 3 字节；截到 4 字节时必须回退到完整字符边界。
	if got := truncateUTF8("中文字", 4); got != "中" {
		t.Fatalf("截断结果不是合法 UTF-8 边界: %q", got)
	}
	if got := truncateUTF8("abcdef", 3); got != "abc" {
		t.Fatalf("ASCII 截断异常: %q", got)
	}
}

func TestClientErrors(t *testing.T) {
	if _, err := NewClient("", false); err == nil {
		t.Fatal("空地址应报错")
	}
	if _, err := NewClient("ftp://example.com", false); err == nil {
		t.Fatal("非 http(s) 地址应报错")
	}

	// 5xx 视为可重试，401/70110 视为令牌失效，其余业务错误不是瞬时错误。
	if !IsTransient(&APIError{Status: http.StatusBadGateway}) {
		t.Fatal("5xx 应为可重试错误")
	}
	if IsTransient(&APIError{Status: http.StatusBadRequest}) {
		t.Fatal("4xx 不应为可重试错误")
	}
	if !IsTokenInvalid(&APIError{Status: http.StatusUnauthorized}) {
		t.Fatal("401 应识别为令牌失效")
	}
	if !IsTokenInvalid(&APIError{Status: http.StatusForbidden, Code: 70110}) {
		t.Fatal("70110 应识别为令牌失效")
	}
	if IsTokenInvalid(errors.New("boom")) {
		t.Fatal("普通错误不应识别为令牌失效")
	}
}

func TestNewValidatesConfig(t *testing.T) {
	if _, err := New(Config{DataDir: "/tmp/x"}); err == nil {
		t.Fatal("缺少控制器地址应报错")
	}
	if _, err := New(Config{ControllerURL: "http://127.0.0.1:1"}); err == nil {
		t.Fatal("缺少数据目录应报错")
	}
	if _, err := New(Config{ControllerURL: "http://127.0.0.1:1", DataDir: "relative/dir"}); err == nil {
		t.Fatal("相对数据目录应报错")
	}
}

// TestAgentManageNebulaDisabledDoesNotStartProcess 验证 manage_nebula=false 时
// 只把证书与配置落盘，绝不创建进程管理器、绝不执行 nebula 可执行文件。
//
// 假二进制一旦被启动就会 touch 标记文件；同时断言没有 .proc.json，
// 从“进程管理器”和“真实可执行文件”两个层面证明未启动进程。
func TestAgentManageNebulaDisabledDoesNotStartProcess(t *testing.T) {
	dataDir := t.TempDir()
	stateDir := filepath.Join(dataDir, "state")
	if err := SaveState(stateDir, &State{
		TenantID: 1, NodeID: 11, SN: testSN, AgentToken: testAgentToken,
	}); err != nil {
		t.Fatalf("预置状态失败: %v", err)
	}

	binDir := t.TempDir()
	marker := filepath.Join(binDir, "nebula-started")
	fakeBin := filepath.Join(binDir, "nebula")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\ntouch "+marker+"\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("写入假二进制失败: %v", err)
	}

	var cancelOnce sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mux := http.NewServeMux()
	mux.HandleFunc(pathHeartbeat, func(w http.ResponseWriter, r *http.Request) {
		requireToken(t, r)
		writeEnvelope(t, w, http.StatusOK, 0, heartbeatResult{
			NodeID:     11,
			NodeStatus: "online",
			Networks:   []heartbeatNetwork{{NetworkID: 5, ConfigVersion: 3}},
		})
	})
	mux.HandleFunc(pathPullConfig, func(w http.ResponseWriter, r *http.Request) {
		requireToken(t, r)
		writeEnvelope(t, w, http.StatusOK, 0, agentConfigResult{
			NodeID: 11, NetworkID: 5, DeliveryID: 7, Version: 3, Payload: testPayload,
		})
	})
	mux.HandleFunc(pathRefreshCred, func(w http.ResponseWriter, r *http.Request) {
		requireToken(t, r)
		writeEnvelope(t, w, http.StatusOK, 0, credentialResult{
			TenantID: 1,
			NodeID:   11,
			SN:       testSN,
			Credentials: []nodeCredential{{
				NetworkID: 5, NodeID: 11, Kind: "nebula",
				CAPEM: "CA-PEM", CertPEM: "CERT-PEM", KeyPEM: "KEY-PEM",
			}},
		})
	})
	mux.HandleFunc(pathAckConfig, func(w http.ResponseWriter, r *http.Request) {
		var req configAckReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析回执失败: %v", err)
			return
		}
		if !req.Success || req.DeliveryID != 7 || req.Version != 3 {
			t.Errorf("回执内容异常: %+v", req)
		}
		writeEnvelope(t, w, http.StatusOK, 0, nil)
		// 回执完成后结束主循环，避免测试等待真实心跳间隔。
		cancelOnce.Do(cancel)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a, err := New(Config{
		ControllerURL:     srv.URL,
		SN:                testSN,
		DataDir:           dataDir,
		NebulaBin:         fakeBin,
		ManageNebula:      false,
		HeartbeatInterval: time.Hour,
		Logger:            slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatalf("创建 Agent 失败: %v", err)
	}
	if a.mgr != nil {
		t.Fatal("manage_nebula=false 不应创建 Nebula 进程管理器")
	}

	if err := a.Run(ctx); err != nil {
		t.Fatalf("Agent 运行失败: %v", err)
	}
	if a.mgr != nil {
		t.Fatal("manage_nebula=false 运行后不应出现进程管理器")
	}

	// 假二进制没有被执行：标记文件不存在。
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("manage_nebula=false 不应执行 nebula 二进制（标记文件 err=%v）", err)
	}

	// 配置仍应正常落盘，且不带进程状态文件。
	instDir := filepath.Join(dataDir, "1", "11", "5")
	if _, err := os.Stat(filepath.Join(instDir, "config.yaml")); err != nil {
		t.Fatalf("配置应落盘: %v", err)
	}
	if _, err := os.Stat(filepath.Join(instDir, ".proc.json")); !os.IsNotExist(err) {
		t.Fatalf("manage_nebula=false 不应写进程状态文件: %v", err)
	}
	state, err := LoadState(stateDir)
	if err != nil {
		t.Fatalf("读取状态失败: %v", err)
	}
	if state.AppliedVersions["5"] != 3 {
		t.Fatalf("已应用版本异常: %+v", state.AppliedVersions)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// TestAgentCredentialSelfHealOnPullFailure 覆盖数据面证书过期（code=70208）场景：
// 配置拉取失败时 Agent 主动刷新一次凭据（触发控制面重签并推进配置版本），
// 下一轮心跳拿到新版本后配置成功下发；凭据刷新在成功前只触发一次。
func TestAgentCredentialSelfHealOnPullFailure(t *testing.T) {
	dataDir := t.TempDir()
	stateDir := filepath.Join(dataDir, "state")
	if err := SaveState(stateDir, &State{
		TenantID: 1, NodeID: 11, SN: testSN, AgentToken: testAgentToken,
	}); err != nil {
		t.Fatalf("预置状态失败: %v", err)
	}

	var (
		round        atomic.Int32
		refreshCalls atomic.Int32
		cancelOnce   sync.Once
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mux := http.NewServeMux()
	mux.HandleFunc(pathHeartbeat, func(w http.ResponseWriter, r *http.Request) {
		requireToken(t, r)
		// 第一轮下发版本 3；凭据刷新后控制面因重签把版本推进到 4。
		version := int64(3)
		if round.Load() > 0 {
			version = 4
		}
		writeEnvelope(t, w, http.StatusOK, 0, heartbeatResult{
			NodeID:     11,
			NodeStatus: "online",
			Networks:   []heartbeatNetwork{{NetworkID: 5, ConfigVersion: version}},
		})
	})
	mux.HandleFunc(pathPullConfig, func(w http.ResponseWriter, r *http.Request) {
		requireToken(t, r)
		if round.Load() == 0 {
			writeEnvelope(t, w, http.StatusBadRequest, errs.ErrCertNetworksOutdated.Code, nil)
			return
		}
		writeEnvelope(t, w, http.StatusOK, 0, agentConfigResult{
			NodeID: 11, NetworkID: 5, DeliveryID: 8, Version: 4, Payload: testPayload,
		})
	})
	mux.HandleFunc(pathRefreshCred, func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		requireToken(t, r)
		// 重签后控制面推进配置版本，下一轮心跳可见。
		round.Add(1)
		writeEnvelope(t, w, http.StatusOK, 0, credentialResult{
			TenantID: 1,
			NodeID:   11,
			SN:       testSN,
			Credentials: []nodeCredential{{
				NetworkID: 5, NodeID: 11, Kind: "nebula",
				CAPEM: "CA-PEM", CertPEM: "CERT-PEM", KeyPEM: "KEY-PEM",
			}},
		})
	})
	mux.HandleFunc(pathAckConfig, func(w http.ResponseWriter, r *http.Request) {
		var req configAckReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析回执失败: %v", err)
			return
		}
		if !req.Success || req.Version != 4 {
			t.Errorf("回执内容异常: %+v", req)
		}
		writeEnvelope(t, w, http.StatusOK, 0, nil)
		cancelOnce.Do(cancel)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a, err := New(Config{
		ControllerURL:     srv.URL,
		SN:                testSN,
		DataDir:           dataDir,
		ManageNebula:      false,
		HeartbeatInterval: time.Millisecond,
		Logger:            slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatalf("创建 Agent 失败: %v", err)
	}
	a.sleep = fakeSleep
	if err := a.Run(ctx); err != nil {
		t.Fatalf("Agent 运行失败: %v", err)
	}
	if got := refreshCalls.Load(); got != 2 {
		t.Fatalf("应恰好刷新两次凭据（失败自愈一次 + 成功同步一次），实际 %d 次", got)
	}
	state, err := LoadState(stateDir)
	if err != nil {
		t.Fatalf("读取状态失败: %v", err)
	}
	if state.AppliedVersions["5"] != 4 {
		t.Fatalf("自愈后应应用新版本，实际 %+v", state.AppliedVersions)
	}
}

// fakeSleep 跳过真实等待，用于缩短短周期多轮同步的测试耗时。
func fakeSleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }
