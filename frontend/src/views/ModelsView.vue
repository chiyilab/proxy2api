<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { client } from '../api/svc'
import AppIcon from '../components/AppIcon.vue'

interface ModelPrice { quality: string; price: number }
interface ModelRow {
  id: number; publicName: string; upstreamModel: string
  kind: string; qualities: string[]
  durationMode: string; durationMin: number; durationMax: number; durationOptions: number[]
  refImageMax: number; refVideoMax: number; refAudioMax: number
  refVideoSeconds: number; refAudioSeconds: number
  prices: ModelPrice[]; successCount: number; enabled: boolean
}

const rows = ref<ModelRow[]>([])
const loading = ref(true)
const busy = ref(false)
const kind = ref('')
const editing = ref<ModelRow | null>(null)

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
  busy.value = true
  const r = await client.modelSvc.save({ id: m.id, enabled: !m.enabled })
  busy.value = false
  if (r.status === 0) m.enabled = !m.enabled
}

async function del(m: ModelRow) {
  if (!confirm(`删除模型「${m.publicName}」？下架中的调用会立即失败。`)) return
  const r = await client.modelSvc.delete({ id: m.id })
  if (r.status === 0) rows.value = rows.value.filter((x) => x.id !== m.id)
}

function openEdit(m: ModelRow) {
  editing.value = { ...m }
}

async function save() {
  const m = editing.value
  if (!m) return
  busy.value = true
  const r = await client.modelSvc.save({ id: m.id, enabled: m.enabled })
  busy.value = false
  if (r.status === 0) {
    const row = rows.value.find((x) => x.id === m.id)
    if (row) row.enabled = m.enabled
    editing.value = null
  }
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
                <span class="sub mono">{{ m.upstreamModel }}</span>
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
                <button class="switch" :class="{ on: m.enabled }" :disabled="busy" :aria-label="m.enabled ? '点击下架' : '点击上架'" @click="toggle(m)">
                  <i></i>
                </button>
              </td>
              <td class="col-op">
                <button class="op" title="编辑" aria-label="编辑" @click="openEdit(m)"><AppIcon name="pen" :size="14" /></button>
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

    <!-- 编辑：规格来自内置目录只读，仅上下架 -->
    <Teleport to="body">
      <div v-if="editing" class="m-mask" @click.self="editing = null">
        <div class="m-box">
          <div class="m-head">
            <h2>编辑模型</h2>
            <button class="m-x" aria-label="关闭" @click="editing = null"><AppIcon name="close" :size="16" /></button>
          </div>
          <div class="field"><span>模型</span><div class="fixed-value mono">{{ editing.publicName }}</div></div>

          <div class="param-card">
            <div class="param-head">
              <span class="tag" :class="editing.kind">{{ kindText[editing.kind] }}</span>
              <span class="param-channel mono">{{ editing.upstreamModel }}</span>
              <span class="param-ro">内置参数，不可改</span>
            </div>
            <div class="param-grid">
              <span class="pl">档位</span>
              <div class="chips"><span v-for="q in editing.qualities" :key="q" class="ro-chip">{{ q }}</span></div>
              <template v-if="editing.kind === 'video'">
                <span class="pl">时长</span>
                <div class="chips"><span class="ro-chip">{{ durationText(editing) }}</span></div>
              </template>
              <span class="pl">参考素材</span>
              <div class="chips">
                <template v-if="editing.refImageMax > 0 || editing.refVideoMax > 0 || editing.refAudioMax > 0">
                  <span v-if="editing.refImageMax > 0" class="ro-chip">图片 {{ editing.refImageMax }}</span>
                  <span v-if="editing.refVideoMax > 0" class="ro-chip">视频 {{ editing.refVideoMax }}<template v-if="editing.refVideoSeconds"> · {{ editing.refVideoSeconds }}s</template></span>
                  <span v-if="editing.refAudioMax > 0" class="ro-chip">音频 {{ editing.refAudioMax }}<template v-if="editing.refAudioSeconds"> · {{ editing.refAudioSeconds }}s</template></span>
                </template>
                <span v-else class="ro-chip">不支持</span>
              </div>
            </div>
          </div>

          <div class="field">
            <span>状态</span>
            <div class="field-control">
              <button type="button" class="switch" :class="{ on: editing.enabled }" @click="editing.enabled = !editing.enabled"><i></i></button>
              <span class="hint">{{ editing.enabled ? '上架 — 可被 /v1 调用' : '下架 — 调用返回模型未开放' }}</span>
            </div>
          </div>

          <div class="m-foot">
            <button class="btn-ghost" @click="editing = null">取消</button>
            <button class="btn-ink" :disabled="busy" @click="save">{{ busy ? '保存中…' : '保存' }}</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.model-code { font-size: 13px; font-weight: 600; color: var(--fg); }

/* 弹层（本项目无 AppModal 的统一样式，用内联轻量版） */
.m-mask {
  position: fixed; inset: 0; z-index: 100;
  background: rgba(23, 21, 17, 0.42); backdrop-filter: blur(3px);
  display: flex; align-items: center; justify-content: center; padding: 20px;
}
.m-box {
  width: min(560px, 100%); background: var(--surface);
  border-radius: var(--radius-lg); box-shadow: var(--shadow-lg); padding: 20px 22px;
}
.m-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 18px; }
.m-head h2 { margin: 0; font-size: 16px; font-weight: 700; color: var(--fg); }
.m-x {
  width: 30px; height: 30px; border-radius: 8px; border: 0; background: transparent;
  color: var(--fg-3); cursor: pointer; display: flex; align-items: center; justify-content: center;
}
.m-x:hover { background: var(--hover); color: var(--fg); }
.m-foot { display: flex; justify-content: flex-end; gap: 10px; margin-top: 8px; }
</style>
