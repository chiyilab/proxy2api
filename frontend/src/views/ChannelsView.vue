<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>账号池</h1>
        <p>ChatGPT 渠道账号 · 凭据直转 chatgpt.com · 最新在前</p>
      </div>
      <div class="head-actions">
        <button v-if="selected.size" class="btn-danger" @click="delSelected"><AppIcon name="trash" :size="14" />删除选中（{{ selected.size }}）</button>
        <button class="btn-ink" @click="openAdd"><AppIcon name="plus" :size="14" />添加账号</button>
      </div>
    </header>

    <section class="toolbar">
      <div class="tabs">
        <button v-for="t in providerTabs" :key="t.value" class="tab" :class="{ active: provider === t.value }" @click="provider = t.value">{{ t.label }}</button>
      </div>
      <div class="tools right">
        <FilterSelect v-model="st" :options="statusOptions" />
        <label class="search"><AppIcon name="search" :size="14" /><input v-model.trim="keyword" type="text" placeholder="搜索账号名…" /></label>
      </div>
    </section>


    <section class="table-card">
      <div class="table-wrap">
        <table>
          <thead><tr>
            <th class="chk-col"><input type="checkbox" class="chk" :checked="allSelected" title="全选本页" @change="toggleSelectAll" /></th><th>账号</th><th>供应商</th><th>权重</th><th>并发</th><th class="ta-r">运行中</th><th class="ta-r">成功次数</th><th class="ta-r">失败次数</th>
            <th>状态</th><th>额度</th><th>调用</th><th>创建时间</th><th>最后调用</th><th class="col-op">操作</th>
          </tr></thead>
          <tbody>
            <tr v-for="a in paged" :key="a.id" :class="{ picked: selected.has(a.id) }">
              <td class="chk-col"><input type="checkbox" class="chk" :checked="selected.has(a.id)" @change="toggleSelect(a.id)" /></td>
              <td><CopyText class="mono" :text="a.name"><code>{{ a.name }}</code></CopyText></td>
              <td><span class="tag" :class="a.provider">{{ providerText[a.provider] || a.provider }}</span></td>
              <td><span class="num">{{ a.weight }}</span></td>
              <td><span class="num">{{ a.concurrency }}</span></td>
              <td class="ta-r"><span class="num" :class="{ run: a.runningCount > 0 }">{{ a.runningCount || 0 }}</span></td>
              <td class="ta-r"><span class="num">{{ (a.successCount || 0).toLocaleString() }}</span></td>
              <td class="ta-r"><span class="num bad">{{ (a.failedCount || 0).toLocaleString() }}</span></td>
              <td>
                <span class="st has-tip" :class="rowStatus(a)">
                  <i></i>{{ statusText[rowStatus(a)] || rowStatus(a) }}
                  <span class="tip">{{ a.note || statusTip(a) }}</span>
                </span>
              </td>
              <td>
                <div v-if="a.quotaRemaining != null" class="quota-cell"><span class="quota-num">{{ a.quotaRemaining }}</span><span v-if="a.status === 'limited' && a.quotaResetAt" class="quota-reset">{{ fmtChinaTime(a.quotaResetAt) }} 恢复</span></div>
                <span v-else class="quota-unknown">—</span>
              </td>

              <td>
                <button class="switch has-tip" :class="{ on: rowStatus(a) === 'normal' && a.active }" :disabled="rowStatus(a) !== 'normal' || busy" @click="toggle(a)">
                  <span class="track"><i></i></span>
                  <span class="tip">{{ accountToggleTitle(a) }}</span>
                </button>
              </td>
              <td><span class="time-cell">{{ fmtChinaTime(a.createdAt) }}</span></td>
              <td><span class="time-cell" :class="{ dim: !a.lastUsedAt }">{{ a.lastUsedAt ? fmtChinaTime(a.lastUsedAt) : '未调用' }}</span></td>
              <td class="col-op">
                <button class="op" title="编辑" aria-label="编辑" @click="openEdit(a)"><AppIcon name="pen" :size="14" /></button>
                <button class="op danger" title="删除" aria-label="删除" @click="del(a)"><AppIcon name="trash" :size="14" /></button>
              </td>
            </tr>
            <tr v-if="loading"><td colspan="14" class="empty">正在加载账号…</td></tr>
            <tr v-else-if="!paged.length"><td colspan="14" class="empty">没有账号，点右上角「添加账号」导入</td></tr>
          </tbody>
        </table>
      </div>
      <Pagination v-if="total > pageSize" v-model:page="page" :page-count="totalPages" :total="total" />
    </section>

    <AppModal :show="showAdd" title="添加账号" @close="closeAdd">
      <div v-if="importSummary" class="import-summary" :class="{ bad: !importSummary.imported }">识别到 {{ importSummary.imported }} 个 {{ providerText[addForm.provider] }} 账号<template v-if="importSummary.skipped">，跳过 {{ importSummary.skipped }} 条</template></div>
      <div class="field"><span>供应商</span><div class="provider-options"><button v-for="p in addProviders" :key="p.value" :class="{ active: addForm.provider === p.value }" @click="addForm.provider = p.value; reRecognize()">{{ p.label }}</button></div></div>
      <label class="field">
        <span>凭据（可多行批量）<i class="req">*</i></span>
        <textarea v-model="addForm.credential" class="no-resize" :readonly="credentialLocked" @input="scheduleRecognition" @paste="scheduleRecognition" rows="6" :placeholder="credentialPlaceholder"></textarea>
        <span class="hint">{{ credentialHint }}</span>
        <span v-if="recognizing" class="hint">正在识别…</span>
        <span v-else-if="credentialLocked" class="hint locked">已识别并锁定（有效 {{ importStats.valid }} 条 · 无效 {{ importStats.invalid }} 条），修改请点「重新识别」<button type="button" class="re-recognize" :disabled="recognizing" @click="reRecognize">重新识别</button></span>
        <span v-else-if="importStats" class="hint">有效 {{ importStats.valid }} 条 · 无效 {{ importStats.invalid }} 条</span>
      </label>
      <div class="field-row">
        <label class="field"><span>权重<i class="req">*</i></span><input v-model.number="addForm.weight" type="text" inputmode="numeric" @input="sanitizeInt" @blur="snapInt" /></label>
        <label class="field"><span>并发数<i class="req">*</i></span><input v-model.number="addForm.concurrency" type="text" inputmode="numeric" @input="sanitizeInt" @blur="snapInt" /></label>
      </div>
      <template #foot><button class="btn-ghost" @click="closeAdd">取消</button><button class="btn-ink" :disabled="adding || recognizing || !importStats || importStats.valid === 0 || !!importSummary" @click="add">{{ adding ? '提交中…' : (importSummary ? '已提交' : '添加') }}</button></template>
    </AppModal>

    <AppModal :show="!!editing" title="编辑账号" @close="editing = null">
      <template v-if="editing"><label class="field"><span>账号名<i class="req">*</i></span><input v-model.trim="editing.name" type="text" maxlength="64" /></label><div class="field-row"><label class="field"><span>权重<i class="req">*</i></span><input v-model.number="editing.weight" type="text" inputmode="numeric" @input="sanitizeInt" @blur="snapInt" /></label><label class="field"><span>并发数<i class="req">*</i></span><input v-model.number="editing.concurrency" type="text" inputmode="numeric" @input="sanitizeInt" @blur="snapInt" /></label></div></template>
      <template #foot><button class="btn-ghost" @click="editing = null">取消</button><button class="btn-ink" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存' }}</button></template>
    </AppModal>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import Pagination from '../components/Pagination.vue'
