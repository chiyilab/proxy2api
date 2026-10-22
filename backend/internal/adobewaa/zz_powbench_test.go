package adobewaa

// 临时微基准:goja 里解一轮 forter PoW(md5(c+y) 末尾 tz 个 0)。不提交。

import (
	"crypto/md5"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

const powWorkerJS = `
function T(m,S,A,Y){var F=md5(m+(S+""));return F.substring(F.length-A)===Y;}
function w(H,M){var y=1,J=new Array(M+1).join("0");for(;!T(H,++y,M,J););return y;}
`

func TestPowNativeMd5(t *testing.T) {
	vm := goja.New()
	_ = vm.Set("md5", func(call goja.FunctionCall) goja.Value {
		sum := md5.Sum([]byte(call.Argument(0).String()))
		return vm.ToValue(hex.EncodeToString(sum[:]))
	})
	if _, err := vm.RunString(powWorkerJS); err != nil {
		t.Fatal(err)
	}
	challenges := []string{"eBdwBWkMjB0=", "nd6luAZIPKk=", "isW9hS5l9lU=", "AarLHlKEYss=", "x1VHTQX1ZxE="}
	var total time.Duration
	var iters int64
	for _, c := range challenges {
		t0 := time.Now()
		v, err := vm.RunString(`w(` + benchJSStr(c) + `,3)`)
		if err != nil {
			t.Fatal(err)
		}
		d := time.Since(t0)
		total += d
		y := v.ToInteger()
		iters += y
		sum := md5.Sum([]byte(c + benchItoa(y)))
		if !strings.HasSuffix(hex.EncodeToString(sum[:]), "000") {
			t.Fatalf("bad solution %s %d", c, y)
		}
		t.Logf("c=%s solution=%d took=%s", c, y, d.Round(time.Millisecond))
	}
	t.Logf("5 rounds total=%s (iters=%d, %.1fµs/iter)", total.Round(time.Millisecond), iters, float64(total.Microseconds())/float64(iters))
}

func benchJSStr(s string) string { return `"` + s + `"` }

func benchItoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
