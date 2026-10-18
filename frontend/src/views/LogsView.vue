<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { client } from '../api/svc'
import Pagination from '../components/Pagination.vue'

interface LogRow {
  id: number; createdAt: string; accountName: string
  model: string; prompt: string; params: string; durationMs: number; status: string; error: string
}

const rows = ref<LogRow[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(true)

const pageCount = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

const statusTag: Record<string, string> = { succeeded: 'ok', failed: 'err', running: 'warn' }
const statusText: Record<string, string> = { succeeded: '成功', failed: '失败', running: '进行中' }

function fmtMs(ms: number) {
  if (ms <= 0) return '-'
  if (ms >= 1000) return (ms / 1000).toFixed(2) + 's'
  return ms + 'ms'
}

async function load() {
  loading.value = true
  const r = await client.logSvc.list({ page: page.value, size: pageSize })
  if (r.status === 0 && r.data) {
    const d = r.data as { total: number; items: LogRow[] }
    total.value = d.total
    rows.value = d.items ?? []
  }
  loading.value = false
}

function changePage(p: number) {
  page.value = p
  load()
}

onMounted(load)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>调用日志</h1>
        <p>/v1 转发记录 · 提示词 / 模型 / 参数 / 账号 / 耗时 / 状态</p>
      </div>
      <button class="btn-ghost" :disabled="loading" @click="load">刷新</button>
    </header>

    <section class="table-card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>提示词</th>
              <th>模型</th>
              <th>参数</th>
              <th>账号</th>
              <th>时间</th>
              <th class="ta-r">耗时</th>
              <th>状态</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.id">
              <td><div class="prompt-cell" :title="r.prompt || ''">{{ r.prompt || '—' }}</div></td>
              <td><span class="mono">{{ r.model }}</span></td>
              <td><span class="param-cell mono" :title="r.params || ''">{{ r.params || '—' }}</span></td>
              <td>{{ r.accountName || '—' }}</td>
              <td class="mono dim">{{ r.createdAt }}</td>
              <td class="ta-r num">{{ fmtMs(r.durationMs) }}</td>
              <td>
                <span class="tag" :class="statusTag[r.status] || 'off'" :title="r.error || ''">{{ statusText[r.status] || r.status }}</span>
              </td>
            </tr>
            <tr v-if="loading"><td colspan="7" class="empty">正在加载日志…</td></tr>
            <tr v-else-if="!rows.length"><td colspan="7" class="empty">还没有调用记录</td></tr>
          </tbody>
        </table>
      </div>
      <Pagination :page="page" :page-count="pageCount" :total="total" @update:page="changePage" />
    </section>
  </div>
</template>

<style scoped>
.param-cell {
  font-size: 12px; color: var(--fg-3); white-space: nowrap;
}
.prompt-cell {
  max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  font-size: 12.5px; color: var(--fg-2);
}
.tag.err[title]:not([title=""]),
.tag.err[data-tip] {
  cursor: help;
}
</style>
