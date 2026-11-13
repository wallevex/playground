# 第八步：封装 HTTP 请求、携带 Token 和统一处理 401

## 本步结果

注册、登录改为通过 fetch 发出真正的 HTTP 请求。
本地接口由 Vite 插件提供，暂时不需要启动 Go 服务，也没有新增依赖。
首页进入时获取一次最新用户信息，也可以点击“刷新用户信息”重新获取。
受保护接口返回 401 时，统一清空会话、回到登录页，并保留原目标地址。

## 阅读顺序

1. `src/api/auth.ts`：先看业务接口怎样调用 request。
2. `src/utils/request.ts`：统一请求头、JSON、超时和错误处理，本步重点。
3. `src/main.ts`：注册登录失效后的跳转操作。
4. `src/views/HomeView.vue`：请求的加载状态、错误显示和重试。
5. `mock/auth-api.ts`：本地服务端模拟实现，可稍后阅读。

## 1. 业务接口与请求工具分工

```ts
export function getCurrentUser(): Promise<AuthUser> {
  return request<AuthUser>('/auth/me')
}
```

业务接口关心“调用哪个地址、传什么、返回什么类型”。
request 负责重复的 HTTP 操作，页面负责何时调用和怎样显示结果。

```text
HomeView → getCurrentUser → request → HTTP → 本地模拟接口
```

`request<AuthUser>` 中的泛型表示：这个请求成功后，按约定返回 AuthUser。
它不会自动检查服务器返回的 JSON 是否符合接口结构；本步使用我们自己控制的接口约定。

## 2. fetch 与请求参数

```ts
response = await fetch(`/api${path}`, {
  method: options.method ?? 'GET',
  headers,
  body: options.body === undefined ? undefined : JSON.stringify(options.body),
  signal,
})
```

fetch 是浏览器提供的 HTTP 请求函数。
地址统一加 `/api` 前缀；method 默认 GET，注册和登录使用 POST。
有请求体时，用 JSON.stringify 转成字符串，并设置 `Content-Type: application/json`。
Accept 告诉服务器希望收到 JSON。
signal 来自 `AbortSignal.timeout(10000)`，设置 10 秒超时，用于中止长时间没有完成的请求。

本步接口使用与页面相同的域名和端口，因此没有跨域配置。

## 3. 请求自动携带 Token

```ts
const needsAuth = options.auth !== false
const sentToken = authStore.token

if (needsAuth && sentToken) {
  headers.set('Authorization', `Bearer ${sentToken}`)
}
```

请求默认需要身份认证，从 Pinia 中读取 Token，放进 Authorization 请求头。
Bearer 是这里约定的认证方案，后面跟登录接口发放的 Token。
Token 放在请求头，不拼进 URL。

登录和注册不要求已有会话，所以明确传 `auth: false`：

```ts
return request<LoginResponse>('/auth/login', {
  method: 'POST',
  body: credentials,
  auth: false,
})
```

这也意味着登录接口返回的 401 只表示账号或密码错误，不触发全局的登录失效跳转。

## 4. 为什么请求成功返回了，还要检查 response.ok

HTTP 请求到达服务器、服务器返回 401 或 500 时，fetch 通常仍会成功返回 Response。
只有网络失败等情况才会直接进入 fetch 的 catch。
因此需要再检查 HTTP 状态：

```ts
if (!response.ok) {
  // 处理 401 等状态，然后抛出 HttpError。
}
```

response.ok 表示状态码在 200～299 范围内。
HttpError 保留 status 和 message；页面可以显示 message，也可以在以后按 status 做不同处理。
服务器错误响应里的 message 会先检查类型再读取；没有有效提示时使用状态码提示。
错误响应不是 JSON 时，仍会按 HTTP 状态处理；成功响应不是 JSON 时则提示格式错误。
网络失败显示网络错误，不会直接把用户退出登录。

## 5. 统一处理受保护接口的 401

```ts
if (response.status === 401 && needsAuth && authStore.token === sentToken) {
  authStore.logout()
  await unauthorizedHandler?.()
}
```

401 表示服务器不认可本次请求的身份凭据。
本地接口会检查 Token 是否存在于会话表中，以及是否过期。
请求工具清除 Pinia 和 sessionStorage 中的登录信息，再调用入口注册的处理函数。
`unauthorizedHandler?.()` 表示函数存在时才调用。

