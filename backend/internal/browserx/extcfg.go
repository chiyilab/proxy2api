package browserx

import (
	"log"
	"strings"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// ConfigureCloakExtension 在外部浏览器里找到 CapMonster 扩展并写入 API key。
// 扩展的配置存在自己的 storage 里（profile 级），2api 只能通过 CDP 写进去。
// 找不到扩展或写入失败只记日志，不影响登录主流程。
func ConfigureCloakExtension(browser *rod.Browser, apiKey string) {
	if strings.TrimSpace(apiKey) == "" {
		return
	}
	targets, err := (proto.TargetGetTargets{}).Call(browser)
	if err != nil {
		log.Printf("[browser] 枚举扩展目标失败: %v", err)
		return
	}
	var extTargets []proto.TargetTargetID
	for _, t := range targets.TargetInfos {
		if strings.HasPrefix(t.URL, "chrome-extension://") {
			extTargets = append(extTargets, t.TargetID)
		}
	}
	if len(extTargets) == 0 {
		log.Printf("[browser] 未发现已加载的扩展（cloak 容器可能没能力加载扩展）")
		return
	}
	for _, tid := range extTargets {
		page, perr := browser.PageFromTarget(tid)
		if perr != nil {
			continue
		}
		expr := `(() => {
            try {
                chrome.storage.local.set({
                    isEnabled: true,
                    clientKey: "` + apiKey + `",
                    captchaExtra: { ReCaptcha2: 1, HCaptcha: 1, ReCaptchaEnterprise: 1 }
                });
                return "ok";
            } catch (e) { return "err:" + e; }
        })()`
		res, everr := page.Eval(expr)
		if everr == nil && res != nil {
			log.Printf("[browser] 已配置扩展 key: %s", res.Value.Str())
			return
		}
	}
	log.Printf("[browser] 扩展 key 写入失败（可在 cloak 浏览器里手动配置）")
}
