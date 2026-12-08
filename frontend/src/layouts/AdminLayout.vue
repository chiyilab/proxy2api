<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NIcon } from 'naive-ui'
import {
  GridOutline,
  LayersOutline,
  MailOutline,
  CubeOutline,
  DocumentTextOutline,
  BarChartOutline,
  SettingsOutline,
  LogOutOutline,
} from '@vicons/ionicons5'

import { call, clearSession } from '../api/client'
import BrandWordmark from '../components/BrandWordmark.vue'

const route = useRoute()
const router = useRouter()

const QQ_GROUP = '1106849765'
const qqCopied = ref(false)
async function copyQqGroup() {
  try {
    await navigator.clipboard.writeText(QQ_GROUP)
  } catch {
    const ta = document.createElement('textarea')
    ta.value = QQ_GROUP
    document.body.appendChild(ta)
    ta.select()
    document.execCommand('copy')
    ta.remove()
  }
  qqCopied.value = true
  setTimeout(() => { qqCopied.value = false }, 1600)
}

const navItems = [
  { label: '仪表盘', key: 'dashboard', icon: GridOutline },
  { label: '号池', key: 'pool', icon: LayersOutline },
  { label: '邮箱', key: 'outlooks', icon: MailOutline },
  { label: '模型', key: 'models', icon: CubeOutline },
  { label: '日志', key: 'logs', icon: DocumentTextOutline },
  { label: '统计', key: 'stats', icon: BarChartOutline },
  { label: '设置', key: 'settings', icon: SettingsOutline },
]

const activeIndex = computed(() => {
  const idx = navItems.findIndex((item) => route.name === item.key)
  return idx === -1 ? 0 : idx
})

function go(key: string) {
  if (route.name !== key) router.push({ name: key })
}

async function logout() {
  try {
    await call('AuthSvc', 'Logout')
  } catch {
    // 会话可能已过期，本地照常登出
  }
  clearSession()
  router.push('/login')
}

</script>

<template>
  <div class="shell">
    <header class="topbar">
      <div class="topbar-inner">
        <div class="brand">
          <BrandWordmark :height="28" />
        </div>
        <div class="topbar-right">
          <button type="button" class="qq-chip" title="点击复制 QQ 群号" @click="copyQqGroup">
            <span class="qq-badge">QQ</span>
            <span class="qq-text">{{ qqCopied ? '已复制群号' : '交流群 1106849765' }}</span>
          </button>
          <button type="button" class="logout-btn" @click="logout">
            <n-icon :size="15"><LogOutOutline /></n-icon>
            <span>退出登录</span>
          </button>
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

  </div>
</template>

<style scoped>
.shell {
  min-height: 100dvh;
  display: flex;
  flex-direction: column;
  /* 顶栏 fixed 后给内容留位（顶栏高度 + 一点呼吸感） */
  padding-top: var(--topbar-h, 58px);
  padding-bottom: calc(108px + env(safe-area-inset-bottom));
  position: relative;
  overflow-x: clip; /* clip 不会创建滚动容器，fixed/sticky 都不受影响 */
}

/* ── 顶栏:白底细线（真固定） ── */
.topbar {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  z-index: 50;
  background: #fff;
  border-bottom: 1px solid var(--hairline);
  box-shadow: 0 1px 0 rgba(255, 255, 255, 0.8), 0 4px 16px -8px rgba(16, 24, 40, 0.08);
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
.topbar-right { display: flex; align-items: center; gap: 14px; }
.logout-btn {
  display: flex; align-items: center; gap: 7px;
  padding: 7px 14px; border-radius: 10px; cursor: pointer;
  border: 1px solid var(--hairline);
  background: var(--surface-2); color: var(--fg-2);
  font-family: inherit; font-size: 12.5px; font-weight: 600;
  transition: all var(--dur) var(--ease);
}
.logout-btn:hover { border-color: #fecaca; color: var(--err); background: var(--err-bg); }
.logout-btn:active { transform: scale(0.97); }
.qq-chip {
  display: flex; align-items: center; gap: 7px;
  padding: 5px 12px 5px 6px; border-radius: 10px; cursor: pointer;
  border: 1px solid #bae6fd;
  background: linear-gradient(135deg, #f0f9ff, #e0f2fe);
  color: #0369a1;
  font-family: inherit; font-size: 12.5px; font-weight: 600;
  transition: all var(--dur) var(--ease);
}
.qq-chip:hover { border-color: #7dd3fc; box-shadow: 0 2px 10px -2px rgba(2, 132, 199, 0.25); }
.qq-chip:active { transform: scale(0.97); }
.qq-badge {
  display: inline-flex; align-items: center; justify-content: center;
  height: 22px; padding: 0 6px; border-radius: 7px;
  background: linear-gradient(135deg, #38bdf8, #0284c7);
  color: #fff; font-size: 10.5px; font-weight: 800; letter-spacing: 0.02em;
}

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

/* ── 底部 Dock（固定悬浮：独立层 + 高 z-index + 安全区） ── */
.dock-wrap {
  position: fixed;
  left: 0; right: 0; bottom: 0;
  display: flex;
  justify-content: center;
  padding: 0 16px max(16px, env(safe-area-inset-bottom));
  z-index: 60;
  pointer-events: none;
  /* 独立合成层：防止祖先 transform/filter 让 fixed 失效 */
  transform: translateZ(0);
  will-change: transform;
}
.dock {
  --dock-item-w: 64px;
  --dock-gap: 2px;
  --dock-pad: 6px;
  width: min(100%, calc(var(--dock-item-w) * 7 + var(--dock-gap) * 6 + var(--dock-pad) * 2));
  position: relative;
  display: flex;
  gap: var(--dock-gap);
  padding: var(--dock-pad);
  background: #fff;
  border-radius: 16px;
  box-shadow: 0 8px 30px rgba(16, 24, 40, 0.12), 0 1px 3px rgba(16, 24, 40, 0.06);
  border: 1px solid var(--hairline);
  pointer-events: auto;
}
.dock-pill {
  position: absolute;
  top: var(--dock-pad);
  left: var(--dock-pad);
  width: var(--dock-item-w);
  height: 54px;
  border-radius: 12px;
  background: var(--grad-ink);
  box-shadow: 0 6px 16px -4px rgba(79, 70, 229, 0.45);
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
.dock-item.active .dock-icon { transform: translateY(-1px) scale(1.1); }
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
  .logout-btn span { display: none; }
  .qq-chip .qq-text { display: none; }
  .qq-chip { padding: 5px 6px; }
  .dock-wrap { padding-left: 8px; padding-right: 8px; }
  .dock {
    --dock-item-w: clamp(44px, calc((100vw - 32px) / 7), 64px);
    --dock-gap: 0px;
    --dock-pad: 5px;
    width: 100%;
    justify-content: space-between;
  }
  .dock-pill { width: var(--dock-item-w); height: 52px; }
  .dock-item { width: var(--dock-item-w); height: 52px; }
  .dock-icon { font-size: 18px; }
}

@media (prefers-reduced-motion: reduce) {
  .dock-pill, .dock-icon, .page-fade-enter-active, .page-fade-leave-active { transition: none; }
}
</style>
