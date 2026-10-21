// SHA-512 mid-state 优化 —— pows grind 热路径:
// chunk 的完整块只压一次得到 mid-state;每个 nonce 只压
// tail(chunk 尾块残片 + nonce + padding)1-2 块。
// 压缩函数移植自 GOROOT crypto/internal/fips140/sha512/sha512block.go(BSD)。
package adobewaa

import (
	"encoding/binary"
	"math/bits"

	"golang.org/x/sys/cpu"
)

//go:noescape
func blockAVX2(dig *[8]uint64, p []byte)

var sha512UseAVX2 = cpu.X86.HasAVX && cpu.X86.HasAVX2 && cpu.X86.HasBMI2

// block512f:压缩一个 128B 块 —— 优先 AVX2 asm,回退纯 Go
func block512f(h *[8]uint64, p []byte) {
	if sha512UseAVX2 {
		blockAVX2(h, p)
		return
	}
	block512(h, p)
}

var _K = [...]uint64{
	0x428a2f98d728ae22, 0x7137449123ef65cd, 0xb5c0fbcfec4d3b2f, 0xe9b5dba58189dbbc,
	0x3956c25bf348b538, 0x59f111f1b605d019, 0x923f82a4af194f9b, 0xab1c5ed5da6d8118,
	0xd807aa98a3030242, 0x12835b0145706fbe, 0x243185be4ee4b28c, 0x550c7dc3d5ffb4e2,
	0x72be5d74f27b896f, 0x80deb1fe3b1696b1, 0x9bdc06a725c71235, 0xc19bf174cf692694,
	0xe49b69c19ef14ad2, 0xefbe4786384f25e3, 0x0fc19dc68b8cd5b5, 0x240ca1cc77ac9c65,
	0x2de92c6f592b0275, 0x4a7484aa6ea6e483, 0x5cb0a9dcbd41fbd4, 0x76f988da831153b5,
	0x983e5152ee66dfab, 0xa831c66d2db43210, 0xb00327c898fb213f, 0xbf597fc7beef0ee4,
	0xc6e00bf33da88fc2, 0xd5a79147930aa725, 0x06ca6351e003826f, 0x142929670a0e6e70,
	0x27b70a8546d22ffc, 0x2e1b21385c26c926, 0x4d2c6dfc5ac42aed, 0x53380d139d95b3df,
	0x650a73548baf63de, 0x766a0abb3c77b2a8, 0x81c2c92e47edaee6, 0x92722c851482353b,
	0xa2bfe8a14cf10364, 0xa81a664bbc423001, 0xc24b8b70d0f89791, 0xc76c51a30654be30,
	0xd192e819d6ef5218, 0xd69906245565a910, 0xf40e35855771202a, 0x106aa07032bbd1b8,
	0x19a4c116b8d2d0c8, 0x1e376c085141ab53, 0x2748774cdf8eeb99, 0x34b0bcb5e19b48a8,
	0x391c0cb3c5c95a63, 0x4ed8aa4ae3418acb, 0x5b9cca4f7763e373, 0x682e6ff3d6b2b8a3,
	0x748f82ee5defb2fc, 0x78a5636f43172f60, 0x84c87814a1f0ab72, 0x8cc702081a6439ec,
	0x90befffa23631e28, 0xa4506cebde82bde9, 0xbef9a3f7b2c67915, 0xc67178f2e372532b,
	0xca273eceea26619c, 0xd186b8c721c0c207, 0xeada7dd6cde0eb1e, 0xf57d4f7fee6ed178,
	0x06f067aa72176fba, 0x0a637dc5a2c898a6, 0x113f9804bef90dae, 0x1b710b35131c471b,
	0x28db77f523047d84, 0x32caab7b40c72493, 0x3c9ebe0a15c9bebc, 0x431d67c49c100d4c,
	0x4cc5d4becb3e42b6, 0x597f299cfc657e2a, 0x5fcb6fab3ad6faec, 0x6c44198c4a475817,
}

var _iv = [8]uint64{
	0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
	0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
}

