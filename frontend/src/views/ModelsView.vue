<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { client } from '../api/svc'
import AppIcon from '../components/AppIcon.vue'
import AppModal from '../components/AppModal.vue'

interface ModelPrice { quality: string; price: number }
interface ModelRow {
  id: number; publicName: string; upstreamModel: string; provider?: string
  kind: string; qualities: string[]
  durationMode: string; durationMin: number; durationMax: number; durationOptions: number[]
  refImageMax: number; refVideoMax: number; refAudioMax: number
  refVideoSeconds: number; refAudioSeconds: number
  prices: ModelPrice[]; successCount: number; enabled: boolean
}

const rows = ref<ModelRow[]>([])
const loading = ref(true)
const pending = new Set<number>()
const kind = ref('')

const tabs = [
  { key: '', label: '全部' },
  { key: 'image', label: '图像' },
  { key: 'video', label: '视频' },
  { key: 'text', label: '文本' },
]
const kindText: Record<string, string> = { image: '图像', video: '视频', text: '文本' }

const filtered = computed(() => rows.value.filter((m) => !kind.value || m.kind === kind.value))

async function load() {
  loading.value = true
  const r = await client.modelSvc.adminList()
  if (r.status === 0) rows.value = (r.data as ModelRow[]) ?? []
  loading.value = false
}

async function toggle(m: ModelRow) {
  if (pending.has(m.id)) return
  pending.add(m.id)
  m.enabled = !m.enabled // 乐观更新，失败回滚
  const r = await client.modelSvc.save({ id: m.id, enabled: m.enabled })
  if (r.status !== 0) m.enabled = !m.enabled
  pending.delete(m.id)
}

async function del(m: ModelRow) {
  if (!confirm(`删除模型「${m.publicName}」？下架中的调用会立即失败。`)) return
  const r = await client.modelSvc.delete({ id: m.id })
  if (r.status === 0) rows.value = rows.value.filter((x) => x.id !== m.id)
}

// ---- 模型测试：只收提示词，走真实调度但不进调用日志 ----

interface TestResult { kind: string; result: string; account: string; durationMs: number }

const testing = ref<ModelRow | null>(null)
const testPrompt = ref('')
const testBusy = ref(false)
const testResult = ref<TestResult | null>(null)
const testError = ref('')

function openTest(m: ModelRow) {
  testing.value = m
  testPrompt.value = ''
  testResult.value = null
  testError.value = ''
}

async function runTest() {
  if (!testing.value || !testPrompt.value.trim() || testBusy.value) return
  testBusy.value = true
  testResult.value = null
  testError.value = ''
  const r = await client.modelSvc.test({ id: testing.value.id, prompt: testPrompt.value.trim() })
  testBusy.value = false
  if (r.status === 0 && r.data) {
    testResult.value = r.data
  } else {
    testError.value = r.msg || '测试失败'
  }
}

function fmtTestMs(ms: number) {
  return ms >= 1000 ? (ms / 1000).toFixed(1) + 's' : ms + 'ms'
}

function durationText(m: ModelRow) {
  if (m.durationMode === 'options') return (m.durationOptions || []).join(' / ') + ' s'
  if (m.durationMode === 'range') return `${m.durationMin}-${m.durationMax} s`
  if (m.durationMode === 'fixed') return `${m.durationMin} s`
  return '—'
}

function cfgTags(m: ModelRow) {
  const t: string[] = []
  for (const q of m.qualities || []) t.push(q)
  if (m.kind === 'video' && m.durationMode && m.durationMode !== 'none') t.push(durationText(m))
  if (m.refImageMax > 0) t.push(`图×${m.refImageMax}`)
  if (m.refVideoMax > 0) t.push(`视×${m.refVideoMax}${m.refVideoSeconds ? ` ${m.refVideoSeconds}s` : ''}`)
  if (m.refAudioMax > 0) t.push(`音×${m.refAudioMax}${m.refAudioSeconds ? ` ${m.refAudioSeconds}s` : ''}`)
  return t
}