import FilterSelect from '../components/FilterSelect.vue'
import AppIcon from '../components/AppIcon.vue'
import AppModal from '../components/AppModal.vue'
import message from '../utils/message'
import { sanitizeInt, snapInt } from '../utils/intInput'
import { showApiError } from '../utils/apiError'
import { client } from '../api/svc'
import CopyText from '../components/CopyText.vue'

// 展示态：openai 额度为 0 显示"限额"（等日重置自动恢复）；其余非正常状态
// 一律按失败呈现。库里 status 可能是 normal（本地计数减到 0 不再翻状态），
// 展示层统一收口，避免出现"正常 + 0 额度"这种自相矛盾的行。
function rowStatus(a) {
  if (a.status === 'normal' && (a.provider === 'openai' || a.provider === 'adobe') && a.quotaRemaining === 0) return 'limited'
  return a.status
}
const statusText = { importing: '导入中', normal: '正常', failed: '失败', limited: '限额' }
const chinaFormatter = new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
function fmtChinaTime(ts) { return ts ? chinaFormatter.format(new Date(ts * 1000)).replaceAll('/', '-') : '-' }
function formatPoints(value) { return value == null ? '—' : Number(value).toLocaleString() }

const accounts = ref([]), loading = ref(false), adding = ref(false), saving = ref(false), busy = ref(false), deletingBatch = ref(false)
const selected = ref(new Set())
const keyword = ref(''), showAdd = ref(false), importSummary = ref(null), editing = ref(null)
const addForm = ref({ provider: 'openai', credential: '', weight: 1, concurrency: 1 })
let watchTimer = null
const seenImporting = new Set()
const credentialLocked = computed(() => !recognizing.value && importStats.value != null && importStats.value.valid > 0)
function reRecognize() { importStats.value = null; importSummary.value = null; scheduleRecognition() }


