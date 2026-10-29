<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>账号池</h1>
        <p>ChatGPT 渠道账号 · 邮箱注册机产出 · 凭据直转 chatgpt.com · 最新在前</p>
      </div>
      <div class="head-actions">
        <button v-if="selected.size" class="btn-danger" @click="delSelected"><AppIcon name="trash" :size="14" />删除选中（{{ selected.size }}）</button>
        <button class="btn-ghost" @click="$router.push({ name: 'outlooks' })"><AppIcon name="mail" :size="14" />邮箱注册</button>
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
            <tr v-else-if="!paged.length"><td colspan="14" class="empty">没有账号，去「邮箱」页批量导入邮箱并注册，或点右上角「添加账号」</td></tr>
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
  if (a.status === 'normal' && a.provider === 'openai' && a.quotaRemaining === 0) return 'limited'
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


const providerText = { openai: 'OpenAI' }
const providerTabs = [
  { value: '', label: '全部' },
  { value: 'openai', label: 'OpenAI' },
]
const addProviders = [
  { value: 'openai', label: 'OpenAI（ChatGPT）' },
]
const credentialPlaceholder = computed(() => '账号----密码----2FA----accesstoken')
const credentialHint = computed(() => '格式：账号----密码----2FA----accesstoken。accesstoken 过期或留空时，后端自动登录换新；token 到期前 30 分钟自动刷新。凭据密文存储不回显。')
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
  // 新的登录型格式：账号----密码----2FA----accesstoken
  if (String(line || '').includes('----')) return validLoginCredential(line, true)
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

// 登录型导入：账号----密码----2FA[----accesstoken]
function validLoginCredential(line, needToken) {
  const parts = String(line || '').trim().split('----')
  if (needToken ? parts.length < 4 : parts.length < 2) return false
  const email = (parts[0] || '').trim()
  const pass = (parts[1] || '').trim()
  if (!email.includes('@') || !pass) return false
  if (needToken) {
    const token = (parts[3] || '').trim()
    // accesstoken 可留空（后端会登录换取）
    if (token && token.split('.').length !== 3) return false
  }
  return true
}

function recognitionItems(raw) {
  return splitLines(raw)
}

let recognitionSerial = 0
function recognizeImport(serial = recognitionSerial) {
  const raw = addForm.value.credential
  const items = recognitionItems(raw)
  if (!raw.trim()) {
    if (serial === recognitionSerial) importStats.value = null
    return
  }
  const isValid = validOpenAICredential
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
.chk-col { width: 40px; text-align: center; }
.chk { accent-color: var(--ink); cursor: pointer; width: 15px; height: 15px; }
tr.picked { background: var(--ink-soft) !important; }
table { min-width: 1120px; }

.search {
  display: inline-flex; align-items: center; gap: 8px; padding: 0 13px; height: 36px;
  border-radius: 9px; border: 1px solid var(--hairline-2); background: #fff; color: var(--fg-3);
  transition: border-color var(--dur) var(--ease), box-shadow var(--dur) var(--ease);
}
.search:focus-within { border-color: var(--ink); box-shadow: 0 0 0 3px var(--ring); color: var(--ink); }
.search input { border: 0; outline: 0; background: transparent; color: var(--fg); width: 200px; font-family: inherit; font-size: 13px; }
.search input::placeholder { color: var(--fg-faint); }

.num { font-size: 13px; font-weight: 650; }
.num.run { color: var(--ink); }
.num.bad { color: var(--err); }
.time-cell { font-size: 12px; color: var(--fg-2); white-space: nowrap; }
.time-cell.dim { color: var(--fg-faint); }
.quota-cell { display: flex; flex-direction: column; gap: 1px; }
.quota-num { font-size: 13px; font-weight: 700; }
.quota-reset { font-size: 10.5px; white-space: nowrap; }

.has-tip { position: relative; }
.has-tip .tip {
  position: absolute; left: 50%; bottom: calc(100% + 8px); transform: translateX(-50%) translateY(4px);
  background: rgba(24, 24, 27, 0.95); color: #f4f4f5; font-size: 12px; font-weight: 500; line-height: 1.45;
  padding: 7px 10px; border-radius: 8px; box-shadow: 0 10px 24px rgba(16, 24, 40, 0.22);
  white-space: normal; width: max-content; max-width: 260px;
  opacity: 0; visibility: hidden; transition: opacity 0.14s ease, transform 0.14s ease; pointer-events: none; z-index: 30;
}
.has-tip .tip::after { content: ''; position: absolute; top: 100%; left: 50%; transform: translateX(-50%); border: 5px solid transparent; border-top-color: rgba(24, 24, 27, 0.95); }
.has-tip:hover .tip, .has-tip:focus-visible .tip { opacity: 1; visibility: visible; transform: translateX(-50%) translateY(0); }

.tag.openai { background: var(--ok-bg); color: var(--ok); }
.st {
  display: inline-flex; align-items: center; gap: 6px; padding: 3px 10px; border-radius: 999px;
  font-size: 12px; font-weight: 650; white-space: nowrap;
}
.st i { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.st.importing i { animation: pulse-dot 1.4s ease-in-out infinite; }
.st.importing, .st.limited { color: var(--warn); background: var(--warn-bg); }
.st.normal { color: var(--ok); background: var(--ok-bg); }
.st.failed { color: var(--err); background: var(--err-bg); }

.switch { width: 38px; height: 22px; border: 0; background: none; padding: 0; position: relative; cursor: pointer; }
.switch .track { display: block; width: 38px; height: 22px; border-radius: 999px; background: #d4d4d8; position: relative; transition: 0.2s var(--ease); }
.switch .track i { position: absolute; top: 3px; left: 3px; width: 16px; height: 16px; border-radius: 50%; background: #fff; box-shadow: 0 1px 2px rgba(0, 0, 0, 0.2); transition: 0.2s var(--ease); }
.switch.on .track { background: var(--ink); }
.switch.on .track i { transform: translateX(16px); }
.switch:disabled { cursor: not-allowed; }
.switch:disabled .track { opacity: 0.45; }

.provider-options { display: flex; gap: 8px; }
.provider-options button {
  flex: 1; padding: 9px; border: 1px solid var(--hairline-2); border-radius: 9px; background: #fff;
  color: var(--fg-2); font-family: inherit; font-weight: 600; cursor: pointer; transition: all var(--dur) var(--ease);
}
.provider-options button:hover { border-color: var(--ink); color: var(--ink); }
.provider-options button.active { border-color: var(--ink); background: var(--ink-soft); color: var(--ink); box-shadow: 0 0 0 3px var(--ink-soft); }
.import-summary { padding: 10px 14px; border-radius: 9px; background: var(--ok-bg); color: var(--ok); font-size: 13px; font-weight: 650; margin-bottom: 14px; }
.import-summary.bad { background: var(--err-bg); color: var(--err); }
.re-recognize { padding: 2px 10px; border: 1px solid var(--hairline-2); border-radius: 6px; background: #fff; color: var(--fg-2); font: 600 12px inherit; cursor: pointer; text-decoration: none; }
.hint.locked { color: var(--ok); font-weight: 600; }
</style>