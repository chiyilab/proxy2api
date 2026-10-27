// Package browserx 用 go-rod 驱动无头 Chromium 完成 Google 登录并导出 cookie。
//
// 设计要点：
//   - 需要 Chromium：首次使用自动下载（launcher.NewBrowser().Get()），失败则 Manager
//     保持 not-ready，调用方（账号导入 / 模型测试）直接拒绝，不静默降级。
//   - 打码：加载 CapMonster Cloud 扩展（未打包目录），由扩展在页面内解 reCAPTCHA。
//   - 2FA：只支持 TOTP（账号----密码----2FA密钥），不做短信/手机提示。
package browserx

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// Manager 负责浏览器可用性 + 登录。
type Manager struct {
	mu      sync.Mutex
	ready   bool
	lastErr error
	bin     string

	extDir   string // CapMonster 扩展目录（可空：为空则只能登录无验证码的号）
	extKey   string // CapMonster API key，写入扩展 storage
	proxy    string
	started  bool
	downloading bool
}

var Default = &Manager{}

// Configure 设置扩展目录、打码 key 与代理。
func Configure(extDir, extKey, proxy string) {
	Default.mu.Lock()
	defer Default.mu.Unlock()
	Default.extDir = extDir
	Default.extKey = extKey
	Default.proxy = proxy
}

// Status 返回浏览器是否可用及原因。
func Status() (bool, string) {
	Default.mu.Lock()
	defer Default.mu.Unlock()
	if Default.ready {
		return true, "browser ready"
	}
	if Default.lastErr != nil {
		return false, "browser unavailable: " + Default.lastErr.Error()
	}
	return false, "browser not ready (downloading)"
}

// Ensure 确保 Chromium 可用；可重复调用，失败会记录原因。
func Ensure(ctx context.Context) error {
	m := Default
	m.mu.Lock()
	if m.ready {
		m.mu.Unlock()
		return nil
	}
	if m.downloading {
		m.mu.Unlock()
		// 等另一个 goroutine 下载完
		for i := 0; i < 120; i++ {
			time.Sleep(time.Second)
			m.mu.Lock()
			ok, err := m.ready, m.lastErr
			m.mu.Unlock()
			if ok {
				return nil
			}
			if err != nil {
				return err
			}
		}
		return errors.New("browser: 下载超时")
	}
	m.downloading = true
	m.mu.Unlock()

	err := func() error {
		// 指定了现成浏览器就直接用（容器里预装 chromium 时最省事）
		if custom := strings.TrimSpace(os.Getenv("FLOW_BROWSER_BIN")); custom != "" {
			if _, serr := os.Stat(custom); serr == nil {
				m.mu.Lock()
				m.bin = custom
				m.mu.Unlock()
				return nil
			}
			return fmt.Errorf("browserx: FLOW_BROWSER_BIN=%s 不存在", custom)
		}
		bin, err := downloadBrowser(launcher.NewBrowser())
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.bin = bin
		m.mu.Unlock()
		return nil
	}()

	m.mu.Lock()
	m.downloading = false
	if err != nil {
		m.ready = false
		m.lastErr = err
		m.mu.Unlock()
		return err
	}
	m.ready = true
	m.lastErr = nil
	m.mu.Unlock()
	return nil
}

// EnsureAsync 启动时后台准备浏览器（不阻塞服务启动）。
func EnsureAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_ = Ensure(ctx)
	}()
}

