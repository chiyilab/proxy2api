<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NIcon, NAvatar, NDropdown, NTooltip } from 'naive-ui'
import {
  GridOutline,
  LayersOutline,
  CubeOutline,
  DocumentTextOutline,
  SettingsOutline,
  LogOutOutline,
  PersonCircleOutline,
  ChevronDownOutline,
  ChevronBackOutline,
} from '@vicons/ionicons5'

import { call, clearSession, getUser } from '../api/client'
import { client } from '../api/svc'
import BrandLogo from '../components/BrandLogo.vue'
import BrandWordmark from '../components/BrandWordmark.vue'

const route = useRoute()
const router = useRouter()
const collapsed = ref(false)
const user = getUser()

const renderIcon = (icon: unknown) => () => h(NIcon, { size: 18 }, { default: () => h(icon as never) })

const navGroups = [
  {
    label: '总览',
    items: [{ label: '仪表盘', key: 'dashboard', icon: GridOutline }],
  },
  {
    label: '调度',
    items: [
      { label: '号池管理', key: 'pool', icon: LayersOutline },
      { label: '模型管理', key: 'models', icon: CubeOutline },
    ],
  },
  {
    label: '接入',
    items: [
      { label: '调用日志', key: 'logs', icon: DocumentTextOutline },
      { label: '系统设置', key: 'settings', icon: SettingsOutline },
    ],
  },
]

const activeKey = computed(() => (route.name as string) ?? '')

const userOptions = [
  { label: '个人资料', key: 'profile', icon: renderIcon(PersonCircleOutline) },
  { type: 'divider', key: 'd1' },
  { label: '退出登录', key: 'logout', icon: renderIcon(LogOutOutline) },
]

