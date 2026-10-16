<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { NIcon } from 'naive-ui'
import { PulseOutline, LayersOutline, WalletOutline, AlertCircleOutline, CubeOutline } from '@vicons/ionicons5'
import { client } from '../api/svc'

interface Stats {
  todayCalls: number
  todayFailed: number
  failureRateBp: number
  activeAccounts: number
  totalAccounts: number
  quotaRemaining: number
  modelCount: number
  enabledModels: number
}

interface LogRow {
  id: number; createdAt: string; tokenName: string; accountName: string
  upstreamUrl: string; model: string; durationMs: number; status: string; clientIp: string
}

const stats = ref<Stats | null>(null)
const logs = ref<LogRow[]>([])
const loading = ref(true)

// ---- 接入密钥引导 ----
interface KeyState { exists: boolean; keyPrefix: string; name: string; enabled: boolean }
const apiKey = ref<KeyState | null>(null)
const freshKey = ref('')
const regenBusy = ref(false)
const baseUrl = location.origin + '/v1'

async function loadKey() {
  const r = await client.tokenSvc.default()
  if (r.status === 0) apiKey.value = r.data as KeyState
}

async function regen() {
  if (apiKey.value?.exists && !confirm('重建密钥会使旧密钥立即失效，确定？')) return
  regenBusy.value = true
  const r = await client.tokenSvc.regenerate()
  regenBusy.value = false
  if (r.status === 0 && r.data) {
    freshKey.value = r.data.key
    loadKey()
  }
}

async function copy(text: string) {
  try { await navigator.clipboard.writeText(text) } catch { /* 剪贴板不可用时忽略 */ }
}

const cards = () => [
  { label: '今日调用', value: stats.value?.todayCalls ?? 0, suffix: '次', icon: PulseOutline, tone: '' },
  { label: '可用账号', value: stats.value?.activeAccounts ?? 0, suffix: `/ ${stats.value?.totalAccounts ?? 0}`, icon: LayersOutline, tone: 'ok' },
  { label: '池内剩余配额', value: (stats.value?.quotaRemaining ?? 0).toLocaleString(), suffix: '', icon: WalletOutline, tone: 'info' },
  { label: '上架模型', value: stats.value?.enabledModels ?? 0, suffix: `/ ${stats.value?.modelCount ?? 0}`, icon: CubeOutline, tone: 'warn' },
  { label: '今日失败率', value: ((stats.value?.failureRateBp ?? 0) / 100).toFixed(1), suffix: '%', icon: AlertCircleOutline, tone: (stats.value?.failureRateBp ?? 0) > 500 ? 'err' : '' },
]

function fmtTime(t: string) {
  // "2006-01-02 15:04:05" → "15:04:05"
  const p = t.split(' ')
  return p.length > 1 ? p[1] : t
}

const statusTag: Record<string, string> = { succeeded: 'ok', failed: 'err', running: 'warn' }
const statusText: Record<string, string> = { succeeded: '成功', failed: '失败', running: '进行中' }

