package agent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// 控制器 API 路径。与 internal/router 中的注册保持一致。
const (
	pathEnrollSubmit = "/api/v1/public/sdwan/enroll"
	pathEnrollClaim  = "/api/v1/public/sdwan/enroll/claim"
	pathHeartbeat    = "/api/v1/agent/heartbeat"
	pathPullConfig   = "/api/v1/agent/config"
	pathAckConfig    = "/api/v1/agent/config/ack"
	pathRefreshCred  = "/api/v1/agent/credentials/refresh"
)

// 单次请求超时。心跳/配置请求体很小，15s 足够；避免网络半开时永久挂起。
const requestTimeout = 15 * time.Second

// maxResponseBytes 限制响应体大小，防止异常控制器拖垮节点内存。
const maxResponseBytes = 4 << 20

// APIError 表示控制器返回了业务错误。
type APIError struct {
	Code    int    // 业务错误码；0 表示非标准响应（如网关错误页）
	Message string // 控制器返回的提示，已截断
	Status  int    // HTTP 状态码
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("控制器返回错误 code=%d status=%d: %s", e.Code, e.Status, e.Message)
	}
	return fmt.Sprintf("控制器返回 HTTP %d: %s", e.Status, e.Message)
}

// IsCode 判断错误是否携带指定业务码。
func IsCode(err error, code int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

// IsTokenInvalid 判断错误是否表示 Agent 长期令牌无效（401 或 70110）。
func IsTokenInvalid(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	return ae.Status == http.StatusUnauthorized || ae.Code == 70110
}

// IsTransient 判断错误是否值得退避重试：网络错误、超时、5xx、429。
//
// 网络层错误（连接被拒绝、no route to host、DNS 失败、EOF 等）一律按可重试
// 处理：节点侧在引导中心不可达时必须进入安全等待而不是退出进程（指标 43）。
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status == http.StatusTooManyRequests || ae.Status >= 500
	}
	// APIError 之外的错误都按可重试处理：包括 net.Error（含 Timeout/Temporary
	// 都为 false 的 *net.OpError）以及底层的 syscall 类错误。
	return true
}

// Client 是控制器 Agent API 的轻量客户端。
type Client struct {
	base  string
	http  *http.Client
	token string
	// mgmtBase/mgmtHTTP 启用管理通道 mTLS 后使用：/api/v1/agent/* 走独立 HTTPS 客户端。
	mgmtBase string
	mgmtHTTP *http.Client
}

// NewClient 创建客户端。controllerURL 必须是 http/https 绝对地址。
func NewClient(controllerURL string, insecureSkipVerify bool) (*Client, error) {
	raw := strings.TrimSpace(controllerURL)
	if raw == "" {
		return nil, fmt.Errorf("控制器地址不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("控制器地址非法: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("控制器地址必须以 http:// 或 https:// 开头")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("控制器地址缺少主机名")
	}
	base := strings.TrimRight(raw, "/")
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: insecureSkipVerify}, //nolint:gosec // 仅测试环境显式开启
	}
	return &Client{
		base:  base,
		http:  &http.Client{Timeout: requestTimeout, Transport: transport},
		token: "",
	}, nil
}

// EnableMTLS 切换管理通道到 HTTPS + 客户端证书（指标 12）。
//
// caFile 用于校验控制器服务端证书；certFile/keyFile 为节点 mgmt 证书。
// 任一步失败都返回错误，调用方可回退到 HTTP（控制器同时保留 HTTP 入口）。
func (c *Client) EnableMTLS(baseURL, certFile, keyFile, caFile string) error {
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return fmt.Errorf("读取控制器 CA 失败: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("控制器 CA 不是合法 PEM")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("加载管理通道客户端证书失败: %w", err)
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
			RootCAs:      pool,
		},
	}
	c.mgmtBase = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.mgmtHTTP = &http.Client{Timeout: requestTimeout, Transport: transport}
	return nil
}

// SetToken 更新长期令牌（入网成功后调用）。
func (c *Client) SetToken(token string) { c.token = strings.TrimSpace(token) }

// Submit 提交入网申请（ZTP 上电注册）。
//
// 控制器对同一「令牌 + SN」是幂等的：重复提交只返回已有节点与申请记录，
// 不会重复消耗令牌次数，因此 Agent 可在网络抖动时安全重试。
func (c *Client) Submit(ctx context.Context, req *enrollSubmitReq) error {
	ts, nonce, sig, err := enrollSignature(pathEnrollSubmit, req.Token, req.SN)
	if err != nil {
		return err
	}
	req.Timestamp, req.Nonce, req.Signature = ts, nonce, sig
	return c.doJSON(ctx, http.MethodPost, pathEnrollSubmit, "", req, nil)
}

