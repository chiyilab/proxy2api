// flowui 用 CloakBrowser（CDP）走真实页面操作 Flow，用来判断
// 「协议被风控」还是「账号本身不能用」。
//
//	flowui -cookie /root/ck.txt -mode inspect          # 打印页面结构
//	flowui -cookie /root/ck.txt -mode gen -prompt "..." # 实际点一次生成
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
	"github.com/cyi-cc/proxy2api/backend/internal/browserx"
)

func main() {
	cookieFile := flag.String("cookie", "", "cookie 文件（k=v; k2=v2）")
	mode := flag.String("mode", "inspect", "inspect|gen")
	prompt := flag.String("prompt", "a red apple rotating slowly", "提示词")
	shot := flag.String("shot", "/tmp/flowui.png", "截图路径")
	flag.Parse()

	raw, err := os.ReadFile(*cookieFile)
	if err != nil {
		log.Fatalf("读取 cookie: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	page, err := browserx.OpenCloakPage(ctx, string(raw))
	if err != nil {
		log.Fatalf("打开页面: %v", err)
	}
	defer page.Close()

	page = page.Context(ctx).Timeout(8 * time.Minute)
	if err := page.Navigate("https://flow.google.com/projects"); err != nil {
		log.Fatalf("导航: %v", err)
	}
	page.WaitLoad()
	time.Sleep(8 * time.Second)
	log.Printf("url=%s", page.MustInfo().URL)
	if strings.Contains(page.MustInfo().URL, "accounts.google.com") {
		log.Fatalf("未登录：cookie 无效")
	}

	// 先点掉引导弹窗（新号/未接受 Flow 引导时页面只显示 Next）
	for i := 0; i < 12; i++ {
		hit := false
		scrollDialogsToBottom(page)
		time.Sleep(500 * time.Millisecond)
		for _, label := range []string{"Next", "Continue", "No thanks", "Got it", "Skip", "Dismiss", "Accept", "Agree"} {
			if clickText(page, label) || clickTextJS(page, label) {
				log.Printf("点击引导 %q 第 %d 轮", label, i+1)
				hit = true
				time.Sleep(2500 * time.Millisecond)
				break
			}
		}
		if !hit {
			if label := clickDialogPrimary(page); label != "" {
				log.Printf("弹窗主按钮 %q 第 %d 轮", label, i+1)
				hit = true
				time.Sleep(2500 * time.Millisecond)
			}
		}
		if !hit {
			break
		}
	}
	time.Sleep(2 * time.Second)
	if png, e := page.Screenshot(false, nil); e == nil {
		_ = os.WriteFile(*shot, png, 0o644)
	}

	// 页面结构
	html, _ := page.HTML()
	_ = html
	els, _ := page.Elements("textarea, [contenteditable=true], button, [role=button]")
	for _, el := range els {
		txt, _ := el.Text()
		attr, _ := el.Attribute("placeholder")
		tag, _ := el.Eval(`() => this.tagName + (this.getAttribute('aria-label') ? ' aria=' + this.getAttribute('aria-label') : '')`)
		ph := ""
		if attr != nil {
			ph = *attr
		}
		fmt.Printf("EL %v | text=%q placeholder=%q\n", tag.Value, strings.TrimSpace(txt), ph)
	}
	if png, e := page.Screenshot(false, nil); e == nil {
		_ = os.WriteFile(*shot, png, 0o644)
		log.Printf("截图: %s (%d bytes)", *shot, len(png))
	}
	if *mode != "gen" {
		return
	}

	// 输入提示词
	var box *rod.Element
	if el, e := page.Element(`textarea`); e == nil && el != nil {
		box = el
	} else if el, e := page.Element(`[contenteditable=true]`); e == nil && el != nil {
		box = el
	}
	if box == nil {
		log.Fatalf("找不到提示词输入框")
	}
	_ = box.Click(proto.InputMouseButtonLeft, 1)
	_ = box.Input(*prompt)
	time.Sleep(1 * time.Second)

	// 点生成
	clicked := false
	for _, label := range []string{"Generate", "Create", "生成", "生成视频"} {
		if clickText(page, label) {
			clicked = true
			log.Printf("点击了 %q", label)
			break
		}
	}
	if !clicked && !sendPrompt(page) {
		log.Printf("没找到发送按钮，改用回车")
		_ = page.Keyboard.Press(input.Enter)
	}
	time.Sleep(15 * time.Second)
	if png, e := page.Screenshot(false, nil); e == nil {
		_ = os.WriteFile(*shot+"-after.png", png, 0o644)
	}
	body, _ := page.Element("body")
	if body != nil {
		if t, e := body.Text(); e == nil {
			if len(t) > 600 {
				t = t[:600]
			}
			log.Printf("页面文字: %s", strings.ReplaceAll(t, "\n", " | "))
		}
	}
	// 再等一会看是否出现视频
	time.Sleep(60 * time.Second)
	if png, e := page.Screenshot(false, nil); e == nil {
		_ = os.WriteFile(*shot+"-later.png", png, 0o644)
	}
}

func clickText(page *rod.Page, text string) bool {
	els, err := page.Elements("button, [role=button], a")
	if err != nil {
		return false
	}
	for _, el := range els {
		t, terr := el.Text()
		if terr != nil || !strings.Contains(t, text) {
			continue
		}
		if vis, _ := el.Visible(); !vis {
			continue
		}
		if err := el.Click(proto.InputMouseButtonLeft, 1); err == nil {
			return true
		}
	}
	return false
}

// clickTextJS 用 JS 按文字点击（对遮罩层上的按钮更可靠）。
func clickTextJS(page *rod.Page, text string) bool {
	res, err := page.Eval(`(t) => {
        const els = [...document.querySelectorAll('button, [role=button], a')];
        const el = els.find(e => (e.innerText || '').trim() === t) ||
                   els.find(e => (e.innerText || '').includes(t));
        if (!el) return false;
        el.scrollIntoView({ block: 'center' });
        el.click();
        return true;
    }`, text)
	if err != nil || res == nil {
		return false
	}
	return res.Value.Bool()
}

// clickDialogPrimary 在弹窗（role=dialog）里点最后一个可用按钮（Next/Continue 等）。
func clickDialogPrimary(page *rod.Page) string {
	res, err := page.Eval(`() => {
        const dialog = document.querySelector('[role=dialog]');
        if (!dialog) return "";
        const btns = [...dialog.querySelectorAll('button')].filter(b => !b.disabled && b.offsetParent !== null);
        if (!btns.length) return "";
        const last = btns[btns.length - 1];
        const label = (last.innerText || '').trim();
        last.scrollIntoView({ block: 'center' });
        last.click();
        return label;
    }`)
	if err != nil || res == nil {
		return ""
	}
	return res.Value.Str()
}

// scrollDialogsToBottom 把弹窗里的可滚动区域滚到底（隐私政策要点到底才启用 Continue）。
func scrollDialogsToBottom(page *rod.Page) {
	_, _ = page.Eval(`() => {
        const roots = [...document.querySelectorAll('[role=dialog], .mat-mdc-dialog-surface, ms-dialog')];
        for (const root of roots) {
            const all = [root, ...root.querySelectorAll('*')];
            for (const el of all) {
                if (el.scrollHeight > el.clientHeight + 20) {
                    el.scrollTop = el.scrollHeight;
                    el.dispatchEvent(new Event('scroll', { bubbles: true }));
                }
            }
        }
        // 兜底：页面自身也滚到底
        window.scrollTo(0, document.body.scrollHeight);
        return true;
    }`)
}

// sendPrompt Flow 底部输入框的发送按钮是图标按钮，按 aria-label / icon 文字找。
func sendPrompt(page *rod.Page) bool {
	res, err := page.Eval(`() => {
        const cands = [...document.querySelectorAll('button, [role=button]')];
        const byName = cands.find(b => /generate|send|create|arrow_forward|submit/i.test(
            (b.getAttribute('aria-label') || '') + ' ' + (b.innerText || '') + ' ' + (b.getAttribute('data-testid') || '')
        ));
        if (byName) { byName.scrollIntoView({block:'center'}); byName.click(); return 'btn:' + (byName.getAttribute('aria-label') || byName.innerText || ''); }
        const ta = document.querySelector('textarea');
        if (ta) {
            const wrap = ta.closest('div[class*=composer], div[class*=prompt], form') || ta.parentElement;
            if (wrap) {
                const btns = [...wrap.querySelectorAll('button')].filter(b => !b.disabled && b.offsetParent !== null);
                if (btns.length) { const b = btns[btns.length-1]; b.click(); return 'wrap-last'; }
            }
        }
        return '';
    }`)
	if err != nil || res == nil {
		return false
	}
	label := res.Value.Str()
	if label != "" {
		log.Printf("发送按钮: %s", label)
		return true
	}
	return false
}
