<template>
  <div ref="root" class="fselect" :class="{ open }">
    <button type="button" class="fselect-btn" :disabled="disabled" @click="open = !open">
      <span v-if="multiple && selectedValues.length" class="fselect-label chips">
        <span v-for="v in selectedValues" :key="v" class="fselect-chip">{{ labelOf(v) }}</span>
      </span>
      <span v-else class="fselect-label">{{ currentLabel }}</span>
      <svg class="chev" viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="6 9 12 15 18 9" />
      </svg>
    </button>
    <Transition name="pop">
      <div v-if="open" class="fselect-pop">
        <button
          v-for="o in options"
          :key="o.value"
          type="button"
          class="fselect-opt"
          :class="{ active: isActive(o.value) }"
          @click="pick(o.value)"
        >
          <span>{{ o.label }}</span>
          <svg v-if="isActive(o.value)" viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="20 6 9 17 4 12" />
          </svg>
        </button>
      </div>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'

type OptionValue = string | number
type Option = { value: OptionValue, label: string }

const props = withDefaults(defineProps<{
  modelValue?: OptionValue | OptionValue[]
  options?: Option[]
  disabled?: boolean
  multiple?: boolean
}>(), {
  modelValue: '',
  options: () => [],
  disabled: false,
  multiple: false
})
const emit = defineEmits<{ 'update:modelValue': [value: OptionValue | OptionValue[]] }>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const selectedValues = computed<OptionValue[]>(() => Array.isArray(props.modelValue) ? props.modelValue : [])

const labelOf = (v: OptionValue) => props.options.find(o => o.value === v)?.label ?? String(v)

const currentLabel = computed(() => {
  if (props.multiple) return selectedValues.value.length ? `${selectedValues.value.length} 项已选` : ''
  return labelOf(Array.isArray(props.modelValue) ? '' : props.modelValue)
})

const isActive = (v: OptionValue) => (props.multiple ? selectedValues.value.includes(v) : props.modelValue === v)

function pick(v: OptionValue) {
  if (props.disabled) return
  if (props.multiple) {
    const arr = [...selectedValues.value]
    const i = arr.indexOf(v)
    if (i >= 0) arr.splice(i, 1)
    else arr.push(v)
    emit('update:modelValue', arr)
  } else {
    emit('update:modelValue', v)
    open.value = false
  }
}

let alive = true
function onDocClick(e: MouseEvent) {
  if (!open.value) return
  if (root.value && e.target instanceof Node && !root.value.contains(e.target)) {
    setTimeout(() => { if (alive) open.value = false })
  }
}
onMounted(() => document.addEventListener('click', onDocClick))
onBeforeUnmount(() => {
  alive = false
  document.removeEventListener('click', onDocClick)
})
</script>

<style scoped>
.fselect { position: relative; }
.fselect-btn {
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-width: 108px;
  min-height: 38px;
  height: auto;
  padding: 6px 11px 6px 13px;
  border-radius: 11px;
  border: 1px solid var(--surface-3);
  background: var(--surface);
  color: var(--fg-2);
  font-family: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 0.15s ease, color 0.15s ease;
}
.fselect-btn:hover { border-color: rgba(15, 23, 42, 0.35); color: var(--fg); }
.fselect-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.fselect.open .fselect-btn { border-color: rgba(15, 23, 42, 0.4); color: var(--fg); }
.chev { color: var(--fg-3); flex-shrink: 0; transition: transform 0.18s ease; }
.fselect.open .chev { transform: rotate(180deg); }

.fselect-label.chips {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
}
.fselect-chip {
  padding: 2.5px 8px;
  border-radius: 7px;
  background: var(--primary-soft);
  color: var(--fg-2);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
}

.fselect-pop {
  position: absolute;
  top: calc(100% + 6px);
  left: 0;
  min-width: 100%;
  width: max-content;
  z-index: 60;
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding: 5px;
  border-radius: 12px;
  background: var(--surface);
  border: 1px solid var(--surface-3);
  box-shadow: var(--shadow-xl);
}
.fselect-opt {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  padding: 7.5px 11px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: var(--fg-2);
  font-family: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  text-align: left;
}
.fselect-opt:hover { background: var(--surface-2); color: var(--fg); }
.fselect-opt.active { color: var(--accent-strong); }

.pop-enter-active,
.pop-leave-active { transition: opacity 0.14s ease, transform 0.14s ease; }
.pop-enter-from,
.pop-leave-to { opacity: 0; transform: translateY(-4px); }
</style>
