package browserx

import (
	"log"
	"time"

	"github.com/go-rod/rod"
)

// waitElement 轮询等待元素出现且可见（Google 登录页是渐进渲染，直接 Element 会拿到 nil）。
func waitElement(page *rod.Page, selector string, timeout time.Duration) *rod.Element {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		el, err := page.Element(selector)
		if err == nil && el != nil {
			if vis, verr := el.Visible(); verr == nil && vis {
				return el
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	log.Printf("[browser] 等待元素超时: %s", selector)
	return nil
}