const providerText = { openai: 'OpenAI', aistudio: 'AI Studio', adobe: 'Adobe' }
const providerTabs = [
  { value: '', label: '全部' },
  { value: 'openai', label: 'OpenAI' },
  { value: 'aistudio', label: 'AI Studio' },
  { value: 'adobe', label: 'Adobe' },
]
const addProviders = [
  { value: 'openai', label: 'OpenAI（ChatGPT）' },
  { value: 'aistudio', label: 'AI Studio（Google Cookie）' },
  { value: 'adobe', label: 'Adobe（Firefly Cookie）' },
]
const credentialPlaceholder = computed(() => ({
  aistudio: '每行一条 Google Cookie（浏览器 F12 复制 aistudio.google.com 的 Cookie 头）',
  adobe: '每行一条：Adobe Cookie（含 ims_sid）或 邮箱----密码----msClient----msRefresh',
}[addForm.value.provider] || '每行一个 OpenAI JWT'))
const credentialHint = computed(() => ({
  aistudio: '每行一条完整 Cookie 头（需含 SAPISID）；导入后自动探测权益层，凭据密文存储不回显。',
  adobe: '每行一条完整 Cookie 头（必须含 ims_sid）或邮箱密码行 email----password----msclient----msrefresh（MFA 需 Outlook refresh_token）；导入后自动登录探测，凭据密文存储不回显。',
}[addForm.value.provider] || '每行一个 JWT；不符合规则的行不会提交。导入时自动校验会话并同步额度，凭据密文存储不回显。'))
const provider = ref('')
const st = ref("")
const page = ref(1)
const pageSize = 20
const total = ref(0)
// 服务端分页：过滤条件由后端完成，前端只展示当前页
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const paged = computed(() => accounts.value)
const pageSelected = computed(() => paged.value.filter(a => selected.value.has(a.id)))
const allSelected = computed(() => paged.value.length > 0 && pageSelected.value.length === paged.value.length)
function toggleSelect(id) { const next = new Set(selected.value); next.has(id) ? next.delete(id) : next.add(id); selected.value = next }
function toggleSelectAll() {
  const next = new Set(selected.value)
  if (allSelected.value) paged.value.forEach(a => next.delete(a.id))
  else paged.value.forEach(a => next.add(a.id))
  selected.value = next
}
const statusOptions = [
  { value: '', label: '全部' },
  { value: 'normal', label: '正常' },
  { value: 'limited', label: '限额' },
  { value: 'failed', label: '失败' },
  { value: 'importing', label: '导入中' }
]
// 筛选改变：若当前不在第 1 页，仅改 page（由 page watcher 唯一触发加载）；
// 已在第 1 页才直接加载，避免筛选一次产生两次 adminList。
watch([keyword, st, provider], () => {
  selected.value = new Set()
  if (page.value !== 1) page.value = 1
  else load()
})
// 翻页保留已选：批量删除按 id 提交，不受分页边界限制；筛选变化才清空
watch(page, () => load())
watch(totalPages, () => { if (page.value > totalPages.value) page.value = 1 })