function go(key: string) {
  router.push({ name: key })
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
    <aside class="sider" :class="{ collapsed }">
      <div class="brand" :class="{ collapsed }">
        <BrandWordmark v-if="!collapsed" :height="30" />
        <BrandLogo v-else :size="34" />
      </div>

      <nav class="nav">
        <div v-for="g in navGroups" :key="g.label" class="nav-group">
          <div v-if="!collapsed" class="nav-label">{{ g.label }}</div>
          <div v-else class="nav-sep"></div>
          <n-tooltip
            v-for="item in g.items"
            :key="item.key"
            :disabled="!collapsed"
            placement="right"
            trigger="hover"
          >
            <template #trigger>
              <div
                class="nav-item"
                :class="{ active: activeKey === item.key, collapsed }"
                @click="go(item.key)"
              >
                <n-icon :size="18"><component :is="item.icon" /></n-icon>
                <span v-if="!collapsed" class="nav-text">{{ item.label }}</span>
              </div>
            </template>
            {{ item.label }}
          </n-tooltip>
        </div>
      </nav>

      <div class="sider-bottom">
        <button class="collapse-btn" :title="collapsed ? '展开' : '收起'" @click="collapsed = !collapsed">
          <n-icon :size="14" :class="{ flip: collapsed }"><ChevronBackOutline /></n-icon>
        </button>
        <div v-if="!collapsed" class="status-card">
          <span class="dot"><i></i></span>
          <div class="status-text">
            <div class="status-title">服务运行中</div>
            <div class="status-sub">账号转发在线</div>
          </div>
        </div>
      </div>
    </aside>

    <div class="main">
      <header class="topbar">
        <div class="crumb">
          <span class="crumb-root">管理后台</span>
          <span class="crumb-sep">/</span>
          <span class="crumb-cur">{{ route.meta.title ?? '' }}</span>
        </div>
        <n-dropdown :options="userOptions" trigger="click" @select="onUserSelect">
          <div class="user-chip">
            <n-avatar round :size="28" color="#1c1a17">A</n-avatar>
            <div class="user-meta">
              <span class="user-name">{{ user?.username ?? 'admin' }}</span>
              <span class="user-role">管理员</span>
            </div>
            <n-icon :size="12" color="#8a847b"><ChevronDownOutline /></n-icon>
          </div>
        </n-dropdown>
      </header>

      <main class="page-content">
        <router-view />
      </main>
    </div>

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
.shell { display: flex; height: 100dvh; overflow: hidden; }

/* —— 左侧导航 —— */
.sider {
  width: 220px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: var(--surface);
  border-right: 1px solid var(--hairline);
  transition: width 0.22s var(--ease);
}
.sider.collapsed { width: 64px; }

.brand {
  display: flex; align-items: center; gap: 11px;
  padding: 18px 16px; min-height: 64px; box-sizing: border-box;
}
.brand.collapsed { justify-content: center; padding: 18px 0; }

.nav { flex: 1; overflow-y: auto; overflow-x: hidden; padding: 6px 10px 8px; }
.nav-group + .nav-group { margin-top: 18px; }
.nav-label {
  padding: 0 12px 6px; font-size: 10.5px; font-weight: 700;
  color: var(--fg-faint); letter-spacing: 0.1em; text-transform: uppercase;
}
.nav-sep { height: 1px; background: var(--hairline); margin: 6px 10px; }
.nav-item {
  display: flex; align-items: center; gap: 10px;
  padding: 9px 12px; border-radius: 9px;
  color: var(--fg-2); font-size: 13.5px; font-weight: 500;
  cursor: pointer; margin-bottom: 2px; white-space: nowrap;
  transition: background-color 0.15s var(--ease), color 0.15s var(--ease);
}
.nav-item.collapsed { justify-content: center; padding: 10px 0; }
.nav-item:hover { background: var(--hover); color: var(--fg); }
.nav-item.active {
  background: var(--grad-ink); color: #f5f3ef; font-weight: 600;
  box-shadow: 0 3px 10px rgba(23, 21, 17, 0.22);
}
.nav-item:active { transform: scale(0.98); }

/* —— 底部 —— */
.sider-bottom { padding: 10px; border-top: 1px solid var(--hairline); position: relative; }
.collapse-btn {
  position: absolute; top: -13px; right: -12px;
  width: 26px; height: 26px; border-radius: 50%;
  border: 1px solid var(--hairline); background: var(--surface);
  color: var(--fg-3); display: flex; align-items: center; justify-content: center;
  cursor: pointer; box-shadow: var(--shadow-sm); transition: all 0.15s var(--ease);
}
.collapse-btn:hover { color: var(--ink); border-color: var(--hairline-2); }
.collapse-btn .flip { transform: rotate(180deg); }
.status-card {
  display: flex; align-items: center; gap: 10px;
  padding: 10px 12px; border-radius: 10px;
  background: var(--surface-2); border: 1px solid var(--hairline);
}
.dot { width: 8px; height: 8px; border-radius: 50%; background: var(--ok); flex-shrink: 0; position: relative; }
.dot i {
  position: absolute; inset: -4px; border-radius: 50%;
  border: 1.5px solid var(--ok); opacity: 0.35;
  animation: pulse 2.4s var(--ease) infinite;
}
@keyframes pulse {
  0% { transform: scale(0.6); opacity: 0.5; }
  70% { transform: scale(1.4); opacity: 0; }
  100% { transform: scale(1.4); opacity: 0; }
}
.status-title { font-size: 12.5px; font-weight: 600; color: var(--fg); }
.status-sub { font-size: 11px; color: var(--fg-3); }

/* —— 右侧 —— */
.main { flex: 1; min-width: 0; display: flex; flex-direction: column; height: 100%; }
.topbar {
  height: 56px; flex-shrink: 0; padding: 0 24px;
  display: flex; align-items: center; justify-content: space-between;
  background: rgba(244, 242, 238, 0.82); backdrop-filter: blur(10px);
  border-bottom: 1px solid var(--hairline);
}
.crumb { font-size: 13px; }
.crumb-root { color: var(--fg-3); }
.crumb-sep { color: var(--fg-faint); margin: 0 9px; }
.crumb-cur { color: var(--fg); font-weight: 600; }
.user-chip {
  display: flex; align-items: center; gap: 10px; cursor: pointer;
  padding: 5px 12px 5px 5px; border-radius: 999px;
  border: 1px solid var(--hairline); background: var(--surface);
  transition: all 0.15s var(--ease); box-shadow: var(--shadow-sm);
}
.user-chip:hover { border-color: var(--hairline-2); box-shadow: var(--shadow-md); }
.user-meta { display: flex; flex-direction: column; line-height: 1.2; }
.user-name { font-size: 13px; font-weight: 600; color: var(--fg); }
.user-role { font-size: 10.5px; color: var(--fg-3); }

.page-content { flex: 1; overflow-y: auto; padding: 24px 28px; }

.fade-enter-active { transition: opacity 0.18s ease; }
.fade-enter-from { opacity: 0; }

/* —— 授权激活浮层 —— */
.lic-overlay {
  position: fixed; inset: 0; z-index: 1000;
  background: var(--bg, #f4f2ee);
  display: flex; align-items: center; justify-content: center;
}
.lic-card {
  width: 380px; padding: 36px 32px; border-radius: 16px;
  background: var(--surface); border: 1px solid var(--hairline);
  box-shadow: var(--shadow-md); text-align: center;
}
.lic-brand { display: flex; justify-content: center; margin-bottom: 18px; }
.lic-title { font-size: 19px; font-weight: 700; color: var(--fg); margin: 0 0 6px; }
.lic-sub { font-size: 12.5px; color: var(--fg-3); margin: 0 0 20px; }
.lic-input {
  width: 100%; box-sizing: border-box; padding: 11px 14px;
  border: 1px solid var(--hairline); border-radius: 9px;
  font-size: 14px; letter-spacing: 0.08em; text-align: center;
  background: var(--surface-2); color: var(--fg); outline: none;
  transition: border-color 0.15s var(--ease);
}
.lic-input:focus { border-color: var(--ink); }
.lic-error { font-size: 12px; color: #b3261e; margin: 8px 0 0; }
.lic-btn {
  width: 100%; margin-top: 14px; padding: 11px 0;
  border: none; border-radius: 9px; cursor: pointer;
  background: var(--grad-ink); color: #f5f3ef;
  font-size: 14px; font-weight: 600; letter-spacing: 0.05em;
  transition: opacity 0.15s var(--ease), transform 0.1s var(--ease);
}
.lic-btn:hover:not(:disabled) { opacity: 0.92; }
.lic-btn:active:not(:disabled) { transform: scale(0.98); }
.lic-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.lic-meta { font-size: 11.5px; color: var(--fg-3); margin: 12px 0 0; }
.lic-meta.dim { color: var(--fg-faint); margin-top: 4px; }
</style>
