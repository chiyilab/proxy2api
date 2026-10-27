package browserx

import (
	"context"
	"log"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// newIsolatedPage 在一个全新的 browser context 里开标签页，
// 这样每次登录都是干净会话（不复用上次登录态，也不会串号）。
func newIsolatedPage(ctx context.Context, browser *rod.Browser) (*rod.Page, func(), error) {
	bctx, err := proto.TargetCreateBrowserContext{DisposeOnDetach: true}.Call(browser)
	if err != nil {
		// 创建不了独立 context 就退回默认 context（至少能登录，但可能复用会话）
		log.Printf("[browser] 创建独立 context 失败，退回默认: %v", err)
		page, perr := browser.Page(proto.TargetCreateTarget{URL: "about:blank"})
		return page, func() {}, perr
	}
	target, terr := proto.TargetCreateTarget{URL: "about:blank", BrowserContextID: bctx.BrowserContextID}.Call(browser)
	if terr != nil {
		_ = proto.TargetDisposeBrowserContext{BrowserContextID: bctx.BrowserContextID}.Call(browser)
		return nil, func() {}, terr
	}
	page, perr := browser.PageFromTarget(target.TargetID)
	if perr != nil {
		_ = proto.TargetDisposeBrowserContext{BrowserContextID: bctx.BrowserContextID}.Call(browser)
		return nil, func() {}, perr
	}
	cleanup := func() {
		_ = proto.TargetDisposeBrowserContext{BrowserContextID: bctx.BrowserContextID}.Call(browser)
	}
	return page, cleanup, nil
}
