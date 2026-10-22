package adobewaa

import (
	"crypto/rand"
	"fmt"

	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja"
)

// fillRandomTypedArray 用 crypto/rand 逐字节填充 TypedArray。
//
// 之前这里（以及 dom_ext 的兜底）用的是确定性/低熵值：Uint32Array 每个字只剩
// 一个字节随机，forter 拿到 crypto.getRandomValues(new Uint32Array(4)) 后
// 生成的设备号就变成 6700000004004000b000000045000000 这种"位图"，真人浏览器
// 是 abc6ab035a9441a8bc6d280b155771a0 这种均匀随机 32hex。设备号一眼假，
// 3p 生图直接 408。
func fillRandomTypedArray(arr *goja.Object) {
	if arr == nil {
		return
	}
	n := int(arr.Get("length").ToInteger())
	bpe := 1
	if v := arr.Get("BYTES_PER_ELEMENT"); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
		if k := int(v.ToInteger()); k > 0 {
			bpe = k
		}
	}
	if n <= 0 || bpe <= 0 || n*bpe > 1<<20 {
		return
	}
	buf := make([]byte, n*bpe)
	if _, err := rand.Read(buf); err != nil {
		return
	}
	for i := 0; i < n; i++ {
		var val int64
		for k := 0; k < bpe; k++ {
			val |= int64(buf[i*bpe+k]) << (8 * k)
		}
		_ = arr.Set(fmt.Sprint(i), val)
	}
}

// randomUUIDString 生成 v4 UUID（crypto.randomUUID）。
func randomUUIDString() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