入口中的处理函数检查当前页面：如果是需要登录的页面，替换为登录页，附带：

```ts
query: { redirect: currentRoute.fullPath, expired: '1' }
```

redirect 用于重新登录后返回；expired 只用于显示“登录已失效，请重新登录。”。
请求工具通过 setUnauthorizedHandler 接收这个函数，不直接导入路由器，避免模块循环依赖。

`authStore.token === sentToken` 是为了防止旧请求影响新会话：
用户用 Token A 发出请求，随后重新登录拿到 Token B；旧请求此时才返回 401，不能把 B 清掉。

## 6. 路由守卫和接口认证各做什么

| 位置       | 检查内容                     | 时机       |
| ---------- | ---------------------------- | ---------- |
| 路由守卫   | 前端是否保存了登录状态       | 导航时     |
| 服务端接口 | 请求携带的 Token 是否被认可  | 收到请求时 |
| 请求工具   | 是否收到了需要统一处理的错误 | 收到响应时 |

浏览器里即使存着一个格式正确的 Token，也可能已经过期或被修改。
所以守卫允许进入首页后，用户信息接口仍可能返回 401，由请求工具处理。
本步没有自动刷新 Token，401 后需要重新登录。

## 7. 首页如何使用请求

onMounted 在首页挂载后调用 refreshUser；按钮也调用同一个函数。
isLoading 控制“获取中…”和按钮禁用，requestError 显示错误，成功后更新 Store 并保存会话。
失败后按钮恢复，用户可以再次点击重试。
退出按钮在加载期间也可以使用。

异步响应返回后，先检查组件还在不在、Token 有没有变化。
这样离开首页或退出登录后，之前发出的请求不会重新写回用户信息。

## 本地模拟接口约定

| 方法 | 地址                 | 认证         | 成功响应                  |
| ---- | -------------------- | ------------ | ------------------------- |
| POST | `/api/auth/register` | 不需要       | `201`，`{ id, username }` |
| POST | `/api/auth/login`    | 不需要       | `200`，`{ token, user }`  |
| GET  | `/api/auth/me`       | Bearer Token | `200`，`{ id, username }` |

注册和登录接收 `{ username, password }`；错误响应使用 `{ message }`。
重复注册返回 409，密码错误返回 401，无效输入返回 400。
Token 有效期为 30 分钟，服务端检查到过期后返回 401。
客户端不会仅因为时间到了就自动跳转，而是在下一次受保护请求收到 401 时处理。

账号和会话从浏览器模块移到了 Vite 进程的 Map 中：

- 刷新页面：账号和服务端会话仍在，可以恢复会话，也可以退出后重新登录。
- 重启 Vite：账号和服务端会话清空；浏览器中的旧 Token 会在请求时被拒绝。
- 浏览器退出登录：清空客户端会话，暂不调用服务端注销接口；旧 Token 到期前仍存在于模拟会话表。

这是教学用模拟服务，密码暂存在服务端进程内存中，并非正式账号系统。
Vite 的 dev 和 preview 都安装了模拟接口，但单独部署 dist 静态文件不会提供这些接口。
之后接 Go 后端时，移除 mockAuthApi 插件，将 `/api` 代理到后端，并按真实接口调整约定。

## 手动验证

1. 启动开发服务器，注册并登录，确认首页显示“用户信息已更新。”。
2. 打开开发者工具 Network，查看登录请求的 JSON 和 `/api/auth/me` 的 Authorization 请求头。
3. 刷新页面，应仍能获取用户信息；退出后用同一账号登录，应成功。
4. 退出后输入错误密码，应留在登录页，只显示账号或密码错误。
5. 登录后在开发者工具 Network 切换 Offline，点击刷新用户信息，应显示网络错误，保留登录状态。
6. 恢复网络，再次点击刷新用户信息，应成功。
7. 在 Session Storage 的 hellovue.auth 中，把 token 改成任意其他非空字符串并保留 user，然后刷新首页。
8. 守卫先允许进入，但 `/api/auth/me` 返回 401；随后清空会话，回到登录页并显示失效提示。
9. 重新登录，应回到之前的首页地址。

下一步可以接入 Go 后端，实现账号持久化和真实认证。

参考：[MDN fetch](https://developer.mozilla.org/zh-CN/docs/Web/API/Window/fetch)、[401 状态码](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Status/401)、[Vite 插件 API](https://vite.dev/guide/api-plugin.html)。