const recognizing = ref(false)
const importStats = ref(null)
let recognizeTimer = null

function splitLines(raw) {
  return String(raw || '').replace(/\r\n/g, '\n').split('\n').map(s => s.trim()).filter(Boolean)
}

// 本地识别规则与后端 AccountSvc.recognize 逐条对齐：前端只做即时计数，
// 最终以后端 Add 校验为准。
// 合法 JWT 形状：三段非空、每段纯 base64url 字符（拒绝 "Bearer " 等前缀）、
// 第一段解出的 header 含 alg。
function validJWTShape(line) {
  const parts = String(line || '').trim().split('.')
  if (parts.length !== 3) return false
  if (!parts.every(p => p && /^[A-Za-z0-9_-]+$/.test(p))) return false
  try {
    const seg = parts[0].replace(/-/g, '+').replace(/_/g, '/')
    const bytes = Uint8Array.from(atob(seg + '='.repeat((4 - seg.length % 4) % 4)), c => c.charCodeAt(0))
    return !!JSON.parse(new TextDecoder().decode(bytes)).alg
  } catch (_) { return false }
}
function validOpenAICredential(line) {
  if (!validJWTShape(line)) return false
  const parts = String(line || '').trim().split('.')
  try {
    const seg = parts[1].replace(/-/g, '+').replace(/_/g, '/')
    const bytes = Uint8Array.from(atob(seg + '='.repeat((4 - seg.length % 4) % 4)), c => c.charCodeAt(0))
    const claims = JSON.parse(new TextDecoder().decode(bytes))
    if (claims.iss !== 'https://auth.openai.com' && claims.iss !== 'https://auth0.openai.com') return false
    if (!claims['https://api.openai.com/profile']?.email) return false
    const exp = Number(claims.exp) || 0
    return !(exp > 0 && exp <= Math.floor(Date.now() / 1000)) // exp=0 视为不过期，同后端
  } catch (_) { return false }
}

// AI Studio 凭据：一行一条 Google Cookie 头串，必须含 SAPISID 系列
function validAIStudioCredential(line) {
  const s = String(line || '')
  return s.includes('SAPISID=') || s.includes('__Secure-1PAPISID=')
}

// Adobe 凭据：Cookie 头串(必须含 ims_sid)或邮箱密码行
// email----password----msclient----msrefresh(ms 两段可选,给了才走 MFA)
function validAdobeCredential(line) {
  const s = String(line || '')
  if (s.includes('ims_sid=')) return true
  if (s.startsWith('susi|') && s.split('|').length >= 5) return true
  const parts = s.split('----')
  return parts.length >= 2 && parts.length <= 4 && parts[0].includes('@') && parts.every(p => p.trim())
}

function recognitionItems(provider, raw) {
  return splitLines(raw)
}

let recognitionSerial = 0
function recognizeImport(serial = recognitionSerial) {
  const provider = addForm.value.provider
  const raw = addForm.value.credential
  const items = recognitionItems(provider, raw)
  if (!raw.trim()) {
    if (serial === recognitionSerial) importStats.value = null
    return
  }
  const isValid = provider === 'aistudio' ? validAIStudioCredential : (provider === 'adobe' ? validAdobeCredential : validOpenAICredential)
  const validIndexes = items.reduce((acc, item, index) => { if (isValid(item)) acc.push(index); return acc }, [])
  const validIndexSet = new Set(validIndexes)
  const validItems = items.filter((_, index) => validIndexSet.has(index))
  const total = items.length || 1
  importStats.value = {
    valid: validItems.length,
    invalid: Math.max(0, total - validItems.length),
    total,
    validIndexes,
    validItems,
  }
}

function scheduleRecognition() {
  const serial = ++recognitionSerial
  recognizing.value = true
  importStats.value = null
  if (recognizeTimer) clearTimeout(recognizeTimer)
  recognizeTimer = setTimeout(async () => {
    try { await recognizeImport(serial) }
    finally { if (serial === recognitionSerial) recognizing.value = false }
  }, 180)
}

