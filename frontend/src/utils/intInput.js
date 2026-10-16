// 整数输入框净化（同模型定价框）：input 事件即刻剔除非数字字符——
// "."、"e"、"+" 根本敲不进去，粘贴 "1.5" 直接变 "15"。
// 吸附后派发 input 回灌 v-model，覆盖 type=number 解析不了的中间态。
function strip(e, signed) {
  const el = e.target
  const neg = signed && el.value.startsWith('-')
  let v = el.value.replace(/\D/g, '')
  if (neg) v = '-' + v
  if (v === el.value) return
  el.value = v
  el.dispatchEvent(new Event('input', { bubbles: true }))
}

// sanitizeInt 无符号整数：权重/并发/上限/积分/端口等一律这个
export function sanitizeInt(e) { strip(e, false) }

// snapInt 带符号整数：仅积分调整（-50 扣减）用，保留首位负号
export function snapInt(e) { strip(e, true) }
