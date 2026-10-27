package browserx

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// LoginTOTP 用 账号/密码/TOTP 密钥登录 Google，返回可直接使用的 Cookie 头。
//
// 两条路径：
//   - FLOW_BROWSER_CDP 有值：连外部反检测浏览器（CloakBrowser 等，C++ 层指纹补丁），
//     普通 Chromium 会被 Google 判 signin/rejected；
//   - 否则自己拉起本地 Chromium（Alpine 预装或 rod 下载）。
func LoginTOTP(ctx context.Context, email, password, secret string) (cookie string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("browser: 登录异常: %v", r)
		}
	}()

	// 1) 外部 CDP（推荐：CloakBrowser cloakserve）
	if cdpBase := strings.TrimSpace(os.Getenv("FLOW_BROWSER_CDP")); cdpBase != "" {
		ws, rerr := resolveCDP(cdpBase)
		if rerr != nil {
			return "", rerr
		}
		log.Printf("[browser] 使用外部 CDP: %s → %s", cdpBase, ws)
		client, derr := dialCloakCDP(ws)
		if derr != nil {
			return "", fmt.Errorf("browser: 连接 CDP %s 失败: %w", cdpBase, derr)
		}
		browser := rod.New().Client(client)
		if cerr := browser.Connect(); cerr != nil {
			return "", fmt.Errorf("browser: CDP 初始化失败: %w", cerr)
		}
		// 个别账号登录会弹 reCAPTCHA：把 key 写进 cloak 里加载的 CapMonster 扩展
		Default.mu.Lock()
		extKey := Default.extKey
		Default.mu.Unlock()
		ConfigureCloakExtension(browser, extKey)
		// 每次登录用独立 browser context：避免复用上一次已登录的会话
		// （否则访问 signin 会被直接跳到 myaccount，找不到输入框），
		// 同时多账号之间不会串 cookie。
		page, cleanup, perr := newIsolatedPage(ctx, browser)
		if perr != nil {
			return "", perr
		}
		defer cleanup()
		return loginOnPage(page.Context(ctx).Timeout(4*time.Minute), email, password, secret)
	}

	// 2) 本地浏览器
	if err := Ensure(ctx); err != nil {
		return "", err
	}
	m := Default
	m.mu.Lock()
	bin, extDir, proxy := m.bin, m.extDir, m.proxy
	m.mu.Unlock()

	const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
	headful := strings.TrimSpace(os.Getenv("FLOW_BROWSER_HEADFUL")) == "1"
	l := launcher.New().Bin(bin).NoSandbox(true).Leakless(false).
		Set("user-agent", chromeUA).
		Set("lang", "en-US").
		Set("window-size", "1440,900").
		Set("disable-blink-features", "AutomationControlled")
	if headful {
		l = l.HeadlessNew(false)
	} else {
		l = l.HeadlessNew(true)
	}
	profileDir := strings.TrimSpace(os.Getenv("FLOW_BROWSER_PROFILE"))
	if profileDir == "" {
		profileDir = "/data/rodprofile"
	}
	if mkErr := os.MkdirAll(profileDir, 0o755); mkErr == nil {
		l = l.Set("user-data-dir", profileDir)
	}
	if proxy != "" {
		l = l.Set("proxy-server", proxy)
	}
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
	log.Printf("[browser] bin=%s ext=%s proxy=%v headful=%v", bin, dir, proxy != "", headful)

	url, lerr := l.Launch()
	if lerr != nil {
		return "", fmt.Errorf("browser: 启动失败: %w", lerr)
	}
	defer l.Cleanup()

	browser := rod.New().ControlURL(url)
	if cerr := browser.Connect(); cerr != nil {
		return "", fmt.Errorf("browser: 连接失败: %w", cerr)
	}
	defer browser.MustClose()

	page, perr := browser.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if perr != nil {
		return "", perr
	}
	return loginOnPage(page.Context(ctx).Timeout(3*time.Minute), email, password, secret)
}

