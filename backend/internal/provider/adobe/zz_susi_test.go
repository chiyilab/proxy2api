package adobe

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveSusiSignin 真实邮箱密码 + Outlook MFA 登录 → 出 cookie。
func TestLiveSusiSignin(t *testing.T) {
	if os.Getenv("ADOBE_TEST_LIVE") == "" {
		t.Skip("live")
	}
	email := os.Getenv("ADOBE_SUSI_EMAIL")
	pw := os.Getenv("ADOBE_SUSI_PW")
	msc := os.Getenv("ADOBE_SUSI_MSCLIENT")
	msr := os.Getenv("ADOBE_SUSI_MSREFRESH")
	if email == "" || pw == "" {
		t.Skip("no creds")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	opts := SusiOptions{Email: email, Password: pw, Proxy: os.Getenv("ADOBE_TEST_PROXY"),
		Log: func(m string) { t.Logf("[susi] %s", m) }}
	if msc != "" && msr != "" {
		mail := &OutlookMail{Email: email, ClientID: msc, RefreshToken: msr, Proxy: opts.Proxy}
		opts.MailCode = func(cctx context.Context, sentAt time.Time) (string, error) {
			return mail.PollAdobeCode(cctx, sentAt, 90*time.Second, func(m string) { t.Logf("[mail] %s", m) })
		}
	}
	cookie, err := SusiSignin(ctx, opts)
	if err != nil {
		t.Fatalf("signin: %v", err)
	}
	t.Logf("cookie len=%d hasImsSid=%v", len(cookie), contains(cookie, "ims_sid="))
	// 再探一把:cookie → token 是否合法
	p := NewPool("")
	res, perr := p.Probe(ctx, cookie, opts.Proxy)
	if perr != nil {
		t.Fatalf("probe: %v", perr)
	}
	t.Logf("probe: email=%s name=%s remaining=%d(%v) plan=%s", res.Email, res.DisplayName, res.Remaining, res.RemainingKnown, res.Plan)
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
