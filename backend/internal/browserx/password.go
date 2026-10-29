package browserx

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

// fillPassword 把密码真正输进可见的输入框，并校验值。
// Google 页面上可能有隐藏的密码框（密码管理器用），Input 落错地方会导致
// Next 一直 disabled、页面毫无反应。
func fillPassword(page *rod.Page, pw *rod.Element, password string) {
	verify := func() bool {
		val, err := pw.Property("value")
		if err != nil {
			return false
		}
		return val.Str() == password
	}

	_ = pw.Focus()
	time.Sleep(150 * time.Millisecond)
	_ = pw.Input(password)
	time.Sleep(400 * time.Millisecond)
	if verify() {
		return
	}

	// 二次：清空后重输
	_ = pw.SelectAllText()
	_ = page.Keyboard.Press(input.Backspace)
	time.Sleep(150 * time.Millisecond)
	_ = pw.Input(password)
	time.Sleep(400 * time.Millisecond)
	if verify() {
		log.Printf("[browser] 密码输入成功（重输）")
		return
	}

	// 兜底：JS 直接写值并派发事件
	escaped := strings.ReplaceAll(password, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	_, _ = page.Eval(`(v) => {
        const el = document.querySelector('input[type=password]');
        if (!el) return false;
        el.focus();
        el.value = v;
        el.dispatchEvent(new Event('input', {bubbles: true}));
        el.dispatchEvent(new Event('change', {bubbles: true}));
        return true;
    }`, escaped)
	time.Sleep(400 * time.Millisecond)
	if verify() {
		log.Printf("[browser] 密码输入成功（JS）")
		return
	}
	log.Printf("[browser] 密码输入校验未通过，仍尝试提交")
}

// submitPassword 提交密码页。Google 的 Next 按钮在输入事件未派发时是 disabled，
// 单纯 Click 会静默失败，所以依次尝试：回车 → 点击 → JS click，每次等 URL 变化。
func submitPassword(page *rod.Page) {
	start := safeURL(page)
	moved := func() bool {
		u := safeURL(page)
		return u != start && !strings.Contains(u, "challenge/pwd")
	}
	wait := func(rounds int) bool {
		for i := 0; i < rounds; i++ {
			time.Sleep(2 * time.Second)
			if moved() {
				return true
			}
		}
		return false
	}

	// 1) 回车（最常见且最可靠）
	_ = page.Keyboard.Press(input.Enter)
	if wait(8) {
		log.Printf("[browser] 密码提交成功（回车）")
		return
	}

	// 2) 点击 Next
	if btn := waitElement(page, "#passwordNext", 5*time.Second); btn != nil {
		_ = btn.Click(proto.InputMouseButtonLeft, 1)
	}
	if wait(8) {
		log.Printf("[browser] 密码提交成功（点击）")
		return
	}

	// 3) JS 强制点击
	_, _ = page.Eval(`() => {
        const b = document.querySelector('#passwordNext') || document.querySelector('[jsname="LgbsSe"]');
        if (b) { b.removeAttribute('disabled'); b.click(); return true; }
        const f = document.querySelector('form');
        if (f) { f.submit(); return true; }
        return false;
    }`)
	if wait(8) {
		log.Printf("[browser] 密码提交成功（JS）")
		return
	}
	log.Printf("[browser] 密码提交失败，仍停在 %s", safeURL(page))
	dumpFailure(page)
}

// dumpFailure 失败时把页面文字和截图落盘（截图在容器 /tmp），便于排查。
func dumpFailure(page *rod.Page) {
	if el, err := page.Element("body"); err == nil && el != nil {
		if txt, terr := el.Text(); terr == nil {
			cut := txt
			if len(cut) > 400 {
				cut = cut[:400]
			}
			log.Printf("[browser] 页面文字: %s", strings.ReplaceAll(cut, "\n", " | "))
		}
	}
	if png, err := page.Screenshot(false, nil); err == nil {
		path := "/tmp/proxy2api-login-fail.png"
		if werr := os.WriteFile(path, png, 0o644); werr == nil {
			log.Printf("[browser] 失败截图: %s (%d bytes)", path, len(png))
		}
	}
}
