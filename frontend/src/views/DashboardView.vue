<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { NIcon } from 'naive-ui'
import { PulseOutline, LayersOutline, WalletOutline, AlertCircleOutline, CubeOutline, RocketOutline, HardwareChipOutline, SpeedometerOutline, ServerOutline } from '@vicons/ionicons5'
import { client } from '../api/svc'
import AppIcon from '../components/AppIcon.vue'
import message from '../utils/message'
import { copyText } from '../utils/clipboard'

interface Stats {
  todayCalls: number
  todayFailed: number
  failureRateBp: number
  activeAccounts: number
  totalAccounts: number
  quotaRemaining: number
  quotaKnown: number
  quotaUnknown: number
  modelCount: number
  enabledModels: number
  runningTasks: number
  postprocInflight: number
  postprocCap: number
  cpuPercent: number
  memUsedBytes: number
  memMaxBytes: number
}

const fmtGB = (n: number) => (n / 2 ** 30).toFixed(1) + 'G'

interface LogRow {
  id: number; createdAt: string; accountName: string
  model: string; durationMs: number; status: string
}

const stats = ref<Stats | null>(null)
const logs = ref<LogRow[]>([])
const loading = ref(true)

// ---- 接入密钥：单密钥制，样式对齐 vivid 设置页 API Key 区块 ----
const API_KEY_LEN = 44 // v2k_ + 40 位十六进制，与后端生成格式一致
interface KeyState { exists: boolean; keyPrefix: string; name: string; enabled: boolean }
const apiKey = ref<KeyState | null>(null)
const freshKey = ref('')
const regenBusy = ref(false)
const copied = ref('')

// 已有密钥不回显明文：前缀 + 定长圆点遮罩
const maskedKey = computed(() =>
  apiKey.value ? apiKey.value.keyPrefix + '•'.repeat(Math.max(API_KEY_LEN - apiKey.value.keyPrefix.length, 0)) : ''
)

async function loadKey() {
  const r = await client.tokenSvc.default()
  if (r.status === 0) apiKey.value = r.data as KeyState
}

async function regen() {
  if (apiKey.value?.exists && !confirm('重新生成会让旧密钥立刻失效，确定？')) return
  regenBusy.value = true
  const r = await client.tokenSvc.regenerate()
  regenBusy.value = false
  if (r.status === 0 && r.data) {
    freshKey.value = r.data.key
    copied.value = ''
    message.success('密钥已生成，完整内容仅此一次显示，请立即复制保存')
    loadKey()
  } else {
    message.error(r.msg || '生成失败，请重试')
  }
}

let copiedTimer: ReturnType<typeof setTimeout> | undefined
async function copyField(text: string) {
  if (await copyText(text)) {
    copied.value = 'key'
    clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => (copied.value = ''), 1600)
  } else {
    message.error('复制失败')
  }
}

const pct = (a: number, b: number) => (b > 0 ? Math.min(100, Math.round((a / b) * 100)) : 0)

