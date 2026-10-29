<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useMessage, NIcon } from 'naive-ui'
import { LockClosedOutline, ArrowForwardOutline, LayersOutline, SwapHorizontalOutline, ServerOutline } from '@vicons/ionicons5'
import { call, setSession, type ApiError } from '../api/client'
import { takeRedirect } from '../utils/redirect'
import BrandWordmark from '../components/BrandWordmark.vue'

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
    router.replace(takeRedirect() || '/dashboard')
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
          <BrandWordmark :height="30" dark />
        </div>
        <div class="brand-body">
          <h2>ChatGPT 账号池<br />统一 <em>/v1</em> 出口</h2>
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
                <span>OpenAI Images 契约，/v1/images/generations 与 edits</span>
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
        <p class="brand-foot">proxy2api · 凭据转发号池</p>
      </div>
    </aside>

    <!-- 表单栏 -->
    <main class="form-pane">
      <div class="form-card">
        <BrandWordmark :height="34" class="logo-mb" />
        <h1>欢迎回来</h1>
        <p class="form-sub">输入管理密码进入号池控制台</p>
        <form @submit.prevent="login">
          <label class="field">
            <span class="f-label">管理密码</span>
            <div class="pw-wrap">
              <n-icon :component="LockClosedOutline" :size="17" class="pw-icon" />
              <input
                v-model="password"
                type="password"
                placeholder="输入管理密码"
                autocomplete="current-password"
                autofocus
              />
            </div>
          </label>
          <button type="submit" class="login-btn" :disabled="loading || !password">
            {{ loading ? '登录中…' : '登 录' }}
            <n-icon :component="ArrowForwardOutline" :size="15" />
          </button>
        </form>
        <p class="form-foot">默认密码 admin123 · 首次登录后请尽快修改</p>
      </div>
    </main>
  </div>
</template>

<style scoped>
.login-page { min-height: 100dvh; display: flex; background: #e9e7fb; }

/* ---- 品牌栏 ---- */
.brand-pane {
  width: 44%; min-width: 420px; flex-shrink: 0;
  background:
    radial-gradient(1100px 560px at 18% -12%, rgba(107, 121, 255, 0.30), transparent 60%),
    radial-gradient(800px 420px at 92% 108%, rgba(102, 227, 205, 0.18), transparent 60%),
    radial-gradient(700px 400px at 70% 30%, rgba(255, 155, 139, 0.14), transparent 60%),
    #242143;
  color: #cdc9ec;
  display: flex;
}
.brand-inner {
  display: flex; flex-direction: column; justify-content: space-between;
  width: 100%; padding: 52px 60px 44px;
  background-image: radial-gradient(rgba(255, 255, 255, 0.055) 1px, transparent 1px);
  background-size: 24px 24px;
}
.brand-top { display: flex; align-items: center; gap: 12px; }
.brand-body h2 {
  margin: 0 0 14px; font-size: 34px; line-height: 1.25; font-weight: 700;
  letter-spacing: -0.02em; color: #f0eeff;
}
.brand-body h2 em { font-style: normal; color: #9aa4ff; }
.brand-desc { margin: 0 0 36px; font-size: 14.5px; line-height: 1.7; color: #a5a0cc; max-width: 400px; }
.feature-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 20px; }
.feature-list li { display: flex; align-items: flex-start; gap: 14px; }
.feature-list .n-icon { margin-top: 2px; color: #9aa4ff; flex-shrink: 0; }
.feature-list strong { display: block; font-size: 14px; font-weight: 600; color: #e4e1f8; margin-bottom: 2px; }
.feature-list span { font-size: 13px; color: #8d89b3; }
.brand-foot { margin: 0; font-size: 12.5px; color: #7d79a3; }

/* ---- 表单栏 ---- */
.form-pane {
  flex: 1; display: flex; align-items: center; justify-content: center;
  padding: 24px;
  background:
    radial-gradient(900px 500px at 110% -10%, rgba(107, 121, 255, 0.14), transparent 60%),
    radial-gradient(700px 500px at -10% 110%, rgba(102, 227, 205, 0.14), transparent 60%),
    radial-gradient(rgba(36, 33, 67, 0.05) 1px, transparent 1px),
    var(--bg);
  background-size: auto, 22px 22px, auto;
}
.form-card {
  width: 100%; max-width: 400px;
  padding: 36px 36px 28px;
  border-radius: 20px;
  background: var(--glass-surface);
  border: 1px solid var(--glass-border);
  backdrop-filter: blur(var(--glass-blur)) saturate(160%);
  -webkit-backdrop-filter: blur(var(--glass-blur)) saturate(160%);
  box-shadow: var(--shadow-lg);
  animation: rise 0.25s ease-out;
}
@keyframes rise { from { opacity: 0; transform: translateY(8px); } to { opacity: 1; transform: none; } }

.form-card h1 { margin: 0 0 6px; font-size: 24px; font-weight: 700; letter-spacing: -0.02em; color: var(--fg); }
.form-sub { margin: 0 0 26px; font-size: 13.5px; color: var(--fg-3); }

.field { display: flex; flex-direction: column; gap: 7px; margin-bottom: 16px; }
.f-label { font-size: 12px; font-weight: 600; color: var(--fg-3); }

.pw-wrap { position: relative; }
.pw-icon { position: absolute; left: 14px; top: 50%; transform: translateY(-50%); color: var(--fg-faint); pointer-events: none; }
.pw-wrap input {
  width: 100%; box-sizing: border-box; height: 46px;
  padding: 0 14px 0 40px; border-radius: 12px;
  border: 1px solid var(--hairline-2); background: var(--glass-surface-2);
  font-size: 14px; font-family: var(--font); color: var(--fg);
  transition: border-color 0.15s, box-shadow 0.15s, background 0.15s;
}
.pw-wrap input::placeholder { color: var(--fg-faint); }
.pw-wrap input:focus { outline: none; border-color: var(--ink); background: var(--hover); box-shadow: 0 0 0 3px var(--ink-soft); }

.login-btn {
  width: 100%; height: 46px; border: 0; border-radius: 12px;
  background: var(--grad-ink); color: #fff;
  font-size: 14.5px; font-weight: 650; letter-spacing: 0.06em; font-family: var(--font);
  cursor: pointer; display: flex; align-items: center; justify-content: center; gap: 8px;
  box-shadow: 0 6px 20px rgba(85, 96, 232, 0.4);
  transition: all 0.18s var(--ease);
}
.login-btn:hover:not(:disabled) { transform: translateY(-1px); box-shadow: 0 10px 28px rgba(85, 96, 232, 0.5); filter: brightness(1.06); }
.login-btn:active:not(:disabled) { transform: scale(0.98); }
.login-btn:disabled { opacity: 0.7; cursor: not-allowed; }

.form-foot { margin: 20px 0 0; text-align: center; font-size: 12px; color: var(--fg-3); }

/* ---- Logo ---- */
.logo-mb { margin-bottom: 20px; }

@media (max-width: 860px) { .brand-pane { display: none; } }
@media (prefers-reduced-motion: reduce) { .form-box { animation: none; } }
</style>
