// 登录回跳目标暂存：URL 不带 ?redirect=,登录成功后取回并清除。
const KEY = 'v2api_redirect'

export function saveRedirect(path: string) {
  sessionStorage.setItem(KEY, path)
}

export function takeRedirect(): string {
  const path = sessionStorage.getItem(KEY)
  sessionStorage.removeItem(KEY)
  return path || ''
}
