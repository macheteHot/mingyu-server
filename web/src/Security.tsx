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
  Table,
  Tag,
  Typography,
} from 'antd'
import {
  CopyOutlined,
  DeleteOutlined,
  KeyOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyOutlined,
} from '@ant-design/icons'
import { api } from './api'
import { authErrorMessage, errorText } from './auth'
import { copyText } from './clipboard'
import { useT } from './i18n'
import RecoveryCodes from './RecoveryCodes'
import type { V1Passkey, V1SecuritySummary, V1Session } from './v1'
import {
  createPasskey,
  type PublicKeyCredentialCreationOptionsJSON,
} from './webauthn'

type Props = {
  onUpdated?: () => Promise<void> | void
}

function formatDate(value: string | number | null | undefined): string {
  if (!value) return '—'
  const date = typeof value === 'number' ? new Date(value < 1e12 ? value * 1000 : value) : new Date(value)
  if (Number.isNaN(date.getTime())) return String(value)
  return date.toLocaleString()
}

export default function Security({ onUpdated }: Props) {
  const t = useT()
  const { message } = App.useApp()
  const [summary, setSummary] = useState<V1SecuritySummary | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [passkeyName, setPasskeyName] = useState('')
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauthUri: string } | null>(null)
  const [totpCode, setTotpCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)

  const load = useCallback(async () => {
    try {
      setSummary(await api<V1SecuritySummary>('/api/v1/me/security'))
      setError('')
    } catch (err) {
      setError(errorText(err, t('无法加载安全设置')))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const addPasskey = async () => {
    setBusy('passkey')
    setError('')
    try {
      const start = await api<{ challengeId: string; publicKey: PublicKeyCredentialCreationOptionsJSON }>(
        '/api/v1/me/passkeys/start',
        { method: 'POST', body: JSON.stringify({}) },
      )
      const credential = await createPasskey(start.publicKey)
      const name = passkeyName.trim()
      await api('/api/v1/me/passkeys/finish', {
        method: 'POST',
        body: JSON.stringify({
          challengeId: start.challengeId,
          credential,
          ...(name ? { name } : {}),
        }),
      })
      setPasskeyName('')
      message.success(t('已添加通行密钥'))
      await load()
    } catch (err) {
      setError(authErrorMessage(err, t('添加通行密钥失败')))
    } finally {
      setBusy('')
    }
  }

  const removePasskey = async (passkey: V1Passkey) => {
    setBusy('passkey-' + passkey.id)
    setError('')
    try {
      await api(`/api/v1/me/passkeys/${encodeURIComponent(passkey.id)}`, { method: 'DELETE' })
      message.success(t('已删除通行密钥'))
      await load()
    } catch (err) {
      setError(errorText(err, t('删除通行密钥失败')))
    } finally {
      setBusy('')
    }
  }

  const startTotp = async () => {
    setBusy('start-totp')
    setError('')
    try {
      const result = await api<{ secret: string; otpauthUri: string }>('/api/v1/me/totp/start', {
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
      message.success(t('已启用 TOTP 验证器'))
      await load()
      await onUpdated?.()
    } catch (err) {
      setError(authErrorMessage(err, t('验证码不正确，请重试')))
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
      message.success(t('已停用 TOTP 验证器'))
      await load()
      await onUpdated?.()
    } catch (err) {
      setError(authErrorMessage(err, t('停用验证器失败')))
    } finally {
      setBusy('')
    }
  }

  const regenerateRecovery = async () => {
    setBusy('recovery')
    setError('')
    try {
      const result = await api<{ recoveryCodes: string[] }>('/api/v1/me/recovery/regenerate', {
        method: 'POST',
        body: JSON.stringify({}),
      })
      setRecoveryCodes(result.recoveryCodes ?? [])
      await load()
    } catch (err) {
      setError(authErrorMessage(err, t('重新生成恢复码失败')))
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

  const revokeSession = async (session: V1Session) => {
    setBusy('session-' + session.id)
    setError('')
    try {
      await api(`/api/v1/me/sessions/${encodeURIComponent(session.id)}`, { method: 'DELETE' })
      message.success(t('已撤销该会话'))
      await load()
    } catch (err) {
      setError(errorText(err, t('撤销会话失败')))
    } finally {
      setBusy('')
    }
  }

  const revokeOthers = async () => {
    setBusy('revoke-others')
    setError('')
    try {
      await api('/api/v1/me/sessions/revoke-others', {
        method: 'POST',
        body: JSON.stringify({}),
      })
      message.success(t('已撤销其他所有会话'))
      await load()
    } catch (err) {
      setError(errorText(err, t('撤销其他会话失败')))
    } finally {
      setBusy('')
    }
  }

  const sessionColumns = [
    {
      title: t('设备 / 客户端'),
      key: 'agent',
      render: (_: unknown, session: V1Session) => (
        <Flex vertical style={{ lineHeight: 1.35, minWidth: 180 }}>
          <Space size={6} wrap>
            <Typography.Text>{session.userAgent || t('未知设备')}</Typography.Text>
            {session.current ? <Tag color="#3aa76d">{t('当前')}</Tag> : null}
            {session.revoked ? <Tag>{t('已撤销')}</Tag> : null}
          </Space>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {session.ip || t('未知 IP')}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('最近活动'),
      dataIndex: 'lastSeenAt',
      key: 'lastSeenAt',
      render: (value: string) => (
        <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
      ),
    },
    {
      title: t('过期时间'),
      dataIndex: 'expiresAt',
      key: 'expiresAt',
      render: (value: string) => (
        <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
      ),
    },
    {
      title: '',
      key: 'actions',
      align: 'right' as const,
      render: (_: unknown, session: V1Session) =>
        session.current ? (
          <Typography.Text type="secondary">{t('当前会话')}</Typography.Text>
        ) : (
          <Popconfirm
            title={t('撤销此会话？')}
            description={t('该设备将需要重新登录。')}
            okText={t('撤销')}
            cancelText={t('取消')}
            okButtonProps={{ danger: true }}
            disabled={session.revoked || busy === 'session-' + session.id}
            onConfirm={() => void revokeSession(session)}
          >
            <Button
              size="small"
              danger
              disabled={session.revoked}
              loading={busy === 'session-' + session.id}
            >
              {t('撤销')}
            </Button>
          </Popconfirm>
        ),
    },
  ]

  return (
    <>
      <Flex align="baseline" justify="space-between" gap={16} style={{ margin: '26px 0 14px' }}>
        <Typography.Title level={5} style={{ margin: 0 }}>
          {t('账号安全')}
        </Typography.Title>
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          {t('刷新')}
        </Button>
      </Flex>

      {error ? (
        <Alert type="error" showIcon message={error} style={{ marginBottom: 16 }} />
      ) : null}

      <Flex gap={16} wrap align="stretch" style={{ marginBottom: 16 }}>
      <Card
        title={t('恢复码')}
        style={{ flex: '1 1 460px', minWidth: 0, height: '100%', order: 1 }}
        loading={loading && !summary}
      >
        <Flex align="center" justify="space-between" gap={16} wrap>
          <Flex vertical gap={4}>
            <Typography.Text>
              {t('剩余可用恢复码：')}<Typography.Text strong>{summary?.recoveryRemaining ?? 0}</Typography.Text>
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {t('恢复码用于在无法使用通行密钥和验证器时登录。重新生成后，旧恢复码将全部失效。')}
            </Typography.Text>
          </Flex>
          <Popconfirm
            title={t('重新生成恢复码？')}
            description={t('所有旧的恢复码会立即失效，新恢复码只显示一次。')}
            okText={t('重新生成')}
            cancelText={t('取消')}
            okButtonProps={{ danger: true }}
            disabled={busy === 'recovery'}
            onConfirm={() => void regenerateRecovery()}
          >
            <Button danger loading={busy === 'recovery'}>
              {t('重新生成恢复码')}
            </Button>
          </Popconfirm>
        </Flex>
      </Card>

      <Card
        title={
          <Space>
            <KeyOutlined />
            <span>{t('通行密钥（Passkey）')}</span>
          </Space>
        }
        style={{ flex: '1 1 100%', minWidth: 0, order: 3 }}
        loading={loading && !summary}
      >
        <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
          {t('通行密钥无需密码即可安全登录，可使用 Touch ID、Windows Hello 或安全密钥。')}
        </Typography.Paragraph>
        <Space.Compact style={{ width: '100%', maxWidth: 480, marginBottom: 16 }}>
          <Input
            value={passkeyName}
            placeholder={t('设备名称，例如 MacBook Touch ID')}
            maxLength={64}
            onChange={(event) => setPasskeyName(event.target.value)}
            onPressEnter={() => void addPasskey()}
          />
          <Button
            type="primary"
            icon={<PlusOutlined />}
            loading={busy === 'passkey'}
            onClick={() => void addPasskey()}
          >
            {t('添加 Passkey')}
          </Button>
        </Space.Compact>
        <Table<V1Passkey>
          rowKey="id"
          size="small"
          pagination={false}
          scroll={{ x: 480 }}
          dataSource={summary?.passkeys ?? []}
          locale={{ emptyText: t('还没有绑定通行密钥。') }}
          columns={[
            { title: t('名称'), dataIndex: 'name', key: 'name', render: (value: string) => value || t('未命名设备') },
            {
              title: t('创建时间'),
              dataIndex: 'createdAt',
              key: 'createdAt',
              render: (value: string) => (
                <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
              ),
            },
            {
              title: t('最后使用'),
              dataIndex: 'lastUsedAt',
              key: 'lastUsedAt',
              render: (value: string | null) => (
                <Typography.Text type="secondary">
                  {value ? formatDate(value) : t('从未')}
                </Typography.Text>
              ),
            },
            {
              title: '',
              key: 'actions',
              align: 'right',
              render: (_: unknown, passkey: V1Passkey) => (
                <Popconfirm
                  title={t('删除通行密钥「{0}」？', passkey.name || t('未命名设备'))}
                  description={t('删除后该设备将无法再使用此通行密钥登录。')}
                  okText={t('删除')}
                  cancelText={t('取消')}
                  okButtonProps={{ danger: true }}
                  disabled={busy === 'passkey-' + passkey.id}
                  onConfirm={() => void removePasskey(passkey)}
                >
                  <Button
                    size="small"
                    danger
                    icon={<DeleteOutlined />}
                    loading={busy === 'passkey-' + passkey.id}
                  >
                    {t('删除')}
                  </Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Card>

      <Card
        title={
          <Space>
            <SafetyOutlined />
            <span>{t('TOTP 身份验证器')}</span>
          </Space>
        }
        style={{ flex: '1 1 460px', minWidth: 0, height: '100%', order: 2 }}
        loading={loading && !summary}
      >
        {summary?.totpEnabled ? (
          <Flex align="center" justify="space-between" gap={16} wrap>
            <Flex vertical gap={4}>
              <Space>
                <Tag color="#3aa76d">{t('已启用')}</Tag>
                <Typography.Text>{t('登录时使用身份验证器中的 6 位验证码')}</Typography.Text>
              </Space>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {t('如需更换设备，请先停用后再重新设置。')}
              </Typography.Text>
            </Flex>
            <Popconfirm
              title={t('停用 TOTP 验证器？')}
              description={t('停用后将无法使用验证码登录。')}
              okText={t('停用')}
              cancelText={t('取消')}
              okButtonProps={{ danger: true }}
              disabled={busy === 'disable-totp'}
              onConfirm={() => void disableTotp()}
            >
              <Button danger loading={busy === 'disable-totp'}>
                {t('停用验证器')}
              </Button>
            </Popconfirm>
          </Flex>
        ) : totpSetup ? (
          <Flex vertical gap={16}>
            <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
              {t('用身份验证器扫描二维码，或手动输入密钥，然后输入 6 位验证码完成启用。')}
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
              <Flex vertical gap={10} style={{ flex: 1, minWidth: 220 }}>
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
            <Form
              layout="vertical"
              onFinish={() => void enableTotp()}
              style={{ maxWidth: 360 }}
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
                  onChange={(event) =>
                    setTotpCode(event.target.value.replace(/\D/g, '').slice(0, 6))
                  }
                />
              </Form.Item>
              <Space wrap>
                <Button type="primary" htmlType="submit" loading={busy === 'enable-totp'}>
                  {t('启用')}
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
          <Flex align="center" justify="space-between" gap={16} wrap>
            <Typography.Text type="secondary">
              {t('未启用。启用后每次登录需要输入身份验证器生成的 6 位验证码。')}
            </Typography.Text>
            <Button type="primary" loading={busy === 'start-totp'} onClick={() => void startTotp()}>
              {t('设置验证器')}
            </Button>
          </Flex>
        )}
      </Card>
      </Flex>

      {recoveryCodes ? (
        <RecoveryCodes
          codes={recoveryCodes}
          style={{ marginBottom: 16 }}
          onConfirm={() => setRecoveryCodes(null)}
          confirmText={t('我已保存，关闭')}
        />
      ) : null}

      <Card
        title={t('登录会话')}
        extra={
          <Popconfirm
            title={t('撤销其他所有会话？')}
            description={t('其他设备上的登录状态将立即失效。')}
            okText={t('撤销其他会话')}
            cancelText={t('取消')}
            okButtonProps={{ danger: true }}
            disabled={busy === 'revoke-others'}
            onConfirm={() => void revokeOthers()}
          >
            <Button danger loading={busy === 'revoke-others'}>
              {t('撤销其他会话')}
            </Button>
          </Popconfirm>
        }
        loading={loading && !summary}
      >
        <Table<V1Session>
          rowKey="id"
          size="small"
          pagination={false}
          scroll={{ x: 720 }}
          dataSource={summary?.sessions ?? []}
          locale={{ emptyText: t('没有会话记录。') }}
          columns={sessionColumns}
        />
      </Card>
    </>
  )
}
