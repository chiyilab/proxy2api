<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NIcon, NAvatar, NDropdown } from 'naive-ui'
import {
  GridOutline,
  LayersOutline,
  MailOutline,
  CubeOutline,
  DocumentTextOutline,
  SettingsOutline,
  LogOutOutline,
  PersonCircleOutline,
  ChevronDownOutline,
} from '@vicons/ionicons5'

import { call, clearSession, getUser } from '../api/client'
import { client } from '../api/svc'
import BrandWordmark from '../components/BrandWordmark.vue'

const route = useRoute()
const router = useRouter()
const user = getUser()

const renderIcon = (icon: unknown) => () => h(NIcon, { size: 18 }, { default: () => h(icon as never) })

const navItems = [
  { label: '仪表盘', key: 'dashboard', icon: GridOutline },
  { label: '号池', key: 'pool', icon: LayersOutline },
  { label: '邮箱', key: 'outlooks', icon: MailOutline },
  { label: '模型', key: 'models', icon: CubeOutline },
  { label: '日志', key: 'logs', icon: DocumentTextOutline },
  { label: '设置', key: 'settings', icon: SettingsOutline },
]

const activeIndex = computed(() => {
  const idx = navItems.findIndex((item) => route.name === item.key)
  return idx === -1 ? 0 : idx
})

const userOptions = [
  { label: '个人资料', key: 'profile', icon: renderIcon(PersonCircleOutline) },
  { type: 'divider', key: 'd1' },
  { label: '退出登录', key: 'logout', icon: renderIcon(LogOutOutline) },
]

function go(key: string) {
  if (route.name !== key) router.push({ name: key })
}

async function onUserSelect(key: string) {
  if (key === 'logout') {
    try {
      await call('AuthSvc', 'Logout')
    } catch {
      // 会话可能已过期，本地照常登出
    }
    clearSession()
    router.push('/login')
  }
}

// ---- 授权卡密：5s 轮询状态,未授权全屏激活界面 ----

const licChecking = ref(true)
const licensed = ref(true)
const licMsg = ref('')
const licDomain = ref('')
const licExpiresAt = ref(0)
const licCard = ref('')
const cardInput = ref('')
const activating = ref(false)
const activateError = ref('')
let licTimer: ReturnType<typeof setInterval> | undefined

async function refreshLicense() {
  const res = await client.licenseSvc.status()
  licChecking.value = false
  if (res.status === 0 && res.data) {
    licensed.value = res.data.licensed
    licMsg.value = res.data.msg
    licDomain.value = res.data.domain
    licExpiresAt.value = res.data.expiresAt
    licCard.value = res.data.card
  }
}

const expiresText = computed(() =>
  licExpiresAt.value > 0 ? new Date(licExpiresAt.value * 1000).toLocaleString('zh-CN') : '永久',
)

async function onActivate() {
  if (!cardInput.value.trim() || activating.value) return
  activating.value = true
  activateError.value = ''
  const res = await client.licenseSvc.activate({ card: cardInput.value.trim() })
  activating.value = false
  if (res.status === 0 && res.data?.licensed) {
    licensed.value = true
    licMsg.value = res.data.msg
    licCard.value = res.data.card
    cardInput.value = ''
    void refreshLicense()
  } else {
    activateError.value = res.msg || res.message || '激活失败'
  }
}

onMounted(() => {
  void refreshLicense()
  licTimer = setInterval(refreshLicense, 5000)
})
onUnmounted(() => clearInterval(licTimer))
</script>

