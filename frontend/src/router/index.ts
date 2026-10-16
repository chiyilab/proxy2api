import { createRouter, createWebHistory } from 'vue-router'
import { getToken } from '../api/client'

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
        { path: 'models', name: 'models', component: () => import('../views/ModelsView.vue'), meta: { title: '模型管理' } },
        { path: 'logs', name: 'logs', component: () => import('../views/LogsView.vue'), meta: { title: '调用日志' } },
        { path: 'users', name: 'users', component: () => import('../views/UsersView.vue'), meta: { title: '用户管理' } },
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
  return authed ? true : { name: 'login', query: to.fullPath === '/' ? {} : { redirect: to.fullPath } }
})

export default router
