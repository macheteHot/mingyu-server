import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Drawer,
  Input,
  Modal,
  Flex,
  Popconfirm,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import { KeyOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import Tokens from './Tokens'
import Invites from './Invites'
import { ApiError, api } from './api'
import { t, useT } from './i18n'

type User = {
  id: string
  username: string
  displayName: string
  email: string
  issuer: string
  isAdmin: boolean
  lyricApprovalRequired: boolean
  aiRecommendationEnabled: boolean
  createdAt: string
  lastLoginAt: string
}

type UsersView = {
  users: User[]
  selfId: string
}

function sourceLabel(issuer: string): string {
  if (!issuer) return t('本地')
  if (issuer === 'builtin') return t('内置账号')
  return t('外部')
}

function formatDate(value: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

export default function Users() {
  const t = useT()
  const { message } = App.useApp()
  const [view, setView] = useState<UsersView | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [creating, showCreate] = useState(false),
    [name, setName] = useState(''),
    [createError, setCreateError] = useState('')
  const [tokenOwner, setTokenOwner] = useState<User | null>(null)
  async function create() {
    if (!name.trim() || busy) return
    setBusy('create')
    setCreateError('')
    try {
      const next = await api<UsersView>('/api/admin/users', {
        method: 'POST',
        body: JSON.stringify({ username: name.trim() }),
      })
      setView(next)
      setError('')
      showCreate(false)
      message.success(t('已创建普通用户 {0}', name.trim()))
    } catch (e) {
      setCreateError(e instanceof ApiError ? e.message : t('无法创建用户'))
    } finally {
      setBusy('')
    }
  }

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setView(await api<UsersView>('/api/admin/users'))
      setError('')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取用户列表'))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const patch = async (
    user: User,
    body: {
      isAdmin?: boolean
      lyricApprovalRequired?: boolean
      aiRecommendationEnabled?: boolean
    },
    success: string,
  ) => {
    setBusy(user.id)
    setError('')
    try {
      setView(
        await api<UsersView>(`/api/admin/users/${encodeURIComponent(user.id)}`, {
          method: 'PATCH',
          body: JSON.stringify(body),
        }),
      )
      message.success(success)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('修改失败'))
    } finally {
      setBusy('')
    }
  }

  const remove = async (user: User) => {
    setBusy(user.id)
    setError('')
    try {
      setView(
        await api<UsersView>(`/api/admin/users/${encodeURIComponent(user.id)}`, {
          method: 'DELETE',
        }),
      )
      message.success(t('已删除 {0}', user.username))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('删除失败'))
    } finally {
      setBusy('')
    }
  }

  const adminCount = view?.users.filter((u) => u.isAdmin).length ?? 0

  return (
    <>
      <Card
        title={t('用户')}
      extra={
        <Space>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              setName('')
              setCreateError('')
              showCreate(true)
            }}
          >
            {t('新增用户')}
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
            {t('刷新')}
          </Button>
        </Space>
      }
    >
      <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
        {t('可提前创建普通用户并分配客户端令牌。删除账号后再次登录会重新创建。至少要保留一名管理员。')}
      </Typography.Paragraph>
      <Modal
        title={t('新增用户')}
        open={creating}
        onCancel={() => showCreate(false)}
        onOk={create}
        confirmLoading={busy === 'create'}
        okButtonProps={{ disabled: !name.trim() }}
        okText={t('创建')}
        cancelText={t('取消')}
        destroyOnHidden
      >
        <Flex vertical gap={12}>
          <Input
            autoFocus
            placeholder={t('用户名')}
            maxLength={100}
            value={name}
            onChange={(e) => setName(e.target.value)}
            onPressEnter={(e) => {
              if (!e.nativeEvent.isComposing) void create()
            }}
          />
          <Typography.Text type="secondary">
            {t('请准确填写用户名（包括大小写）。创建后将生成本地账号，可由管理员在令牌管理中为其签发客户端令牌。')}
          </Typography.Text>
          {createError && <Alert type="error" message={createError} />}
        </Flex>
      </Modal>
      <Drawer
        title={t('管理令牌 · {0}', tokenOwner?.username ?? '')}
        open={!!tokenOwner}
        onClose={() => setTokenOwner(null)}
        size={720}
        destroyOnHidden
      >
        {tokenOwner && <Tokens key={tokenOwner.id} userID={tokenOwner.id} me={tokenOwner} />}
      </Drawer>

      <Table<User>
        rowKey="id"
        loading={loading}
        dataSource={view?.users ?? []}
        pagination={false}
        size="middle"
        locale={{ emptyText: t('还没有用户。') }}
        scroll={{ x: 960 }}
        columns={[
          {
            title: t('用户'),
            key: 'user',
            render: (_, user) => (
              <Flex vertical style={{ lineHeight: 1.35 }}>
                <Typography.Text strong>{user.username}</Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {[user.displayName, user.email].filter(Boolean).join(' · ') || '—'}
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: t('客户端令牌'),
            key: 'tokens',
            width: 115,
            render: (_, user) => (
              <Button size="small" icon={<KeyOutlined />} onClick={() => setTokenOwner(user)}>
                {t('管理令牌')}
              </Button>
            ),
          },
          {
            title: t('来源'),
            dataIndex: 'issuer',
            key: 'issuer',
            render: (value: string, user) => (
              <Typography.Text type="secondary">
                {user.lastLoginAt ? sourceLabel(value) : t('手动创建')}
              </Typography.Text>
            ),
          },
          {
            title: t('角色'),
            dataIndex: 'isAdmin',
            key: 'role',
            render: (value: boolean) =>
              value ? <Tag color="#52d6c7">{t('管理员')}</Tag> : <Tag>{t('普通用户')}</Tag>,
          },
          {
            title: t('高精度歌词审批'),
            key: 'lyricApproval',
            width: 160,
            render: (_, user) =>
              user.isAdmin ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('免审批')}
                </Typography.Text>
              ) : (
                <Space size={6}>
                  <Switch
                    size="small"
                    checked={Boolean(user.lyricApprovalRequired)}
                    loading={busy === user.id}
                    disabled={busy === user.id}
                    onChange={(checked) =>
                      void patch(
                        user,
                        { lyricApprovalRequired: checked },
                        checked ? t('已开启高精度歌词审批') : t('已关闭高精度歌词审批'),
                      )
                    }
                  />
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {user.lyricApprovalRequired ? t('需审批') : t('免审批')}
                  </Typography.Text>
                </Space>
              ),
          },
          {
            title: t('AI 推荐'),
            key: 'aiRecommendation',
            width: 150,
            render: (_, user) => (
              <Space size={6}>
                <Switch
                  size="small"
                  checked={Boolean(user.aiRecommendationEnabled)}
                  loading={busy === user.id}
                  disabled={busy === user.id}
                  onChange={(checked) =>
                    void patch(
                      user,
                      { aiRecommendationEnabled: checked },
                      checked ? t('已允许该用户使用 AI 推荐') : t('已关闭该用户的 AI 推荐'),
                    )
                  }
                />
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {user.aiRecommendationEnabled ? t('已允许') : t('未允许')}
                </Typography.Text>
              </Space>
            ),
          },
          {
            title: t('创建时间'),
            dataIndex: 'createdAt',
            key: 'createdAt',
            render: (value: string) => (
              <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
            ),
          },
          {
            title: t('最近登录'),
            dataIndex: 'lastLoginAt',
            key: 'lastLoginAt',
            render: (value: string) => (
              <Typography.Text type="secondary">{formatDate(value)}</Typography.Text>
            ),
          },
          {
            title: '',
            key: 'actions',
            align: 'right',
            render: (_, user) => {
              const self = user.id === view?.selfId
              const lastAdmin = user.isAdmin && adminCount <= 1
              if (self) return <Typography.Text type="secondary">{t('当前账号')}</Typography.Text>
              return (
                <Space size={6}>
                  <Tooltip title={lastAdmin ? t('至少要保留一名管理员') : undefined}>
                    <Button
                      size="small"
                      disabled={busy === user.id || lastAdmin}
                      onClick={() =>
                        void patch(
                          user,
                          { isAdmin: !user.isAdmin },
                          user.isAdmin ? t('已取消管理员') : t('已设为管理员'),
                        )
                      }
                    >
                      {user.isAdmin ? t('取消管理员') : t('设为管理员')}
                    </Button>
                  </Tooltip>
                  <Popconfirm
                    title={t('删除用户「{0}」?', user.username)}
                    description={t('其令牌、歌单、收藏和播放记录会一并删除。')}
                    okText={t('删除')}
                    cancelText={t('取消')}
                    okButtonProps={{ danger: true }}
                    disabled={busy === user.id || lastAdmin}
                    onConfirm={() => void remove(user)}
                  >
                    <Tooltip title={lastAdmin ? t('至少要保留一名管理员') : undefined}>
                      <Button size="small" danger disabled={busy === user.id || lastAdmin}>
                        {t('删除')}
                      </Button>
                    </Tooltip>
                  </Popconfirm>
                </Space>
              )
            },
          },
        ]}
      />

      {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
      </Card>
      <Invites />
    </>
  )
}
