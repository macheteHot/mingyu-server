import { getLang } from './i18n'

export class ApiError extends Error {
  status: number
  body: unknown

  constructor(status: number, message: string, body: unknown) {
    super(message)
    this.status = status
    this.body = body
  }
}

function errorMessage(status: number, data: unknown): string {
  if (data && typeof data === 'object' && 'error' in data) {
    const value = (data as { error: unknown }).error
    if (typeof value === 'string') return value
    if (value && typeof value === 'object') {
      const details = value as { code?: unknown; message?: unknown }
      if (typeof details.message === 'string' && details.message) return details.message
      if (typeof details.code === 'string' && details.code) return details.code
    }
  }
  return `HTTP ${status}`
}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const isFormData = typeof FormData !== 'undefined' && init.body instanceof FormData
  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers: {
      ...(isFormData ? {} : { 'Content-Type': 'application/json' }),
      'Accept-Language': getLang() === 'zh' ? 'zh-CN' : 'en',
      ...(init.headers ?? {}),
    },
  })

  if (res.status === 204) {
    return undefined as T
  }

  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }

  if (!res.ok) {
    throw new ApiError(res.status, errorMessage(res.status, data), data)
  }
  return data as T
}
