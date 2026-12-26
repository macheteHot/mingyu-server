import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Flex,
  Form,
  Input,
  QRCode,
  Radio,
  Space,
  Spin,
  Tag,
  Typography,
} from 'antd'
import { CopyOutlined } from '@ant-design/icons'
import { api } from './api'
import { authErrorMessage } from './auth'
import { copyText } from './clipboard'
import { useT } from './i18n'
import RecoveryCodes from './RecoveryCodes'
import { navigate } from './router'
import type { Boot } from './types'
import {
  createPasskey,
  type PublicKeyCredentialCreationOptionsJSON,
  type RegistrationResponseJSON,
} from './webauthn'

type Props = {
  boot: Boot
  onDone: () => Promise<void>
}

type InviteCheck = {
  valid: boolean
  purpose: string
  isAdmin: boolean
  expiresAt: number
}

type RegisterStartResponse = {
  challengeId: string
  method: 'passkey' | 'totp'
  publicKey?: PublicKeyCredentialCreationOptionsJSON
  totp?: { secret: string; otpauthUri: string }
}

type PendingTotp = {
  challengeId: string
  secret: string
  otpauthUri: string
}

function readInviteToken(): string {
  const hash = window.location.hash.slice(1).trim()
  if (hash) {
    try {
      return decodeURIComponent(hash)
    } catch {
      return hash
    }
  }
  const params = new URLSearchParams(window.location.search)
  return (params.get('invite') ?? '').trim()
}

