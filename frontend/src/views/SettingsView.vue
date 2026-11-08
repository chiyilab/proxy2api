<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { client } from '../api/svc'
import AppIcon from '../components/AppIcon.vue'

interface SysInfo { storage: string; models: number; accounts: number; version: string; startedAt: string }
interface ProxyTest { spec: string; resolved: string; exitIp: string; latencyMs: number }

const info = ref<SysInfo | null>(null)
const pw = ref({ old: '', next: '', confirm: '' })
const busy = ref(false)
const pwMsg = ref<{ ok: boolean; text: string } | null>(null)

// ---- 上游代理 ----
const proxySpec = ref('')
const proxyBusy = ref(false)
const proxyTesting = ref(false)
const proxyMsg = ref<{ ok: boolean; text: string } | null>(null)
const proxyTest = ref<ProxyTest | null>(null)

// ---- 计费余额 ----
interface Billing { balanceCents: number; priceCents: number }
const billing = ref<Billing | null>(null)
const topUpYuan = ref('')
const priceCents = ref(1)
const billingBusy = ref(false)
const billingMsg = ref<{ ok: boolean; text: string } | null>(null)

const storageText: Record<string, string> = { rustfs: 'RustFS 对象存储', sqlite: '本地 SQLite 兜底' }

async function load() {
  const r = await client.systemSvc.info()
  if (r.status === 0) info.value = r.data as SysInfo
  const pr = await client.systemSvc.getProxy()
  if (pr.status === 0 && pr.data) proxySpec.value = pr.data.proxy
  await loadBilling()
}

async function loadBilling() {
  const r = await client.systemSvc.billing()
  if (r.status === 0 && r.data) {
    billing.value = r.data
    priceCents.value = r.data.priceCents
  }
}

async function topUp() {
  billingMsg.value = null
  const cents = Math.round(Number(topUpYuan.value) * 100)
  if (!Number.isFinite(cents) || cents <= 0) {
    billingMsg.value = { ok: false, text: '请输入有效的充值金额' }
    return
  }
  billingBusy.value = true
  const r = await client.systemSvc.topUp({ amountCents: cents })
  billingBusy.value = false
  if (r.status === 0 && r.data) {
    billing.value = r.data
    topUpYuan.value = ''
    billingMsg.value = { ok: true, text: `已充值 ¥${(cents / 100).toFixed(2)}` }
  } else {
    billingMsg.value = { ok: false, text: r.msg || '充值失败' }
  }
}

async function savePrice() {
  billingMsg.value = null
  const cents = Math.round(Number(priceCents.value))
  if (!Number.isFinite(cents) || cents < 0) {
    billingMsg.value = { ok: false, text: '单价必须是非负整数（分）' }
    return
  }
  billingBusy.value = true
  const r = await client.systemSvc.saveBillingPrice({ priceCents: cents })
  billingBusy.value = false
  if (r.status === 0 && r.data) {
    billing.value = r.data
    priceCents.value = r.data.priceCents
    billingMsg.value = { ok: true, text: '单价已保存，下次调用生效' }
  } else {
    billingMsg.value = { ok: false, text: r.msg || '保存失败' }
  }
}

async function saveProxy() {
  proxyMsg.value = null
  proxyBusy.value = true
  const r = await client.systemSvc.saveProxy({ proxy: proxySpec.value.trim() })
  proxyBusy.value = false
  proxyMsg.value = r.status === 0
    ? { ok: true, text: '已保存，下次调用生效' }
    : { ok: false, text: r.msg || '保存失败' }
}

async function testProxy() {
  proxyMsg.value = null
  proxyTest.value = null
  proxyTesting.value = true
  const r = await client.systemSvc.testProxy({ proxy: proxySpec.value.trim() })
  proxyTesting.value = false
  if (r.status === 0 && r.data) {
    proxyTest.value = r.data
  } else {
    proxyMsg.value = { ok: false, text: r.msg || '测试失败' }
  }
}

