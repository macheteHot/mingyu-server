import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Flex,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd'
import { CopyOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { errorText } from './auth'
import { copyText } from './clipboard'
import { t, useT } from './i18n'

type InviteRow = {
  id: string
  prefix: string
  purpose: string
  isAdmin: boolean
  expiresAt: string | number | null
  maxUses: number
  uses: number
  revoked: boolean
  createdAt: string | number
  usedBy?: string
  usedAt?: string | number | null
}

type CreatedInvite = {
  id: string
  token: string
  url: string
  purpose: string
  isAdmin: boolean
  expiresAt: string | number | null
  maxUses: number
  createdAt: string | number
}

function formatDate(value: string | number | null | undefined): string {
  if (value === null || value === undefined || value === '') return t('永不过期')
  if (typeof value === 'number') {
    if (value <= 0) return t('永不过期')
    const date = new Date(value < 1e12 ? value * 1000 : value)
    return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString()
  }
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

function isExpired(value: string | number | null | undefined): boolean {
  if (value === null || value === undefined || value === '') return false
  if (typeof value === 'number') {
    if (value <= 0) return false
    const ms = value < 1e12 ? value * 1000 : value
    return ms <= Date.now()
  }
  const ms = new Date(value).getTime()
  return !Number.isNaN(ms) && ms <= Date.now()
}

function inviteStatus(invite: InviteRow): { text: string; color?: string } {
  if (invite.revoked) return { text: t('已撤销') }
  if (invite.maxUses > 0 && invite.uses >= invite.maxUses) return { text: t('已用完') }
  if (isExpired(invite.expiresAt)) return { text: t('已过期') }
  return { text: t('有效'), color: '#3aa76d' }
}

function normalizeUrl(url: string, token: string): string {
  if (!url) return token
  if (/^https?:\/\//i.test(url)) return url
  if (url.startsWith('/')) return window.location.origin + url
  return url
}

export default function Invites() {
  const t = useT()
  const { message } = App.useApp()
  const [invites, setInvites] = useState<InviteRow[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [hidden, setHidden] = useState(false)
  const [created, setCreated] = useState<CreatedInvite | null>(null)
  const [purpose, setPurpose] = useState<'register' | 'admin'>('register')
  const [isAdmin, setIsAdmin] = useState(false)
  const [maxUses, setMaxUses] = useState<number | null>(1)
  const [expiresInHours, setExpiresInHours] = useState<number | null>(0)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await api<InviteRow[]>('/api/admin/invites')
      setInvites(Array.isArray(data) ? data : [])
      setError('')
    } catch (err) {
      if (err instanceof ApiError && err.status === 403) {
        setHidden(true)
        setError('')
      } else {
        setError(errorText(err, t('无法读取邀请列表')))
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const create = async () => {
    if (busy) return
    setBusy('create')
    setError('')
    try {
      const result = await api<CreatedInvite>('/api/admin/invites', {
        method: 'POST',
        body: JSON.stringify({
          purpose,
          isAdmin: purpose === 'admin' ? isAdmin : false,
          maxUses: maxUses ?? 1,
          expiresInHours: expiresInHours ?? 0,
        }),
      })
      setCreated(result)
      message.success(t('邀请链接已创建'))
      await load()
    } catch (err) {
      setError(errorText(err, t('创建邀请失败')))
    } finally {
      setBusy('')
    }
  }

  const revoke = async (invite: InviteRow) => {
    setBusy(invite.id)
    setError('')
    try {
      await api(`/api/admin/invites/${encodeURIComponent(invite.id)}`, { method: 'DELETE' })
      message.success(t('邀请已撤销'))
      await load()
    } catch (err) {
      setError(errorText(err, t('撤销邀请失败')))
    } finally {
      setBusy('')
    }
  }

  const copyCreated = async () => {
    if (!created) return
    const text = normalizeUrl(created.url, created.token)
    const ok = await copyText(text)
    if (ok) message.success(t('邀请链接已复制'))
    else message.error(t('复制失败，请手动选择复制'))
  }

  const copyToken = async () => {
    if (!created) return
    const ok = await copyText(created.token)
    if (ok) message.success(t('邀请码已复制'))
    else message.error(t('复制失败，请手动选择复制'))
  }

  if (hidden) return null

  return (
    <Card
      title={t('邀请注册')}
      style={{ marginTop: 16 }}
      extra={
        <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
          {t('刷新')}
        </Button>
      }
    >
      <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
        {t('生成邀请链接后，新用户可通过链接使用 Passkey 或 TOTP 注册内置账号。邀请码只在创建时显示一次。')}
      </Typography.Paragraph>

      {created ? (
        <Card
          style={{ marginBottom: 16, borderColor: '#3aa76d' }}
          title={t('邀请链接（只显示这一次）')}
          extra={<Tag color="#3aa76d">{created.purpose === 'admin' ? t('管理员注册') : t('普通注册')}</Tag>}
        >
          <Flex vertical gap={10}>
            <div>
              <Typography.Text type="secondary">{t('邀请链接')}</Typography.Text>
              <pre className="code-block" style={{ margin: '6px 0 0', whiteSpace: 'pre-wrap' }}>
                {normalizeUrl(created.url, created.token)}
              </pre>
            </div>
            <div>
              <Typography.Text type="secondary">{t('邀请码')}</Typography.Text>
              <pre className="code-block" style={{ margin: '6px 0 0', whiteSpace: 'pre-wrap' }}>
                {created.token}
              </pre>
            </div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {created.maxUses > 0 ? t('可使用 {0} 次', created.maxUses) : t('不限使用次数')} ·{' '}
              {t('有效期至')} {formatDate(created.expiresAt)}
            </Typography.Text>
            <Space wrap>
              <Button type="primary" icon={<CopyOutlined />} onClick={() => void copyCreated()}>
                {t('复制链接')}
              </Button>
              <Button icon={<CopyOutlined />} onClick={() => void copyToken()}>
                {t('复制邀请码')}
              </Button>
              <Button onClick={() => setCreated(null)}>{t('我已保存，关闭')}</Button>
            </Space>
          </Flex>
        </Card>
      ) : null}

      <Flex gap={12} wrap align="flex-end" style={{ marginBottom: 16 }}>
        <div>
          <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 4 }}>
            {t('用途')}
          </Typography.Text>
          <Select
            value={purpose}
            style={{ width: 140 }}
            onChange={(value: 'register' | 'admin') => {
              setPurpose(value)
              if (value !== 'admin') setIsAdmin(false)
            }}
            options={[
              { value: 'register', label: t('普通注册') },
              { value: 'admin', label: t('管理员注册') },
            ]}
          />
        </div>
        {purpose === 'admin' ? (
          <div>
            <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 4 }}>
              {t('授予管理员')}
            </Typography.Text>
            <Switch checked={isAdmin} onChange={setIsAdmin} />
          </div>
        ) : null}
        <div>
          <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 4 }}>
            {t('最大使用次数（0 不限）')}
          </Typography.Text>
          <InputNumber
            min={0}
            precision={0}
            value={maxUses}
            style={{ width: 150 }}
            onChange={(value) => setMaxUses(value ?? 0)}
          />
        </div>
        <div>
          <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 4 }}>
            {t('有效小时数（0 永久）')}
          </Typography.Text>
          <InputNumber
            min={0}
            max={8760}
            precision={0}
            value={expiresInHours}
            style={{ width: 150 }}
            onChange={(value) => setExpiresInHours(value ?? 0)}
          />
        </div>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          loading={busy === 'create'}
          onClick={() => void create()}
        >
          {t('创建邀请')}
        </Button>
      </Flex>

      <Table<InviteRow>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={invites}
        pagination={false}
        scroll={{ x: 900 }}
        locale={{ emptyText: t('还没有邀请链接。') }}
        columns={[
          {
            title: t('邀请码前缀'),
            dataIndex: 'prefix',
            key: 'prefix',
            render: (value: string) => <Typography.Text code>{value}</Typography.Text>,
          },
          {
            title: t('用途'),
            dataIndex: 'purpose',
            key: 'purpose',
            render: (value: string, row) => (
              <Space size={4} wrap>
                <Tag color={value === 'admin' ? '#3aa76d' : undefined}>
                  {value === 'admin' ? t('管理员注册') : t('普通注册')}
                </Tag>
                {row.isAdmin ? <Tag color="#3aa76d">{t('管理员')}</Tag> : null}
              </Space>
            ),
          },
          {
            title: t('状态'),
            key: 'status',
            render: (_, row) => {
              const status = inviteStatus(row)
              return <Tag color={status.color}>{status.text}</Tag>
            },
          },
          {
            title: t('使用次数'),
            key: 'uses',
            render: (_, row) => (
              <Typography.Text type="secondary">
                {row.uses} / {row.maxUses > 0 ? row.maxUses : t('不限')}
              </Typography.Text>
            ),
          },
          {
            title: t('有效期至'),
            dataIndex: 'expiresAt',
            key: 'expiresAt',
            render: (value: string | number | null) => (
              <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
            ),
          },
          {
            title: t('创建时间'),
            dataIndex: 'createdAt',
            key: 'createdAt',
            render: (value: string | number) => (
              <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
            ),
          },
          {
            title: t('使用者'),
            key: 'usedBy',
            render: (_, row) =>
              row.usedBy ? (
                <Typography.Text type="secondary">
                  {row.usedBy}
                  {row.usedAt ? ` · ${formatDate(row.usedAt)}` : ''}
                </Typography.Text>
              ) : (
                <Typography.Text type="secondary">—</Typography.Text>
              ),
          },
          {
            title: '',
            key: 'actions',
            align: 'right',
            render: (_, row) => (
              <Popconfirm
                title={t('撤销此邀请？')}
                description={t('撤销后该邀请链接将立即失效。')}
                okText={t('撤销')}
                cancelText={t('取消')}
                okButtonProps={{ danger: true }}
                disabled={row.revoked || busy === row.id}
                onConfirm={() => void revoke(row)}
              >
                <Button
                  size="small"
                  danger
                  disabled={row.revoked}
                  loading={busy === row.id}
                >
                  {t('撤销')}
                </Button>
              </Popconfirm>
            ),
          },
        ]}
      />

      {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
    </Card>
  )
}