// block512:压缩一个 128B 块,更新并返回 mid-state(官方 blockGeneric 的单块版)
func block512(h *[8]uint64, p []byte) {
	var w [80]uint64
	h0, h1, h2, h3, h4, h5, h6, h7 := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7]
	a, b, c, d, e, f, g, hh := h0, h1, h2, h3, h4, h5, h6, h7
	for i := 0; i < 80; i++ {
		if i < 16 {
			j := i * 8
			w[i] = uint64(p[j])<<56 | uint64(p[j+1])<<48 | uint64(p[j+2])<<40 | uint64(p[j+3])<<32 |
				uint64(p[j+4])<<24 | uint64(p[j+5])<<16 | uint64(p[j+6])<<8 | uint64(p[j+7])
		} else {
			v1 := w[i-2]
			t1 := bits.RotateLeft64(v1, -19) ^ bits.RotateLeft64(v1, -61) ^ (v1 >> 6)
			v2 := w[i-15]
			t2 := bits.RotateLeft64(v2, -1) ^ bits.RotateLeft64(v2, -8) ^ (v2 >> 7)
			w[i] = t1 + w[i-7] + t2 + w[i-16]
		}
		t1 := hh + (bits.RotateLeft64(e, -14) ^ bits.RotateLeft64(e, -18) ^ bits.RotateLeft64(e, -41)) + ((e & f) ^ (^e & g)) + _K[i] + w[i]
		t2 := (bits.RotateLeft64(a, -28) ^ bits.RotateLeft64(a, -34) ^ bits.RotateLeft64(a, -39)) + ((a & b) ^ (a & c) ^ (b & c))
		hh = g
		g = f
		f = e
		e = d + t1
		d = c
		c = b
		b = a
		a = t1 + t2
	}
	h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7] = h0+a, h1+b, h2+c, h3+d, h4+e, h5+f, h6+g, h7+hh
}

// sha512Mid:msg 的 mid-state(只压完整 128B 块) + 尾部残片
func sha512Mid(msg []byte) (h [8]uint64, tail []byte, totalLen uint64) {
	h = _iv
	full := len(msg) / 128
	for i := 0; i < full; i++ {
		block512(&h, msg[i*128:])
	}
	return h, msg[full*128:], uint64(len(msg))
}

// sha512Tail:mid-state + tail + 追加数据 app + padding → 最终 digest
func sha512Tail(h [8]uint64, tail []byte, totalLen uint64, app []byte) (sum [64]byte) {
	// 尾块 = tail + app + 0x80 + 0.. + 16B bit-len
	var blk [256]byte
	n := copy(blk[:], tail)
	n += copy(blk[n:], app)
	blk[n] = 0x80
	n++
	for n%128 != 112 {
		n++
	}
	bitLen := (totalLen + uint64(len(app))) * 8
	binary.BigEndian.PutUint64(blk[n+8:], bitLen)
	n += 16
	for i := 0; i < n; i += 128 {
		block512f(&h, blk[i:i+128])
	}
	for i, v := range h {
		binary.BigEndian.PutUint64(sum[i*8:], v)
	}
	return
}

// tailBlocks:为 tail + 定长 nonce 预构尾块(nonce 位置留零,调用方覆写数字)
// appLen=nonce 位数 —— 位数变化须重建(padding 位移)。返回 blk 与总字节数
func tailBlocks(tail []byte, totalLen uint64, appLen int) (blk [256]byte, end int) {
	n := copy(blk[:], tail)
	n += appLen
	blk[n] = 0x80
	end = n + 1
	for end%128 != 112 {
		end++
	}
	binary.BigEndian.PutUint64(blk[end+8:], (totalLen+uint64(appLen))*8)
	return blk, end + 16
}

// tailDigest:覆写 nonce 数字 + 压块 → digest
func tailDigest(h [8]uint64, blk *[256]byte, nonceOff int, nonce []byte, nbytes int) (sum [64]byte) {
	copy(blk[nonceOff:], nonce)
	for i := 0; i < nbytes; i += 128 {
		block512f(&h, blk[i:i+128])
	}
	for i, v := range h {
		binary.BigEndian.PutUint64(sum[i*8:], v)
	}
	return
}