onMounted(async () => {
  const [s, l] = await Promise.all([
    client.dashboardSvc.stats(),
    client.logSvc.list({ page: 1, size: 8 }),
    loadKey(),
  ])
  if (s.status === 0) stats.value = s.data as Stats
  if (l.status === 0) logs.value = (l.data as { items: LogRow[] }).items ?? []
  loading.value = false
})
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>仪表盘</h1>
        <p>号池运行情况 · 凭据转发调度</p>
      </div>
    </header>

    <section class="stat-grid">
      <div v-for="c in cards()" :key="c.label" class="stat-card">
        <div class="stat-top">
          <span class="stat-label">{{ c.label }}</span>
          <span class="stat-icon" :class="c.tone"><n-icon :size="17" :component="c.icon" /></span>
        </div>
        <div class="stat-value">{{ c.value }}<small>{{ c.suffix }}</small></div>
      </div>
    </section>

    <!-- 接入密钥引导：单密钥制，vivid 渠道配置从这里抄 -->
    <section class="panel key-panel">
      <div class="panel-head">
        <div>
          <div class="panel-title">接入密钥</div>
          <div class="panel-sub">vivid 渠道 → 上游地址填 /v1，Bearer 填此密钥</div>
        </div>
        <button class="btn-ghost" :disabled="regenBusy" @click="regen">
          {{ regenBusy ? '生成中…' : apiKey?.exists ? '重建密钥' : '生成接入密钥' }}
        </button>
      </div>
      <div class="key-body">
        <div v-if="freshKey" class="key-fresh">
          <div class="field"><span>新密钥（只显示这一次，请立即保存）</span></div>
          <button class="key-full mono" @click="copy(freshKey)" title="点击复制">{{ freshKey }}</button>
        </div>
        <div v-else-if="apiKey?.exists" class="key-row">
          <div class="key-item">
            <span class="key-label">密钥</span>
            <code class="mono key-mask">{{ apiKey.keyPrefix }}••••••••••••••••••••••••••••••••</code>
            <span class="tag" :class="apiKey.enabled ? 'ok' : 'off'">{{ apiKey.enabled ? '启用中' : '已停用' }}</span>
          </div>
          <div class="key-item">
            <span class="key-label">上游地址</span>
            <button class="mono url" @click="copy(baseUrl)" title="点击复制">{{ baseUrl }}</button>
          </div>
        </div>
        <div v-else class="key-empty">
          <p>还没有接入密钥。点右上角「生成接入密钥」，把它填到 vivid 的渠道配置里即可开始调用。</p>
        </div>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head">
        <div>
          <div class="panel-title">近期调用</div>
          <div class="panel-sub">最新 8 条转发记录</div>
        </div>
        <router-link to="/logs" class="more-link">全部日志 →</router-link>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>时间</th>
              <th>令牌</th>
              <th>模型</th>
              <th>账号</th>
              <th class="ta-r">耗时</th>
              <th>状态</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in logs" :key="r.id">
              <td class="mono">{{ fmtTime(r.createdAt) }}</td>
              <td>{{ r.tokenName || '—' }}</td>
              <td class="mono">{{ r.model }}</td>
              <td>{{ r.accountName || '—' }}</td>
              <td class="ta-r num">{{ r.durationMs }}ms</td>
              <td><span class="tag" :class="statusTag[r.status] || 'off'">{{ statusText[r.status] || r.status }}</span></td>
            </tr>
            <tr v-if="loading"><td colspan="6" class="empty">加载中…</td></tr>
            <tr v-else-if="!logs.length"><td colspan="6" class="empty">还没有调用记录</td></tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.more-link { font-size: 12.5px; color: var(--fg-3); text-decoration: none; }
.more-link:hover { color: var(--fg); }

.key-panel { margin-bottom: 16px; }
.key-body { padding: 16px 20px; }
.key-row { display: flex; flex-direction: column; gap: 10px; }
.key-item { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.key-label { width: 64px; font-size: 12.5px; color: var(--fg-3); flex-shrink: 0; }
.key-mask { font-size: 13px; color: var(--fg); letter-spacing: 0.02em; }
.url {
  border: 0; background: var(--ink-soft); padding: 5px 11px; border-radius: 8px;
  font-size: 12.5px; color: var(--info); cursor: pointer; font-family: 'JetBrains Mono', Consolas, monospace;
}
.url:hover { background: rgba(51, 98, 143, 0.14); }
.key-fresh .key-full {
  display: block; width: 100%; box-sizing: border-box; text-align: left;
  padding: 13px 15px; border-radius: 10px; border: 1px dashed var(--hairline-2);
  background: var(--surface-2); color: var(--fg); font-size: 13px;
  word-break: break-all; cursor: pointer;
}
.key-fresh .key-full:hover { border-color: var(--ink); }
.key-empty p { margin: 0; font-size: 13px; color: var(--fg-3); line-height: 1.7; }
</style>
