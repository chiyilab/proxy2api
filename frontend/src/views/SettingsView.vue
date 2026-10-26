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

// ---- Flow 渠道（Google 视频）----
const flowCfg = ref({ engineUrl: '', engineKey: '', captchaKey: '', engineAdmin: '' })
const flowBusy = ref(false)
const flowMsg = ref<{ ok: boolean; text: string } | null>(null)
const flowState = ref<{ reachable: boolean; pushed: boolean }>({ reachable: false, pushed: false })

async function loadFlow() {
  const r = await client.flowSvc.config()
  if (r.status === 0 && r.data) {
    const d = r.data as any
    flowCfg.value = {
      engineUrl: d.engineUrl || '',
      engineKey: d.engineKey || '',
      captchaKey: d.captchaKey || '',
      engineAdmin: d.engineAdmin || '',
    }
    flowState.value = { reachable: !!d.engineReachable, pushed: !!d.captchaPushed }
  }
}

async function saveFlow() {
  flowMsg.value = null
  flowBusy.value = true
  const r = await client.flowSvc.saveConfig(flowCfg.value)
  flowBusy.value = false
  if (r.status === 0) {
    const d = (r.data || {}) as any
    flowMsg.value = { ok: true, text: '已保存' + (d.captchaPushed ? '，CapMonster key 已推送到引擎' : '') }
    flowState.value = { reachable: !!d.engineReachable, pushed: !!d.captchaPushed }
  } else {
    flowMsg.value = { ok: false, text: r.msg || '保存失败' }
  }
}


const storageText: Record<string, string> = { rustfs: 'RustFS 对象存储', sqlite: '本地 SQLite 兜底' }

async function load() {
  const r = await client.systemSvc.info()
  if (r.status === 0) info.value = r.data as SysInfo
  const pr = await client.systemSvc.getProxy()
  if (pr.status === 0 && pr.data) proxySpec.value = pr.data.proxy
  await loadFlow()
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
        <p>管理密码 · 服务信息</p>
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
            <div class="info-row"><dt>对外协议</dt><dd class="mono">/v1（vivid 兼容 · NDJSON）</dd></div>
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

      <section class="panel">
        <div class="panel-head">
          <div>
            <div class="panel-title">Flow 渠道</div>
            <div class="panel-sub">Google 视频 · reCAPTCHA 打码走 CapMonster</div>
          </div>
          <span v-if="flowState.reachable" class="engine-badge">引擎可达</span>
        </div>
        <div class="panel-body">
          <div class="field">
            <span>CapMonster Key</span>
            <input v-model="flowCfg.captchaKey" type="password" placeholder="打码 API key" />
            <span class="hint">直连模式（FLOW_DIRECT）必需；引擎模式保存后自动推送到引擎</span>
          </div>
          <div class="field">
            <span>引擎地址</span>
            <input v-model="flowCfg.engineUrl" placeholder="http://127.0.0.1:8010" />
          </div>
          <div class="field">
            <span>引擎密钥</span>
            <input v-model="flowCfg.engineKey" type="password" placeholder="flow2api api_key" />
          </div>
          <div class="field">
            <span>引擎管理员</span>
            <input v-model="flowCfg.engineAdmin" placeholder="admin" />
          </div>
          <div v-if="flowMsg" class="pw-msg" :class="{ ok: flowMsg.ok }">{{ flowMsg.text }}</div>
          <button class="btn-ink" :disabled="flowBusy" @click="saveFlow">{{ flowBusy ? '保存中…' : '保存' }}</button>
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
.engine-badge { font-size: 11px; color: var(--ok); border: 1px solid var(--ok); border-radius: 999px; padding: 2px 8px; }
</style>
