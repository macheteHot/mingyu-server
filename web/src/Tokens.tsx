import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Flex,
  Input,
  Modal,
  Popconfirm,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import { CopyOutlined, DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { useT } from './i18n'
import { palette } from './theme'
import type { CreatedToken, Me, Token } from './types'

type Props = {
  me: Pick<Me, 'username'>
  userID?: string
}

export default function Tokens({ userID }: Props) {
  const t = useT()
  const endpoint = userID
    ? `/api/admin/users/${encodeURIComponent(userID)}/tokens`
    : '/api/v1/me/tokens'
  const { message } = App.useApp()
  const [tokens, setTokens] = useState<Token[]>([])
  const [created, setCreated] = useState<CreatedToken | null>(null)
  const [name, setName] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<Token | null>(null)
  const [editName, setEditName] = useState('')
  const [renaming, setRenaming] = useState(false)

  const load = useCallback(async () => {
    try {
      type TokenList = Token[] | { tokens?: Token[]; items?: Token[] }
      const data = await api<TokenList>(endpoint)
      setTokens(Array.isArray(data) ? data : (data.tokens ?? data.items ?? []))
      setError('')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法加载令牌'))
    } finally {
      setLoading(false)
    }
  }, [endpoint])

  useEffect(() => {
    void load()
  }, [load])

  const create = async () => {
    if (creating) return
    setCreating(true)
    try {
      const result = await api<CreatedToken>(endpoint, {
        method: 'POST',
        body: JSON.stringify({ name: name.trim() }),
      })
      setCreated(result)
      setName('')
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('创建失败'))
    } finally {
      setCreating(false)
    }
  }

  const rename = async () => {
    if (!editing || renaming) return
    const trimmed = editName.trim()
    if (!trimmed) return
    setRenaming(true)
    try {
      const updated = await api<{ id: string; name: string }>(
        `${endpoint}/${encodeURIComponent(editing.id)}`,
        { method: 'PATCH', body: JSON.stringify({ name: trimmed }) },
      )
      setTokens((prev) => prev.map((tok) => (tok.id === updated.id ? { ...tok, name: updated.name } : tok)))
      if (created?.id === updated.id) setCreated({ ...created, name: updated.name })
      setEditing(null)
      message.success(t('令牌已重命名'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('重命名失败'))
    } finally {
      setRenaming(false)
    }
  }

  const remove = async (id: string) => {
    try {
      await api(`${endpoint}/${encodeURIComponent(id)}`, { method: 'DELETE' })
      if (created?.id === id) setCreated(null)
      message.success(t('令牌已删除'))
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('删除失败'))
    }
  }

  const copy = async () => {
    if (!created) return
    try {
      await navigator.clipboard.writeText(created.token)
      message.success(t('已复制到剪贴板'))
    } catch {
      message.error(t('复制失败,请手动选择'))
    }
  }

  return (
    <>
      {created ? (
        <Card
          style={{ marginBottom: 16, borderColor: palette.accent }}
          title={t('新令牌(只显示这一次)')}
        >
          <div className="code-block">{created.token}</div>
          <Space style={{ marginTop: 12 }}>
            <Button type="primary" icon={<CopyOutlined />} onClick={() => void copy()}>
              {t('复制')}
            </Button>
            <Button onClick={() => setCreated(null)}>{t('我已保存,关闭')}</Button>
          </Space>
        </Card>
      ) : null}

      <Card title={t('已创建的令牌')}>
        <Flex gap={8} wrap style={{ marginBottom: 12 }}>
          <Input
            value={name}
            placeholder={t('设备名,例如 Pixel 7')}
            onChange={(event) => setName(event.target.value)}
            onPressEnter={() => void create()}
            style={{ maxWidth: 280 }}
          />
          <Button
            type="primary"
            icon={<PlusOutlined />}
            loading={creating}
            onClick={() => void create()}
          >
            {t('添加')}
          </Button>
        </Flex>
        <Table<Token>
          rowKey="id"
          scroll={{ x: 530 }}
          loading={loading}
          dataSource={tokens}
          pagination={false}
          size="small"
          locale={{ emptyText: t('还没有令牌。') }}
          columns={[
            {
              title: t('名称'),
              dataIndex: 'name',
              key: 'name',
              render: (value: string, token) => (
                <Space size={4} wrap>
                  <span>{value}</span>
                  {token.source === 'app_handoff' ? (
                    <>
                      <Tag color="blue" style={{ marginInlineEnd: 0 }}>
                        {t('客户端使用')}
                      </Tag>
                      <Tag color="green" style={{ marginInlineEnd: 0 }}>
                        {t('自动生成')}
                      </Tag>
                    </>
                  ) : null}
                </Space>
              ),
            },
            {
              title: t('前缀'),
              dataIndex: 'prefix',
              key: 'prefix',
              render: (value: string) => <Typography.Text code>{value}</Typography.Text>,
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
              render: (_, token) => (
                <Space size={6}>
                  <Button
                    size="small"
                    icon={<EditOutlined />}
                    onClick={() => {
                      setEditing(token)
                      setEditName(token.name)
                    }}
                  >
                    {t('重命名')}
                  </Button>
                  <Popconfirm
                    title={t('删除令牌「{0}」?', token.name)}
                    okText={t('删除')}
                    cancelText={t('取消')}
                    okButtonProps={{ danger: true }}
                    onConfirm={() => void remove(token.id)}
                  >
                    <Button size="small" danger icon={<DeleteOutlined />}>
                      {t('删除')}
                    </Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
        {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
      </Card>

      <Modal
        open={editing !== null}
        title={t('重命名令牌')}
        okText={t('保存')}
        cancelText={t('取消')}
        confirmLoading={renaming}
        onOk={() => void rename()}
        onCancel={() => setEditing(null)}
        destroyOnHidden
      >
        <Input
          value={editName}
          maxLength={120}
          placeholder={t('设备名,例如 Pixel 7')}
          onChange={(event) => setEditName(event.target.value)}
          onPressEnter={() => void rename()}
        />
      </Modal>
    </>
  )
}

function formatDate(value: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}
