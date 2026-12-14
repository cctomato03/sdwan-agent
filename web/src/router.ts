import { createRouter, createWebHashHistory } from 'vue-router'

const routes = [
  { path: '/login', name: 'login', component: () => import('./views/Login.vue'), meta: { public: true } },
  { path: '/', name: 'overview', component: () => import('./views/Overview.vue') },
  { path: '/connection', name: 'connection', component: () => import('./views/Connection.vue') },
  { path: '/device', name: 'device', component: () => import('./views/Device.vue') },
  { path: '/logs', name: 'logs', component: () => import('./views/Logs.vue') },
  { path: '/about', name: 'about', component: () => import('./views/About.vue') },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

export const router = createRouter({
  history: createWebHashHistory(),
  routes,
})

router.beforeEach((to) => {
  if (to.meta.public) return true
  // 未登录时后端 API 会返回 401，由 axios 拦截器跳转登录页。
  return true
})
