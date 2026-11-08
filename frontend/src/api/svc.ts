// 服务调用适配层：把 fun /cell 的 call() 包成老 vivid 前端习惯的
// {status,data,message} 结果形状，页面代码与 vivid 保持一致。
import { call, type ApiError } from './client'

interface Result<T = unknown> {
  status: number
  data?: T
  code?: number
  msg?: string
  message?: string
}

const wrap = <T>(p: Promise<T>): Promise<Result<T>> =>
  p
    .then((data) => ({ status: 0, data }))
    .catch((e: ApiError) => ({ status: 2, code: e.code, msg: e.msg, message: e.msg }))

export const client = {
  accountSvc: {
    adminList: (d: unknown) => wrap(call<{ accounts: unknown[]; total: number }>('AccountSvc', 'AdminList', d)),
    add: (d: unknown) => wrap(call<{ imported: number; skipped: number; accounts: unknown[] }>('AccountSvc', 'Add', d)),
    update: (d: unknown) => wrap(call('AccountSvc', 'Update', d)),
    toggle: (d: unknown) => wrap(call('AccountSvc', 'Toggle', d)),
    delete: (d: unknown) => wrap(call('AccountSvc', 'Delete', d)),
    deleteBatch: (d: unknown) => wrap(call<{ message: string }>('AccountSvc', 'DeleteBatch', d)),
  },
  outlookSvc: {
    import: (d: { raw: string }) => wrap(call<{ imported: number; skipped: number }>('OutlookSvc', 'Import', d)),
    list: (d: unknown) => wrap(call<{ items: unknown[]; total: number; counts: unknown }>('OutlookSvc', 'List', d)),
    delete: (d: { id: number }) => wrap(call('OutlookSvc', 'Delete', d)),
    deleteMany: (d: { ids: number[] }) => wrap(call('OutlookSvc', 'DeleteMany', d)),
    verify: (d: { id: number }) => wrap(call('OutlookSvc', 'Verify', d)),
    verifyMany: (d: { ids: number[] }) => wrap(call<{ ok: number; fail: number }>('OutlookSvc', 'VerifyMany', d)),
    reset: (d: { ids: number[] }) => wrap(call('OutlookSvc', 'Reset', d)),
    mails: (d: { id: number }) => wrap(call<{ items: unknown[] }>('OutlookSvc', 'Mails', d)),
    body: (d: { id: number; msgId: string }) => wrap(call<{ content: string }>('OutlookSvc', 'Body', d)),
  },
  regSvc: {
    status: () => wrap(call<unknown>('RegSvc', 'Status')),
    start: () => wrap(call<unknown>('RegSvc', 'Start')),
    stop: () => wrap(call<unknown>('RegSvc', 'Stop')),
    setWorkers: (d: { workers: number }) => wrap(call<unknown>('RegSvc', 'SetWorkers', d)),
  },
  modelSvc: {
    adminList: (d?: unknown) => wrap(call<unknown[]>('ModelSvc', 'List', d)),
    save: (d: unknown) => wrap(call('ModelSvc', 'Save', d)),
    delete: (d: unknown) => wrap(call('ModelSvc', 'Delete', d)),
    test: (d: unknown) => wrap(call<{ kind: string; result: string; account: string; durationMs: number }>('ModelSvc', 'Test', d)),
  },
  tokenSvc: {
    list: (d?: unknown) => wrap(call<unknown[]>('TokenSvc', 'List', d)),
    default: () => wrap(call<{ exists: boolean; id: number; name: string; keyPrefix: string; enabled: boolean; createdAt: number }>('TokenSvc', 'Default')),
    regenerate: () => wrap(call<{ key: string; name: string; keyPrefix: string }>('TokenSvc', 'Regenerate')),
    create: (d: unknown) => wrap(call('TokenSvc', 'Create', d)),
    toggle: (d: unknown) => wrap(call('TokenSvc', 'Toggle', d)),
    delete: (d: unknown) => wrap(call('TokenSvc', 'Delete', d)),
  },
  systemSvc: {
    info: () => wrap(call<{ storage: string; models: number; accounts: number; version: string; startedAt: string }>('SystemSvc', 'Info')),
    getProxy: () => wrap(call<{ proxy: string; extract: boolean }>('SystemSvc', 'GetProxy')),
    saveProxy: (d: unknown) => wrap(call('SystemSvc', 'SaveProxy', d)),
    testProxy: (d: unknown) => wrap(call<{ spec: string; resolved: string; exitIp: string; latencyMs: number }>('SystemSvc', 'TestProxy', d)),
    billing: () => wrap(call<{ balanceCents: number; priceCents: number }>('SystemSvc', 'Billing')),
    topUp: (d: { amountCents: number }) => wrap(call<{ balanceCents: number; priceCents: number }>('SystemSvc', 'TopUp', d)),
    saveBillingPrice: (d: { priceCents: number }) => wrap(call<{ balanceCents: number; priceCents: number }>('SystemSvc', 'SaveBillingPrice', d)),
  },
  logSvc: {
    list: (d: unknown) => wrap(call('LogSvc', 'List', d)),
  },
  dashboardSvc: {
    stats: () => wrap(call('DashboardSvc', 'Stats')),
    daily: () => wrap(call<{ day: string; calls: number; succeeded: number; failed: number }[]>('DashboardSvc', 'Daily')),
  },
  authSvc: {
    login: (d: unknown) => wrap(call('AuthSvc', 'Login', d)),
    logout: () => wrap(call('AuthSvc', 'Logout')),
    me: () => wrap(call('AuthSvc', 'Me')),
    changePassword: (d: unknown) => wrap(call('AuthSvc', 'ChangePassword', d)),
  },
}