const cards = () => [
  { label: '今日调用', value: stats.value?.todayCalls ?? 0, suffix: '次', icon: PulseOutline, tone: '', meter: -1, meterTone: '' },
  {
    label: '可用账号', value: stats.value?.activeAccounts ?? 0, suffix: `/ ${stats.value?.totalAccounts ?? 0}`, icon: LayersOutline, tone: 'ok',
    meter: pct(stats.value?.activeAccounts ?? 0, stats.value?.totalAccounts ?? 0), meterTone: 'ok',
  },
  { label: '池内剩余配额', value: (stats.value?.quotaRemaining ?? 0).toLocaleString(), suffix: '', icon: WalletOutline, tone: 'info', meter: -1, meterTone: '' },
  {
    label: '上架模型', value: stats.value?.enabledModels ?? 0, suffix: `/ ${stats.value?.modelCount ?? 0}`, icon: CubeOutline, tone: 'warn',
    meter: pct(stats.value?.enabledModels ?? 0, stats.value?.modelCount ?? 0), meterTone: '',
  },
  {
    label: '今日失败率', value: ((stats.value?.failureRateBp ?? 0) / 100).toFixed(1), suffix: '%', icon: AlertCircleOutline,
    tone: (stats.value?.failureRateBp ?? 0) > 500 ? 'err' : '',
    meter: Math.min(100, Math.round((stats.value?.failureRateBp ?? 0) / 100)), meterTone: (stats.value?.failureRateBp ?? 0) > 500 ? 'err' : 'ok',
  },
  { label: '运行中任务', value: stats.value?.runningTasks ?? 0, suffix: '个', icon: RocketOutline, tone: 'info', meter: -1, meterTone: '' },
  {
    label: '后处理槽位', value: stats.value?.postprocInflight ?? 0, suffix: `/ ${stats.value?.postprocCap ?? 0}`, icon: HardwareChipOutline, tone: '',
    meter: pct(stats.value?.postprocInflight ?? 0, stats.value?.postprocCap ?? 0), meterTone: 'info',
  },
  {
    label: 'CPU 使用', value: ((stats.value?.cpuPercent ?? 0) / 100).toFixed(1), suffix: '核', icon: SpeedometerOutline, tone: '',
    meter: Math.min(100, (stats.value?.cpuPercent ?? 0) / 16), meterTone: (stats.value?.cpuPercent ?? 0) > 1200 ? 'err' : 'warn',
  },
  {
    label: '容器内存', value: fmtGB(stats.value?.memUsedBytes ?? 0), suffix: `/ ${fmtGB(stats.value?.memMaxBytes ?? 0)}`, icon: ServerOutline, tone: '',
    meter: pct(stats.value?.memUsedBytes ?? 0, stats.value?.memMaxBytes ?? 0),
    meterTone: (stats.value?.memMaxBytes ?? 0) > 0 && (stats.value?.memUsedBytes ?? 0) * 100 / (stats.value?.memMaxBytes ?? 1) > 80 ? 'err' : 'ok',
  },
]

function fmtTime(t: string) {
  // "2006-01-02 15:04:05" → "15:04:05"
  const p = t.split(' ')
  return p.length > 1 ? p[1] : t
}

const statusTag: Record<string, string> = { succeeded: 'ok', failed: 'err', running: 'warn' }
const statusText: Record<string, string> = { succeeded: '成功', failed: '失败', running: '进行中' }

async function refreshStats() {
  const s = await client.dashboardSvc.stats()
  if (s.status === 0) stats.value = s.data as Stats
}

let statsTimer: ReturnType<typeof setInterval> | undefined
onMounted(async () => {
  const [s, l] = await Promise.all([
    client.dashboardSvc.stats(),
    client.logSvc.list({ page: 1, size: 8 }),
    loadKey(),
  ])
  if (s.status === 0) stats.value = s.data as Stats
  if (l.status === 0) logs.value = (l.data as { items: LogRow[] }).items ?? []
  loading.value = false
  // 额度巡检在后台更新 quota_remaining，仪表盘定时拉一次，避免一直停在旧值。
  statsTimer = setInterval(refreshStats, 30000)
})
onBeforeUnmount(() => { if (statsTimer) clearInterval(statsTimer) })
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
        <div v-if="c.meter >= 0" class="stat-meter" :class="c.meterTone"><i :style="{ width: c.meter + '%' }"></i></div>
      </div>
    </section>

    <!-- 接入密钥：单密钥制，proxy2api 渠道配置从这里抄 -->
    <section class="panel key-panel">
      <div class="panel-head">
        <div>
          <div class="panel-title">接入密钥</div>
          <div class="panel-sub">proxy2api 渠道 → 上游地址填 本站点/v1，Bearer 填此密钥</div>
        </div>
      </div>
      <div class="key-body">
        <div class="key-box">
          <span class="key-label">当前密钥</span>

          <template v-if="freshKey">
            <!-- 刚生成：完整密钥仅此一次展示 -->
            <div class="key-value">
              <code>{{ freshKey }}</code>
              <button class="key-copy" @click="copyField(freshKey)">
                <AppIcon name="copy" :size="13" />
                {{ copied === 'key' ? '已复制' : '复制' }}
              </button>
            </div>
            <button class="key-btn ghost" :disabled="regenBusy" @click="regen">
              <AppIcon name="zap" :size="13" />
              {{ regenBusy ? '生成中…' : '重新生成' }}
            </button>
          </template>

          <template v-else-if="apiKey?.exists">
            <!-- 已有密钥：前缀 + 定长圆点，明文不再下发 -->
            <div class="key-value">
              <code>{{ maskedKey }}</code>
              <span class="tag" :class="apiKey.enabled ? 'ok' : 'off'">{{ apiKey.enabled ? '启用中' : '已停用' }}</span>
            </div>
            <button class="key-btn ghost" :disabled="regenBusy" @click="regen">
              <AppIcon name="zap" :size="13" />
              {{ regenBusy ? '生成中…' : '重新生成' }}
            </button>
          </template>

          <template v-else>
            <span class="key-empty">还没有密钥 — 点「生成」自动生成</span>
            <button class="key-btn" :disabled="regenBusy" @click="regen">
              <AppIcon name="zap" :size="13" />
              {{ regenBusy ? '生成中…' : '生成接入密钥' }}
            </button>
          </template>
        </div>

        <p class="key-note">密钥由系统随机生成，不能手动填写；完整内容仅生成时显示一次。重新生成会让旧密钥立刻失效。</p>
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
              <th>模型</th>
              <th>账号</th>
              <th class="ta-r">耗时</th>
              <th>状态</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in logs" :key="r.id">
              <td class="mono">{{ fmtTime(r.createdAt) }}</td>
              <td class="mono">{{ r.model }}</td>
              <td>{{ r.accountName || '—' }}</td>
              <td class="ta-r num">{{ r.durationMs }}ms</td>
              <td><span class="tag" :class="statusTag[r.status] || 'off'">{{ statusText[r.status] || r.status }}</span></td>
            </tr>
            <tr v-if="loading"><td colspan="5" class="empty">加载中…</td></tr>
            <tr v-else-if="!logs.length"><td colspan="5" class="empty">还没有调用记录</td></tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.more-link {
  font-size: 12.5px; font-weight: 600; color: var(--ink); text-decoration: none;
  padding: 5px 12px; border-radius: 999px; background: var(--ink-soft);
  transition: background var(--dur) var(--ease), transform var(--dur) var(--ease);
}
.more-link:hover { background: rgba(79, 70, 229, 0.14); transform: translateX(2px); }

