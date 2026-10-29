<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>邮箱池</h1>
        <p>导入 Outlook 凭据 · 一键注册 ChatGPT，产出的账号直接进入号池（注册走设置页的上游代理）</p>
      </div>
      <div class="head-actions">
        <button class="btn-ghost" @click="openImport"><AppIcon name="download" :size="14" />批量导入邮箱</button>
        <button v-if="!reg.on" class="btn-ink" :disabled="!counts.active || busyStart" @click="startReg">
          <AppIcon name="zap" :size="14" />{{ busyStart ? '启动中…' : `开始注册${counts.active ? `（${counts.active}）` : ''}` }}
        </button>
        <button v-else class="btn-danger" :disabled="reg.stopping" @click="stopReg">
          <AppIcon name="close" :size="14" />{{ reg.stopping ? '停止中…' : '停止注册' }}
        </button>
      </div>
    </header>

    <section class="overview">
      <div class="ov-card"><span class="ov-label">邮箱总数</span><span class="ov-num">{{ counts.total || 0 }}</span></div>
      <div class="ov-card"><span class="ov-label">可注册</span><span class="ov-num ok">{{ counts.active || 0 }}</span></div>
      <div class="ov-card"><span class="ov-label">注册中</span><span class="ov-num run">{{ reg.running || 0 }}</span></div>
      <div class="ov-card"><span class="ov-label">已产出</span><span class="ov-num">{{ counts.used || 0 }}</span></div>
      <div class="ov-card"><span class="ov-label">失效</span><span class="ov-num bad">{{ counts.disabled || 0 }}</span></div>
      <div class="ov-card workers">
        <span class="ov-label">并发</span>
        <div class="workers-box">
          <input v-model.number="workersInput" type="text" inputmode="numeric" :disabled="savingWorkers" @blur="saveWorkers" @keyup.enter="saveWorkers" />
          <span class="workers-hint">1–16</span>
        </div>
      </div>
    </section>

    <section v-if="reg.on || reg.logs.length" class="reg-panel">
      <div class="reg-head">
        <div class="reg-status">
          <span class="dot" :class="{ live: reg.on }"></span>
          <strong>{{ reg.on ? (reg.stopping ? '停止中：等待在途任务' : '注册任务进行中') : '注册任务已停止' }}</strong>
          <span class="reg-meta">本次成功 <b class="ok">{{ reg.created }}</b> · 失败 <b class="bad">{{ reg.failed }}</b> · 在途 {{ reg.running }}</span>
        </div>
        <span v-if="reg.lastErr" class="reg-err" :title="reg.lastErr">{{ reg.lastErr }}</span>
      </div>
      <div v-if="reg.logs.length" class="reg-logs">
        <div v-for="(l, i) in reg.logs.slice(0, 30)" :key="i" class="reg-log" :class="l.level">
          <span class="t">{{ l.time }}</span>
          <span v-if="l.email" class="e">{{ l.email }}</span>
          <span class="m">{{ l.message }}</span>
        </div>
      </div>
    </section>

    <section class="toolbar">
      <div class="tabs">
        <button v-for="t in statusTabs" :key="t.value" class="tab" :class="{ active: status === t.value }" @click="status = t.value">{{ t.label }}</button>
      </div>
      <div class="tools right">
        <div v-if="selected.size" class="batch">
          <span>已选 {{ selected.size }}</span>
          <button class="mini" @click="verifySelected">验证</button>
          <button class="mini" @click="resetSelected">重置</button>
          <button class="mini danger" @click="deleteSelected">删除</button>
          <button class="mini" @click="clearSelected">取消</button>
        </div>
        <label class="search"><AppIcon name="search" :size="14" /><input v-model.trim="keyword" type="text" placeholder="搜索邮箱…" /></label>
      </div>
    </section>

    <section class="table-card">
      <div class="table-wrap">
        <table>
          <thead><tr>
            <th class="chk-col"><input type="checkbox" class="chk" :checked="allSelected" title="全选本页" @change="toggleSelectAll" /></th>
            <th>邮箱</th><th>状态</th><th>号池</th><th>最近错误</th><th>更新时间</th><th class="col-op">操作</th>
          </tr></thead>
          <tbody>
            <tr v-for="o in rows" :key="o.id" :class="{ picked: selected.has(o.id) }">
              <td class="chk-col"><input type="checkbox" class="chk" :checked="selected.has(o.id)" @change="toggleSelect(o.id)" /></td>
              <td><CopyText class="mono" :text="o.email"><code>{{ o.email }}</code></CopyText></td>
              <td><span class="st" :class="o.status"><i></i>{{ statusText[o.status] || o.status }}</span></td>
              <td>
                <span v-if="o.hasAccount" class="tag ok">已入池</span>
                <span v-else class="dim">—</span>
              </td>
              <td><span class="err-cell" :title="o.lastError">{{ o.lastError || '—' }}</span></td>
              <td><span class="time-cell">{{ fmtChinaTime(o.updatedAt) }}</span></td>
              <td class="col-op">
                <button class="op" title="取件" aria-label="取件" @click="openMailBox(o)"><AppIcon name="mail" :size="14" /></button>
                <button class="op" title="验证凭据" aria-label="验证凭据" :disabled="verifying.has(o.id)" @click="verifyOne(o)"><AppIcon name="check" :size="14" /></button>
                <button class="op" title="重置为可注册" aria-label="重置" :disabled="o.status === 'active' || o.status === 'verifying'" @click="resetOne(o)"><AppIcon name="arrow" :size="14" /></button>
                <button class="op danger" title="删除" aria-label="删除" @click="del(o)"><AppIcon name="trash" :size="14" /></button>
              </td>
            </tr>
            <tr v-if="loading"><td colspan="7" class="empty">正在加载邮箱…</td></tr>
            <tr v-else-if="!rows.length"><td colspan="7" class="empty">邮箱池为空，点右上角「批量导入邮箱」粘贴 Outlook 凭据</td></tr>
          </tbody>
        </table>
      </div>
      <Pagination v-if="total > pageSize" v-model:page="page" :page-count="totalPages" :total="total" />
    </section>

    <AppModal :show="showImport" title="批量导入邮箱" width="min(680px, 100%)" @close="showImport = false">
      <label class="field">
        <span>Outlook / Microsoft 凭据<i class="req">*</i></span>
        <textarea
          v-model="importRaw"
          class="no-resize drop-area"
          rows="9"
          placeholder="每行一条，可直接拖入 txt 文件：&#10;someone@outlook.com----密码----client_id----refresh_token"
          @dragover.prevent
          @drop.prevent="onDrop"
        ></textarea>
        <span class="hint">已识别 {{ importCount }} 个邮箱 · 重复邮箱自动跳过 · 密码与 refresh_token 加密落库</span>
      </label>
      <div v-if="importResult" class="import-summary" :class="{ bad: !importResult.imported }">
        导入 {{ importResult.imported }} 条，跳过 {{ importResult.skipped }} 条
      </div>
      <template #foot>
        <button class="btn-ghost" @click="showImport = false">取消</button>
        <button class="btn-ink" :disabled="importing || !importCount" @click="doImport">{{ importing ? '导入中…' : '导入并验证' }}</button>
      </template>
    </AppModal>

    <AppModal :show="showMail" :title="mailEmail" width="min(980px, 96vw)" @close="closeMailBox">
      <div class="mail-body">
        <div class="mail-list">
          <div
            v-for="(m, i) in mails"
            :key="m.id"
            class="mail-item"
            :class="{ active: i === mailIndex }"
            @click="openMail(i)"
          >
            <div class="mi-from">{{ m.fromName || m.from }}</div>
            <div class="mi-subject">{{ m.subject || '(无主题)' }}</div>
            <div class="mi-time">{{ fmtMailTime(m.receivedAt) }}</div>
          </div>
          <div v-if="!mails.length" class="mail-empty">暂无邮件，每 3 秒自动刷新…</div>
        </div>
        <div class="mail-detail">
          <div v-if="mails[mailIndex]" class="md-meta">
            <div class="md-subject">{{ mails[mailIndex].subject || '(无主题)' }}</div>
            <div class="md-from">{{ mails[mailIndex].fromName }} &lt;{{ mails[mailIndex].from }}&gt;</div>
            <div class="md-time">{{ fmtMailTime(mails[mailIndex].receivedAt) }}</div>
          </div>
          <iframe ref="mailFrame" class="mail-frame" sandbox="" title="邮件内容" :srcdoc="mailBody"></iframe>
        </div>
      </div>
      <template #foot><span class="hint">收件箱（含垃圾箱）· 每 3 秒自动刷新</span></template>
    </AppModal>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import Pagination from '../components/Pagination.vue'