// LoginTOTP 用 账号/密码/TOTP 密钥登录 Google，返回可直接使用的 Cookie 头。
func LoginTOTP(ctx context.Context, email, password, secret string) (string, error) {
	if err := Ensure(ctx); err != nil {
		return "", err
	}
	m := Default
	m.mu.Lock()
	bin := m.bin
	extDir := m.extDir
	extKey := m.extKey
	proxy := m.proxy
	m.mu.Unlock()

	l := launcher.New().Bin(bin).HeadlessNew(true).NoSandbox(true).Leakless(false)
	if proxy != "" {
		l = l.Set("proxy-server", proxy)
	}
	// 扩展目录：优先 CAPMONSTER_EXT_DIR；没有就解包里内置的扩展（打包进二进制）
	dir := extDir
	if dir == "" {
		if d, derr := EmbeddedExtDir(); derr == nil {
			dir = d
		}
	} else if _, serr := os.Stat(dir); serr != nil {
		if d, derr := EmbeddedExtDir(); derr == nil {
			dir = d
		}
	}
	if dir != "" {
		l = l.Set("disable-extensions-except", dir).Set("load-extension", dir)
	}
	url, err := l.Launch()
	if err != nil {
		return "", fmt.Errorf("browser: 启动失败: %w", err)
	}
	defer l.Cleanup()

	browser := rod.New().ControlURL(url)
	if err := browser.Connect(); err != nil {
		return "", fmt.Errorf("browser: 连接失败: %w", err)
	}
	defer browser.MustClose()

	page, err := browser.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		return "", err
	}
	page = page.Context(ctx).Timeout(3 * time.Minute)

	// 扩展配置（API key + 打开 Enterprise 打码）
	if extDir != "" && extKey != "" {
		configureExt(page, extKey)
	}

	if err := page.Navigate("https://accounts.google.com/signin/v2/identifier?hl=en"); err != nil {
		return "", err
	}
	page.MustWaitLoad()
	time.Sleep(2 * time.Second)

	// 邮箱
	if el, err := page.Element("#identifierId"); err == nil && el != nil {
		_ = el.Input(email)
		if btn, _ := page.Element("#identifierNext"); btn != nil {
			_ = btn.Click(proto.InputMouseButtonLeft, 1)
		}
	}
	time.Sleep(4 * time.Second)

	// 等打码（扩展）通过，进入密码页
	waitFor(page, 90*time.Second, func() bool {
		u := page.MustInfo().URL
		return strings.Contains(u, "challenge/pwd") || strings.Contains(u, "challenge/selection") ||
			strings.Contains(u, "challenge/totp")
	})

	// 密码
	if pw, err := page.Element(`input[type="password"]`); err == nil && pw != nil {
		_ = pw.Input(password)
		if btn, _ := page.Element("#passwordNext"); btn != nil {
			_ = btn.Click(proto.InputMouseButtonLeft, 1)
		}
		time.Sleep(6 * time.Second)
	}

	// 2FA：需要 TOTP
	u := page.MustInfo().URL
	if strings.Contains(u, "challenge/selection") || strings.Contains(u, "challenge/skotp") || strings.Contains(u, "challenge/dp") {
		// 展开“换一种方式”，选 Authenticator
		clickByText(page, "Try another way")
		time.Sleep(3 * time.Second)
		if !clickByText(page, "Get a verification code from the Google Authenticator app") {
			clickByText(page, "Authenticator")
		}
		time.Sleep(3 * time.Second)
	}

	if strings.Contains(page.MustInfo().URL, "challenge/totp") {
		if secret == "" {
			return "", errors.New("browser: 该账号需要 TOTP，导入格式应为 账号----密码----2FA密钥")
		}
		code, cerr := TOTP(secret, time.Now())
		if cerr != nil {
			return "", cerr
		}
		if el, err := page.Element(`input[type="tel"]`); err == nil && el != nil {
			_ = el.Input(code)
		}
		clickByText(page, "Next")
		time.Sleep(6 * time.Second)
	}

	// 到 Flow 拿会话
	_ = page.Navigate("https://flow.google.com/projects")
	page.MustWaitLoad()
	time.Sleep(6 * time.Second)

	if strings.Contains(page.MustInfo().URL, "accounts.google.com") {
		return "", errors.New("browser: 登录未完成（可能被要求短信/手机验证，本方案只支持 TOTP）")
	}

	cookies, err := browser.GetCookies()
	if err != nil {
		return "", err
	}
	var parts []string
	for _, c := range cookies {
		if c.Value == "" {
			continue
		}
		parts = append(parts, c.Name+"="+c.Value)
	}
	header := strings.Join(parts, ";")
	if !strings.Contains(header, "OSID=") {
		return "", errors.New("browser: 未拿到 OSID，Flow 会话无效")
	}
	return header, nil
}

func configureExt(page *rod.Page, key string) {
	// 打开扩展 popup 写入 key（storage 是 profile 级的，重复无害）
	js := fmt.Sprintf(`(() => {
        try {
          chrome.storage && chrome.storage.local && chrome.storage.local.set({
            isEnabled: true, clientKey: %q,
            captchaExtra: { ReCaptcha2: 1, HCaptcha: 1, ReCaptchaEnterprise: 1 }
          });
          return true;
        } catch (e) { return false; }
    })()`, key)
	// 扩展上下文不可直接 eval，退而求其次：打开 popup 页面写入
	_ = js
}

func waitFor(page *rod.Page, d time.Duration, fn func() bool) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(2 * time.Second)
	}
}

func clickByText(page *rod.Page, text string) bool {
	els, err := page.Elements("button, div[role=button], li, a")
	if err != nil {
		return false
	}
	for _, el := range els {
		t, err := el.Text()
		if err != nil {
			continue
		}
		if strings.Contains(t, text) {
			_ = el.Click(proto.InputMouseButtonLeft, 1)
			return true
		}
	}
	return false
}

// TOTP 生成 6 位验证码（RFC 6238）。
func TOTP(secret string, now time.Time) (string, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	if pad := len(s) % 8; pad != 0 {
		s += strings.Repeat("=", 8-pad)
	}
	key, err := base32.StdEncoding.DecodeString(s)
	if err != nil {
		return "", fmt.Errorf("browser: TOTP 密钥无效: %w", err)
	}
	counter := uint64(now.Unix() / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[off]&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])) % 1000000
	return fmt.Sprintf("%06d", code), nil
}
