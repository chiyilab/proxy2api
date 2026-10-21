// dbgaistudio 服务器端诊断:读 SQLite 解密 aistudio 账号凭据,
// 直连探测 + 真实生成,打印原始错误与限额分类。仅排障用。
//
//	dbgaistudio <db> <data-secret> [账号名片段] [probe|text|image]
package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/cyi-cc/vivid2api/backend/internal/provider/aistudio"
	"github.com/cyi-cc/vivid2api/backend/internal/service"
	"github.com/cyi-cc/vivid2api/backend/internal/store"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: dbgaistudio <db> <data-secret> [name-filter] [probe|text|image]")
		os.Exit(2)
	}
	dbPath, secret := os.Args[1], os.Args[2]
	nameFilter, mode := "", "text"
	if len(os.Args) > 3 {
		nameFilter = os.Args[3]
	}
	if len(os.Args) > 4 {
		mode = os.Args[4]
	}

	dbh, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer dbh.Close()
	q := store.New(dbh)

	ctx := context.Background()
	accounts, err := q.ListProviderAccounts(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "list:", err)
		os.Exit(1)
	}
	for _, a := range accounts {
		if a.Provider != "aistudio" {
			continue
		}
		if nameFilter != "" && !strings.Contains(a.Name, nameFilter) {
			continue
		}
		fmt.Printf("=== #%d %s status=%s note=%q ===\n", a.ID, a.Name, a.Status, a.Note)
		cred, err := service.DecryptAccount(secret, a)
		if err != nil {
			fmt.Println("decrypt:", err)
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		res, err := aistudio.Probe(pctx, []byte(cred), "")
		cancel()
		if err != nil {
			fmt.Println("probe:", err)
		} else {
			fmt.Printf("probe ok: tier=%s email=%s models=%d\n", res.Tier, res.Email, res.ModelCount)
		}
		if mode == "probe" {
			continue
		}
		cl := aistudio.NewClient(func(id int64, storageJSON []byte) {
			fmt.Printf("  [cookie merged %d bytes]\n", len(storageJSON))
		})
		work := filepath.Join(os.TempDir(), fmt.Sprintf("dbgai-%d", a.ID))
		_ = os.MkdirAll(work, 0o755)
		gctx, gcancel := context.WithTimeout(ctx, 4*time.Minute)
		image := mode == "image"
		model := "gemini-3.8-flash"
		var imgCfg *aistudio.ImageConfig
		if image {
			model = "gemini-nano-banana-2.1"
			imgCfg = &aistudio.ImageConfig{ImageSize: "1K"}
		}
		out, gerr := cl.Generate(gctx, aistudio.AccountRuntime{
			ID: a.ID, StorageJSON: []byte(cred), Proxy: "", WorkDir: work,
		}, model, "用一句话回复:你好", image, nil, imgCfg)
		gcancel()
		if gerr != nil {
			fmt.Println("generate ERR:", gerr)
			if cd, ok := aistudio.QuotaCooldownForError(gerr, time.Now()); ok {
				fmt.Printf("  => 限额冷却 kind=%s until=%s global=%v escalate=%v\n",
					cd.Kind, cd.Until.Format("2006-01-02 15:04:05"), cd.Global, cd.Escalate)
			} else {
				fmt.Println("  => 非限额类错误")
			}
			kind, resetAt := service.AIStudioClassify(gerr)
			fmt.Printf("  => classify=%s resetAt=%d\n", kind, resetAt)
			continue
		}
		fmt.Printf("generate ok: text=%q media=%d\n", out.Text, len(out.Media))
	}
}
