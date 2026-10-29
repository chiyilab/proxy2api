<template>
  <Teleport to="body">
    <div v-if="show" class="modal-mask" :style="{ zIndex }">
      <div class="modal" :style="width ? { width } : null">
        <div class="modal-head">
          <h2>{{ title }}</h2>
          <button class="modal-close" @click="emit('close')" aria-label="关闭">
            <AppIcon name="close" :size="15" />
          </button>
        </div>
        <div class="form">
          <slot />
        </div>
        <div v-if="$slots.foot" class="modal-foot">
          <slot name="foot" />
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import AppIcon from './AppIcon.vue'

defineProps({
  show: Boolean,
  title: String,
  width: { type: String, default: '' },
  zIndex: { type: Number, default: 90 }
})
const emit = defineEmits(['close'])
</script>

<style scoped>
.modal-mask { position: fixed; inset: 0; z-index: 90; background: rgba(24, 24, 27, 0.45); display: grid; place-items: start center; overflow-y: auto; padding: 56px 16px; animation: mask-in 0.18s ease-out; }
.modal { width: min(520px, 100%); padding: 24px; border-radius: 18px; background: #fff; border: 1px solid var(--hairline); box-shadow: 0 24px 60px rgba(16, 24, 40, 0.22); animation: modal-in 0.26s var(--ease); }
.modal-head { display: flex; align-items: center; justify-content: space-between; margin: -4px 0 18px; padding-bottom: 14px; border-bottom: 1px solid var(--hairline); }
.modal-head h2 { margin: 0; font-size: 16px; font-weight: 750; color: var(--fg); letter-spacing: -0.01em; }
@keyframes mask-in { from { opacity: 0; } to { opacity: 1; } }
@keyframes modal-in { from { opacity: 0; transform: translateY(14px) scale(0.98); } to { opacity: 1; transform: none; } }
.modal-close { width: 30px; height: 30px; border: none; border-radius: 8px; background: var(--surface-2); color: var(--fg-3); display: grid; place-items: center; cursor: pointer; }
.modal-close:hover { background: var(--surface-3); color: var(--fg); }
.form { display: flex; flex-direction: column; gap: 14px; }
.modal-foot { display: flex; justify-content: flex-end; gap: 10px; margin-top: 20px; }
</style>