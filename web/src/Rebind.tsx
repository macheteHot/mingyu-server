import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Flex,
  Form,
  Input,
  Popconfirm,
  QRCode,
  Space,
  Spin,
  Tabs,
  Typography,
} from 'antd'
import { CopyOutlined } from '@ant-design/icons'
import { api } from './api'
import { authErrorMessage } from './auth'
import { copyText } from './clipboard'
import { useT } from './i18n'
import RecoveryCodes from './RecoveryCodes'
import type { Boot } from './types'
import type { V1SecuritySummary } from './v1'
import {
  createPasskey,
  type PublicKeyCredentialCreationOptionsJSON,
} from './webauthn'

type Props = {
  boot: Boot
  onDone: () => Promise<void>
}

type TotpSetup = { secret: string; otpauthUri: string }

export default function Rebind({ boot, onDone }: Props) {
  const t = useT()
  const { message } = App.useApp()
  const [security, setSecurity] = useState<V1SecuritySummary | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [totpSetup, setTotpSetup] = useState<TotpSetup | null>(null)
  const [totpCode, setTotpCode] = useState('')
  const [method, setMethod] = useState<'passkey' | 'totp'>(() =>
    boot.passkeyEnabled ? 'passkey' : 'totp',
  )

  const load = useCallback(async () => {
    try {
      setSecurity(await api<V1SecuritySummary>('/api/v1/me/security'))
      setError('')
    } catch (err) {
      setError(authErrorMessage(err, t('无法读取安全设置')))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const completeRebind = async () => {
    const result = await api<{ recoveryCodes: string[] }>('/api/v1/auth/rebind/complete', {
      method: 'POST',
      body: JSON.stringify({}),
    })
    setRecoveryCodes(result.recoveryCodes ?? [])
  }

  const bindPasskey = async () => {
    setBusy('passkey')
    setError('')
    try {
      const start = await api<{ challengeId: string; publicKey: PublicKeyCredentialCreationOptionsJSON }>(
        '/api/v1/me/passkeys/start',
        { method: 'POST', body: JSON.stringify({}) },
      )
      const credential = await createPasskey(start.publicKey)
      await api('/api/v1/me/passkeys/finish', {
        method: 'POST',
        body: JSON.stringify({ challengeId: start.challengeId, credential, name: '重绑定通行密钥' }),
      })
      await completeRebind()
    } catch (err) {
      setError(authErrorMessage(err, t('绑定 Passkey 失败，请重试')))
    } finally {
      setBusy('')
    }
  }

  const disableTotp = async () => {
    setBusy('disable-totp')
    setError('')
    try {
      await api('/api/v1/me/totp', { method: 'DELETE' })
      setTotpSetup(null)
      setTotpCode('')
      await load()
      message.success(t('已停用旧验证器'))
    } catch (err) {
      setError(authErrorMessage(err, t('停用验证器失败')))
    } finally {
      setBusy('')
    }
  }

  const startTotp = async () => {
    setBusy('start-totp')
    setError('')
    try {
      const result = await api<TotpSetup>('/api/v1/me/totp/start', {
        method: 'POST',
        body: JSON.stringify({}),
      })
      setTotpSetup(result)
      setTotpCode('')
    } catch (err) {
      setError(authErrorMessage(err, t('无法开始设置验证器')))
    } finally {
      setBusy('')
    }
  }

  const enableTotp = async () => {
    const value = totpCode.trim()
    if (!/^\d{6}$/.test(value)) {
      setError(t('请输入 6 位验证码'))
      return
    }
    setBusy('enable-totp')
    setError('')
    try {
      await api('/api/v1/me/totp/enable', {
        method: 'POST',
        body: JSON.stringify({ code: value }),
      })
      setTotpSetup(null)
      setTotpCode('')
      await completeRebind()
    } catch (err) {
      setError(authErrorMessage(err, t('验证码不正确，请重试')))
    } finally {
      setBusy('')
    }
  }

  const copySecret = async () => {
    if (!totpSetup) return
    const ok = await copyText(totpSetup.secret)
    if (ok) message.success(t('密钥已复制'))
    else message.error(t('复制失败，请手动选择'))
  }

  const logout = async () => {
    setBusy('logout')
    try {
      await api('/api/v1/auth/logout', { method: 'POST', body: JSON.stringify({}) })
      await onDone()
    } catch (err) {
      setError(authErrorMessage(err, t('退出登录失败')))
    } finally {
      setBusy('')
    }
  }

  if (recoveryCodes) {
    return (
      <div className="center-page">
        <div style={{ width: 460, maxWidth: '100%' }}>
          <Alert
            type="success"
            showIcon
            message={t('账号已重新绑定')}
            description={t('新的登录方式已生效，请保存新的恢复码。')}
            style={{ marginBottom: 16 }}
          />
          <RecoveryCodes
            codes={recoveryCodes}
            onConfirm={() => {
              void onDone()
            }}
            confirmText={t('我已保存，完成')}
          />
        </div>
      </div>
    )
  }

  if (loading) {
    return (
      <Flex className="center-page" vertical align="center" justify="center" gap={12}>
        <Spin size="large" />
        <Typography.Text type="secondary">{t('加载中…')}</Typography.Text>
      </Flex>
    )
  }

  const totpEnabled = Boolean(security?.totpEnabled)
  const totpTab = totpEnabled ? (
    <Flex vertical gap={12}>
      <Alert
        type="info"
        showIcon
        message={t('当前已绑定 TOTP 验证器')}
        description={t('如需绑定新的验证器，请先停用旧验证器。')}
      />
      <div>
        <Popconfirm
          title={t('停用当前 TOTP 验证器？')}
          okText={t('停用')}
          cancelText={t('取消')}
          okButtonProps={{ danger: true }}
          onConfirm={() => void disableTotp()}
        >
          <Button danger loading={busy === 'disable-totp'}>
            {t('停用旧验证器')}
          </Button>
        </Popconfirm>
      </div>
    </Flex>
  ) : totpSetup ? (
    <Flex vertical gap={16}>
      <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
        {t('用身份验证器扫描二维码，或手动输入密钥，然后输入 6 位验证码完成绑定。')}
      </Typography.Paragraph>
      <Flex gap={18} wrap align="flex-start">
        {totpSetup.otpauthUri ? (
          <div className="qr-image" style={{ flex: 'none' }}>
            <QRCode
              value={totpSetup.otpauthUri}
              size={160}
              bordered={false}
              color="#000000"
              bgColor="#ffffff"
            />
          </div>
        ) : null}
        <Flex vertical gap={10} style={{ flex: 1, minWidth: 200 }}>
          <div>
            <Typography.Text type="secondary">{t('密钥')}</Typography.Text>
            <pre className="code-block" style={{ margin: '6px 0 0', whiteSpace: 'pre-wrap' }}>
              {totpSetup.secret}
            </pre>
          </div>
          <Space wrap>
            <Button size="small" icon={<CopyOutlined />} onClick={() => void copySecret()}>
              {t('复制密钥')}
            </Button>
            {totpSetup.otpauthUri ? (
              <Typography.Link href={totpSetup.otpauthUri} target="_blank" rel="noreferrer">
                {t('在身份验证器中打开')}
              </Typography.Link>
            ) : null}
          </Space>
          {totpSetup.otpauthUri ? (
            <Typography.Text type="secondary" style={{ fontSize: 12, wordBreak: 'break-all' }}>
              {totpSetup.otpauthUri}
            </Typography.Text>
          ) : null}
        </Flex>
      </Flex>
      <Form layout="vertical" onFinish={() => void enableTotp()}>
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
          <Button type="primary" htmlType="submit" loading={busy === 'enable-totp'}>
            {t('验证并完成绑定')}
          </Button>
          <Button
            disabled={busy === 'enable-totp'}
            onClick={() => {
              setTotpSetup(null)
              setTotpCode('')
              setError('')
            }}
          >
            {t('取消')}
          </Button>
        </Space>
      </Form>
    </Flex>
  ) : (
    <Flex vertical gap={12}>
      <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
        {t('绑定一个新的 TOTP 身份验证器（Google Authenticator、1Password 等）。')}
      </Typography.Paragraph>
      <div>
        <Button
          type="primary"
          loading={busy === 'start-totp'}
          onClick={() => void startTotp()}
        >
          {t('获取验证器密钥')}
        </Button>
      </div>
    </Flex>
  )

  const passkeyTab = (
    <Flex vertical gap={12}>
      <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
        {t('绑定一个新的通行密钥（Touch ID、Windows Hello、安全密钥等），之后即可用它在登录页一键登录。')}
      </Typography.Paragraph>
      <div>
        <Button type="primary" loading={busy === 'passkey'} onClick={() => void bindPasskey()}>
          {t('绑定新 Passkey')}
        </Button>
      </div>
    </Flex>
  )

  const available = [
    boot.passkeyEnabled ? 'passkey' : null,
    boot.totpEnabled ? 'totp' : null,
  ].filter(Boolean) as ('passkey' | 'totp')[]
  const active = available.includes(method) ? method : (available[0] ?? 'passkey')

  const items = available.map((key) => ({
    key,
    label: key === 'passkey' ? t('绑定 Passkey') : t('绑定 TOTP 验证器'),
    children: key === 'passkey' ? passkeyTab : totpTab,
  }))

  return (
    <div className="center-page">
      <Card style={{ width: 500, maxWidth: '100%' }}>
        <Typography.Title level={4} style={{ marginTop: 0 }}>
          {t('重新绑定登录方式')}
        </Typography.Title>
        <Typography.Paragraph type="secondary">
          {t('你使用恢复码登录。出于安全考虑，请先绑定一个新的 Passkey 或 TOTP 验证器，完成后系统会生成新的恢复码。')}
        </Typography.Paragraph>

        {available.length === 0 ? (
          <Alert type="warning" showIcon message={t('服务器未启用 Passkey 或 TOTP，无法重新绑定。')} />
        ) : (
          <Tabs
            activeKey={active}
            onChange={(key) => {
              setMethod(key as 'passkey' | 'totp')
              setError('')
            }}
            items={items}
          />
        )}

        {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}

        <Flex justify="flex-end" style={{ marginTop: 16 }}>
          <Button type="link" loading={busy === 'logout'} onClick={() => void logout()}>
            {t('退出登录')}
          </Button>
        </Flex>
      </Card>
    </div>
  )
}
