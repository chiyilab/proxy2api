<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { client } from '../api/svc'

interface UserRow {
  id: number; username: string; email: string; role: string
  status: string; createdAt: number
}

const rows = ref<UserRow[]>([])
const loading = ref(true)

const roleTag: Record<string, string> = { admin: 'video', user: 'info' }
const roleText: Record<string, string> = { admin: '管理员', user: '普通用户' }

function fmtDate(t: number) {
  if (!t) return '—'
  const d = new Date(t * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

onMounted(async () => {
  const r = await client.userSvc.list()
  if (r.status === 0) rows.value = (r.data as UserRow[]) ?? []
  loading.value = false
})
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1>用户管理</h1>
        <p>后台账号 · 密码登录 · 默认管理员 admin</p>
      </div>
    </header>

    <section class="table-card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>用户名</th>
              <th>邮箱</th>
              <th>角色</th>
              <th>状态</th>
              <th>注册时间</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="u in rows" :key="u.id">
              <td><b class="uname">{{ u.username }}</b></td>
              <td class="dim">{{ u.email || '—' }}</td>
              <td><span class="tag" :class="roleTag[u.role]">{{ roleText[u.role] || u.role }}</span></td>
              <td><span class="tag" :class="u.status === 'active' ? 'ok' : 'err'">{{ u.status === 'active' ? '正常' : u.status }}</span></td>
              <td class="dim mono">{{ fmtDate(u.createdAt) }}</td>
            </tr>
            <tr v-if="loading"><td colspan="5" class="empty">正在加载用户…</td></tr>
            <tr v-else-if="!rows.length"><td colspan="5" class="empty">没有用户</td></tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.uname { font-weight: 600; color: var(--fg); }
</style>