import AppIcon from '../components/AppIcon.vue'
import AppModal from '../components/AppModal.vue'
import CopyText from '../components/CopyText.vue'
import message from '../utils/message'
import { showApiError } from '../utils/apiError'
import { client } from '../api/svc'

const statusText = {
  verifying: '待验证',
  active: '可注册',
  registering: '注册中',
  used: '已产出',
  disabled: '失效',
}
const statusTabs = [
  { value: '', label: '全部' },
  { value: 'active', label: '可注册' },
  { value: 'verifying', label: '待验证' },
  { value: 'registering', label: '注册中' },
  { value: 'used', label: '已产出' },
  { value: 'disabled', label: '失效' },
]
const emptyCounts = { total: 0, active: 0, verifying: 0, registering: 0, used: 0, disabled: 0 }

const rows = ref([])
const counts = ref({ ...emptyCounts })
const loading = ref(false)
const total = ref(0)
const page = ref(1)
const pageSize = 20
const keyword = ref('')
const status = ref('')
const selected = ref(new Set())
const verifying = ref(new Set())
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const allSelected = computed(() => rows.value.length > 0 && rows.value.every(o => selected.value.has(o.id)))

const reg = ref({ on: false, stopping: false, running: 0, created: 0, failed: 0, workers: 2, lastErr: '', logs: [] })
const workersInput = ref(2)
const savingWorkers = ref(false)
const busyStart = ref(false)