onMounted(load)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>模型管理</h1>
        <p>内置模型目录 · 上架即可被 /v1 调用 · 默认未上架</p>
      </div>
    </header>

    <section class="toolbar">
      <div class="tabs">
        <button v-for="t in tabs" :key="t.key" class="tab" :class="{ active: kind === t.key }" @click="kind = t.key">{{ t.label }}</button>
      </div>
    </section>

    <section class="table-card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>模型</th>
              <th>类型</th>
              <th>规格</th>
              <th class="ta-r">成功次数</th>
              <th>状态</th>
              <th class="col-op">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in filtered" :key="m.id">
              <td>
                <code class="mono model-code">{{ m.publicName }}</code>
                <span v-if="m.provider !== 'aistudio'" class="sub mono">{{ m.upstreamModel }}</span>
                <span v-else class="sub" style="color:#b45309">AI Studio</span>
              </td>
              <td><span class="tag" :class="m.kind">{{ kindText[m.kind] || m.kind }}</span></td>
              <td>
                <div class="chips">
                  <span v-for="t in cfgTags(m)" :key="t" class="cfg-tag">{{ t }}</span>
                  <span v-if="!cfgTags(m).length" class="dim">-</span>
                </div>
              </td>
              <td class="ta-r"><span class="num">{{ (m.successCount || 0).toLocaleString() }}</span></td>
              <td>
                <button class="switch" :class="{ on: m.enabled }" :aria-label="m.enabled ? '点击下架' : '点击上架'" @click="toggle(m)">
                  <i></i>
                </button>
              </td>
              <td class="col-op">
                <button class="op" title="测试" aria-label="测试" @click="openTest(m)"><AppIcon name="zap" :size="14" /></button>
                <button class="op danger" title="删除" aria-label="删除" @click="del(m)"><AppIcon name="trash" :size="14" /></button>
              </td>
            </tr>
            <tr v-if="loading">
              <td colspan="6" class="empty">正在加载模型…</td>
            </tr>
            <tr v-else-if="!filtered.length">
              <td colspan="6" class="empty">模型目录为空</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <AppModal :show="!!testing" :title="`测试 ${testing?.publicName ?? ''}`" @close="testing = null">
      <label class="field">
        <span>提示词</span>
        <textarea v-model="testPrompt" class="no-resize" rows="4" placeholder="输入提示词…"></textarea>
      </label>
      <div v-if="testBusy" class="test-state">生成中…图像模型约需 30-60 秒</div>
      <div v-if="testError" class="test-err">{{ testError }}</div>
      <div v-if="testResult" class="test-result">
        <img v-if="testResult.kind !== 'text'" :src="testResult.result" alt="测试结果" />
        <pre v-else>{{ testResult.result }}</pre>
        <div class="test-meta">{{ testResult.account }} · {{ fmtTestMs(testResult.durationMs) }}</div>
      </div>
      <template #foot>
        <button class="btn-ink" :disabled="testBusy || !testPrompt.trim()" @click="runTest">
          {{ testBusy ? '生成中…' : '开始测试' }}
        </button>
      </template>
    </AppModal>
  </div>
</template>

<style scoped>
.model-code { font-size: 13px; font-weight: 600; color: var(--fg); }
.test-state { font-size: 13px; color: var(--fg-3); }
.test-err { padding: 10px 12px; border-radius: 8px; background: rgba(239,68,68,.08); color: #dc2626; font-size: 12.5px; word-break: break-all; }
.test-result img { max-width: 100%; border-radius: 10px; display: block; }
.test-result pre { margin: 0; padding: 10px 12px; border-radius: 8px; background: var(--surface-2); font-size: 12.5px; white-space: pre-wrap; word-break: break-word; max-height: 260px; overflow-y: auto; }
.test-meta { margin-top: 8px; font-size: 12px; color: var(--fg-3); }
</style>
