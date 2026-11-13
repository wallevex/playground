# 第七步：使用路由守卫控制页面访问

## 本步结果

| 当前状态   | 访问地址                 | 结果                     |
| ---------- | ------------------------ | ------------------------ |
| 未登录     | `/home`                  | 跳转登录，记录原目标地址 |
| 未登录     | `/login`、`/register`    | 正常显示                 |
| 已登录     | `/home`                  | 正常显示                 |
| 已登录     | `/login`、`/register`    | 自动回到首页             |
| 退出登录后 | 再次访问首页或后退到首页 | 重新检查状态，跳转登录   |

登录成功后回到原本想访问的页面，保留查询参数和 hash；没有合法目标地址时进入首页。
从登录页去注册、注册后返回登录时，也会保留这个目标地址。

## 阅读顺序

1. `src/router/index.ts`：路由上的标记与全局前置守卫，本步重点。
2. `src/views/LoginView.vue`：登录成功后的目标地址和 replace。
3. `src/views/RegisterView.vue`：在注册流程中传递目标地址。
4. `src/types/router.d.ts`：补充 meta 的 TypeScript 类型，可稍后阅读。

## 1. meta 为路由添加标记

```ts
{ path: '/home', name: 'home', component: HomeView, meta: { requiresAuth: true } }
{ path: '/login', name: 'login', component: LoginView, meta: { guestOnly: true } }
```

`meta` 是 Vue Router 提供的附加信息字段。
`requiresAuth` 和 `guestOnly` 是我们自己起的名字，分别表示需要登录、只供未登录用户访问。
仅写标记不会自动限制访问，下面的守卫负责读取它们并执行规则。

## 2. beforeEach 在导航前检查状态

```ts
router.beforeEach((to) => {
  const authStore = useAuthStore()

  if (to.meta.requiresAuth && !authStore.isLoggedIn) {
    return { name: 'login', query: { redirect: to.fullPath }, replace: true }
  }

  if (to.meta.guestOnly && authStore.isLoggedIn) {
    return { name: 'home', replace: true }
  }
})
```

`to` 是即将进入的目标路由，`to.meta` 可以读取目标页面上的标记。
返回一个地址，表示改去这个地址；执行到末尾没有返回值，表示放行。
Vue Router 也支持返回 `false` 取消导航，本步没有用到。

守卫会在应用首次导航，以及 RouterLink、router.push、router.replace、浏览器前进后退触发的导航中执行。
因此退出后，即使历史记录里还留着首页，重新导航到它时也会被拦截。
这不会删除浏览器的全部历史记录。

登录页没有 `requiresAuth` 标记，所以未登录用户可以正常到达登录页，不会反复跳回自身。
首页没有 `guestOnly` 标记，所以已登录用户也不会被无限重定向。

## 3. 为什么在回调里获取 store

`main.ts` 保持以下顺序：

```ts
app.use(pinia)
useAuthStore(pinia).restoreSession()
app.use(router)
app.mount('#app')
```

导入路由模块时，先注册守卫函数；此时并没有调用回调中的 `useAuthStore()`。
等安装路由器、开始导航时，Pinia 已安装，会话也已恢复。
这样刷新首页时，守卫能直接读到恢复的状态，不会先把已登录用户错误地送去登录页。

与上一步区分：`restoreSession()` 在应用启动时执行；守卫在每次导航时读取当前的 Pinia 状态。
守卫不需要每次都重新读取浏览器存储。

## 4. 记录目标地址并在登录后返回

假设未登录时访问：

```text
/home?tab=learning#profile
```

守卫把 `to.fullPath` 放进登录页的 `redirect` 查询参数。
`fullPath` 包含路径、查询参数和 hash；Vue Router 会处理放进 URL 时所需的编码。

登录成功后：

```ts
authStore.setSession(session)
await router.replace(getLoginTarget())
```

先保存登录状态，再跳转，目标页面的守卫检查才能通过。
`replace` 替换当前登录页的历史条目，避免这次登录再新增一条记录。

`getLoginTarget()` 先检查 redirect 是单个字符串、以 `/` 开头且不是 `//` 开头，
再用 `router.resolve()` 解析它，只接受带有 `requiresAuth` 标记的目标页面。
`router.resolve()` 只是解析地址，不会实际导航。
外部地址、登录页、注册页、未知路径和重复的 redirect 参数都会回退到 `/home`。

`redirect` 是可修改的普通 URL 参数，不是登录凭证。
登录页的注册链接、注册成功后的跳转和注册页的返回链接都会继续传递这个参数，
最终统一由登录页检查并使用。

## 5. router.d.ts 做了什么

```ts
import 'vue-router'

declare module 'vue-router' {
  interface RouteMeta {
    requiresAuth?: boolean
    guestOnly?: boolean
  }
}
```

这是给 Vue Router 已有的 RouteMeta 接口补充字段。
`?: boolean` 表示字段可以不写，写了就必须是布尔值。
`.d.ts` 只提供类型信息，不执行登录检查；运行时的检查仍由守卫完成。

## 手动验证

1. 清除当前应用的会话记录，直接访问 `/home?tab=learning#profile`，应进入登录页，地址中带有 redirect。
2. 点击注册，再点击返回登录，确认 redirect 没有丢失。
3. 注册一个账号，成功后回到登录页，输入密码登录，应回到 `/home?tab=learning#profile`。
4. 刷新首页，应仍显示当前账号。
5. 已登录时直接访问 `/login` 或 `/register`，应回到 `/home`。
6. 点击退出，手动访问首页或使用浏览器后退，不应显示之前的用户信息。
7. 把会话记录改成无效 JSON 后刷新首页，应清除无效记录并跳转登录。
8. 未登录时访问 `/login?redirect=https://example.com`，完成注册登录后应回首页。

模拟账号库仍只在内存中：刷新后会清空账号库，但已保存的会话可恢复。
刷新后再退出，需要重新注册才能再次登录。

本步判断的是客户端保存的登录状态。当前模拟接口没有 Token 有效期或 401 响应，
因此尚未实现服务端判定登录过期；接真实后端后，请求模块再统一处理 401、清空会话并跳转登录。
真实接口的访问权限也需要由后端校验。

参考：[Vue Router 导航守卫](https://router.vuejs.org/zh/guide/advanced/navigation-guards.html)、[路由元信息](https://router.vuejs.org/zh/guide/advanced/meta.html)。