const chinaFormatter = new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
function fmtChinaTime(ts) { return ts ? chinaFormatter.format(new Date(ts * 1000)).replaceAll('/', '-') : '-' }
function fmtMailTime(iso) {
  if (!iso) return ''
  return iso.replace('T', ' ').slice(5, 16)
}

function toggleSelect(id) { const next = new Set(selected.value); next.has(id) ? next.delete(id) : next.add(id); selected.value = next }
function clearSelected() { selected.value = new Set() }
function toggleSelectAll() {
  const next = new Set(selected.value)
  if (allSelected.value) rows.value.forEach(o => next.delete(o.id))
  else rows.value.forEach(o => next.add(o.id))
  selected.value = next
}

let loadingSeq = 0
async function load(silent = false) {
  const seq = ++loadingSeq
  if (!silent) { rows.value = []; loading.value = true }
  try {
    const r = await client.outlookSvc.list({
      email: keyword.value, status: status.value, page: page.value, size: pageSize,
    })
    if (seq !== loadingSeq) return
    if (r.status !== 0) { if (!silent) showApiError(r, '邮箱加载失败'); return }
    const data = r.data || { items: [], total: 0, counts: emptyCounts }
    rows.value = data.items || []
    total.value = data.total || 0
    counts.value = { ...emptyCounts, ...(data.counts || {}) }
  } catch (error) {
    if (!silent) message.error(error.message || '邮箱加载失败')
  } finally {
    if (seq === loadingSeq) loading.value = false
  }
}

watch([keyword, status], () => {
  clearSelected()
  if (page.value !== 1) page.value = 1
  else load()
})
watch(page, () => load())
watch(totalPages, () => { if (page.value > totalPages.value) page.value = 1 })

// ---- 注册任务 ----
async function loadStatus(silent = true) {
  const r = await client.regSvc.status()
  if (r.status !== 0 || !r.data) return
  const prev = reg.value
  reg.value = r.data
  workersInput.value = r.data.workers || 2
  if (prev.on !== r.data.on) await load(true)
}
let statusTimer = null
let alive = true
function startStatusPoll() {
  statusTimer = setInterval(async () => {
    if (!alive) return
    try { await loadStatus() } catch (_) { /* ignore */ }
  }, 3000)
}

async function startReg() {
  if (busyStart.value) return
  busyStart.value = true
  try {
    const r = await client.regSvc.start()
    if (r.status !== 0) return showApiError(r, '启动失败')
    reg.value = r.data
    message.success('注册任务已启动')
    await load(true)
  } catch (error) {
    message.error(error.message || '启动失败')
  } finally {
    busyStart.value = false
  }
}

