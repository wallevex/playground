import { randomUUID } from 'node:crypto'
import type { IncomingMessage, ServerResponse } from 'node:http'
import { setTimeout as delay } from 'node:timers/promises'
import type { Connect, Plugin } from 'vite'
import type { AuthCredentials, AuthUser } from '../src/types/auth.ts'

interface MockAccount extends AuthUser {
  password: string
}

interface MockSession {
  user: AuthUser
  expiresAt: number
}

function sendJson(res: ServerResponse, status: number, data: unknown): void {
  res.statusCode = status
  res.setHeader('Content-Type', 'application/json; charset=utf-8')
  res.setHeader('Cache-Control', 'no-store')
  if (status === 401) res.setHeader('WWW-Authenticate', 'Bearer')
  res.end(JSON.stringify(data))
}

async function readCredentials(req: IncomingMessage): Promise<AuthCredentials> {
  req.setEncoding('utf8')
  let body = ''
  for await (const chunk of req) {
    body += String(chunk)
    if (body.length > 8192) throw new Error('请求内容过大')
  }

  const data: unknown = JSON.parse(body)
  if (
    typeof data !== 'object' ||
    data === null ||
    !('username' in data) ||
    typeof data.username !== 'string' ||
    !data.username.trim() ||
    !('password' in data) ||
    typeof data.password !== 'string' ||
    !data.password
  ) {
    throw new Error('账号和密码不能为空')
  }

  return { username: data.username.trim(), password: data.password }
}

// 教学用本地 HTTP 接口：账号和会话只存在 Vite 进程内存中，不写入磁盘。
export function mockAuthApi(): Plugin {
  const accounts = new Map<string, MockAccount>()
  const sessions = new Map<string, MockSession>()
  let nextUserId = 1

  async function handleRequest(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const path = new URL(req.url ?? '/', 'http://localhost').pathname
    await delay(350)

    if (req.method === 'POST' && (path === '/api/auth/register' || path === '/api/auth/login')) {
      let credentials: AuthCredentials
      try {
        credentials = await readCredentials(req)
      } catch {
        sendJson(res, 400, { message: '请提交有效的账号和密码' })
        return
      }

      const { username, password } = credentials
      if (path === '/api/auth/register') {
        if (accounts.has(username)) {
          sendJson(res, 409, { message: '账号已存在，请使用其他账号或返回登录' })
          return
        }
        const user: AuthUser = { id: nextUserId++, username }
        accounts.set(username, { ...user, password })
        sendJson(res, 201, user)
        return
      }

      const account = accounts.get(username)
      if (!account || account.password !== password) {
        sendJson(res, 401, { message: '账号或密码错误' })
        return
      }
      const user: AuthUser = { id: account.id, username: account.username }
      const token = `mock-token-${randomUUID()}`
      sessions.set(token, { user, expiresAt: Date.now() + 30 * 60 * 1000 })
      sendJson(res, 200, { token, user })
      return
    }

    if (req.method === 'GET' && path === '/api/auth/me') {
      const authorization = req.headers.authorization ?? ''
      const token = authorization.startsWith('Bearer ') ? authorization.slice(7) : ''
      const session = sessions.get(token)
      if (!session || session.expiresAt <= Date.now()) {
        sessions.delete(token)
        sendJson(res, 401, { message: '登录已失效，请重新登录' })
        return
      }
      sendJson(res, 200, session.user)
      return
    }

    sendJson(res, 404, { message: '接口不存在' })
  }

  const middleware: Connect.NextHandleFunction = (req, res, next) => {
    const path = new URL(req.url ?? '/', 'http://localhost').pathname
    if (!path.startsWith('/api/')) {
      next()
      return
    }
    void handleRequest(req, res).catch(() => {
      if (!res.headersSent) sendJson(res, 500, { message: '模拟接口暂时不可用，请稍后重试' })
    })
  }

  return {
    name: 'mock-auth-api',
    configureServer(server) {
      server.middlewares.use(middleware)
    },
    configurePreviewServer(server) {
      server.middlewares.use(middleware)
    },
  }
}
