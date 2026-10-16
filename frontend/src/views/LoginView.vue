<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useMessage, NIcon } from 'naive-ui'
import { LockClosedOutline, ArrowForwardOutline, LayersOutline, SwapHorizontalOutline, ServerOutline } from '@vicons/ionicons5'
import { call, setSession, type ApiError } from '../api/client'

const router = useRouter()
const message = useMessage()
const loading = ref(false)
const password = ref('')

interface SessionView {
  token: string
  username: string
  role: string
  expiresAt: string
}

async function login() {
  if (!password.value) {
    message.warning('请输入管理密码')
    return
  }
  loading.value = true
  try {
    const s = await call<SessionView>('AuthSvc', 'Login', { password: password.value })
    setSession(s.token, { username: s.username, role: s.role })
    router.push('/dashboard')
  } catch (e) {
    message.error((e as ApiError).msg ?? '登录失败')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-page">
    <!-- 品牌栏：深墨色 + 暖光斑 + 点阵 -->
    <aside class="brand-pane">
      <div class="brand-inner">
        <div class="brand-top">
          <div class="logo-mark">V2</div>
          <span class="brand-name">vivid2api</span>
        </div>
        <div class="brand-body">
          <h2>ChatGPT 账号池<br />统一 /v1 出口</h2>
          <p class="brand-desc">把多个 ChatGPT 凭据池化成一个标准接入点——选号、重传、转发全部自动完成。</p>
          <ul class="feature-list">
            <li>
              <n-icon :component="LayersOutline" :size="18" />
              <div>
                <strong>池化调度</strong>
                <span>权重 + 占用率挑号，单点失败自动降级</span>
              </div>
            </li>
            <li>
              <n-icon :component="SwapHorizontalOutline" :size="18" />
              <div>
                <strong>协议同构</strong>
                <span>vivid /v1 契约，NDJSON 流逐行返回</span>
              </div>
            </li>
            <li>
              <n-icon :component="ServerOutline" :size="18" />
              <div>
                <strong>素材签名链路</strong>
                <span>HMAC 短链直传，存储不外暴露</span>
              </div>
            </li>
          </ul>
        </div>
        <p class="brand-foot">vivid2api · 凭据转发号池</p>
      </div>
    </aside>

    <!-- 表单栏 -->
    <main class="form-pane">
      <div class="form-box">
        <div class="form-head">
          <div class="logo-mark sm">V2</div>
          <h1>欢迎回来</h1>
          <p>输入管理密码进入号池控制台</p>
        </div>
        <form @submit.prevent="login">
          <div class="pw-wrap">
            <n-icon :component="LockClosedOutline" :size="17" class="pw-icon" />
            <input
              v-model="password"
              type="password"
              placeholder="管理密码"
              autocomplete="current-password"
              autofocus
            />
          </div>
          <button type="submit" class="login-btn" :disabled="loading || !password">
            {{ loading ? '登录中…' : '登录控制台' }}
            <n-icon :component="ArrowForwardOutline" :size="15" />
          </button>
        </form>
        <p class="form-foot">默认密码 admin123 · 首次登录后请尽快修改</p>
      </div>
    </main>
  </div>
</template>

<style scoped>
.login-page { min-height: 100dvh; display: flex; background: var(--surface); }

/* ---- 品牌栏 ---- */
.brand-pane {
  width: 44%; min-width: 420px; flex-shrink: 0;
  background:
    radial-gradient(1100px 560px at 18% -12%, rgba(214, 196, 160, 0.16), transparent 60%),
    radial-gradient(800px 420px at 92% 108%, rgba(180, 130, 90, 0.14), transparent 60%),
    #14120f;
  color: #d9d4cb;
  display: flex;
}
.brand-inner {
  display: flex; flex-direction: column; justify-content: space-between;
  width: 100%; padding: 52px 60px 44px;
  background-image: radial-gradient(rgba(255, 255, 255, 0.055) 1px, transparent 1px);
  background-size: 24px 24px;
}
.brand-top { display: flex; align-items: center; gap: 12px; }
.brand-name { font-size: 17px; font-weight: 650; letter-spacing: -0.01em; color: #f0ece4; }
.brand-body h2 {
  margin: 0 0 14px; font-size: 34px; line-height: 1.25; font-weight: 700;
  letter-spacing: -0.02em; color: #f6f2ea;
}
.brand-desc { margin: 0 0 36px; font-size: 14.5px; line-height: 1.7; color: #9a937f; max-width: 400px; }
.feature-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 20px; }
.feature-list li { display: flex; align-items: flex-start; gap: 14px; }
.feature-list .n-icon { margin-top: 2px; color: #cfc5b0; flex-shrink: 0; }
.feature-list strong { display: block; font-size: 14px; font-weight: 600; color: #e8e2d5; margin-bottom: 2px; }
.feature-list span { font-size: 13px; color: #8a8375; }
.brand-foot { margin: 0; font-size: 12.5px; color: #6e685c; }

/* ---- 表单栏 ---- */
.form-pane {
  flex: 1; display: flex; align-items: center; justify-content: center;
  background: var(--bg); padding: 24px;
}
.form-box { width: 100%; max-width: 360px; animation: rise 0.25s ease-out; }
@keyframes rise { from { opacity: 0; transform: translateY(8px); } to { opacity: 1; transform: none; } }
.form-head { margin-bottom: 28px; }
.form-head h1 { margin: 0 0 6px; font-size: 24px; font-weight: 700; letter-spacing: -0.02em; color: var(--fg); }
.form-head p { margin: 0; font-size: 13.5px; color: var(--fg-3); }

.pw-wrap { position: relative; margin-bottom: 14px; }
.pw-icon { position: absolute; left: 14px; top: 50%; transform: translateY(-50%); color: var(--fg-3); pointer-events: none; }
.pw-wrap input {
  width: 100%; box-sizing: border-box; height: 46px;
  padding: 0 14px 0 40px; border-radius: 12px;
  border: 1px solid var(--hairline-2); background: var(--surface);
  font-size: 14px; font-family: var(--font); color: var(--fg);
  transition: border-color 0.15s, box-shadow 0.15s;
}
.pw-wrap input:focus { outline: none; border-color: var(--ink); box-shadow: 0 0 0 3px var(--ink-soft); }

.login-btn {
  width: 100%; height: 46px; border: 0; border-radius: 12px;
  background: var(--grad-ink); color: #f5f3ef;
  font-size: 14.5px; font-weight: 650; font-family: var(--font);
  cursor: pointer; display: flex; align-items: center; justify-content: center; gap: 8px;
  box-shadow: 0 2px 10px rgba(23, 21, 17, 0.3);
  transition: all 0.18s var(--ease);
}
.login-btn:hover:not(:disabled) { transform: translateY(-1px); box-shadow: 0 6px 20px rgba(23, 21, 17, 0.35); }
.login-btn:active:not(:disabled) { transform: scale(0.98); }
.login-btn:disabled { opacity: 0.55; cursor: not-allowed; }

.form-foot { margin: 20px 0 0; text-align: center; font-size: 12px; color: var(--fg-3); }

/* ---- Logo ---- */
.logo-mark {
  width: 36px; height: 36px; border-radius: 10px;
  background: var(--grad-ink); color: #f5f3ef;
  font-size: 13px; font-weight: 700; letter-spacing: 0.02em;
  display: flex; align-items: center; justify-content: center; flex-shrink: 0;
  box-shadow: 0 2px 8px rgba(23, 21, 17, 0.3);
}
.logo-mark.sm { width: 46px; height: 46px; border-radius: 12px; font-size: 16px; margin-bottom: 20px; }

@media (max-width: 860px) { .brand-pane { display: none; } }
@media (prefers-reduced-motion: reduce) { .form-box { animation: none; } }
</style>