function closeStatusPoll() { if (watchTimer) { clearTimeout(watchTimer); watchTimer = null } }
// 有导入中行时 2s 静默对账（后端本地校验即刻落终态，基本一轮就完）
function syncStatusPoll() {
  closeStatusPoll()
  if (!accounts.value.some(a => a.status === 'importing')) return
  watchTimer = setTimeout(async () => {
    watchTimer = null
    if (accounts.value.some(a => a.status === 'importing')) {
      await load(true)
      syncStatusPoll()
    }
  }, 1500)
}
async function load(silent = false) {
  if (!silent) {
    accounts.value = []
    loading.value = true
  }
  try {
    const r = await client.accountSvc.adminList({ provider: provider.value, search: keyword.value, status: st.value, page: page.value, pageSize })
    if (r.status !== 0) { if (!silent) showApiError(r, '账号加载失败'); return }
    const data = r.data || { accounts: [], total: 0 }
    accounts.value = data.accounts || []
    total.value = data.total || 0
    syncStatusPoll()
  }
  catch (error) { if (!silent) message.error(error.message || '账号加载失败') } finally { loading.value = false }
}
function openAdd() { addForm.value = { provider: 'openai', credential: '', weight: 1, concurrency: 1 }; importSummary.value = null; importStats.value = null; recognizing.value = false; showAdd.value = true }
function closeAdd() { showAdd.value = false; importSummary.value = null }
async function add() {
  if (adding.value || recognizing.value) return
  if (!importStats.value || importStats.value.valid === 0) return message.error('没有可提交的有效凭据')
  const credentials = importStats.value.validItems.join('\n')
  adding.value = true
  try {
    const r = await client.accountSvc.add({ provider: addForm.value.provider, name: '', credentials, weight: Number(addForm.value.weight) || 1, concurrency: Number(addForm.value.concurrency) || 1 })
    if (r.status !== 0) return showApiError(r, '添加失败')
    const { imported = 0, skipped = 0 } = r.data || {}
    const created = (r.data && r.data.accounts) || [] // 后端无新账号时 accounts 可能是 null
    if (created.length) {
      created.forEach(a => seenImporting.add(a.id)); accounts.value.unshift(...created)
      message.success(`导入 ${imported} 个${skipped ? `，跳过 ${skipped} 个` : ''}，正在探测`)
      syncStatusPoll()
    } else {
      message.info(`没有新账号导入${skipped ? `，跳过 ${skipped} 条重复或无效凭据` : ''}`)
    }
    addForm.value.credential = ''; importStats.value = null; importSummary.value = null; showAdd.value = false
  } catch (error) { message.error(error.message || '添加失败') } finally { adding.value = false }
}
function openEdit(a) { editing.value = { ...a } }
async function save() { const e = editing.value; if (!e.name?.trim()) return message.error('账号名不能为空'); if (saving.value) return; saving.value = true; try {
  const dto = { id: e.id, name: e.name.trim(), weight: Number(e.weight) || 0, concurrency: Number(e.concurrency) || 1 }
  const r = await client.accountSvc.update(dto); if (r.status !== 0) return showApiError(r, '保存失败'); editing.value = null; await load(true) } catch (error) { message.error(error.message || '保存失败') } finally { saving.value = false } }
