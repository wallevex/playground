import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import { useAuthStore } from './stores/auth'
import { setUnauthorizedHandler } from './utils/request'
import './assets/main.css'

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
// 在首次路由显示前恢复当前标签页里保存的登录信息。
useAuthStore(pinia).restoreSession()
setUnauthorizedHandler(async () => {
  const currentRoute = router.currentRoute.value
  if (currentRoute.meta.requiresAuth) {
    await router.replace({
      name: 'login',
      query: { redirect: currentRoute.fullPath, expired: '1' },
    })
  }
})
app.use(router)
app.mount('#app')