async function stopReg() {
  try {
    const r = await client.regSvc.stop()
    if (r.status !== 0) return showApiError(r, '停止失败')
    reg.value = r.data
    message.info('已请求停止，等待在途任务完成')
  } catch (error) {
    message.error(error.message || '停止失败')
  }
}

async function saveWorkers() {
  const n = Math.min(16, Math.max(1, Number(workersInput.value) || 1))
  workersInput.value = n
  if (n === reg.value.workers) return
  savingWorkers.value = true
  try {
    const r = await client.regSvc.setWorkers({ workers: n })
    if (r.status !== 0) return showApiError(r, '并发保存失败')
    reg.value = r.data
    message.success(`并发已设为 ${n}`)
  } catch (error) {
    message.error(error.message || '并发保存失败')
  } finally {
    savingWorkers.value = false
  }
}

// ---- 导入 ----
const showImport = ref(false)
const importRaw = ref('')
const importing = ref(false)
const importResult = ref(null)
const importCount = computed(() => parseImportLines(importRaw.value).length)

function parseImportLines(text) {
  const items = []
  for (let line of String(text || '').split(/\r?\n/)) {
    line = line.trim()
    if (!line || line.startsWith('#')) continue
    const parts = line.split('----').map(p => p.trim())
    if (parts.length < 4 || !parts[0].includes('@') || !parts[2] || !parts[3]) continue
    items.push({ email: parts[0], password: parts[1], clientId: parts[2], refreshToken: parts[3] })
  }
  return items
}

function openImport() { importRaw.value = ''; importResult.value = null; showImport.value = true }
function onDrop(e) {
  const f = e.dataTransfer?.files?.[0]
  if (!f) return
  const reader = new FileReader()
  reader.onload = () => { importRaw.value = String(reader.result || '') }
  reader.readAsText(f)
}

async function doImport() {
  if (importing.value) return
  importing.value = true
  importResult.value = null
  try {
    const r = await client.outlookSvc.import({ raw: importRaw.value })
    if (r.status !== 0) return showApiError(r, '导入失败')
    importResult.value = r.data
    message.success(`导入 ${r.data.imported} 条，跳过 ${r.data.skipped} 条`)
    await load(true)
    if (r.data.imported > 0) {
      await verifyAll()
    }
  } catch (error) {
    message.error(error.message || '导入失败')
  } finally {
    importing.value = false
  }
}

async function verifyAll() {
  try {
    const r = await client.outlookSvc.verifyMany({ ids: [] })
    if (r.status !== 0) {
      showApiError(r, '验证失败')
    } else {
      message.success(`验证完成：有效 ${r.data.ok}，失效 ${r.data.fail}`)
    }
    await load(true)
  } catch (error) {
    message.error(error.message || '验证失败')
  }
}

// ---- 行操作 ----
function markBusy(id, on) {
  const next = new Set(verifying.value)
  on ? next.add(id) : next.delete(id)
  verifying.value = next
}
async function verifyOne(o) {
  if (verifying.value.has(o.id)) return
  markBusy(o.id, true)
  try {
    const r = await client.outlookSvc.verify({ id: o.id })
    if (r.status !== 0) showApiError(r, '验证失败')
    else message.success(`${o.email} 凭据有效`)
    await load(true)
  } catch (error) {
    message.error(error.message || '验证失败')
  } finally {
    markBusy(o.id, false)
  }
}

async function verifySelected() {
  const ids = [...selected.value]
  if (!ids.length) return
  const r = await client.outlookSvc.verifyMany({ ids })
  if (r.status !== 0) showApiError(r, '验证失败')
  else message.success(`验证完成：有效 ${r.data.ok}，失效 ${r.data.fail}`)
  clearSelected()
  await load(true)
}

async function resetOne(o) {
  const r = await client.outlookSvc.reset({ ids: [o.id] })
  if (r.status !== 0) return showApiError(r, '重置失败')
  message.success(`${o.email} 已重置为可注册`)
  await load(true)
}

