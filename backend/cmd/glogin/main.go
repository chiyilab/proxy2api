// glogin 容器内自检：账号----密码----2FA 跑一遍无头登录，打印每步 URL。
//
//	glogin <email> <password> <totp> [out_cookie_file]
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/browserx"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Println("usage: glogin <email> <password> <totp> [out]")
		os.Exit(2)
	}
	email, pass, totp := os.Args[1], os.Args[2], os.Args[3]
	out := ""
	if len(os.Args) > 4 {
		out = os.Args[4]
	}
	// 让登录流程能把 EZCaptcha key 写进 cloak 里加载的扩展
	browserx.Configure("", os.Getenv("EZCAPTCHA_KEY"), "")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	start := time.Now()
	cookie, err := browserx.LoginTOTP(ctx, email, pass, totp)
	if err != nil {
		fmt.Println("LOGIN FAILED:", err)
		os.Exit(1)
	}
	fmt.Printf("LOGIN OK cookie_len=%d elapsed=%s\n", len(cookie), time.Since(start).Round(time.Second))
	if out != "" {
		_ = os.WriteFile(out, []byte(cookie), 0o600)
		fmt.Println("saved:", out)
	}
}
