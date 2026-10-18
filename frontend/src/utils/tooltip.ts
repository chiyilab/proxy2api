// 全局悬浮提示：接管所有 title 属性，统一渲染深色气泡，屏蔽浏览器默认样式。
// 悬停约 380ms 后弹出（快于原生 ~1s，弹出前把 title 挪到 data-tip，原生气泡不再出现）。
// 位置默认在目标上方，空间不足翻转到下方；箭头始终对准目标中心。
// （移植自老 vividai utils/tooltip）
let tipEl: HTMLElement | null = null
let host: Element | null = null
let timer = 0
const DELAY = 380

function el(): HTMLElement {
  if (!tipEl) {
    tipEl = document.createElement('div')
    tipEl.className = 'v-tip'
    document.body.appendChild(tipEl)
  }
  return tipEl
}

function show(target: Element) {
  const text = target.getAttribute('title') || target.getAttribute('data-tip')
  if (!text) {
    hide()
    return
  }
  if (target.hasAttribute('title')) {
    target.setAttribute('data-tip', text)
    target.removeAttribute('title')
  }
  const tip = el()
  tip.textContent = text
  tip.style.left = '0px'
  tip.style.top = '0px'
  tip.classList.add('on')
  const r = target.getBoundingClientRect()
  const tw = tip.offsetWidth
  const th = tip.offsetHeight
  let x = r.left + r.width / 2 - tw / 2
  x = Math.max(8, Math.min(x, window.innerWidth - tw - 8))
  let y = r.top - th - 8
  const below = y < 8
  if (below) y = r.bottom + 8
  tip.style.left = `${x}px`
  tip.style.top = `${y}px`
  tip.classList.toggle('below', below)
  // x 被视口钳制时，箭头仍对准目标中心
  const ax = Math.max(12, Math.min(r.left + r.width / 2 - x, tw - 12))
  tip.style.setProperty('--ax', `${ax}px`)
}

function hide() {
  clearTimeout(timer)
  host = null
  if (tipEl) tipEl.classList.remove('on')
}

export function installTooltip() {
  document.addEventListener('mouseover', e => {
    const t = e.target instanceof Element ? e.target.closest('[title],[data-tip]') : null
    if (t === host) return
    hide()
    if (!t) return
    host = t
    timer = window.setTimeout(() => { if (host === t) show(t) }, DELAY)
  }, true)
  // 按下/滚动/失焦立即收起，避免气泡滞留遮挡
  document.addEventListener('pointerdown', hide, true)
  document.addEventListener('wheel', hide, { passive: true, capture: true })
  window.addEventListener('blur', hide)
}