async function resetSelected() {
  const ids = [...selected.value]
  if (!ids.length) return
  if (!window.confirm(`确认把选中的 ${ids.length} 个邮箱重置为可注册？`)) return
  const r = await client.outlookSvc.reset({ ids })
  if (r.status !== 0) return showApiError(r, '重置失败')
  message.success('已重置')
  clearSelected()
  await load(true)
}

async function deleteSelected() {
  const ids = [...selected.value]
  if (!ids.length) return
  if (!window.confirm(`确认删除选中的 ${ids.length} 个邮箱凭据？`)) return
  const r = await client.outlookSvc.deleteMany({ ids })
  if (r.status !== 0) return showApiError(r, '批量删除失败')
  message.success(`已删除 ${ids.length} 个邮箱`)
  clearSelected()
  await load(true)
}

async function del(o) {
  if (!window.confirm(`确认删除邮箱「${o.email}」？`)) return
  const r = await client.outlookSvc.delete({ id: o.id })
  if (r.status !== 0) return showApiError(r, '删除失败')
  message.success('已删除')
  await load(true)
}

// ---- 取件 ----
const showMail = ref(false)
const mailEmail = ref('')
const mailId = ref(0)
const mails = ref([])
const mailIndex = ref(0)
const mailBody = ref('')
const mailFrame = ref(null)
let mailTimer = null
const bodyCache = new Map()

async function openMailBox(o) {
  mailEmail.value = o.email
  mailId.value = o.id
  mails.value = []
  mailIndex.value = 0
  mailBody.value = ''
  bodyCache.clear()
  showMail.value = true
  await fetchMails()
  if (mailTimer) clearInterval(mailTimer)
  mailTimer = setInterval(fetchMails, 3000)
}

function closeMailBox() {
  showMail.value = false
  if (mailTimer) { clearInterval(mailTimer); mailTimer = null }
}

async function fetchMails() {
  if (!mailId.value || !showMail.value) return
  try {
    const r = await client.outlookSvc.mails({ id: mailId.value })
    if (r.status !== 0) return
    mails.value = r.data.items || []
    if (mailIndex.value >= mails.value.length) mailIndex.value = 0
    if (mails.value.length && !mailBody.value) await openMail(mailIndex.value, true)
  } catch (_) {
    // 轮询失败静默：凭据问题会在打开或操作时暴露
  }
}

async function openMail(i, silent = false) {
  mailIndex.value = i
  const m = mails.value[i]
  if (!m) return
  const cached = bodyCache.get(m.id)
  if (cached) { mailBody.value = cached; return }
  try {
    const r = await client.outlookSvc.body({ id: mailId.value, msgId: m.id })
    if (r.status !== 0) {
      if (!silent) showApiError(r, '正文加载失败')
      return
    }
    bodyCache.set(m.id, r.data.content)
    if (mails.value[mailIndex.value]?.id === m.id) mailBody.value = r.data.content
  } catch (error) {
    if (!silent) message.error(error.message || '正文加载失败')
  }
}

onMounted(async () => {
  await load()
  try { await loadStatus(false) } catch (_) { /* ignore */ }
  workersInput.value = reg.value.workers || 2
  startStatusPoll()
})
onBeforeUnmount(() => {
  alive = false
  if (statusTimer) clearInterval(statusTimer)
  if (mailTimer) clearInterval(mailTimer)
})
</script>

