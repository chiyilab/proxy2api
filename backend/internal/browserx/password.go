package browserx

import (
	"log"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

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
}
