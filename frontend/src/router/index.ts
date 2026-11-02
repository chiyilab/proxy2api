import { createRouter, createWebHistory } from 'vue-router'
import { getToken } from '../api/client'
import { saveRedirect } from '../utils/redirect'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', name: 'login', component: () => import('../views/LoginView.vue') },
    {
      path: '/',
      component: () => import('../layouts/AdminLayout.vue'),
      children: [
        { path: '', redirect: '/dashboard' },
        { path: 'dashboard', name: 'dashboard', component: () => import('../views/DashboardView.vue'), meta: { title: '仪表盘' } },
        { path: 'pool', name: 'pool', component: () => import('../views/PoolView.vue'), meta: { title: '号池管理' } },
        { path: 'outlooks', name: 'outlooks', component: () => import('../views/OutlooksView.vue'), meta: { title: '邮箱池' } },
        { path: 'models', name: 'models', component: () => import('../views/ModelsView.vue'), meta: { title: '模型管理' } },
        { path: 'logs', name: 'logs', component: () => import('../views/LogsView.vue'), meta: { title: '调用日志' } },
        { path: 'stats', name: 'stats', component: () => import('../views/StatsView.vue'), meta: { title: '每日统计' } },
        { path: 'settings', name: 'settings', component: () => import('../views/SettingsView.vue'), meta: { title: '系统设置' } },
      ],
    },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('../views/NotFoundView.vue') },
  ],
})

router.beforeEach((to) => {
  const authed = getToken() !== ''
  if (to.name === 'login') {
    return authed ? { name: 'dashboard' } : true
  }
  if (authed) return true
  if (to.fullPath !== '/') saveRedirect(to.fullPath)
  return { name: 'login' }
})

export default router
