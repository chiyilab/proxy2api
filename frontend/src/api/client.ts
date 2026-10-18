// fun /cell RPC 客户端：{serviceName, methodName, data, state:{token}}
// 响应 {status, data?, code?, msg?}——status=0 成功，其余按 {code,msg} 抛错。

import { saveRedirect } from '../utils/redirect'

const TOKEN_KEY = 'v2api_token'
const USER_KEY = 'v2api_user'

export interface ApiError {
  code?: number
  msg: string
}

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

export function setSession(token: string, user: { username: string; role: string }) {
  localStorage.setItem(TOKEN_KEY, token)
  localStorage.setItem(USER_KEY, JSON.stringify(user))
}

export function clearSession() {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(USER_KEY)
}

export function getUser(): { username: string; role: string } | null {
  try {
    const raw = localStorage.getItem(USER_KEY)
    return raw ? (JSON.parse(raw) as { username: string; role: string }) : null
  } catch {
    return null
  }
}

export async function call<T = unknown>(service: string, method: string, data?: unknown): Promise<T> {
  const res = await fetch('/cell', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      serviceName: service,
      methodName: method,
      data: data ?? null,
      state: { token: getToken() },
    }),
  })
  // 滑动续签：守卫在签发满 2h 后自动下发新 token，无感替换
  const renewed = res.headers.get('X-Renewed-Token')
  if (renewed) localStorage.setItem(TOKEN_KEY, renewed)
  if (!res.ok) {
    throw { msg: `请求失败：HTTP ${res.status}` } as ApiError
  }
  const body = (await res.json()) as { status: number; data?: T; code?: number; msg?: string }
  if (body.status !== 0) {
    // 4001 = 未登录/过期：清本地态并跳登录页
    if (body.code === 4001) {
      clearSession()
      if (location.pathname !== '/login') {
        saveRedirect(location.pathname + location.search)
        location.assign('/login')
      }
    }
    throw { code: body.code, msg: body.msg ?? '请求失败' } as ApiError
  }
  return body.data as T
}
