import { useAuthStore } from '../stores/auth'

interface RequestOptions {
  method?: 'GET' | 'POST'
  body?: unknown
  auth?: boolean
}

export class HttpError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'HttpError'
    this.status = status
  }
}

let unauthorizedHandler: (() => void | Promise<void>) | undefined

// 跳转交给入口处理，请求工具不直接依赖 router，避免循环导入。
export function setUnauthorizedHandler(handler: () => void | Promise<void>): void {
  unauthorizedHandler = handler
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const authStore = useAuthStore()
  const needsAuth = options.auth !== false
  const sentToken = authStore.token
  const headers = new Headers({ Accept: 'application/json' })
  if (options.body !== undefined) headers.set('Content-Type', 'application/json')
  if (needsAuth && sentToken) headers.set('Authorization', `Bearer ${sentToken}`)
  const signal = AbortSignal.timeout(10000)

  let response: Response
  try {
    response = await fetch(`/api${path}`, {
      method: options.method ?? 'GET',
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal,
    })
  } catch (error) {
    const isTimeout = error instanceof DOMException && error.name === 'TimeoutError'
    throw new Error(isTimeout ? '请求超时，请稍后重试' : '网络连接失败，请检查网络后重试')
  }

  // 即使错误响应不是 JSON，也要执行后面的 HTTP 状态处理。
  let data: unknown = null
  try {
    data = await response.json()
  } catch {
    if (response.ok) {
      throw new Error(signal.aborted ? '请求超时，请稍后重试' : '接口返回的数据格式不正确')
    }
  }

  if (!response.ok) {
    // 旧请求返回 401 时，不清除用户后来重新登录得到的新会话。
    if (response.status === 401 && needsAuth && authStore.token === sentToken) {
      authStore.logout()
      await unauthorizedHandler?.()
    }
    const message =
      typeof data === 'object' &&
      data !== null &&
      'message' in data &&
      typeof data.message === 'string'
        ? data.message
        : `请求失败（${response.status}）`
    throw new HttpError(response.status, message)
  }

  // 泛型描述接口约定，不会在运行时校验 JSON 的结构。
  return data as T
}
