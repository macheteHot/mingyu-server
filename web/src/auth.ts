import { ApiError } from './api'
import { t } from './i18n'

const errorMap: Record<string, string> = {
  invalid_credentials: '用户名或验证信息不正确',
  'invalid credentials': '用户名或验证信息不正确',
  invalid_login: '用户名或验证信息不正确',
  user_not_found: '用户名或验证信息不正确',
  not_found: '用户名或验证信息不正确',
  invalid_code: '验证码不正确',
  invalid_totp: '验证码不正确',
  totp_invalid: '验证码不正确',
  invalid_recovery_code: '恢复码不正确',
  invalid_recovery: '恢复码不正确',
  invalid_passkey: '通行密钥验证失败',
  passkey_not_found: '该账号未绑定通行密钥',
  challenge_expired: '验证已过期，请重试',
  challenge_not_found: '验证已过期，请重试',
  invalid_challenge: '验证已过期，请重试',
  invite_invalid: '邀请链接无效或已过期',
  invite_expired: '邀请链接已过期',
  invite_used: '邀请链接已被使用',
  invite_revoked: '邀请链接已被撤销',
  username_taken: '用户名已被占用',
  username_exists: '用户名已被占用',
  rate_limited: '尝试次数过多，请稍后再试',
  too_many_attempts: '尝试次数过多，请稍后再试',
  rate_limit_exceeded: '尝试次数过多，请稍后再试',
  'administrator login is disabled in demo mode': '演示模式下禁止管理员登录。',
  'qr code is invalid or expired': '二维码无效或已过期',
  'qr code has already been used': '二维码已被使用',
  'qr code has not been confirmed yet': '二维码尚未确认',
  'qr login service unavailable': '扫码登录服务不可用',
}

const hasChinese = (text: string) => /[\u4e00-\u9fff]/.test(text)

// authErrorMessage translates common backend auth error codes to concise
// localized messages while preserving already-localized server messages.
export function authErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    const raw = (err.message ?? '').trim()
    const key = raw.toLowerCase()
    if (errorMap[key]) return t(errorMap[key])
    if (err.status === 429) return t('尝试次数过多，请稍后再试')
    if (hasChinese(raw)) return t(raw)
    if (err.status === 401 || err.status === 403) return fallback
    if (err.status === 400 && /invalid|wrong|incorrect|expired/i.test(raw)) return fallback
    return fallback
  }
  if (err instanceof Error) {
    if (hasChinese(err.message)) return t(err.message)
    if (err.name === 'NotAllowedError') return t('操作已取消或验证超时，请重试')
    if (err.name === 'InvalidStateError') return t('该设备已注册通行密钥')
  }
  return fallback
}

export function errorText(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (hasChinese(err.message)) return t(err.message)
    return err.message ? `${fallback}` : fallback
  }
  if (err instanceof Error && hasChinese(err.message)) return t(err.message)
  return fallback
}