// loginOnPage 在已打开的页面上完成 Google 登录并导出 cookie。
func loginOnPage(page *rod.Page, email, password, secret string) (string, error) {
	if err := page.Navigate("https://accounts.google.com/signin/v2/identifier?hl=en"); err != nil {
		return "", err
	}
	safeWaitLoad(page)
	time.Sleep(3 * time.Second)

	if el := waitElement(page, "#identifierId", 20*time.Second); el != nil {
		_ = el.Input(email)
		if btn := waitElement(page, "#identifierNext", 8*time.Second); btn != nil {
			_ = btn.Click(proto.InputMouseButtonLeft, 1)
		}
		log.Printf("[browser] 已填邮箱")
	} else {
		log.Printf("[browser] 未找到邮箱输入框（当前 %s）", safeURL(page))
	}

	// 等打码通过（本地扩展 / CloakBrowser 自身），最多 2 分钟
	deadline := time.Now().Add(2 * time.Minute)
	lastURL := ""
	for time.Now().Before(deadline) {
		u := safeURL(page)
		if u != lastURL {
			log.Printf("[browser] url=%s", u)
			lastURL = u
		}
		if strings.Contains(u, "signin/rejected") {
			return "", errors.New("browser: Google 拒绝该浏览器（signin/rejected）——需要 CloakBrowser 这类源码级补丁的 Chromium")
		}
		if !strings.Contains(u, "challenge/recaptcha") && !strings.Contains(u, "/identifier") {
			break
		}
		time.Sleep(3 * time.Second)
	}

	// 密码：页面可能还在渲染，等输入框出现（最多 20 秒）
	if pw := waitElement(page, `input[type="password"]`, 20*time.Second); pw != nil {
		fillPassword(page, pw, password)
		log.Printf("[browser] 已填密码")
		// 点 Next 有时不提交（按钮未解除 disabled），三种方式依次尝试
		submitPassword(page)
		log.Printf("[browser] 密码后 url=%s", safeURL(page))
	} else {
		log.Printf("[browser] 无密码框（当前 %s）", safeURL(page))
	}

	// 2FA：状态机推进，直到进入 totp 输入页或离开账号挑战
	totpFilled := false
	for i := 0; i < 20; i++ {
		u := safeURL(page)
		switch {
		case strings.Contains(u, "challenge/totp"):
			if secret == "" {
				return "", errors.New("browser: 该账号需要 TOTP，导入格式应为 账号----密码----2FA密钥")
			}
			code, cerr := TOTP(secret, time.Now())
			if cerr != nil {
				return "", cerr
			}
			if el := waitElement(page, `input[type="tel"]`, 15*time.Second); el != nil {
				_ = el.Input(code)
				if btn := waitElement(page, "a,button,div[role=button]", 5*time.Second); btn != nil {
					_ = btn.Click(proto.InputMouseButtonLeft, 1)
				} else {
					clickByText(page, "Next")
				}
				log.Printf("[browser] 已填 TOTP")
				totpFilled = true
			}
			time.Sleep(6 * time.Second)
			i = 20
		case strings.Contains(u, "challenge/selection") || strings.Contains(u, "challenge/skotp") ||
			strings.Contains(u, "challenge/dp") || strings.Contains(u, "challenge/ipp"):
			// 换一种方式 → 选 Authenticator
			clickByText(page, "Try another way")
			time.Sleep(2500 * time.Millisecond)
			if !clickByText(page, "Get a verification code from the Google Authenticator app") {
				if !clickByText(page, "Authenticator") {
					clickByText(page, "Choose another way to sign in")
				}
			}
			time.Sleep(3 * time.Second)
		default:
			i = 20
		}
	}
	_ = totpFilled
	log.Printf("[browser] 登录后 url=%s", safeURL(page))

	// 只有真正离开 accounts 域名才算登录成功（否则后面只会拿到 3 条匿名 cookie）
	for i := 0; i < 20; i++ {
		if !strings.Contains(safeURL(page), "accounts.google.com") {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if strings.Contains(safeURL(page), "accounts.google.com") {
		return "", fmt.Errorf("browser: 登录未完成（仍停在 %s；可能需要短信/手机确认，本方案只支持 TOTP）", safeURL(page))
	}

	if err := page.Navigate("https://flow.google.com/projects"); err != nil {
		return "", err
	}
	safeWaitLoad(page)
	time.Sleep(5 * time.Second)
	finalURL := safeURL(page)
	log.Printf("[browser] flow url=%s", finalURL)
	if strings.Contains(finalURL, "accounts.google.com") {
		return "", fmt.Errorf("browser: 登录未完成（停在 %s；可能要求短信/手机验证，本方案只支持 TOTP）", finalURL)
	}
	// 首次使用的引导/隐私政策/同意横幅必须接受，否则协议侧建项目会被判
	// PUBLIC_ERROR_UNUSUAL_ACTIVITY。这里统一点掉，consent 会落进 cookie。
	dismissFlowOnboarding(page)

	// 合并两处 cookie：
	//   Network.getCookies       —— 当前页面（flow.google.com）
	//   Network.getAllCookies    —— 整个浏览器上下文（含 .google.com 的 SAPISID 系列）
	// 只取页面那份会缺 SAPISID，导致后端识别不出是 Google 凭据。
	jar := map[string]string{}
	add := func(list []*proto.NetworkCookie) {
		for _, c := range list {
			if c == nil || c.Value == "" || c.Name == "" {
				continue
			}
			if _, ok := jar[c.Name]; !ok {
				jar[c.Name] = c.Value
			}
		}
	}
	if got, cerr := (proto.NetworkGetCookies{}).Call(page); cerr == nil {
		add(got.Cookies)
	}
	if all, aerr := (proto.NetworkGetAllCookies{}).Call(page); aerr == nil {
		add(all.Cookies)
	}
	if len(jar) == 0 {
		if bc, berr := page.Browser().GetCookies(); berr == nil {
			for _, c := range bc {
				if c.Value != "" && jar[c.Name] == "" {
					jar[c.Name] = c.Value
				}
			}
		}
	}
	parts := make([]string, 0, len(jar))
	for k, v := range jar {
		parts = append(parts, k+"="+v)
	}
	header := strings.Join(parts, ";")
	if !strings.Contains(header, "OSID=") {
		return "", fmt.Errorf("browser: 未拿到 OSID（cookie %d 条），Flow 会话无效", len(jar))
	}
	if !strings.Contains(header, "SAPISID=") && !strings.Contains(header, "__Secure-1PAPISID=") {
		return "", fmt.Errorf("browser: 缺少 SAPISID（cookie %d 条），无法作为 Google 凭据入库", len(jar))
	}
	log.Printf("[browser] 登录成功 cookie=%d", len(jar))
	return header, nil
}

func safeURL(page *rod.Page) string {
	info, err := page.Info()
	if err != nil || info == nil {
		return ""
	}
	return info.URL
}

func safeWaitLoad(page *rod.Page) {
	defer func() { _ = recover() }()
	page.WaitLoad()
}
