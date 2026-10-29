package authflow

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestContinueURLExtraction(t *testing.T) {
	raw := `{"page":{"type":"create_account_password","payload":{"email_verification_mode":"passwordless_signup"}},"continue_url":"/create-account/password"}`
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if pt := pageTypeOf(m); pt != "create_account_password" {
		t.Fatalf("page.type = %q", pt)
	}
	if cu := continueURLOf(m); cu != "/create-account/password" {
		t.Fatalf("continue_url = %q", cu)
	}
	if mode := str(pagePayloadOf(m), "email_verification_mode"); mode != "passwordless_signup" {
		t.Fatalf("mode = %q", mode)
	}
}

func TestQueryFirst(t *testing.T) {
	u := "https://auth.openai.com/authorize?client_id=abc&code=CODE123&state=st"
	if got := queryFirst(u, "code"); got != "CODE123" {
		t.Fatalf("code = %q", got)
	}
	if got := queryFirst(u, "missing", "code"); got != "CODE123" {
		t.Fatalf("fallback order = %q", got)
	}
}

func TestIsCallbackWithCode(t *testing.T) {
	if !isCallbackWithCode("https://chatgpt.com/api/auth/callback/openai?code=XYZ&state=1") {
		t.Fatal("应为 callback with code")
	}
	if isCallbackWithCode("https://auth.openai.com/authorize?client_id=1") {
		t.Fatal("不应判为 callback")
	}
}

func TestFlowErrorClassification(t *testing.T) {
	e := flowErrf(&Resp{StatusCode: 401, Body: []byte(`{"error":"wrong_email_otp_code"}`)}, KindOTP, "OTP 验证失败")
	if e.HTTP != 401 {
		t.Fatalf("HTTP = %d", e.HTTP)
	}
	if !strings.Contains(strings.ToLower(e.Error()), "otp") {
		t.Fatalf("分类丢失: %s", e.Error())
	}
}

// RFC 6238 附录 B 测试向量（SHA1/8位码），本项目取低 6 位。
func TestTOTPCode(t *testing.T) {
	// "12345678901234567890" 的 base32
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	cases := []struct {
		unix int64
		want string
	}{
		{59, "287082"},         // 94287082
		{1111111109, "081804"}, // 07081804
		{1111111111, "050471"}, // 14050471
		{1234567890, "005924"}, // 89005924
		{2000000000, "279037"}, // 69279037
	}
	for _, c := range cases {
		got, err := totpCode(secret, time.Unix(c.unix, 0))
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("T=%d: got %s want %s", c.unix, got, c.want)
		}
	}
}
