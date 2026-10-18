<template>
  <div class="pager" :class="{ bare }">
    <span v-if="total != null" class="pager-info">第 {{ page }} / {{ pageCount }} 页 · 共 {{ total }} 条</span>
    <span v-else class="pager-info"></span>
    <div class="pager-btns">
      <button class="page-btn" :disabled="page === 1" @click="$emit('update:page', page - 1)" aria-label="上一页">
        <AppIcon name="chevron" :size="13" class="flip" />
      </button>
      <template v-for="(p, i) in pages" :key="i">
        <span v-if="p === 0" class="page-dots">…</span>
        <button v-else class="page-btn" :class="{ active: p === page }" @click="$emit('update:page', p)">{{ p }}</button>
      </template>
      <button class="page-btn" :disabled="page === pageCount" @click="$emit('update:page', page + 1)" aria-label="下一页">
        <AppIcon name="chevron" :size="13" />
      </button>
    </div>
  </div>
</template>

<script setup>
import { computed } from "vue"
import AppIcon from "./AppIcon.vue"

const props = defineProps({
  page: { type: Number, required: true },
  pageCount: { type: Number, required: true },
  total: { type: Number, default: null },
  // bare=true：分页条悬浮在列表外（无外框卡片包裹）——去掉分隔线与横向 padding，
  // 两端与列表边缘齐平；false（默认）= 卡片内分页条，border-top 是卡内分隔线
  bare: { type: Boolean, default: false }
})

defineEmits(["update:page"])

// 页码收缩（对齐 naive-ui Pagination，pageSlot=9）：
// 结构为 首页 + [省略号或第2页] + 当前页邻近窗口 + [省略号或倒数第2页] + 末页；0 表示省略号。
const pageSlot = 9
const pages = computed(() => {
  const count = props.pageCount
  const cur = props.page
  if (count <= 1) return [1]
  if (count === 2) return [1, 2]
  let middleEnd = Math.min(Math.max(cur + Math.ceil((pageSlot - 5) / 2), 1 + pageSlot - 3), count - 2)
  let middleStart = Math.max(Math.min(cur - Math.floor((pageSlot - 5) / 2), count - pageSlot + 3), 3)
  const leftSplit = middleStart > 3
  const rightSplit = middleEnd < count - 2
  const out = [1]
  if (leftSplit) out.push(0)
  else if (count >= 2) out.push(2)
  for (let i = middleStart; i <= middleEnd; i++) out.push(i)
  if (rightSplit) out.push(0)
  else if (middleEnd === count - 2 && out[out.length - 1] !== count - 1) out.push(count - 1)
  if (out[out.length - 1] !== count) out.push(count)
  return out
})
</script>
<style scoped>
.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 13px 18px;
  border-top: 1px solid var(--surface-3);
}
.pager.bare {
  border-top: none;
  padding: 13px 0;
}
.pager-info {
  font-size: 12.5px;
  color: var(--fg-3);
  font-variant-numeric: tabular-nums;
}
.pager-btns {
  display: flex;
  align-items: center;
  gap: 6px;
}
.page-btn {
  display: grid;
  place-items: center;
  min-width: 32px;
  height: 32px;
  padding: 0 6px;
  border: none;
  border-radius: 9px;
  background: transparent;
  color: var(--fg-2);
  font-family: inherit;
  font-size: 13px;
  font-weight: 700;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}
.page-btn:hover:not(:disabled):not(.active) {
  background: var(--surface-2);
  color: var(--fg);
}
.page-btn.active {
  color: #f5f3ef;
  background: var(--grad-ink);
  box-shadow: 0 2px 8px rgba(23, 21, 17, 0.25);
}
.page-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}
.page-btn .flip {
  transform: rotate(180deg);
}
.page-dots {
  min-width: 22px;
  text-align: center;
  color: var(--fg-3);
  font-size: 13px;
  user-select: none;
}
</style>
