import { createRouter, createWebHistory } from 'vue-router'
import LoginView from '../views/LoginView.vue'
import RegisterView from '../views/RegisterView.vue'
import HomeView from '../views/HomeView.vue'
import { useAuthStore } from '../stores/auth'

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    { path: '/', redirect: '/login' },
    { path: '/login', name: 'login', component: LoginView, meta: { guestOnly: true } },
    { path: '/register', name: 'register', component: RegisterView, meta: { guestOnly: true } },
    { path: '/home', name: 'home', component: HomeView, meta: { requiresAuth: true } },
    // 未定义的地址统一返回登录页。
    { path: '/:pathMatch(.*)*', redirect: '/login' },
  ],
})

// 放在回调里获取 store：此时 main.ts 已安装 Pinia，并恢复了登录状态。
router.beforeEach((to) => {
  const authStore = useAuthStore()

  if (to.meta.requiresAuth && !authStore.isLoggedIn) {
    // 记住完整目标地址，登录后可以恢复 query 和 hash。
    return { name: 'login', query: { redirect: to.fullPath }, replace: true }
  }

  if (to.meta.guestOnly && authStore.isLoggedIn) {
    return { name: 'home', replace: true }
  }

  // 不返回新的地址，表示允许本次导航。
})

export default router
