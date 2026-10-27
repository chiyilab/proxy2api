package browserx

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// ezSettings 是 EZCaptcha 扩展 chrome.storage.local.settings 的结构
// （字段取自扩展自带 config.json，key 换成我们的）。
func ezSettings(apiKey string) string {
	return `{
        enabled: true,
        language: "",
        proxy: false,
        manualSolving: false,
        blacklistControl: false,
        getParams: false,
        disabledHosts: [],
        key: "` + strings.TrimSpace(apiKey) + `",
        apiBaseUrl: "https://sync.ez-captcha.com/",
        autoReport: true,
        enableLogging: false,
        maxRetries: 50,
        retryDelay: 3000,
        injectWindowFlag: false,
        workingFlagName: "ezcaptcha",
        showWorkStatus: true
    }`
}

// ConfigureCloakExtension 把 EZCaptcha key 写进外部浏览器里加载的扩展。
//
// 直接对扩展的 service worker target 执行 chrome.storage 拿不到 API，
// 所以改为打开扩展自己的页面（options/popup/manifest），在扩展源上下文里写。
func ConfigureCloakExtension(browser *rod.Browser, apiKey string) {
	if strings.TrimSpace(apiKey) == "" {
		return
	}
	ids := map[string]bool{}
	// 1) 扩展 target（懒加载，可能还没出现）
	if targets, terr := (proto.TargetGetTargets{}).Call(browser); terr == nil {
		for _, t := range targets.TargetInfos {
			if !strings.HasPrefix(t.URL, "chrome-extension://") {
				continue
			}
			rest := strings.TrimPrefix(t.URL, "chrome-extension://")
			if i := strings.IndexAny(rest, "/?#"); i > 0 {
				ids[rest[:i]] = true
			}
		}
	}
	// 2) 按 Chrome 规则算出 unpacked 扩展 ID：sha256(绝对路径) 前 16 字节，
	//    每个十六进制位 0-f 映射成 a-p。扩展 target 还没起来时也能命中。
	extPath := strings.TrimSpace(os.Getenv("FLOW_EXT_PATH"))
	if extPath == "" {
		extPath = "/ext/ezcap"
	}
	if id := unpackedExtID(extPath); id != "" {
		ids[id] = true
	}
	if len(ids) == 0 {
		log.Printf("[browser] 未发现已加载的扩展（cloak 容器可能没能力加载扩展）")
		return
	}

	expr := `() => {
        try {
            if (!chrome || !chrome.storage || !chrome.storage.local) return "no-api";
            chrome.storage.local.set({ settings: ` + ezSettings(apiKey) + `, firstRun: false }, () => {});
            return "ok";
        } catch (e) { return "err:" + e; }
    }`

	for id := range ids {
		// EZCaptcha 的页面在子目录：src/options/index.html、src/popup/index.html
		for _, path := range []string{"src/options/index.html", "src/popup/index.html", "options.html", "popup.html"} {
			page, perr := browser.Page(proto.TargetCreateTarget{URL: "chrome-extension://" + id + "/" + path})
			if perr != nil {
				log.Printf("[browser] 扩展页面打不开 %s/%s: %v", id, path, perr)
				continue
			}
			time.Sleep(900 * time.Millisecond)
			res, everr := page.Eval(expr)
			val := ""
			if res != nil {
				val = res.Value.Str()
			}
			cur := ""
			if info, ierr := page.Info(); ierr == nil && info != nil {
				cur = info.URL
			}
			_ = page.Close()
			log.Printf("[browser] 扩展尝试 %s/%s → val=%q err=%v url=%s", id, path, val, everr, cur)
			if everr == nil && val == "ok" {
				log.Printf("[browser] 已配置 EZCaptcha 扩展 key（extension=%s，页面=%s）", id, path)
				return
			}
		}
	}
	log.Printf("[browser] EZCaptcha 扩展 key 写入失败（可在 cloak 浏览器里手动配置）")
}

// unpackedExtID 计算未打包扩展的 ID（Chrome 规则）：
// sha256(扩展绝对路径) 取前 16 字节，十六进制每位 0-9a-f 映射为 a-p。
func unpackedExtID(absPath string) string {
	if absPath == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(absPath))
	hexStr := hex.EncodeToString(sum[:16])
	const src = "0123456789abcdef"
	const dst = "abcdefghijklmnop"
	out := make([]byte, len(hexStr))
	for i := 0; i < len(hexStr); i++ {
		idx := strings.IndexByte(src, hexStr[i])
		if idx < 0 {
			return ""
		}
		out[i] = dst[idx]
	}
	return string(out)
}