function statusTip(a) {
  const st = rowStatus(a)
  if (st === 'limited') return '每日额度已用完，等待恢复'
  if (st === 'failed') return '凭据不可用，请重新导入'
  if (st === 'importing') return '导入探测中'
  return '账号可用'
}
function accountToggleTitle(a) {
  const st = rowStatus(a)
  if (st === 'limited') return '额度受限，等待自动恢复'
  if (st === 'failed') return '凭据失效，请重新导入该号'
  if (st === 'importing') return '导入探测中'
  return a.active ? '点击关闭调用' : '点击开启调用'
}
async function toggle(a) { if (busy.value || rowStatus(a) !== 'normal') return; busy.value = true; a.active = !a.active; try { const r = await client.accountSvc.toggle({ id: a.id, active: a.active }); if (r.status !== 0) { a.active = !a.active; showApiError(r, '状态更新失败') } } catch (error) { a.active = !a.active; message.error(error.message || '状态更新失败') } finally { busy.value = false } }
async function delSelected() {
  const ids = [...selected.value]
  if (deletingBatch.value || !ids.length) return
  if (!window.confirm(`确认删除选中的 ${ids.length} 个账号？删除后不可恢复。`)) return
  deletingBatch.value = true
  try {
    const r = await client.accountSvc.deleteBatch({ ids })
    if (r.status !== 0) return showApiError(r, '批量删除失败')
    message.success(r.data?.message || '已删除')
    selected.value = new Set()
    await load(true)
  } catch (error) {
    message.error(error.message || '批量删除失败')
  } finally {
    deletingBatch.value = false
  }
}
async function del(a) { if (!window.confirm(`确认删除账号「${a.name}」？`)) return; try { const r = await client.accountSvc.delete({ id: a.id }); if (r.status !== 0) return showApiError(r, '删除失败'); await load(true) } catch (error) { message.error(error.message || '删除失败') } }
onMounted(() => { load() })
onBeforeUnmount(() => { closeStatusPoll() })
</script>