<template>
  <div class="shell">
    <div class="bg-decor" aria-hidden="true">
      <span class="blob b1"></span>
      <span class="blob b2"></span>
      <span class="blob b3"></span>
      <span class="blob b4"></span>
    </div>

    <header class="topbar">
      <div class="topbar-inner">
        <div class="brand">
          <BrandWordmark :height="28" />
          <span class="brand-tag">ADMIN</span>
        </div>
        <div class="topbar-right">
          <span class="crumb">{{ route.meta.title ?? '' }}</span>
          <n-dropdown :options="userOptions" trigger="click" @select="onUserSelect">
            <div class="user-chip">
              <n-avatar round :size="28" color="#5560e8">A</n-avatar>
              <div class="user-meta">
                <span class="user-name">{{ user?.username ?? 'admin' }}</span>
                <span class="user-role">管理员</span>
              </div>
              <n-icon :size="12" color="#6f6c96"><ChevronDownOutline /></n-icon>
            </div>
          </n-dropdown>
        </div>
      </div>
    </header>

    <main class="page-content">
      <router-view v-slot="{ Component }">
        <transition name="page-fade" mode="out-in">
          <component :is="Component" />
        </transition>
      </router-view>
    </main>

    <nav class="dock-wrap">
      <div class="dock" :style="{ '--dock-index': activeIndex }">
        <span class="dock-pill" aria-hidden="true"></span>
        <button
          v-for="(item, idx) in navItems"
          :key="item.key"
          type="button"
          class="dock-item"
          :class="{ active: activeIndex === idx }"
          :aria-current="activeIndex === idx ? 'page' : undefined"
          @click="go(item.key)"
        >
          <n-icon class="dock-icon" :size="20"><component :is="item.icon" /></n-icon>
          <span class="dock-label">{{ item.label }}</span>
        </button>
      </div>
    </nav>

    <!-- 授权未激活/失效:全屏激活界面 -->
    <div v-if="!licChecking && !licensed" class="lic-overlay">
      <div class="lic-card">
        <div class="lic-brand"><BrandWordmark :height="30" /></div>
        <h2 class="lic-title">服务未授权</h2>
        <p class="lic-sub">
          {{ licMsg || '请输入卡密激活服务' }}
          <template v-if="licDomain"> · 绑定域名 {{ licDomain }}</template>
        </p>

        <div class="lic-field">
          <input
            v-model="cardInput"
            class="lic-input"
            placeholder="XXXX-XXXX-XXXX-XXXX"
            spellcheck="false"
            @keyup.enter="onActivate"
          />
        </div>
        <p v-if="activateError" class="lic-error">{{ activateError }}</p>
        <button class="lic-btn" :disabled="activating || !cardInput.trim()" @click="onActivate">
          {{ activating ? '校验中…' : '激活' }}
        </button>
        <p v-if="licCard" class="lic-meta">已绑卡密 {{ licCard }} · 到期 {{ expiresText }}</p>
        <p class="lic-meta dim">每 5 秒自动复查授权状态</p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.shell {
  min-height: 100dvh;
  display: flex;
  flex-direction: column;
  padding-bottom: 108px;
  position: relative;
  overflow-x: hidden;
}

/* ── 背景光晕（配色板：长春花蓝 / 薄荷 / 珊瑚） ── */
.bg-decor {
  position: fixed;
  inset: 0;
  pointer-events: none;
  z-index: 0;
  overflow: hidden;
}
.blob {
  position: absolute;
  border-radius: 50%;
  filter: blur(60px);
  opacity: 0.55;
}
.b1 {
  width: 480px; height: 480px; left: -140px; top: -80px;
  background: radial-gradient(circle, rgba(107, 121, 255, 0.5), transparent 68%);
}
.b2 {
  width: 420px; height: 420px; right: -110px; top: 12%;
  background: radial-gradient(circle, rgba(102, 227, 205, 0.45), transparent 68%);
}
.b3 {
  width: 380px; height: 380px; left: 34%; bottom: -140px;
  background: radial-gradient(circle, rgba(255, 155, 139, 0.4), transparent 68%);
}
.b4 {
  width: 340px; height: 340px; right: 22%; bottom: 6%;
  background: radial-gradient(circle, rgba(138, 147, 255, 0.35), transparent 68%);
}