<style scoped>
.page-head{display:flex;align-items:flex-end;justify-content:space-between;margin-bottom:22px}.page-head h1{font-size:24px;font-weight:800;color:var(--fg)}.page-head p{margin-top:4px;font-size:13px;color:var(--fg-3)}
.head-actions{display:flex;align-items:center;gap:10px}
.btn-ink{display:inline-flex;align-items:center;gap:7px;padding:9px 16px;border:0;border-radius:10px;background:var(--grad-ink);color:#fff;font:700 13px inherit;cursor:pointer}.btn-ink:disabled{opacity:.5;cursor:not-allowed}.btn-ghost{padding:9px 16px;border-radius:8px;border:1px solid var(--surface-3);background:var(--surface);color:var(--fg-2);font:700 13px inherit;cursor:pointer}
.btn-danger{display:inline-flex;align-items:center;gap:7px;padding:9px 16px;border:0;border-radius:8px;background:rgba(239,68,68,.1);color:#b91c1c;font:700 13px inherit;cursor:pointer}.btn-danger:hover{background:rgba(239,68,68,.18)}.btn-danger:disabled{opacity:.5;cursor:not-allowed}
.overview{display:grid;grid-template-columns:repeat(6,minmax(0,1fr));gap:10px;margin-bottom:14px}
.ov-card{display:flex;flex-direction:column;gap:5px;padding:12px 15px;border-radius:10px;background:var(--surface);border:1px solid var(--surface-3)}
.ov-label{font-size:12px;color:var(--fg-3);font-weight:600}.ov-num{font-size:21px;font-weight:800;font-variant-numeric:tabular-nums;color:var(--fg)}.ov-num.ok{color:#059669}.ov-num.run{color:#2563eb}.ov-num.bad{color:#dc2626}
.workers-box{display:flex;align-items:center;gap:7px}.workers-box input{width:58px;padding:5px 8px;border-radius:7px;border:1px solid var(--surface-3);background:var(--bg);color:var(--fg);font:700 13px inherit;outline:0}.workers-hint{font-size:11px;color:var(--fg-3)}
.reg-panel{margin-bottom:14px;border:1px solid var(--surface-3);border-radius:10px;background:var(--surface);overflow:hidden}
.reg-head{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:11px 15px;background:var(--surface-2);border-bottom:1px solid var(--surface-3)}
.reg-status{display:flex;align-items:center;gap:9px;font-size:13px;color:var(--fg-2);min-width:0}.reg-status strong{color:var(--fg)}.reg-meta{color:var(--fg-3);font-size:12.5px}.reg-meta b.ok{color:#059669}.reg-meta b.bad{color:#dc2626}
.dot{width:8px;height:8px;border-radius:50%;background:var(--fg-faint);flex-shrink:0}.dot.live{background:#10b981;box-shadow:0 0 0 3px rgba(16,185,129,.16);animation:pulse 1.6s ease-in-out infinite}
@keyframes pulse{0%,100%{opacity:1}50%{opacity:.4}}
.reg-err{font-size:12px;color:#dc2626;max-width:48%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.reg-logs{max-height:190px;overflow-y:auto;padding:8px 0;font-family:Consolas,monospace;font-size:12px}
.reg-log{display:flex;gap:10px;padding:3px 15px;color:var(--fg-2);line-height:1.5}.reg-log .t{color:var(--fg-faint);flex-shrink:0}.reg-log .e{color:#5560e8;flex-shrink:0;max-width:230px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.reg-log .m{white-space:pre-wrap;word-break:break-word}.reg-log.error .m{color:#dc2626}.reg-log.success .m{color:#059669}.reg-log.warning .m{color:#b45309}
.toolbar{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:14px;flex-wrap:wrap}.tabs{display:flex;gap:4px;padding:4px;border-radius:8px;background:var(--surface);border:1px solid var(--surface-3);flex-wrap:wrap}.tab{padding:7px 13px;border:0;border-radius:6px;background:transparent;color:var(--fg-2);font:600 13px inherit;cursor:pointer}.tab.active{color:#fff;background:var(--grad-ink)}
.tools{display:flex;align-items:center;gap:10px}.search{display:inline-flex;align-items:center;gap:8px;padding:0 13px;height:38px;border-radius:8px;border:1px solid var(--surface-3);background:var(--surface);color:var(--fg-3)}.search input{border:0;outline:0;background:transparent;color:var(--fg);width:200px}
.batch{display:flex;align-items:center;gap:7px;font-size:12.5px;color:var(--fg-2)}.mini{padding:5px 10px;border:1px solid var(--surface-3);border-radius:6px;background:var(--surface);color:var(--fg-2);font:600 12px inherit;cursor:pointer}.mini.danger{color:#dc2626}
.table-card{border-radius:8px;background:var(--surface);border:1px solid var(--surface-3);overflow:hidden}.table-wrap{overflow-x:auto}table{width:100%;border-collapse:collapse;min-width:860px}thead th{padding:12px 14px;text-align:left;font-size:12px;color:var(--fg-3);background:var(--surface-2);border-bottom:1px solid var(--surface-3);white-space:nowrap}tbody td{padding:12px 14px;border-bottom:1px solid var(--surface-3);vertical-align:middle}.mono{font-family:Consolas,monospace;font-size:12.5px}.time-cell{font-size:12px;color:var(--fg-2);white-space:nowrap}.empty{padding:40px;text-align:center;color:var(--fg-3)}
.chk-col{width:36px;text-align:center}.chk{accent-color:#0f172a;cursor:pointer}tr.picked{background:rgba(27,26,24,.06)}
.st{display:inline-flex;align-items:center;gap:6px;padding:3px 9px;border-radius:999px;font-size:12px;font-weight:700;white-space:nowrap}.st i{width:6px;height:6px;border-radius:50%;background:currentColor}
.st.verifying{color:#b45309;background:rgba(245,158,11,.12)}.st.active{color:#059669;background:rgba(16,185,129,.12)}.st.registering{color:#2563eb;background:rgba(59,130,246,.12)}.st.used{color:#5560e8;background:rgba(85,96,232,.12)}.st.disabled{color:#dc2626;background:rgba(239,68,68,.1)}
.tag{display:inline-flex;align-items:center;padding:3px 9px;border-radius:999px;font-size:12px;font-weight:700;background:rgba(16,185,129,.12);color:#059669}.dim{color:var(--fg-faint)}
.err-cell{display:inline-block;max-width:250px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:12px;color:#b45309}
.col-op{text-align:right;white-space:nowrap}.op{display:inline-grid;place-items:center;min-width:30px;height:28px;margin-left:4px;border:0;border-radius:6px;background:var(--surface-2);color:var(--fg-2);cursor:pointer}.op:disabled{opacity:.4;cursor:not-allowed}.op.danger:hover{color:#dc2626}
.field{display:flex;flex-direction:column;gap:7px;margin-bottom:12px}.field>span{font-size:12.5px;font-weight:600;color:var(--fg-2)}.field textarea{padding:9px 12px;border-radius:8px;border:1px solid var(--surface-3);background:var(--bg);color:var(--fg);outline:0;width:100%;box-sizing:border-box;font:12px Consolas,monospace;line-height:1.55}.hint{font-size:12px;color:var(--fg-3)}.req{margin-left:2px;color:#dc2626;font-style:normal}.no-resize{resize:none}.drop-area{border-style:dashed!important}
.import-summary{padding:10px 14px;border-radius:8px;background:rgba(16,185,129,.1);color:#059669;font-size:13px;font-weight:700;margin-bottom:12px}.import-summary.bad{background:rgba(239,68,68,.08);color:#dc2626}
/* 取件 */
.mail-body{display:grid;grid-template-columns:300px 1fr;height:min(560px,60vh);min-height:420px;border:1px solid var(--surface-3);border-radius:12px;overflow:hidden}
.mail-list{overflow-y:auto;background:var(--surface-2);border-right:1px solid var(--surface-3)}
.mail-item{padding:13px 16px;border-bottom:1px solid var(--surface-3);cursor:pointer}.mail-item:hover{background:var(--surface)}.mail-item.active{background:var(--surface);border-left:3px solid #5560e8;padding-left:13px}
.mi-from{margin-bottom:3px;font-size:12px;font-weight:700;color:#5560e8;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.mi-subject{margin-bottom:4px;font-size:13px;font-weight:600;color:var(--fg);line-height:1.4;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.mi-time{font-family:Consolas,monospace;font-size:11.5px;color:var(--fg-3);white-space:nowrap}
.mail-empty{padding:40px 20px;text-align:center;font-size:13px;color:var(--fg-3)}
.mail-detail{display:flex;flex-direction:column;min-width:0;overflow:hidden}.md-meta{flex-shrink:0;padding:18px 22px;border-bottom:1px solid var(--surface-3)}.md-subject{margin-bottom:8px;font-size:16px;font-weight:800;line-height:1.35;color:var(--fg)}.md-from{margin-bottom:3px;font-size:13px;color:var(--fg-2)}.md-time{font-family:Consolas,monospace;font-size:12px;color:var(--fg-3)}
.mail-frame{flex:1;width:100%;border:none;background:#fff}
@media(max-width:1100px){.overview{grid-template-columns:repeat(3,minmax(0,1fr))}}
</style>
