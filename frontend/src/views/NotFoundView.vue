<script setup lang="ts">
import { useRouter } from 'vue-router'

const router = useRouter()
</script>

<template>
  <div class="nf">
    <div class="nf-code">404</div>
    <div class="nf-title">页面不存在</div>
    <p class="nf-sub">链接已失效或路径有误</p>
    <button class="btn-ink" @click="router.push('/dashboard')">回到仪表盘</button>
  </div>
</template>

<style scoped>
.nf {
  min-height: 100dvh; display: flex; flex-direction: column;
  align-items: center; justify-content: center; gap: 10px; background: var(--bg);
}
.nf-code {
  font-size: 72px; font-weight: 800; letter-spacing: -0.04em;
  background: var(--grad-ink); -webkit-background-clip: text; background-clip: text; color: transparent;
}
.nf-title { font-size: 16px; font-weight: 600; color: var(--fg); }
.nf-sub { margin: 0 0 14px; font-size: 13px; color: var(--fg-3); }
</style>
