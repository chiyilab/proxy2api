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
.modal-mask { position: fixed; inset: 0; z-index: 90; background: rgba(36, 33, 67, 0.32); backdrop-filter: blur(6px); -webkit-backdrop-filter: blur(6px); display: grid; place-items: start center; overflow-y: auto; padding: 40px 16px; }
.modal { width: min(520px, 100%); padding: 22px; border-radius: 22px; background: rgba(255,255,255,0.72); border: 1px solid var(--glass-border); backdrop-filter: blur(24px) saturate(170%); -webkit-backdrop-filter: blur(24px) saturate(170%); box-shadow: var(--glass-shadow); }
.modal-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 18px; }
.modal-head h2 { font-size: 16px; font-weight: 800; color: var(--fg); }
.modal-close { width: 30px; height: 30px; border: none; border-radius: 8px; background: var(--surface-2); color: var(--fg-3); display: grid; place-items: center; cursor: pointer; }
.modal-close:hover { background: var(--surface-3); color: var(--fg); }
.form { display: flex; flex-direction: column; gap: 14px; }
.modal-foot { display: flex; justify-content: flex-end; gap: 10px; margin-top: 20px; }
</style>