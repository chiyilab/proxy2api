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
  channelSvc: {
    list: (d?: unknown) => wrap(call<unknown[]>('ChannelSvc', 'List', d)),
    save: (d: unknown) => wrap(call('ChannelSvc', 'Save', d)),
    delete: (d: unknown) => wrap(call('ChannelSvc', 'Delete', d)),
    fetchModels: (d: unknown) => wrap(call<unknown[]>('ChannelSvc', 'FetchModels', d)),
    importModels: (d: unknown) => wrap(call('ChannelSvc', 'ImportModels', d)),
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
  },
  flowSvc: {
    config: () => wrap(call<{ engineUrl: string; engineKey: string; captchaKey: string; engineAdmin: string; engineReachable: boolean; captchaPushed: boolean }>('FlowSvc', 'Config')),
    saveConfig: (d: unknown) => wrap(call('FlowSvc', 'SaveConfig', d)),
    balance: () => wrap(call<{ ok: boolean; balance: number; msg: string }>('FlowSvc', 'Balance')),
  },
  logSvc: {
    list: (d: unknown) => wrap(call('LogSvc', 'List', d)),
  },
  dashboardSvc: {
    stats: () => wrap(call('DashboardSvc', 'Stats')),
  },
  authSvc: {
    login: (d: unknown) => wrap(call('AuthSvc', 'Login', d)),
    logout: () => wrap(call('AuthSvc', 'Logout')),
    me: () => wrap(call('AuthSvc', 'Me')),
    changePassword: (d: unknown) => wrap(call('AuthSvc', 'ChangePassword', d)),
  },
  licenseSvc: {
    status: () =>
      wrap(
        call<{
          licensed: boolean
          msg: string
          domain: string
          expiresAt: number
          card: string
          appid: string
          checkedAt: number
        }>('LicenseSvc', 'Status'),
      ),
    activate: (d: { card: string; domain?: string }) =>
      wrap(call<{ licensed: boolean; msg: string; domain: string; expiresAt: number; card: string }>('LicenseSvc', 'Activate', d)),
  },
}
