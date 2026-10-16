<template>
  <span class="copy-text" :class="{ enabled }" :role="enabled ? 'button' : null" :tabindex="enabled ? 0 : null" :title="enabled ? '点击复制' : null" @click.stop="enabled && copy()" @keydown.enter.stop="enabled && copy()">
    <slot>{{ text }}</slot>
  </span>
</template>

<script setup>
import { computed } from 'vue'
import message from '../utils/message'
import { copyText } from '../utils/clipboard'

const props = defineProps({
  text: { type: [String, Number], default: '' },
})

// 空文本不挂复制行为（如"已删除用户"占位）
const enabled = computed(() => String(props.text ?? '').length > 0)

async function copy() {
  const ok = await copyText(props.text)
  if (ok) message.success('已复制')
  else message.error('复制失败')
}
</script>

<style scoped>
.copy-text.enabled { cursor: pointer; }
.copy-text.enabled:hover { color: var(--accent); }
</style>
