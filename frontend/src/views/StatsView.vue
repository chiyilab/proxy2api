<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { client } from '../api/svc'

interface DayRow { day: string; calls: number; succeeded: number; failed: number }

const daily = ref<DayRow[]>([])
const loading = ref(true)

const maxDayCalls = computed(() => Math.max(1, ...daily.value.map(d => d.calls)))
const successRate = (d: { calls: number; succeeded: number }) =>
  d.calls > 0 ? (d.succeeded * 100 / d.calls).toFixed(1) : '0.0'
const totals = computed(() => daily.value.reduce(
  (a, d) => ({ calls: a.calls + d.calls, succeeded: a.succeeded + d.succeeded, failed: a.failed + d.failed }),
  { calls: 0, succeeded: 0, failed: 0 },
))

async function refresh() {
  const d = await client.dashboardSvc.daily()
  if (d.status === 0) daily.value = (d.data as DayRow[]) ?? []
}

let timer: ReturnType<typeof setInterval> | undefined
onMounted(async () => {
  await refresh()
  loading.value = false
  timer = setInterval(refresh, 30000)
})
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>每日统计</h1>
        <p>最近 90 天（UTC）每日调用报表 · 无调用的日期按 0 展示 · 日志清理后仍留档</p>
      </div>
    </header>

    <section class="panel">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>日期</th>
              <th class="ta-r">调用</th>
              <th class="ta-r">成功</th>
              <th class="ta-r">失败</th>
              <th class="ta-r">成功率</th>
              <th>趋势</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in daily" :key="d.day">
              <td class="mono">{{ d.day }}</td>
              <td class="ta-r num">{{ d.calls.toLocaleString() }}</td>
              <td class="ta-r num">{{ d.succeeded.toLocaleString() }}</td>
              <td class="ta-r num">{{ d.failed.toLocaleString() }}</td>
              <td class="ta-r num">{{ successRate(d) }}%</td>
              <td><div class="day-bar"><i :style="{ width: Math.round(d.calls * 100 / maxDayCalls) + '%' }"></i></div></td>
            </tr>
            <tr v-if="loading"><td colspan="6" class="empty">加载中…</td></tr>
            <tr v-else-if="!daily.length"><td colspan="6" class="empty">暂无统计数据</td></tr>
          </tbody>
          <tfoot v-if="daily.length">
            <tr class="day-total">
              <td class="mono">合计（{{ daily.length }} 天）</td>
              <td class="ta-r num">{{ totals.calls.toLocaleString() }}</td>
              <td class="ta-r num">{{ totals.succeeded.toLocaleString() }}</td>
              <td class="ta-r num">{{ totals.failed.toLocaleString() }}</td>
              <td class="ta-r num">{{ successRate(totals) }}%</td>
              <td></td>
            </tr>
          </tfoot>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* 趋势条：对齐 stat-meter 的细条样式 */
.day-bar { width: 120px; max-width: 100%; height: 6px; border-radius: 999px; background: var(--ink-soft); overflow: hidden; }
.day-bar i { display: block; height: 100%; border-radius: 999px; background: var(--grad-ink); }

.day-total td { font-weight: 700; border-top: 2px solid var(--hairline); }
</style>
