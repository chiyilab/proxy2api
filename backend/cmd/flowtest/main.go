// flowtest 直连出片的一次性 CLI：给服务器上验证用（无需 Python 引擎）。
//
//	flowtest -cookie-file /root/ck.txt -email a@b.com -model veo-3.1-fast \
//	         -prompt "a red apple" -out /root/out.mp4
//
// 打码默认 YesCaptcha（-captcha yes，key 取环境变量 YESCAPTCHA_KEY），
// 也支持 CapMonster（-captcha cap，key 取 CAPMONSTER_KEY）。
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/provider/flow"
)

func main() {
	cookieFile := flag.String("cookie-file", "", "Google cookie 文件")
	email := flag.String("email", "", "账号邮箱")
	model := flag.String("model", flow.ModelVeoFast, "模型名")
	prompt := flag.String("prompt", "a red apple rotating slowly on a wooden table", "提示词")
	aspect := flag.String("aspect", "LANDSCAPE", "LANDSCAPE/PORTRAIT")
	duration := flag.Int("duration", 8, "时长秒")
	out := flag.String("out", "/root/out.mp4", "输出文件")
	captchaKind := flag.String("captcha", "yes", "yes|cap")
	proxy := flag.String("proxy", "", "代理（留空=直连）")
	captchaProxy := flag.String("captcha-proxy", "", "打码代理（留空=同 -proxy）")
	flag.Parse()

	raw, err := os.ReadFile(*cookieFile)
	if err != nil {
		die("读取 cookie: %v", err)
	}
	var solver flow.CaptchaSolver
	switch strings.ToLower(*captchaKind) {
	case "ez", "ezcap", "ezcaptcha":
		ez := flow.NewEZCaptcha(os.Getenv("EZCAPTCHA_KEY"))
		cp := *captchaProxy
		if cp == "" {
			cp = *proxy
		}
		ez.Proxy = cp
		solver = ez
		fmt.Printf("captcha=ezcaptcha type=%s proxy=%v\n", ez.TaskTyp, cp != "")
	case "cap":
		cm := flow.NewCapMonster(os.Getenv("CAPMONSTER_KEY"), "")
		cp := *captchaProxy
		if cp == "" {
			cp = *proxy
		}
		// CapMonster 的 proxy 字段格式：ip:port:user:pass
		if cp != "" {
			if u, err := url.Parse(cp); err == nil && u.Hostname() != "" {
				login := ""
				if u.User != nil {
					pass, _ := u.User.Password()
					login = u.User.Username() + ":" + pass + ":"
				}
				cm.Proxy = u.Hostname() + ":" + u.Port() + ":" + login
				cm.Proxy = strings.TrimSuffix(cm.Proxy, ":")
			}
		}
		solver = cm
		fmt.Printf("captcha=capmonster proxy=%v\n", cm.Proxy != "")
	default:
		yes := flow.NewYesCaptcha(os.Getenv("YESCAPTCHA_KEY"))
		cp := *captchaProxy
		if cp == "" {
			cp = *proxy
		}
		yes.Proxy = cp
		solver = yes
		fmt.Printf("captcha=yescaptcha proxy=%v\n", cp != "")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	start := time.Now()
	data, mime, err := flow.Generate(ctx, flow.DirectRequest{
		Cookie:   strings.TrimSpace(string(raw)),
		Email:    *email,
		Proxy:    *proxy,
		Model:    *model,
		Prompt:   *prompt,
		Aspect:   *aspect,
		Duration: *duration,
		Captcha:  solver,
	})
	if err != nil {
		die("generate: %v", err)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		die("写文件: %v", err)
	}
	fmt.Printf("OK bytes=%d mime=%s elapsed=%s out=%s\n", len(data), mime, time.Since(start).Round(time.Second), *out)
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
