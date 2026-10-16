<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { client } from '../api/svc'
import Pagination from '../components/Pagination.vue'

interface LogRow {
  id: number; createdAt: string; tokenName: string; accountName: string
  upstreamUrl: string; model: string; durationMs: number; status: string; clientIp: string; error: string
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
        <p>/v1 转发记录 · 模型 / 账号 / 上游地址 / 耗时 / 状态</p>
      </div>
      <button class="btn-ghost" :disabled="loading" @click="load">刷新</button>
    </header>

    <section class="table-card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>时间</th>
              <th>令牌</th>
              <th>模型</th>
              <th>账号</th>
              <th>上游地址</th>
              <th class="ta-r">耗时</th>
              <th>状态</th>
              <th>调用方 IP</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.id">
              <td class="mono dim">{{ r.createdAt }}</td>
              <td>{{ r.tokenName || '—' }}</td>
              <td class="mono">{{ r.model }}</td>
              <td>{{ r.accountName || '—' }}</td>
              <td><code class="mono url-cell">{{ r.upstreamUrl || '—' }}</code></td>
              <td class="ta-r num">{{ fmtMs(r.durationMs) }}</td>
              <td>
                <span class="tag" :class="statusTag[r.status] || 'off'" :title="r.error || ''">{{ statusText[r.status] || r.status }}</span>
                <div v-if="r.error" class="err-sub">{{ r.error }}</div>
              </td>
              <td class="mono dim">{{ r.clientIp || '—' }}</td>
            </tr>
            <tr v-if="loading"><td colspan="8" class="empty">正在加载日志…</td></tr>
            <tr v-else-if="!rows.length"><td colspan="8" class="empty">还没有调用记录</td></tr>
          </tbody>
        </table>
      </div>
      <Pagination :page="page" :page-count="pageCount" :total="total" @update:page="changePage" />
    </section>
  </div>
</template>

<style scoped>
.url-cell { color: var(--info); font-size: 12px; }
.err-sub {
  margin-top: 3px; font-size: 11px; color: var(--err);
  max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
</style>
