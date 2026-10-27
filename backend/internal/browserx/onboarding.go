package browserx

import (
	"log"
	"time"

	"github.com/go-rod/rod"
)

// dismissFlowOnboarding 点掉 Flow 首次使用引导 / 隐私政策 / 同意横幅。
//
// 这些弹窗必须接受，否则协议侧建项目会被上游判 PUBLIC_ERROR_UNUSUAL_ACTIVITY。
// 全程用 JS 点击：遮罩层上的按钮用真实鼠标事件经常点不动，而且 Click 会阻塞。
func dismissFlowOnboarding(page *rod.Page) {
	labels := []string{
		"Next", "Continue", "Agree", "I agree", "Accept", "Accept all",
		"No thanks", "Got it", "Skip", "Dismiss", "OK",
	}
	for round := 0; round < 14; round++ {
		// 先把弹窗里的可滚动区域滚到底（隐私政策要滚到底才启用 Continue）
		_, _ = page.Eval(`() => {
            const roots = [...document.querySelectorAll('[role=dialog], ms-dialog, .mat-mdc-dialog-surface')];
            for (const root of roots) {
                for (const el of [root, ...root.querySelectorAll('*')]) {
                    if (el.scrollHeight > el.clientHeight + 20) {
                        el.scrollTop = el.scrollHeight;
                        el.dispatchEvent(new Event('scroll', { bubbles: true }));
                    }
                }
            }
            return true;
        }`)
		time.Sleep(400 * time.Millisecond)

		clicked := ""
		for _, label := range labels {
			res, err := page.Eval(`(t) => {
                const els = [...document.querySelectorAll('button, [role=button], a, div[role=button]')];
                const visible = els.filter(e => e.offsetParent !== null && !e.disabled);
                const el = visible.find(e => (e.innerText || '').trim() === t) ||
                           visible.find(e => (e.innerText || '').trim().startsWith(t));
                if (!el) return '';
                el.scrollIntoView({ block: 'center' });
                el.click();
                return (el.innerText || '').trim();
            }`, label)
			if err == nil && res != nil && res.Value.Str() != "" {
				clicked = label
				break
			}
		}
		if clicked == "" {
			// 弹窗里的主按钮兜底（最后一个可用按钮）
			res, err := page.Eval(`() => {
                const d = document.querySelector('[role=dialog], ms-dialog');
                if (!d) return '';
                const btns = [...d.querySelectorAll('button')].filter(b => !b.disabled && b.offsetParent !== null);
                if (!btns.length) return '';
                const b = btns[btns.length - 1];
                b.click();
                return (b.innerText || '').trim();
            }`)
			if err == nil && res != nil && res.Value.Str() != "" {
				clicked = res.Value.Str()
			}
		}
		if clicked == "" {
			log.Printf("[browser] 引导已清理（第 %d 轮）", round)
			return
		}
		log.Printf("[browser] 引导点击 %q（第 %d 轮）", clicked, round+1)
		time.Sleep(2 * time.Second)
	}
}
