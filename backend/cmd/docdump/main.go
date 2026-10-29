// docdump 用 CloakBrowser（CDP）打开页面并输出正文文字，用于读取纯前端渲染的文档站。
//
//	docdump -url https://vividai.run/docs -wait 8
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/cyi-cc/proxy2api/backend/internal/browserx"
)

func main() {
	url := flag.String("url", "", "目标 URL")
	wait := flag.Int("wait", 8, "加载后等待秒数")
	out := flag.String("out", "", "输出文件（留空打印）")
	flag.Parse()
	if *url == "" {
		log.Fatal("缺少 -url")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	page, err := browserx.OpenCloakPage(ctx, "")
	if err != nil {
		log.Fatalf("打开页面: %v", err)
	}
	defer page.Close()
	if err := page.Navigate(*url); err != nil {
		log.Fatalf("导航: %v", err)
	}
	page.WaitLoad()
	time.Sleep(time.Duration(*wait) * time.Second)

	// 有些文档站要滚一下才渲染全部内容
	for i := 0; i < 6; i++ {
		_, _ = page.Eval(`() => { window.scrollBy(0, 1200); return true; }`)
		time.Sleep(700 * time.Millisecond)
	}
	res, err := page.Eval(`() => document.body.innerText`)
	text := ""
	if err == nil && res != nil {
		text = res.Value.Str()
	}
	if *out != "" {
		_ = os.WriteFile(*out, []byte(text), 0o644)
		fmt.Printf("saved %s (%d chars)\n", *out, len(text))
		return
	}
	fmt.Println(strings.TrimSpace(text))
}
