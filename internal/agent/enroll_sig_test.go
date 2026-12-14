package agent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// verifySignature 按控制器的 canonical 规则独立重算签名。
func verifySignature(path, token, sn string, ts int64, nonce string) string {
	canonical := strings.Join([]string{
		http.MethodPost,
		path,
		strconv.FormatInt(ts, 10),
		nonce,
		strings.TrimSpace(token),
		strings.TrimSpace(sn),
	}, "\n")
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(token)))
	mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

// TestEnrollSignatureClaim 验证领取路径的签名与控制器 canonical 逐字节一致，
// 并确认每次签名使用独立 nonce。
func TestEnrollSignatureClaim(t *testing.T) {
	token, sn := " enroll-secret ", "SN-CLAIM-1"
	ts, nonce, sig, err := enrollSignature(pathEnrollClaim, token, sn)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	if ts <= 0 || nonce == "" || sig == "" {
		t.Fatalf("签名字段未填充: ts=%d nonce=%q sig=%q", ts, nonce, sig)
	}
	if delta := time.Since(time.Unix(ts, 0)); delta < -time.Minute || delta > time.Minute {
		t.Fatalf("时间戳偏离过大: %v", delta)
	}
	if want := verifySignature(pathEnrollClaim, token, sn, ts, nonce); sig != want {
		t.Fatalf("签名与控制器 canonical 不一致:\n got=%s\nwant=%s", sig, want)
	}

	// 再次签名必须换用新 nonce，否则同一请求可被重放。
	if _, nonce2, _, err := enrollSignature(pathEnrollClaim, token, sn); err != nil {
		t.Fatalf("二次签名失败: %v", err)
	} else if nonce2 == nonce {
		t.Fatalf("nonce 不应重复: %s", nonce)
	}
}

// TestEnrollSignatureSubmit 验证提交路径使用独立的 canonical：同一令牌/SN
// 在 submit 与 claim 上的签名必须不同，签名不能跨接口复用。
func TestEnrollSignatureSubmit(t *testing.T) {
	token, sn := "enroll-secret", "SN-SUBMIT-1"
	ts, nonce, sig, err := enrollSignature(pathEnrollSubmit, token, sn)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	if sig == "" {
		t.Fatal("提交路径签名不应为空")
	}
	if want := verifySignature(pathEnrollSubmit, token, sn, ts, nonce); sig != want {
		t.Fatalf("提交路径签名不一致:\n got=%s\nwant=%s", sig, want)
	}
	claimSig := verifySignature(pathEnrollClaim, token, sn, ts, nonce)
	if sig == claimSig {
		t.Fatal("submit 与 claim 的签名不应相同")
	}
}

// TestEnrollSignatureEmptyToken 缺少令牌时不生成签名，交由服务端返回令牌无效。
func TestEnrollSignatureEmptyToken(t *testing.T) {
	for _, path := range []string{pathEnrollSubmit, pathEnrollClaim} {
		ts, nonce, sig, err := enrollSignature(path, "   ", "SN-EMPTY")
		if err != nil {
			t.Fatalf("%s: 空令牌不应报错: %v", path, err)
		}
		if sig != "" || nonce != "" || ts != 0 {
			t.Fatalf("%s: 空令牌不应填充签名: ts=%d nonce=%q sig=%q", path, ts, nonce, sig)
		}
	}
}
