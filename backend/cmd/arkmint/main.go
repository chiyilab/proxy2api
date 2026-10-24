// arkmint — 独立 arkose mint CLI(供 register.mjs 这类外部进程调):
//
//	arkmint -pk 436DD567-... [-blob jhw/...] [-site URL] [-proxy URL] [-ua UA]
//	stdout: TOKEN=<arkose token>
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime/pprof"
	"time"

	waa "github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
)

const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36 Edg/155.0.0.0"

func main() {
	pk := flag.String("pk", "", "arkose public key")
	blob := flag.String("blob", "", "arkose blob (susi captcha)")
	site := flag.String("site", "https://auth.services.adobe.com", "site origin")
	page := flag.String("page", "", "page url (default <site>/)")
	proxy := flag.String("proxy", "", "http proxy")
	ua := flag.String("ua", defaultUA, "user agent")
	yc := flag.String("yc", os.Getenv("YC"), "YesCaptcha clientKey (image challenges only)")
	defT := 150 * time.Second
	if os.Getenv("ARK_LOCAL_SOLVE") != "" {
		defT = 25 * time.Minute // 本地读图比验证码服务慢一个量级
	}
	timeout := flag.Duration("t", defT, "timeout")
	flag.Parse()
	if *pk == "" {
		fmt.Fprintln(os.Stderr, "need -pk")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if d := os.Getenv("ARK_DUMP_AFTER"); d != "" {
		if dur, err := time.ParseDuration(d); err == nil {
			go func() {
				time.Sleep(dur)
				if f, e := os.Create("gstack.txt"); e == nil {
					_ = pprof.Lookup("goroutine").WriteTo(f, 2)
					f.Close()
				}
			}()
		}
	}
	tok, err := waa.ArkoseMint(ctx, waa.ArkoseOptions{
		PublicKey: *pk,
		Blob:      *blob,
		Site:      *site,
		PageURL:   *page,
		UserAgent: *ua,
		Proxy:     *proxy,
		YCKey:     *yc,
		Log:       func(m string) { fmt.Fprintln(os.Stderr, "[ark]", m) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL", err)
		os.Exit(1)
	}
	fmt.Println("TOKEN=" + tok)
}
