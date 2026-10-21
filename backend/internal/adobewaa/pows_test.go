package adobewaa

import (
	"context"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestBruteStrided(t *testing.T) {
	chunk := "YWJjZGVmZ2g=" // 任意 base64 段
	wantQ := int64(12345)
	sum := sha512.Sum512([]byte(chunk + fmt.Sprint(wantQ)))
	target := hex.EncodeToString(sum[:])
	ac, err := bruteStrided(context.Background(), chunk, target, 0, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ac != wantQ+1 {
		t.Fatalf("got %d want %d", ac, wantQ+1)
	}
}

func TestBlockAVX2Direct(t *testing.T) {
	if !sha512UseAVX2 {
		t.Skip("no AVX2")
	}
	var blk [128]byte
	copy(blk[:], "abc")
	blk[3] = 0x80
	blk[127] = 24
	h1 := _iv
	blockAVX2(&h1, blk[:])
	h2 := _iv
	block512(&h2, blk[:])
	if h1 != h2 {
		t.Fatalf("avx2=%x generic=%x", h1, h2)
	}
}

func TestBlock512Direct(t *testing.T) {
	var blk [128]byte
	copy(blk[:], "abc")
	blk[3] = 0x80
	blk[127] = 24 // 3*8
	h := _iv
	block512(&h, blk[:])
	var got [64]byte
	for i, v := range h {
		binary.BigEndian.PutUint64(got[i*8:], v)
	}
	want := sha512.Sum512([]byte("abc"))
	if got != want {
		t.Fatalf("got=%x\nwant=%x", got, want)
	}
}

func TestSha512Mid(t *testing.T) {
	for _, s := range []string{"", "a", strings.Repeat("x", 128), strings.Repeat("y", 300)} {
		mid, tail, tl := sha512Mid([]byte(s))
		app := []byte("12345")
		got := sha512Tail(mid, tail, tl, app)
		want := sha512.Sum512([]byte(s + "12345"))
		if got != want {
			// debug:dump tail block
			var blk [256]byte
			n := copy(blk[:], tail)
			n += copy(blk[n:], app)
			blk[n] = 0x80
			n++
			for n%128 != 112 {
				n++
			}
			binary.BigEndian.PutUint64(blk[n+8:], (tl+uint64(len(app)))*8)
			t.Logf("blk[%d]=%x", n+16, blk[:n+16])
			t.Fatalf("len=%d\n got=%x\nwant=%x", len(s), got, want)
		}
	}
}

func BenchmarkTailDigest(b *testing.B) {
	for _, cl := range []int{80, 300, 1200} {
		cb := []byte(strings.Repeat("YWJjZGVmZ2hpams=", cl/16+1)[:cl])
		mid, tail, tl := sha512Mid(cb)
		var blk [256]byte
		blk, nb := tailBlocks(tail, tl, 7)
		off := len(tail)
		var nonce [24]byte
		b.Run(fmt.Sprint("chunk", cl), func(b *testing.B) {
			var sum [64]byte
			for i := 0; i < b.N; i++ {
				n := itoa(nonce[:], int64(i))
				sum = tailDigest(mid, &blk, off, nonce[:n], nb)
			}
			_ = sum
		})
	}
}

func BenchmarkStdlib(b *testing.B) {
	for _, cl := range []int{80, 300, 1200} {
		cb := []byte(strings.Repeat("YWJjZGVmZ2hpams=", cl/16+1)[:cl])
		h := sha512.New()
		buf := make([]byte, cl+16)
		copy(buf, cb)
		var sum [64]byte
		var nb [24]byte
		b.Run(fmt.Sprint("chunk", cl), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				n := itoa(nb[:], int64(i))
				copy(buf[cl:], nb[:n])
				h.Reset()
				h.Write(buf[:cl+n])
				h.Sum(sum[:0])
			}
		})
	}
}

func TestTransform(t *testing.T) {
	// node powsolver: transform([{a:'test12',b:'x9y'}]) → [{"a":"19120&'1201051","b":"=}|"}]
	out, err := arkTransformJSON(`[{"a":"test12","b":"x9y"}]`)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"a":"19120&'1201051","b":"=}|"}]`
	if out != want {
		t.Fatalf("got %s want %s", out, want)
	}
}

func TestTransformRealSeed(t *testing.T) {
	seed := `[{"6O20w3D2xucDorHPJH":"Sj19h163A6hiXa7VMi","LvpqAyElrvF1iPjsWw":"8tIgFGaXXBxmsuErSU","yTpu6QZvKoX2yLV28x":"kIVbbUoknB4q8CxrZm"},{"75X5DWuxsA4BBvpsyn":"BkJuQCao4BnqJ8OOuc","G97GfBA3NQFmi8ZGfG":"XzkNAwXe3tqF7DkQhF"},{"5bg5TQ3A3gOxjav4pY":"n5vosp92J7nLKlGP4m","XI5o6092zqnIgxLmkz":"KzMufXhQLLjpmxkEMg","dL9dBmonNPRxu4Z5Kr":"pDmrXIn945C7jDu72l"}]`
	out, err := arkTransformJSON(seed)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"6O20w3D2xucDorHPJH":"08109\\101;908110987110&=108&:(69:1","LvpqAyElrvF1iPjsWw":"0|113119121731188789<120771077475101\\\\7","yTpu6QZvKoX2yLV28x":"111470)117<71|118^11311177901021028911511"},{"75X5DWuxsA4BBvpsyn":"7011411778<838312110370111781218571101115)","G97GfBA3NQFmi8ZGfG":"11774;721118510874\\~1118269{\\105(120"},{"5bg5TQ3A3gOxjav4pY":"8;11480791127584)113114*122115119116='7","XI5o6092zqnIgxLmkz":"0110116113|111738110779~81121106\\10885808","dL9dBmonNPRxu4Z5Kr":")*71;11072121;'11211672113118\\77114="}]`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}
