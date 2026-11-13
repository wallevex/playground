import type { AuthCredentials, AuthUser, LoginResponse } from '../types/auth'
import { request } from '../utils/request'

export function register(credentials: AuthCredentials): Promise<AuthUser> {
  return request<AuthUser>('/auth/register', { method: 'POST', body: credentials, auth: false })
}

export function login(credentials: AuthCredentials): Promise<LoginResponse> {
  return request<LoginResponse>('/auth/login', { method: 'POST', body: credentials, auth: false })
}

export function getCurrentUser(): Promise<AuthUser> {
  return request<AuthUser>('/auth/me')
}
