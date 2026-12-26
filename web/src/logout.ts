import { api } from './api'

export async function logout(): Promise<void> {
  await api('/api/v1/auth/logout', { method: 'POST' })
}
