import { useCallback, useEffect, useState } from 'react'
import { Alert, App, Button, Card, Flex, Input, Space, Switch, Tag, Typography } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { useT } from './i18n'
import { capabilityLabel } from './pluginCapabilities'

type PluginInfo = {
  id: string
  label: string
  prefix: string
  aliases?: string[]
  baseUrl: string
  tokenSet: boolean
  enabled: boolean
  capabilities: string[]
  urlPatterns?: string[]
  settingsUrl?: string
  healthy: boolean
  status?: string
  error?: string
}

export default function Plugins() {
  const t = useT()
  const { message } = App.useApp()
  const [plugins, setPlugins] = useState<PluginInfo[]>([])
  const [baseUrl, setBaseUrl] = useState('')
  const [token, setToken] = useState('')
  const [editId, setEditId] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [checking, setChecking] = useState('')
  const [toggling, setToggling] = useState('')
  const [refreshing, setRefreshing] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await api<{ plugins: PluginInfo[] }>('/api/admin/plugins')
      setPlugins(res.plugins || [])
      setError('')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取插件列表'))
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const savePlugin = async () => {
    if (!baseUrl.trim()) {
      setError(t('请填写插件地址'))
      return
    }
    setBusy(true)
    setError('')
    try {
      await api('/api/admin/plugins', {
        method: 'POST',
        body: JSON.stringify({
          editId,
          baseUrl: baseUrl.trim(),
          token,
          enabled: true,
        }),
      })
      setBaseUrl('')
      setToken('')
      setEditId('')
      message.success(t('插件已保存'))
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存插件失败'))
    } finally {
      setBusy(false)
    }
  }

  const removePlugin = async (id: string) => {
    setBusy(true)
    setError('')
    try {
      await api(`/api/admin/plugins/${encodeURIComponent(id)}`, { method: 'DELETE' })
      message.success(t('插件已删除'))
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('删除插件失败'))
    } finally {
      setBusy(false)
    }
  }

  const togglePlugin = async (plugin: PluginInfo, enabled: boolean) => {
    setToggling(plugin.id)
    setError('')
    try {
      const res = await api<{ plugins: PluginInfo[] }>(
        `/api/admin/plugins/${encodeURIComponent(plugin.id)}/enabled`,
        {
          method: 'POST',
          body: JSON.stringify({ enabled }),
        },
      )
      setPlugins(res.plugins || [])
      message.success(enabled ? t('插件已启用') : t('插件已关闭'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('切换插件状态失败'))
    } finally {
      setToggling('')
    }
  }

  const refreshPlugins = async () => {
    setRefreshing(true)
    setError('')
    try {
      const res = await api<{ plugins: PluginInfo[] }>('/api/admin/plugins/refresh', {
        method: 'POST',
      })
      setPlugins(res.plugins || [])
      message.success(t('已刷新插件'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('刷新插件失败'))
    } finally {
      setRefreshing(false)
    }
  }

  const checkPlugin = async (id: string) => {
    setChecking(id)
    setError('')
    try {
      const res = await api<{ ok: boolean; error?: string; plugins: PluginInfo[] }>(
        `/api/admin/plugins/${encodeURIComponent(id)}/check`,
        { method: 'POST' },
      )
      setPlugins(res.plugins || [])
      if (res.ok) message.success(t('健康检查通过'))
      else message.error(res.error || t('健康检查失败'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('健康检查失败'))
    } finally {
      setChecking('')
    }
  }

  return (
    <Card
      title={t('插件管理')}
      extra={
        <Button
          icon={<ReloadOutlined />}
          loading={refreshing}
          onClick={() => void refreshPlugins()}
        >
          {t('刷新')}
        </Button>
      }
    >
      <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
        {t('插件是独立的 HTTP 服务，可提供音源、歌词、元数据等能力。地址可带路径前缀（例如 https://example.com/mingyu），不要包含 /v1；核心会自动调用 <地址>/v1/manifest、/v1/health 和 /v1/source 等接口。')}
      </Typography.Paragraph>

      <Flex vertical gap={14}>
        {plugins.map((p) => (
          <Card key={p.id} size="small">
            <Flex justify="space-between" align="center" gap={12} wrap="wrap">
              <Flex align="center" gap={10} wrap="wrap" style={{ minWidth: 0, flex: 1 }}>
                <Switch
                  checked={p.enabled}
                  loading={toggling === p.id}
                  disabled={busy}
                  aria-label={p.enabled ? t('关闭插件') : t('启用插件')}
                  onChange={(checked) => void togglePlugin(p, checked)}
                />
                <Space wrap>
                  <Typography.Text strong>{p.label || p.id}</Typography.Text>
                  <Typography.Text code>{p.prefix}:</Typography.Text>
                  <Tag color={p.healthy ? 'green' : 'red'}>
                    {p.healthy ? t('正常') : t('不可用')}
                  </Tag>
                  {p.enabled ? null : <Tag>{t('已停用')}</Tag>}
                  {p.capabilities.map((c) => (
                    <Tag key={c} title={c}>
                      {capabilityLabel(c)}
                    </Tag>
                  ))}
                  {p.urlPatterns?.map((u) => (
                    <Tag key={`url:${u}`} color="purple">
                      URL: {u}
                    </Tag>
                  ))}
                </Space>
              </Flex>
              <Space wrap>
                {p.settingsUrl ? (
                  <Button href={`/plugins/${encodeURIComponent(p.id)}/`} target="_blank" rel="noreferrer">
                    {t('打开设置')}
                  </Button>
                ) : null}
                <Button loading={checking === p.id} onClick={() => void checkPlugin(p.id)}>
                  {t('健康检查')}
                </Button>
                <Button
                  onClick={() => {
                    setEditId(p.id)
                    setBaseUrl(p.baseUrl)
                    setToken('')
                  }}
                >
                  {t('编辑')}
                </Button>
                <Button danger onClick={() => void removePlugin(p.id)} disabled={busy}>
                  {t('删除')}
                </Button>
              </Space>
            </Flex>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
              {p.baseUrl} · health: {p.baseUrl}/v1/health
            </Typography.Text>
            {p.error ? <Alert type="warning" showIcon message={p.error} style={{ marginTop: 8 }} /> : null}
          </Card>
        ))}
        {plugins.length === 0 ? (
          <Typography.Text type="secondary">{t('还没有插件，添加一个插件地址开始使用。')}</Typography.Text>
        ) : null}

        <Flex vertical gap={10}>
          <Space.Compact style={{ width: '100%' }}>
            <Input
              value={baseUrl}
              spellCheck={false}
              placeholder={t('插件地址，例如 http://127.0.0.1:9101 或 https://example.com/mingyu')}
              onChange={(e) => setBaseUrl(e.target.value)}
            />
            <Input
              value={token}
              spellCheck={false}
              placeholder={editId ? t('Token（留空保持不变）') : t('Token（可选）')}
              onChange={(e) => setToken(e.target.value)}
            />
            <Button type="primary" loading={busy} onClick={() => void savePlugin()}>
              {editId ? t('保存修改') : t('添加插件')}
            </Button>
            {editId ? (
              <Button
                onClick={() => {
                  setEditId('')
                  setBaseUrl('')
                              setToken('')
                }}
              >
                {t('取消')}
              </Button>
            ) : null}
          </Space.Compact>
        </Flex>

        {error ? <Alert type="error" showIcon message={error} /> : null}
      </Flex>
    </Card>
  )
}
