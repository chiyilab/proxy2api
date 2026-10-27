// browsertest 校验内置扩展解包 + rod 浏览器可用性（部署自检用）。
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/browserx"
)

func main() {
	dir, err := browserx.EmbeddedExtDir()
	fmt.Printf("ext_dir=%s err=%v\n", dir, err)
	if dir != "" {
		if _, statErr := os.Stat(dir + "/manifest.json"); statErr == nil {
			fmt.Println("manifest=ok")
		} else {
			fmt.Println("manifest=missing")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	start := time.Now()
	if err := browserx.Ensure(ctx); err != nil {
		fmt.Println("ensure err:", err)
		os.Exit(1)
	}
	ok, msg := browserx.Status()
	fmt.Printf("ready=%v msg=%s download=%s\n", ok, msg, time.Since(start).Round(time.Second))
}