/* ── 顶部玻璃栏 ── */
.topbar {
  position: sticky;
  top: 0;
  z-index: 20;
  background: rgba(233, 231, 251, 0.55);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  border-bottom: 1px solid var(--hairline);
}
.topbar-inner {
  width: min(100%, 1480px);
  margin: 0 auto;
  padding: 12px 26px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.brand { display: flex; align-items: center; gap: 10px; }
.brand-tag {
  font-size: 9.5px; font-weight: 700; letter-spacing: 0.14em;
  color: var(--info); background: var(--info-bg);
  padding: 3px 9px 2px; border-radius: 999px;
}
.topbar-right { display: flex; align-items: center; gap: 14px; }
.crumb { font-size: 13px; font-weight: 600; color: var(--fg-3); }
.user-chip {
  display: flex; align-items: center; gap: 10px; cursor: pointer;
  padding: 5px 12px 5px 5px; border-radius: 999px;
  border: 1px solid var(--glass-border);
  background: var(--glass-surface-2);
  backdrop-filter: blur(var(--glass-blur));
  transition: all var(--dur) var(--ease);
  box-shadow: var(--shadow-sm);
}
.user-chip:hover { border-color: var(--hairline-2); box-shadow: var(--shadow-md); background: var(--hover); }
.user-meta { display: flex; flex-direction: column; line-height: 1.2; }
.user-name { font-size: 13px; font-weight: 600; color: var(--fg); }
.user-role { font-size: 10.5px; color: var(--fg-3); }

.page-content {
  position: relative;
  z-index: 1;
  flex: 1;
  width: min(100%, 1480px);
  margin: 0 auto;
  padding: 26px 26px 20px;
}

.page-fade-enter-active,
.page-fade-leave-active {
  transition: opacity var(--dur) var(--ease), transform var(--dur) var(--ease);
}
.page-fade-enter-from { opacity: 0; transform: translateY(10px); }
.page-fade-leave-to { opacity: 0; transform: translateY(-6px); }

/* ── 底部 Dock ── */
.dock-wrap {
  position: fixed;
  left: 0; right: 0; bottom: 0;
  display: flex;
  justify-content: center;
  padding: 0 16px max(16px, env(safe-area-inset-bottom));
  z-index: 30;
  pointer-events: none;
}
.dock-wrap::before {
  content: '';
  position: absolute;
  left: 0; right: 0; bottom: 0;
  height: 120px;
  background: linear-gradient(180deg, rgba(233, 231, 251, 0) 0%, rgba(233, 231, 251, 0.78) 55%, rgba(233, 231, 251, 0.96) 100%);
  pointer-events: none;
}
.dock {
  --dock-item-w: 64px;
  --dock-gap: 2px;
  --dock-pad: 7px;
  width: min(100%, calc(var(--dock-item-w) * 5 + var(--dock-gap) * 4 + var(--dock-pad) * 2));
  position: relative;
  display: flex;
  gap: var(--dock-gap);
  padding: var(--dock-pad);
  background: rgba(255, 255, 255, 0.55);
  backdrop-filter: blur(28px) saturate(190%);
  -webkit-backdrop-filter: blur(28px) saturate(190%);
  border-radius: 24px;
  box-shadow:
    0 20px 48px -14px rgba(71, 54, 120, 0.32),
    0 2px 6px rgba(71, 54, 120, 0.06),
    inset 0 1px 0 rgba(255, 255, 255, 0.9);
  border: 1px solid var(--glass-border);
  pointer-events: auto;
}
.dock-pill {
  position: absolute;
  top: var(--dock-pad);
  left: var(--dock-pad);
  width: var(--dock-item-w);
  height: 54px;
  border-radius: 17px;
  background: var(--grad-ink);
  box-shadow: 0 10px 22px -6px rgba(85, 96, 232, 0.5);
  transform: translateX(calc(var(--dock-index) * (var(--dock-item-w) + var(--dock-gap))));
  transition: transform 0.38s var(--ease);
}
.dock-item {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  width: var(--dock-item-w);
  height: 54px;
  gap: 3px;
  padding: 0;
  border: none;
  border-radius: 17px;
  background: transparent;
  font-family: inherit;
  cursor: pointer;
  color: var(--fg-3);
  transition: color var(--dur) var(--ease);
}
.dock-item:hover:not(.active) { color: var(--ink); }
.dock-item.active { color: #fff; }
.dock-item:focus-visible { outline: 2px solid var(--ring); outline-offset: 2px; }
.dock-icon { transition: transform 0.3s cubic-bezier(0.34, 1.4, 0.5, 1); }
.dock-item.active .dock-icon {
  transform: translateY(-1px) scale(1.1);
  filter: drop-shadow(0 2px 4px rgba(0, 0, 0, 0.18));
}
.dock-item:hover:not(.active) .dock-icon { transform: translateY(-2px) scale(1.05); }
.dock-label { font-size: 10px; font-weight: 650; letter-spacing: 0.04em; opacity: 0.85; }
.dock-item.active .dock-label { opacity: 1; }

@media (max-width: 960px) {
  .page-content { padding: 20px 16px 16px; }
}
@media (max-width: 560px) {
  .shell { padding-bottom: 96px; }
  .page-content { padding: 18px 12px 14px; }
  .topbar-inner { padding: 10px 16px; }
  .crumb { display: none; }
  .user-meta { display: none; }
  .user-chip { padding: 5px; }
  .dock-wrap { padding-left: 8px; padding-right: 8px; }
  .dock {
    --dock-item-w: clamp(54px, calc((100vw - 36px) / 5), 64px);
    --dock-gap: 0px;
    --dock-pad: 5px;
    width: 100%;
    justify-content: space-between;
  }
  .dock-pill { width: var(--dock-item-w); height: 52px; }
  .dock-item { width: var(--dock-item-w); height: 52px; }
  .dock-icon { font-size: 18px; }
}

/* ── 授权激活浮层 ── */
.lic-overlay {
  position: fixed; inset: 0; z-index: 1000;
  background:
    radial-gradient(900px 500px at 80% 0%, rgba(107, 121, 255, 0.25), transparent 60%),
    radial-gradient(700px 500px at 10% 100%, rgba(102, 227, 205, 0.2), transparent 60%),
    #e9e7fb;
  display: flex; align-items: center; justify-content: center;
}
.lic-card {
  width: 380px; padding: 36px 32px; border-radius: 24px;
  background: var(--glass-surface); border: 1px solid var(--glass-border);
  backdrop-filter: blur(var(--glass-blur)) saturate(160%);
  -webkit-backdrop-filter: blur(var(--glass-blur)) saturate(160%);
  box-shadow: var(--glass-shadow); text-align: center;
}
.lic-brand { display: flex; justify-content: center; margin-bottom: 18px; }
.lic-title { font-size: 19px; font-weight: 700; color: var(--fg); margin: 0 0 6px; }
.lic-sub { font-size: 12.5px; color: var(--fg-3); margin: 0 0 20px; }
.lic-input {
  width: 100%; box-sizing: border-box; padding: 11px 14px;
  border: 1px solid var(--hairline-2); border-radius: 12px;
  font-size: 14px; letter-spacing: 0.08em; text-align: center;
  background: var(--glass-surface-2); color: var(--fg); outline: none;
  transition: border-color var(--dur) var(--ease), box-shadow var(--dur) var(--ease);
}
.lic-input:focus { border-color: var(--ink); box-shadow: 0 0 0 3px var(--ink-soft); }
.lic-error { font-size: 12px; color: var(--err); margin: 8px 0 0; }
.lic-btn {
  width: 100%; margin-top: 14px; padding: 11px 0;
  border: none; border-radius: 12px; cursor: pointer;
  background: var(--grad-ink); color: #fff;
  font-size: 14px; font-weight: 600; letter-spacing: 0.05em;
  box-shadow: 0 6px 20px rgba(85, 96, 232, 0.4);
  transition: opacity var(--dur) var(--ease), transform 0.1s var(--ease);
}
.lic-btn:hover:not(:disabled) { opacity: 0.92; }
.lic-btn:active:not(:disabled) { transform: scale(0.98); }
.lic-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.lic-meta { font-size: 11.5px; color: var(--fg-3); margin: 12px 0 0; }
.lic-meta.dim { color: var(--fg-faint); margin-top: 4px; }

@media (prefers-reduced-motion: reduce) {
  .dock-pill, .dock-icon, .page-fade-enter-active, .page-fade-leave-active { transition: none; }
}
</style>
