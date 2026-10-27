package browserx

import (
	"strings"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// clickByText 在页面里按可见文字点击（找不到返回 false）。
func clickByText(page *rod.Page, text string) bool {
	els, err := page.Elements("button, div[role=button], li, a")
	if err != nil {
		return false
	}
	for _, el := range els {
		t, terr := el.Text()
		if terr != nil || !strings.Contains(t, text) {
			continue
		}
		_ = el.Click(proto.InputMouseButtonLeft, 1)
		return true
	}
	return false
}