<style scoped>
.page-head{display:flex;align-items:flex-end;justify-content:space-between;margin-bottom:22px}.page-head h1{font-size:24px;font-weight:800;color:var(--fg)}.page-head p{margin-top:4px;font-size:13px;color:var(--fg-3)}
.head-actions{display:flex;align-items:center;gap:10px}
.btn-danger{display:inline-flex;align-items:center;gap:7px;padding:9px 16px;border:0;border-radius:8px;background:rgba(239,68,68,.1);color:#b91c1c;font:700 13px inherit;cursor:pointer}
.btn-danger:hover{background:rgba(239,68,68,.18)}
.chk-col{width:36px;text-align:center}
.chk{accent-color:#0f172a;cursor:pointer}
tr.picked{background:rgba(27, 26, 24,.06)}
.btn-ink{display:inline-flex;align-items:center;gap:7px;padding:9px 16px;border:0;border-radius:10px;background:var(--grad-ink);color:#f5f3ef;font:700 13px inherit;cursor:pointer}.btn-ink:disabled{opacity:.5;cursor:not-allowed}.btn-ghost{padding:9px 16px;border-radius:8px;border:1px solid var(--surface-3);background:var(--surface);color:var(--fg-2);font:700 13px inherit;cursor:pointer}
.toolbar{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:14px}.tabs{display:flex;gap:4px;padding:4px;border-radius:8px;background:var(--surface);border:1px solid var(--surface-3)}.tab{padding:7px 15px;border:0;border-radius:6px;background:transparent;color:var(--fg-2);font:600 13px inherit;cursor:pointer}.tab.active{color:#f5f3ef;background:var(--grad-ink)}.search{display:inline-flex;align-items:center;gap:8px;padding:0 13px;height:38px;border-radius:8px;border:1px solid var(--surface-3);background:var(--surface);color:var(--fg-3)}.search input{border:0;outline:0;background:transparent;color:var(--fg);width:200px}
.table-card{border-radius:8px;background:var(--surface);border:1px solid var(--surface-3);overflow:hidden}.table-wrap{overflow-x:auto}table{width:100%;border-collapse:collapse;min-width:1120px}thead th{padding:12px 14px;text-align:left;font-size:12px;color:var(--fg-3);background:var(--surface-2);border-bottom:1px solid var(--surface-3);white-space:nowrap}tbody td{padding:12px 14px;border-bottom:1px solid var(--surface-3);vertical-align:middle}.mono{font-family:Consolas,monospace;font-size:12.5px}.num{font-size:13px;font-weight:700;font-variant-numeric:tabular-nums}.time-cell{font-size:12px;color:var(--fg-2);white-space:nowrap}.time-cell.dim,.quota-unknown{color:var(--fg-faint)}.quota-cell{display:flex;flex-direction:column;gap:1px}.quota-num{font-size:13px;font-weight:700}.quota-num.low,.quota-reset{color:#b45309}.quota-reset{font-size:10.5px;white-space:nowrap}.ta-r{text-align:right}.num.run{color:#2563eb}.num.bad{color:#dc2626}.empty{padding:40px;text-align:center;color:var(--fg-3)}
.has-tip{position:relative}
.has-tip .tip{position:absolute;left:50%;bottom:calc(100% + 8px);transform:translateX(-50%) translateY(4px);background:#0f172a;color:#e2e8f0;font-size:12px;font-weight:500;line-height:1.45;padding:7px 10px;border-radius:8px;border:1px solid rgba(148,163,184,.22);box-shadow:0 10px 24px rgba(2,6,23,.28);white-space:normal;width:max-content;max-width:260px;opacity:0;visibility:hidden;transition:opacity .14s ease,transform .14s ease;pointer-events:none;z-index:30}
.has-tip .tip::after{content:'';position:absolute;top:100%;left:50%;transform:translateX(-50%);border:5px solid transparent;border-top-color:#0f172a}
.has-tip:hover .tip,.has-tip:focus-visible .tip{opacity:1;visibility:visible;transform:translateX(-50%) translateY(0)}
.tag,.st{display:inline-flex;align-items:center;gap:6px;padding:3px 9px;border-radius:999px;font-size:12px;font-weight:700;white-space:nowrap}.tag{background:rgba(56,189,248,.12);color:#0284c7}.st i{width:6px;height:6px;border-radius:50%;background:currentColor}.st.importing,.st.limited{color:#b45309;background:rgba(245,158,11,.12)}.st.normal{color:#059669;background:rgba(16,185,129,.12)}.st.failed{color:#dc2626;background:rgba(239,68,68,.1)}
.switch{width:38px;height:22px;border:0;background:none;padding:0;position:relative;cursor:pointer}.switch .track{display:block;width:38px;height:22px;border-radius:999px;background:var(--surface-3);position:relative;transition:.2s}.switch .track i{position:absolute;top:3px;left:3px;width:16px;height:16px;border-radius:50%;background:#fff;transition:.2s}.switch.on .track{background:var(--ink)}.switch.on .track i{transform:translateX(16px)}.switch:disabled{cursor:not-allowed}.switch:disabled .track{opacity:.45}.col-op{text-align:right;white-space:nowrap}.op{display:inline-grid;place-items:center;min-width:30px;height:28px;margin-left:4px;border:0;border-radius:6px;background:var(--surface-2);color:var(--fg-2);cursor:pointer}.op.danger:hover{color:#dc2626}
.field{display:flex;flex-direction:column;gap:7px;flex:1;margin-bottom:14px}.field>span{font-size:12.5px;font-weight:600;color:var(--fg-2)}.field input,.field textarea{padding:9px 12px;border-radius:8px;border:1px solid var(--surface-3);background:var(--bg);color:var(--fg);outline:0;width:100%;box-sizing:border-box}.field textarea{resize:vertical;line-height:1.5;font:12px Consolas,monospace}.field-row{display:flex;gap:14px}.hint{font-size:12px;color:var(--fg-3)}.field textarea.no-resize{resize:none}.hint.locked{color:#059669;font-weight:600}.re-recognize{margin-left:8px;padding:2px 10px;border:1px solid var(--surface-3);border-radius:6px;background:var(--surface);color:var(--fg-2);font:600 12px inherit;cursor:pointer}.req{margin-left:2px;color:#dc2626;font-style:normal}.fixed-value{padding:9px 12px;border-radius:8px;background:var(--surface-2);font-size:13.5px;color:var(--fg-2)}.provider-options{display:flex;gap:6px}.provider-options button{flex:1;padding:9px;border:1px solid var(--surface-3);border-radius:8px;background:var(--surface-2);color:var(--fg-2);cursor:pointer}.provider-options button.active{border-color:#0f172a;background:#0f172a;color:#fff}.import-summary{padding:10px 14px;border-radius:8px;background:rgba(16,185,129,.1);color:#059669;font-size:13px;font-weight:700;margin-bottom:14px}.import-summary.bad{background:rgba(239,68,68,.08);color:#dc2626}
.tools{display:flex;align-items:center;gap:10px}
</style>