export default function Register({ boot, onDone }: Props) {
  const t = useT()
  const { message } = App.useApp()
  const formatExpiry = (value: number): string => {
    if (!value) return t('永不过期')
    const date = new Date(value < 1e12 ? value * 1000 : value)
    if (Number.isNaN(date.getTime())) return '—'
    return date.toLocaleString()
  }
  const [token] = useState(readInviteToken)
  const [checking, setChecking] = useState(true)
  const [invite, setInvite] = useState<InviteCheck | null>(null)
  const [checkError, setCheckError] = useState('')

  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [method, setMethod] = useState<'passkey' | 'totp'>(() =>
    boot.passkeyEnabled ? 'passkey' : 'totp',
  )
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [pendingTotp, setPendingTotp] = useState<PendingTotp | null>(null)
  const [totpCode, setTotpCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)

  const checkInvite = useCallback(async () => {
    if (!token) {
      setChecking(false)
      setCheckError(t('缺少邀请码，请使用管理员提供的注册链接访问。'))
      return
    }
    setChecking(true)
    setCheckError('')
    try {
      const result = await api<InviteCheck>('/api/v1/auth/invite/check', {
        method: 'POST',
        body: JSON.stringify({ token }),
      })
      if (!result.valid) {
        setCheckError(t('邀请链接无效或已过期。'))
        setInvite(null)
      } else {
        setInvite(result)
      }
    } catch (err) {
      setCheckError(authErrorMessage(err, t('无法验证邀请链接，请稍后重试。')))
      setInvite(null)
    } finally {
      setChecking(false)
    }
  }, [token])

  useEffect(() => {
    void checkInvite()
  }, [checkInvite])

  const availableMethods = [
    boot.passkeyEnabled ? 'passkey' : null,
    boot.totpEnabled ? 'totp' : null,
  ].filter(Boolean) as ('passkey' | 'totp')[]
  const activeMethod = availableMethods.includes(method) ? method : (availableMethods[0] ?? 'passkey')

  const finishRegistration = async (
    challengeId: string,
    payload: { credential?: RegistrationResponseJSON; code?: string },
  ) => {
    setBusy('finish')
    setError('')
    try {
      const result = await api<{ user: unknown; recoveryCodes: string[] }>(
        '/api/v1/auth/register/finish',
        {
          method: 'POST',
          body: JSON.stringify({ challengeId, ...payload }),
        },
      )
      setPendingTotp(null)
      setTotpCode('')
      setRecoveryCodes(result.recoveryCodes ?? [])
    } catch (err) {
      setError(authErrorMessage(err, t('注册失败，请重试。')))
    } finally {
      setBusy('')
    }
  }

  const start = async () => {
    const name = username.trim()
    if (!name) {
      setError(t('请输入用户名'))
      return
    }
    if (availableMethods.length === 0) {
      setError(t('服务器未启用任何可用的注册方式'))
      return
    }
    setBusy('start')
    setError('')
    try {
      const result = await api<RegisterStartResponse>('/api/v1/auth/register/start', {
        method: 'POST',
        body: JSON.stringify({
          inviteToken: token,
          username: name,
          displayName: displayName.trim() || undefined,
          method: activeMethod,
        }),
      })
      if (activeMethod === 'passkey') {
        if (!result.publicKey) throw new Error(t('服务器未返回通行密钥参数'))
        const credential = await createPasskey(result.publicKey)
        await finishRegistration(result.challengeId, { credential })
      } else {
        if (!result.totp) throw new Error(t('服务器未返回验证器密钥'))
        setTotpCode('')
        setPendingTotp({
          challengeId: result.challengeId,
          secret: result.totp.secret,
          otpauthUri: result.totp.otpauthUri,
        })
      }
    } catch (err) {
      setError(authErrorMessage(err, t('无法开始注册，请重试。')))
    } finally {
      setBusy('')
    }
  }

  const confirmTotp = async () => {
    if (!pendingTotp) return
    const value = totpCode.trim()
    if (!/^\d{6}$/.test(value)) {
      setError(t('请输入 6 位验证码'))
      return
    }
    await finishRegistration(pendingTotp.challengeId, { code: value })
  }

  const copySecret = async () => {
    if (!pendingTotp) return
    const ok = await copyText(pendingTotp.secret)
    if (ok) message.success(t('密钥已复制'))
    else message.error(t('复制失败，请手动选择'))
  }

  if (checking) {
    return (
      <Flex className="center-page" vertical align="center" justify="center" gap={12}>
        <Spin size="large" />
        <Typography.Text type="secondary">{t('正在验证邀请链接…')}</Typography.Text>
      </Flex>
    )
  }

  if (recoveryCodes) {
    return (
      <div className="center-page">
        <div style={{ width: 460, maxWidth: '100%' }}>
          <Alert
            type="success"
            showIcon
            message={t('注册成功')}
            description={t('账号已创建并登录。请先保存好下面的恢复码。')}
            style={{ marginBottom: 16 }}
          />
          <RecoveryCodes
            codes={recoveryCodes}
            onConfirm={() => {
              void onDone()
            }}
            confirmText={t('我已保存，进入 Mingyu')}
          />
        </div>
      </div>
    )
  }

  return (
    <div className="center-page">
      <Card style={{ width: 460, maxWidth: '100%' }}>
        <Typography.Title level={4} style={{ marginTop: 0 }}>
          Mingyu
        </Typography.Title>
        <Typography.Paragraph type="secondary">
          {t('使用邀请码注册内置账号。')}
        </Typography.Paragraph>

        {checkError ? (
          <>
            <Alert type="error" showIcon message={t('邀请无效')} description={checkError} />
            <Flex justify="center" style={{ marginTop: 16 }}>
              <Button type="link" onClick={() => navigate('/')}>
                {t('返回登录')}
              </Button>
            </Flex>
          </>
        ) : null}

        {invite && pendingTotp ? (
          <>
            <Typography.Title level={5}>{t('绑定身份验证器')}</Typography.Title>
            <Typography.Paragraph type="secondary">
              {t('用身份验证器（如 Google Authenticator、1Password、微软验证器）扫描二维码，或手动输入密钥，然后输入 6 位验证码完成注册。')}
            </Typography.Paragraph>
            <Flex gap={18} wrap align="flex-start" style={{ marginBottom: 14 }}>
              {pendingTotp.otpauthUri ? (
                <div className="qr-image" style={{ flex: 'none' }}>
                  <QRCode
                    value={pendingTotp.otpauthUri}
                    size={160}
                    bordered={false}
                    color="#000000"
                    bgColor="#ffffff"
                  />
                </div>
              ) : null}
              <Flex vertical gap={10} style={{ flex: 1, minWidth: 180 }}>
                <div>
                  <Typography.Text type="secondary">{t('密钥')}</Typography.Text>
                  <pre className="code-block" style={{ margin: '6px 0 0', whiteSpace: 'pre-wrap' }}>
                    {pendingTotp.secret}
                  </pre>
                </div>
                <Space wrap>
                  <Button size="small" icon={<CopyOutlined />} onClick={() => void copySecret()}>
                    {t('复制密钥')}
                  </Button>
                  {pendingTotp.otpauthUri ? (
                    <Typography.Link href={pendingTotp.otpauthUri} target="_blank" rel="noreferrer">
                      {t('在身份验证器中打开')}
                    </Typography.Link>
                  ) : null}
                </Space>
                {pendingTotp.otpauthUri ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12, wordBreak: 'break-all' }}>
                    {pendingTotp.otpauthUri}
                  </Typography.Text>
                ) : null}
              </Flex>
            </Flex>
            <Form
              layout="vertical"
              onFinish={() => void confirmTotp()}
              style={{ marginTop: 8 }}
            >
              <Form.Item label={t('6 位验证码')} style={{ marginBottom: 12 }}>
                <Input
                  size="large"
                  value={totpCode}
                  placeholder="000000"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  autoFocus
                  onChange={(event) => setTotpCode(event.target.value.replace(/\D/g, '').slice(0, 6))}
                />
              </Form.Item>
              <Space wrap>
                <Button type="primary" htmlType="submit" loading={busy === 'finish'}>
                  {t('完成注册')}
                </Button>
                <Button
                  disabled={busy === 'finish'}
                  onClick={() => {
                    setPendingTotp(null)
                    setTotpCode('')
                    setError('')
                  }}
                >
                  {t('返回修改')}
                </Button>
              </Space>
            </Form>
          </>
        ) : null}

        {invite && !pendingTotp ? (
          <>
            <Descriptions
              column={1}
              size="small"
              style={{ marginBottom: 16 }}
              items={[
                {
                  key: 'purpose',
                  label: t('邀请用途'),
                  children:
                    invite.purpose === 'admin' ? (
                      <Tag color="#3aa76d">{t('管理员注册')}</Tag>
                    ) : (
                      <Tag>{t('普通注册')}</Tag>
                    ),
                },
                {
                  key: 'admin',
                  label: t('账号角色'),
                  children: invite.isAdmin ? t('管理员') : t('普通用户'),
                },
                {
                  key: 'expires',
                  label: t('有效期至'),
                  children: formatExpiry(invite.expiresAt),
                },
              ]}
            />

            {availableMethods.length === 0 ? (
              <Alert
                type="warning"
                showIcon
                message={t('服务器未启用 Passkey 或 TOTP，暂时无法完成注册。')}
              />
            ) : (
              <Form layout="vertical" onFinish={() => void start()}>
                <Form.Item label={t('用户名')} style={{ marginBottom: 12 }} required>
                  <Input
                    size="large"
                    value={username}
                    placeholder={t('登录用户名')}
                    autoComplete="username"
                    autoFocus
                    maxLength={32}
                    onChange={(event) => setUsername(event.target.value)}
                  />
                </Form.Item>
                <Form.Item label={t('显示名称（可选）')} style={{ marginBottom: 12 }}>
                  <Input
                    size="large"
                    value={displayName}
                    placeholder={t('显示名称')}
                    maxLength={64}
                    onChange={(event) => setDisplayName(event.target.value)}
                  />
                </Form.Item>
                <Form.Item label={t('注册方式')} style={{ marginBottom: 16 }}>
                  <Radio.Group
                    value={activeMethod}
                    disabled={availableMethods.length <= 1}
                    onChange={(event) => setMethod(event.target.value as 'passkey' | 'totp')}
                  >
                    {boot.passkeyEnabled ? <Radio value="passkey">{t('Passkey（推荐）')}</Radio> : null}
                    {boot.totpEnabled ? <Radio value="totp">{t('TOTP 验证器')}</Radio> : null}
                  </Radio.Group>
                </Form.Item>
                <Button
                  type="primary"
                  size="large"
                  block
                  htmlType="submit"
                  loading={busy === 'start' || busy === 'finish'}
                >
                  {activeMethod === 'passkey' ? t('使用 Passkey 注册') : t('获取验证器密钥')}
                </Button>
              </Form>
            )}
          </>
        ) : null}

        {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}

        <Flex justify="center" style={{ marginTop: 16 }}>
          <Typography.Link onClick={() => navigate('/')}>{t('已有账号？返回登录')}</Typography.Link>
        </Flex>
      </Card>
    </div>
  )
}