async function changePw() {
  pwMsg.value = null
  if (pw.value.next !== pw.value.confirm) {
    pwMsg.value = { ok: false, text: '两次输入的新密码不一致' }
    return
  }
  busy.value = true
  const r = await client.authSvc.changePassword({ old: pw.value.old, new: pw.value.next })
  busy.value = false
  if (r.status === 0) {
    pwMsg.value = { ok: true, text: '密码已更新，下次登录生效' }
    pw.value = { old: '', next: '', confirm: '' }
  } else {
    pwMsg.value = { ok: false, text: r.msg || '修改失败' }
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>系统设置</h1>
        <p>管理密码 · 计费余额 · 服务信息</p>
      </div>
    </header>

    <div class="settings-grid">
      <section class="panel">
        <div class="panel-head">
          <div>
            <div class="panel-title">修改管理密码</div>
            <div class="panel-sub">单管理员制 · 修改后下次登录生效，已登录会话不中断</div>
          </div>
        </div>
        <div class="panel-body">
          <div class="field">
            <span>当前密码<i class="req">*</i></span>
            <input v-model="pw.old" type="password" autocomplete="current-password" />
          </div>
          <div class="field">
            <span>新密码<i class="req">*</i></span>
            <input v-model="pw.next" type="password" autocomplete="new-password" />
            <span class="hint">至少 8 位</span>
          </div>
          <div class="field">
            <span>确认新密码<i class="req">*</i></span>
            <input v-model="pw.confirm" type="password" autocomplete="new-password" @keyup.enter="changePw" />
          </div>
          <div v-if="pwMsg" class="pw-msg" :class="{ ok: pwMsg.ok }">{{ pwMsg.text }}</div>
          <button class="btn-ink" :disabled="busy || !pw.old || !pw.next" @click="changePw">
            {{ busy ? '保存中…' : '更新密码' }}
          </button>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <div>
            <div class="panel-title">计费余额</div>
            <div class="panel-sub">按张预扣 · 生成失败自动退回</div>
          </div>
        </div>
        <div class="panel-body">
          <dl class="info-list">
            <div class="info-row">
              <dt>当前余额</dt>
              <dd class="mono">¥ {{ ((billing?.balanceCents ?? 0) / 100).toFixed(2) }}</dd>
            </div>
            <div class="info-row">
              <dt>生成单价</dt>
              <dd>{{ billing?.priceCents ?? 1 }} 分 / 张</dd>
            </div>
          </dl>
          <div class="field">
            <span>充值金额（元）</span>
            <input v-model="topUpYuan" inputmode="decimal" placeholder="如 10.00" @keyup.enter="topUp" />
            <span class="hint">每成功生成 1 张图扣 {{ billing?.priceCents ?? 1 }} 分，余额不足时接口返回 429</span>
          </div>
          <div class="field">
            <span>生成单价（分 / 张）</span>
            <input v-model.number="priceCents" type="number" min="0" step="1" />
            <span class="hint">0 = 不收费；修改后下次调用生效</span>
          </div>
          <div v-if="billingMsg" class="pw-msg" :class="{ ok: billingMsg.ok }">{{ billingMsg.text }}</div>
          <div class="btn-row">
            <button class="btn-ink" :disabled="billingBusy || !topUpYuan" @click="topUp">
              {{ billingBusy ? '处理中…' : '充值' }}
            </button>
            <button class="btn-ghost" :disabled="billingBusy" @click="savePrice">保存单价</button>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <div>
            <div class="panel-title">服务信息</div>
            <div class="panel-sub">当前运行环境</div>
          </div>
          <button class="btn-ghost" @click="load"><AppIcon name="arrow" :size="13" />刷新</button>
        </div>
        <div class="panel-body">
          <dl class="info-list">
            <div class="info-row"><dt>版本</dt><dd class="mono">{{ info?.version ?? '—' }}</dd></div>
            <div class="info-row"><dt>启动时间</dt><dd class="mono">{{ info?.startedAt ?? '—' }}</dd></div>
            <div class="info-row"><dt>存储后端</dt><dd>{{ info ? storageText[info.storage] : '—' }}</dd></div>
            <div class="info-row"><dt>池内账号</dt><dd class="num">{{ info?.accounts ?? '—' }}</dd></div>
            <div class="info-row"><dt>模型目录</dt><dd class="num">{{ info?.models ?? '—' }}</dd></div>
            <div class="info-row"><dt>对外协议</dt><dd class="mono">/v1（OpenAI Images）</dd></div>
            <div class="info-row"><dt>转发上游</dt><dd class="mono">chatgpt.com/backend-api</dd></div>
          </dl>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <div>
            <div class="panel-title">上游代理</div>
            <div class="panel-sub">仅生成请求走代理 · 探测 / 配额 / 下载均直连</div>
          </div>
        </div>
        <div class="panel-body">
          <div class="field">
            <span>代理地址</span>
            <input v-model="proxySpec" placeholder="留空直连" />
            <span class="hint">
              格式：<code class="mono">http://[user:pass@]host:port</code>，支持账密认证<br />
              网关实际是 socks5 端点也没关系——自动识别协议，照填即可
            </span>
          </div>
          <div v-if="proxyTest" class="proxy-result">
            <div class="info-row"><dt>出口 IP</dt><dd class="mono">{{ proxyTest.exitIp || '—' }}</dd></div>
            <div class="info-row"><dt>耗时</dt><dd class="mono">{{ proxyTest.latencyMs }}ms</dd></div>
            <div v-if="proxyTest.resolved" class="info-row"><dt>实际代理</dt><dd class="mono">{{ proxyTest.resolved }}</dd></div>
          </div>
          <div v-if="proxyMsg" class="pw-msg" :class="{ ok: proxyMsg.ok }">{{ proxyMsg.text }}</div>
          <div class="btn-row">
            <button class="btn-ink" :disabled="proxyBusy" @click="saveProxy">{{ proxyBusy ? '保存中…' : '保存' }}</button>
            <button class="btn-ghost" :disabled="proxyTesting" @click="testProxy">{{ proxyTesting ? '测试中…' : '测试' }}</button>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.settings-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(380px, 1fr)); gap: 16px; }
.panel-body { padding: 18px 20px; }
.pw-msg { font-size: 12.5px; margin-bottom: 12px; padding: 8px 12px; border-radius: 8px; background: var(--err-bg); color: var(--err); }
.pw-msg.ok { background: var(--ok-bg); color: var(--ok); }
.info-list { margin: 0; }
.info-row {
  display: flex; align-items: center; gap: 12px;
  padding: 10px 0; border-bottom: 1px solid var(--hairline);
}
.info-row:last-child { border-bottom: 0; }
.info-row dt { width: 88px; flex-shrink: 0; font-size: 12.5px; color: var(--fg-3); }
.info-row dd { margin: 0; font-size: 13px; color: var(--fg); }
.btn-row { display: flex; gap: 10px; }
.proxy-result { margin-bottom: 12px; border: 1px solid var(--hairline); border-radius: 10px; padding: 4px 14px; }
.proxy-result .info-row dt { width: 64px; }
</style>