.key-panel { margin-bottom: 16px; }
.key-body { padding: 16px 20px; display: flex; flex-direction: column; gap: 10px; }

/* vivid API Key 区块：标签 + 值 + 复制/生成按钮同行 */
.key-box {
  display: flex; align-items: center; gap: 14px; flex-wrap: wrap;
  padding: 16px 18px; border-radius: 12px;
  background: linear-gradient(135deg, #f8f9ff, #f5faff); border: 1px solid #e3e7fb;
}
.key-label { font-size: 12.5px; font-weight: 700; color: var(--fg-3); flex-shrink: 0; }
.key-empty { flex: 1; font-size: 13px; color: var(--fg-3); }
.key-value { flex: 1; display: flex; align-items: center; gap: 10px; min-width: 0; }
.key-value code {
  font-size: 13px; font-weight: 600; color: var(--fg);
  font-family: 'JetBrains Mono', 'SF Mono', Consolas, monospace;
  word-break: break-all; letter-spacing: 0.02em;
}
.key-copy {
  display: inline-flex; align-items: center; gap: 5px;
  padding: 5px 11px; border: 1px solid var(--hairline); border-radius: 8px;
  background: var(--surface); color: var(--fg-2);
  font-family: inherit; font-size: 12px; font-weight: 600; cursor: pointer;
  transition: border-color 0.15s ease, color 0.15s ease; flex-shrink: 0;
}
.key-copy:hover { border-color: var(--ink); color: var(--fg); }

.key-btn {
  display: inline-flex; align-items: center; gap: 6px;
  padding: 8px 16px; border: none; border-radius: 10px;
  color: #fff; background: var(--grad-ink);
  font-family: inherit; font-size: 13px; font-weight: 700; cursor: pointer;
  box-shadow: 0 1px 3px rgba(79, 70, 229, 0.28);
  transition: transform 0.15s ease, box-shadow 0.15s ease; flex-shrink: 0;
}
.key-btn:hover:not(:disabled) { transform: translateY(-1px); box-shadow: 0 4px 14px rgba(79, 70, 229, 0.36); }
.key-btn.ghost { background: var(--surface); color: var(--fg-2); border: 1px solid var(--hairline); box-shadow: none; }
.key-btn.ghost:hover:not(:disabled) { border-color: var(--hairline-2); color: var(--fg); transform: none; box-shadow: none; }
.key-btn:disabled { opacity: 0.55; cursor: not-allowed; }

.key-note { margin: 2px 0 0; font-size: 12.5px; line-height: 1.6; color: var(--fg-3); }

</style>

