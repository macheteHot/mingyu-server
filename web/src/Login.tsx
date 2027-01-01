import { useState } from 'react'
import { Alert, Button, Card, Flex, Form, Input, Tabs, Typography } from 'antd'
import { api } from './api'
import { authErrorMessage } from './auth'
import { useT } from './i18n'
import { getPasskeyAssertion, type PublicKeyCredentialRequestOptionsJSON } from './webauthn'
import { navigate } from './router'
import QRLoginPanel from './QRLoginPanel'
import type { Boot } from './types'

type Props = {
  boot: Boot
  onDone: () => Promise<void>
  hint?: string
}

type LoginMethod = 'passkey' | 'totp' | 'recovery' | 'qr'

export default function Login({ boot, onDone, hint }: Props) {
  const t = useT()
  const devMode = boot.devMode || boot.authMode === 'dev'
  const demoMode = boot.demoMode || boot.authMode === 'demo'
  const [username, setUsername] = useState(demoMode ? 'user' : '')
  const [password, setPassword] = useState(demoMode ? '123456' : '')
  const [code, setCode] = useState('')
  const [recoveryCode, setRecoveryCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [qrMode, setQrMode] = useState(false)
  const [method, setMethod] = useState<LoginMethod>(() => {
    if (boot.passkeyEnabled) return 'passkey'
    if (boot.totpEnabled) return 'totp'
    return 'recovery'
  })


  const finishLogin = async () => {
    await onDone()
  }

  const displayName = (name: string) => {
    if (name === 'passkey') return t('Passkey 登录')
    if (name === 'totp') return t('TOTP 登录')
    if (name === 'qr') return t('扫码登录')
    return t('恢复码登录')
  }

  const submitDemo = async () => {
    const name = username.trim()
    if (!name) {
      setError(t('请输入用户名'))
      return
    }
    if (!password) {
      setError(t('请输入密码'))
      return
    }
    setBusy('demo')
    setError('')
    try {
      await api('/api/v1/auth/demo-login', {
        method: 'POST',
        body: JSON.stringify({ username: name, password }),
      })
      await finishLogin()
    } catch (err) {
      setError(authErrorMessage(err, t('登录失败，请检查用户名和密码')))
    } finally {
      setBusy('')
    }
  }

  const submitDev = async () => {
    const name = username.trim()
    if (!name) {
      setError(t('请输入用户名'))
      return
    }
    setBusy('dev')
    setError('')
    try {
      await api('/api/v1/auth/dev-login', {
        method: 'POST',
        body: JSON.stringify({ username: name }),
      })
      await finishLogin()
    } catch (err) {
      setError(authErrorMessage(err, t('登录失败，请检查用户名')))
    } finally {
      setBusy('')
    }
  }

  const passkeyLogin = async () => {
    setBusy('passkey')
    setError('')
    try {
      const start = await api<{
        challengeId: string
        publicKey: PublicKeyCredentialRequestOptionsJSON
      }>('/api/v1/auth/passkey/login/start', {
        method: 'POST',
        body: JSON.stringify({}),
      })
      const credential = await getPasskeyAssertion(start.publicKey)
      await api('/api/v1/auth/passkey/login/finish', {
        method: 'POST',
        body: JSON.stringify({ challengeId: start.challengeId, credential }),
      })
      await finishLogin()
    } catch (err) {
      setError(authErrorMessage(err, t('Passkey 登录失败，请重试')))
    } finally {
      setBusy('')
    }
  }

  const totpLogin = async () => {
    const name = username.trim()
    const value = code.trim()
    if (!name) {
      setError(t('请输入用户名'))
      return
    }
    if (!/^\d{6}$/.test(value)) {
      setError(t('请输入 6 位验证码'))
      return
    }
    setBusy('totp')
    setError('')
    try {
      await api('/api/v1/auth/totp/login', {
        method: 'POST',
        body: JSON.stringify({ username: name, code: value }),
      })
      await finishLogin()
    } catch (err) {
      setError(authErrorMessage(err, t('登录失败，验证码或用户名不正确')))
    } finally {
      setBusy('')
    }
  }

  const recoveryLogin = async () => {
    const name = username.trim()
    const value = recoveryCode.trim()
    if (!name) {
      setError(t('请输入用户名'))
      return
    }
    if (!value) {
      setError(t('请输入恢复码'))
      return
    }
    setBusy('recovery')
    setError('')
    try {
      await api('/api/v1/auth/recovery/login', {
        method: 'POST',
        body: JSON.stringify({ username: name, code: value }),
      })
      await finishLogin()
    } catch (err) {
      setError(authErrorMessage(err, t('登录失败，恢复码或用户名不正确')))
    } finally {
      setBusy('')
    }
  }

  if (demoMode) {
    return (
      <div className="center-page">
        <Card style={{ width: 380 }}>
          <Typography.Title level={4} style={{ marginTop: 0, marginBottom: 0 }}>
            Mingyu
          </Typography.Title>
          <Typography.Paragraph type="secondary" style={{ marginTop: 12 }}>
            {t('演示账号：user / 123456')}
          </Typography.Paragraph>
          {hint ? (
            <Alert type="info" showIcon message={hint} style={{ marginBottom: 12 }} />
          ) : null}
          {qrMode ? (
            <>
              <QRLoginPanel onDone={onDone} />
              <Flex justify="center" style={{ marginTop: 12 }}>
                <Typography.Link onClick={() => setQrMode(false)}>
                  {t('使用账号密码登录')}
                </Typography.Link>
              </Flex>
            </>
          ) : (
            <>
              <Form layout="vertical" onFinish={() => void submitDemo()}>
            <Form.Item style={{ marginBottom: 16 }}>
              <Input
                size="large"
                value={username}
                placeholder={t('用户名')}
                autoComplete="username"
                autoFocus
                onChange={(event) => setUsername(event.target.value)}
              />
            </Form.Item>
            <Form.Item style={{ marginBottom: 16 }}>
              <Input.Password
                size="large"
                value={password}
                placeholder={t('密码')}
                autoComplete="current-password"
                onChange={(event) => setPassword(event.target.value)}
              />
            </Form.Item>
            <Form.Item style={{ marginBottom: 0 }}>
              <Button type="primary" size="large" block htmlType="submit" loading={busy === 'demo'}>
                {t('登录')}
              </Button>
            </Form.Item>
          </Form>
          {error ? (
            <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} />
          ) : null}
              <Flex justify="center" style={{ marginTop: 12 }}>
                <Typography.Link onClick={() => setQrMode(true)}>
                  {t('使用手机扫码登录')}
                </Typography.Link>
              </Flex>
            </>
          )}
        </Card>
      </div>
    )
  }

  if (devMode) {
    return (
      <div className="center-page">
        <Card style={{ width: 360 }}>
          <Typography.Title level={4} style={{ marginTop: 0, marginBottom: 0 }}>
            Mingyu
          </Typography.Title>
          <Typography.Paragraph type="secondary" style={{ marginTop: 12 }}>
            {t('开发模式:输入任意用户名即可登录,第一个用户会成为管理员。')}
          </Typography.Paragraph>
          {hint ? (
            <Alert type="info" showIcon message={hint} style={{ marginBottom: 12 }} />
          ) : null}
          {qrMode ? (
            <>
              <QRLoginPanel onDone={onDone} />
              <Flex justify="center" style={{ marginTop: 12 }}>
                <Typography.Link onClick={() => setQrMode(false)}>
                  {t('使用用户名登录')}
                </Typography.Link>
              </Flex>
            </>
          ) : (
            <>
              <Form layout="vertical" onFinish={() => void submitDev()}>
            <Form.Item style={{ marginBottom: 16 }}>
              <Input
                size="large"
                value={username}
                placeholder={t('用户名')}
                autoFocus
                onChange={(event) => setUsername(event.target.value)}
              />
            </Form.Item>
            <Form.Item style={{ marginBottom: 0 }}>
              <Button type="primary" size="large" block htmlType="submit" loading={busy === 'dev'}>
                {t('登录')}
              </Button>
            </Form.Item>
          </Form>
          {error ? (
            <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} />
          ) : null}
              <Flex justify="center" style={{ marginTop: 12 }}>
                <Typography.Link onClick={() => setQrMode(true)}>
                  {t('使用手机扫码登录')}
                </Typography.Link>
              </Flex>
            </>
          )}
          {boot.registrationEnabled ? (
            <Flex justify="center" style={{ marginTop: 14 }}>
              <Typography.Link
                onClick={() => {
                  navigate('/register' + window.location.hash)
                }}
              >
                {t('有邀请码？注册')}
              </Typography.Link>
            </Flex>
          ) : null}
        </Card>
      </div>
    )
  }

  const enabledMethods = [
    'qr' as const,
    boot.passkeyEnabled ? ('passkey' as const) : null,
    boot.totpEnabled ? ('totp' as const) : null,
    boot.recoveryEnabled ? ('recovery' as const) : null,
  ].filter(Boolean) as LoginMethod[]
  const activeMethod = enabledMethods.includes(method) ? method : (enabledMethods[0] ?? 'qr')

  const tabItems = enabledMethods.map((key) => {
    if (key === 'qr') {
      return {
        key: 'qr',
        label: displayName('qr'),
        children: <QRLoginPanel onDone={onDone} />,
      }
    }
    if (key === 'passkey') {
      return {
        key: 'passkey',
        label: displayName('passkey'),
        children: (
          <Flex vertical gap={12}>
            <Typography.Text type="secondary">
              {t('使用此设备上已绑定的通行密钥（Touch ID、Windows Hello、安全密钥等）登录。')}
            </Typography.Text>
            <Button
              type="primary"
              size="large"
              block
              loading={busy === 'passkey'}
              onClick={() => void passkeyLogin()}
            >
              {t('使用 Passkey 登录')}
            </Button>
          </Flex>
        ),
      }
    }
    if (key === 'totp') {
      return {
        key: 'totp',
        label: displayName('totp'),
        children: (
          <Form layout="vertical" onFinish={() => void totpLogin()}>
            <Form.Item label={t('用户名')} style={{ marginBottom: 16 }}>
              <Input
                size="large"
                value={username}
                placeholder={t('用户名')}
                autoFocus
                autoComplete="username"
                onChange={(event) => setUsername(event.target.value)}
              />
            </Form.Item>
            <Form.Item label={t('验证码')} style={{ marginBottom: 16 }}>
              <Input
                size="large"
                value={code}
                placeholder={t('身份验证器中的 6 位数字')}
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                onChange={(event) => setCode(event.target.value.replace(/\D/g, '').slice(0, 6))}
              />
            </Form.Item>
            <Form.Item style={{ marginBottom: 0 }}>
              <Button type="primary" size="large" block htmlType="submit" loading={busy === 'totp'}>
                {t('验证并登录')}
              </Button>
            </Form.Item>
          </Form>
        ),
      }
    }
    return {
      key: 'recovery',
      label: displayName('recovery'),
      children: (
        <Form layout="vertical" onFinish={() => void recoveryLogin()}>
          <Form.Item label={t('用户名')} style={{ marginBottom: 16 }}>
            <Input
              size="large"
              value={username}
              placeholder={t('用户名')}
              autoFocus
              autoComplete="username"
              onChange={(event) => setUsername(event.target.value)}
            />
          </Form.Item>
          <Form.Item label={t('恢复码')} style={{ marginBottom: 16 }}>
            <Input
              size="large"
              value={recoveryCode}
              placeholder={t('输入一个尚未使用的恢复码')}
              autoComplete="off"
              onChange={(event) => setRecoveryCode(event.target.value)}
            />
          </Form.Item>
          <Form.Item style={{ marginBottom: 0 }}>
            <Button
              type="primary"
              size="large"
              block
              htmlType="submit"
              loading={busy === 'recovery'}
            >
              {t('使用恢复码登录')}
            </Button>
          </Form.Item>
        </Form>
      ),
    }
  })

  return (
    <div className="center-page">
      <Card style={{ width: 400 }}>
        <Typography.Title level={4} style={{ marginTop: 0, marginBottom: 0 }}>
          Mingyu
        </Typography.Title>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 12, marginTop: 12 }}>
          {t('使用内置账号登录。')}
        </Typography.Paragraph>
        {hint ? (
          <Alert type="info" showIcon message={hint} style={{ marginBottom: 12 }} />
        ) : null}

        <Tabs
          activeKey={activeMethod}
          onChange={(key) => {
            setMethod(key as LoginMethod)
            if (key !== 'qr') {
              setError('')
              setQrMode(false)
            }
          }}
          items={tabItems}
        />

        {error ? (
          <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} />
        ) : null}

        {boot.registrationEnabled ? (
          <Flex justify="center" style={{ marginTop: 16 }}>
            <Typography.Link
              onClick={() => {
                navigate('/register' + window.location.hash)
              }}
            >
              {boot.inviteRequired ? t('有邀请码？注册') : t('还没有账号？注册')}
            </Typography.Link>
          </Flex>
        ) : null}
      </Card>
    </div>
  )
}