// Claim 一次性领取入网凭据。
//
// 若控制器开启 require_enroll_signature，则请求需带 timestamp/nonce/signature；
// Agent 一律携带签名，控制器未开启时会忽略这些字段，保证双向兼容。
func (c *Client) Claim(ctx context.Context, req *enrollClaimReq) (*enrollClaimResult, error) {
	ts, nonce, sig, err := enrollSignature(pathEnrollClaim, req.Token, req.SN)
	if err != nil {
		return nil, err
	}
	req.Timestamp, req.Nonce, req.Signature = ts, nonce, sig
	var out enrollClaimResult
	if err := c.doJSON(ctx, http.MethodPost, pathEnrollClaim, "", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// enrollSignature 为公开入网请求填充时间戳、随机 nonce 与 HMAC-SHA256 签名。
//
// canonical 与控制器 verifySDWANEnrollSignature 必须逐字节一致：
//
//	POST\n<path>\ntimestamp\nnonce\ntoken\nsn
//
// 提交、状态查询、领取三条公开路径共用同一规则，路径不同则签名不可跨接口复用。
func enrollSignature(path, token, sn string) (ts int64, nonce, signature string, err error) {
	token = strings.TrimSpace(token)
	sn = strings.TrimSpace(sn)
	if token == "" {
		// 缺少令牌时签名无意义，交由服务端返回令牌无效。
		return 0, "", "", nil
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return 0, "", "", fmt.Errorf("生成入网签名 nonce 失败: %w", err)
	}
	ts = time.Now().Unix()
	nonce = hex.EncodeToString(buf)
	canonical := strings.Join([]string{
		http.MethodPost,
		path,
		strconv.FormatInt(ts, 10),
		nonce,
		token,
		sn,
	}, "\n")
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(canonical))
	return ts, nonce, hex.EncodeToString(mac.Sum(nil)), nil
}

// Heartbeat 上报心跳。
func (c *Client) Heartbeat(ctx context.Context, token string, req *heartbeatReq) (*heartbeatResult, error) {
	var out heartbeatResult
	if err := c.doJSON(ctx, http.MethodPost, pathHeartbeat, token, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PullConfig 拉取指定网络的配置。
func (c *Client) PullConfig(ctx context.Context, token string, req *agentConfigReq) (*agentConfigResult, error) {
	var out agentConfigResult
	if err := c.doJSON(ctx, http.MethodPost, pathPullConfig, token, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AckConfig 回执配置应用结果。
func (c *Client) AckConfig(ctx context.Context, token string, req *configAckReq) error {
	return c.doJSON(ctx, http.MethodPost, pathAckConfig, token, req, nil)
}

// RefreshCredentials 刷新当前已签发的证书材料。
func (c *Client) RefreshCredentials(ctx context.Context, token string) (*credentialResult, error) {
	var out credentialResult
	if err := c.doJSON(ctx, http.MethodPost, pathRefreshCred, token, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// envelope 是控制器的统一响应体。
type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	TraceID string          `json:"traceId"`
}

// doJSON 发送 JSON 请求并解析统一响应体。
//
// 业务码非 0 一律转成 *APIError，保留 HTTP 状态码，便于上层区分
// “令牌失效（401/70110）”与“可重试的 5xx/网络错误”。
func (c *Client) doJSON(ctx context.Context, method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		buf, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("序列化请求失败: %w", err)
		}
		body = bytes.NewReader(buf)
	}

	base, hc := c.base, c.http
	if strings.HasPrefix(path, "/api/v1/agent/") && c.mgmtBase != "" && c.mgmtHTTP != nil {
		base, hc = c.mgmtBase, c.mgmtHTTP
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token = strings.TrimSpace(token); token != "" {
		// NodeAuth 同时支持 X-Agent-Token 与 Authorization: Bearer；
		// 这里用专用头，避免与用户态 Bearer 混淆。
		req.Header.Set("X-Agent-Token", token)
	}

	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("请求控制器失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("读取响应失败: %w", err)
	}
	if len(raw) > maxResponseBytes {
		return fmt.Errorf("控制器响应超过 %d 字节", maxResponseBytes)
	}

	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		msg := snippet(raw)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return &APIError{Code: 0, Message: msg, Status: resp.StatusCode}
	}
	if env.Code != 0 {
		return &APIError{Code: env.Code, Message: snippet([]byte(env.Message)), Status: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{Code: 0, Message: snippet([]byte(env.Message)), Status: resp.StatusCode}
	}
	if out == nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("解析响应数据失败: %w", err)
	}
	return nil
}

// snippet 把服务端消息截断为可安全写入日志的一行。
func snippet(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	const max = 256
	if len(s) > max {
		s = s[:max] + "..."
	}
	return s
}
