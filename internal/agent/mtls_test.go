package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type mtlsFixture struct {
	caPEM, serverCert, serverKey, clientCert, clientKey string
}

func writePEM(t *testing.T, dir, name string, blockType string, der []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func buildMTLSFixture(t *testing.T) mtlsFixture {
	t.Helper()
	dir := t.TempDir()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caCert, _ := x509.ParseCertificate(caDER)

	issue := func(cn string, ips []net.IP, dns []string, usage x509.ExtKeyUsage) (string, string) {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage: []x509.ExtKeyUsage{usage},
			IPAddresses: ips, DNSNames: dns,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		keyDER, _ := x509.MarshalECPrivateKey(key)
		certPath := writePEM(t, dir, cn+".crt", "CERTIFICATE", der)
		keyPath := writePEM(t, dir, cn+".key", "EC PRIVATE KEY", keyDER)
		return certPath, keyPath
	}
	caPath := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	srvCert, srvKey := issue("server", []net.IP{net.ParseIP("127.0.0.1")}, []string{"localhost"}, x509.ExtKeyUsageServerAuth)
	cliCert, cliKey := issue("client", nil, nil, x509.ExtKeyUsageClientAuth)
	return mtlsFixture{caPEM: caPath, serverCert: srvCert, serverKey: srvKey, clientCert: cliCert, clientKey: cliKey}
}

// TestClientMTLS 验证 Agent 使用 mgmt 客户端证书访问管理接口，且未带证书会被拒绝。
func TestClientMTLS(t *testing.T) {
	fx := buildMTLSFixture(t)
	caRaw, _ := os.ReadFile(fx.caPEM)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caRaw)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/heartbeat" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"success","data":{"nodeId":"1","nodeStatus":"online","networks":[]}}`))
	}))
	srvCert, err := tls.LoadX509KeyPair(fx.serverCert, fx.serverKey)
	if err != nil {
		t.Fatal(err)
	}
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{srvCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS12,
	}
	srv.StartTLS()
	defer srv.Close()

	c, err := NewClient(srv.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	c.SetToken("token")
	if err := c.EnableMTLS(srv.URL, fx.clientCert, fx.clientKey, fx.caPEM); err != nil {
		t.Fatalf("启用 mTLS 失败: %v", err)
	}
	hb, err := c.Heartbeat(context.Background(), "token", &heartbeatReq{AgentVersion: "test"})
	if err != nil {
		t.Fatalf("mTLS 心跳失败: %v", err)
	}
	if hb.NodeStatus != "online" {
		t.Fatalf("响应解析异常: %+v", hb)
	}

	// 未配置客户端证书的普通客户端应被 TLS 层拒绝。
	plain, _ := NewClient(srv.URL, true)
	plain.SetToken("token")
	if _, err := plain.Heartbeat(context.Background(), "token", &heartbeatReq{}); err == nil {
		t.Fatal("未携带客户端证书应握手失败")
	}
}
