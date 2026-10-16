// 统一剪贴板封装：https 走 clipboard API，http/老环境退回隐藏 textarea。
// 返回是否成功；调用方决定要不要 toast。
export async function copyText(text) {
  const s = String(text ?? '')
  if (!s) return false
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(s)
      return true
    } catch { /* 权限被拒走兜底 */ }
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = s
    ta.style.cssText = 'position:fixed;top:0;left:0;opacity:0'
    document.body.appendChild(ta)
    ta.focus()
    ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  } catch {
    return false
  }
}
