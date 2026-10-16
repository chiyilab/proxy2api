<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { client } from '../api/svc'
import AppIcon from '../components/AppIcon.vue'

interface SysInfo { storage: string; models: number; accounts: number; version: string; startedAt: string }

const info = ref<SysInfo | null>(null)
const pw = ref({ old: '', next: '', confirm: '' })
const busy = ref(false)
const pwMsg = ref<{ ok: boolean; text: string } | null>(null)

const storageText: Record<string, string> = { rustfs: 'RustFS 对象存储', sqlite: '本地 SQLite 兜底' }

async function load() {
  const r = await client.systemSvc.info()
  if (r.status === 0) info.value = r.data as SysInfo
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
</style>
