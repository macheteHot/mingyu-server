import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Collapse,
  Flex,
  Form,
  Input,
  InputNumber,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd'
import { StarFilled } from '@ant-design/icons'
import { ApiError, api } from './api'
import { useT } from './i18n'
import { capabilityLabel } from './pluginCapabilities'

type Source = {
  name: string
  label: string
  prefix: string
  enabled: boolean
  default: boolean
  proxy: string
  linkOnly: boolean
  plugin?: boolean
  capabilities?: string[]
  settingsUrl?: string
}

type SourcesView = {
  sources: Source[]
  perSource: number
  rankMode: string
}


export default function Sources() {
  const t = useT()
  const { message } = App.useApp()
  const [view, setView] = useState<SourcesView | null>(null)
  const [perSource, setPerSource] = useState(10)
  const [rankMode, setRankMode] = useState('llm')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [aiReady, setAiReady] = useState<boolean | null>(null)
  const load = useCallback(async () => {
    try {
      const next = await api<SourcesView>('/api/admin/sources')
      setView({ ...next, sources: next.sources ?? [] })
      setPerSource(next.perSource)
      setRankMode(next.rankMode)
      setError('')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取音源设置'))
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    void api<{ enabled: boolean; baseUrl: string; model: string; hasKey: boolean }>('/api/admin/ai')
      .then((ai) => setAiReady(Boolean(ai.enabled && ai.baseUrl && ai.model && ai.hasKey)))
      .catch(() => setAiReady(false))
  }, [])

  const save = async (
    sources: Source[],
    extra?: { perSource?: number; rankMode?: string },
  ) => {
    setBusy(true)
    setError('')
    try {
      const next = await api<SourcesView>('/api/admin/sources', {
        method: 'POST',
        body: JSON.stringify({
          sources: sources.map((s) => ({ name: s.name, enabled: s.enabled, proxy: s.proxy ?? '' })),
          default: sources.find((s) => s.default)?.name ?? '',
          perSource: extra?.perSource ?? perSource,
          rankMode: extra?.rankMode ?? rankMode,
        }),
      })
      setView(next)
      setPerSource(next.perSource)
      setRankMode(next.rankMode)
      message.success(t('已保存'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setBusy(false)
    }
  }

  const toggle = (name: string, enabled: boolean) => {
    if (!view) return
    const next = view.sources.map((s) => (s.name === name ? { ...s, enabled } : s))
    setView({ ...view, sources: next })
    void save(next)
  }

  const setDefault = (name: string) => {
    if (!view) return
    const next = view.sources.map((s) => ({ ...s, default: s.name === name }))
    setView({ ...view, sources: next })
    void save(next)
  }

  const setProxy = (name: string, proxy: string) => {
    if (!view) return
    const next = view.sources.map((s) => (s.name === name ? { ...s, proxy } : s))
    setView({ ...view, sources: next })
    void save(next)
  }

  if (!view) {
    return error ? <Alert type="error" showIcon message={error} /> : <Typography.Text type="secondary">{t('加载中…')}</Typography.Text>
  }

  const ordered = [...view.sources].sort((a, b) => Number(b.default) - Number(a.default))

  return (
    <>
      <Card title={t('搜索行为')} style={{ marginBottom: 16 }}>
        <Form layout="inline" onFinish={() => void save(view.sources)}>
          <Form.Item label={t('每个音源取')}>
            <InputNumber
              min={1}
              max={25}
              value={perSource}
              onChange={(value) => setPerSource(Number(value) || 10)}
              style={{ width: 90 }}
            />
          </Form.Item>
          <Form.Item label={t('结果排序')}>
            <Select
              value={rankMode}
              onChange={setRankMode}
              style={{ width: 160 }}
              options={[
                {
                  value: 'llm',
                  label: aiReady === false
                    ? t('大模型排序（未配置模型，当前按音源顺序）')
                    : t('大模型排序'),
                },
                { value: 'order', label: t('按音源顺序交替') },
              ]}
            />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>
              {t('保存')}
            </Button>
          </Form.Item>
        </Form>
      </Card>
      {aiReady === false && rankMode === 'llm' ? (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          message={t('当前未启用大模型，结果将自动按音源顺序返回')}
        />
      ) : null}

      <Typography.Title level={5} style={{ margin: '22px 0 10px' }}>
        {t('音源')}
      </Typography.Title>

      <Flex vertical gap={16}>
        {ordered.map((source) => (
          <SourceCard
            key={source.name}
            source={source}
            onToggle={(enabled) => toggle(source.name, enabled)}
            onSetDefault={() => setDefault(source.name)}
            onSetProxy={(proxy) => setProxy(source.name, proxy)}
          />
        ))}
      </Flex>

      {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
    </>
  )
}

type CardProps = {
  source: Source
  onToggle: (enabled: boolean) => void
  onSetDefault: () => void
  onSetProxy: (proxy: string) => void
}

function SourceCard({ source, onToggle, onSetDefault, onSetProxy }: CardProps) {
  const t = useT()
  const [proxyInput, setProxyInput] = useState(source.proxy || '')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    setProxyInput(source.proxy || '')
  }, [source.proxy])

  const saveProxy = async () => {
    setBusy(true)
    try {
      await onSetProxy(proxyInput.trim())
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card
      title={
        <Space wrap>
          <Button
            type="text"
            size="small"
            aria-label={source.default ? t('默认音源') : t('设为默认音源')}
            title={source.default ? t('默认音源') : t('设为默认音源')}
            icon={<StarFilled style={{ color: source.default ? 'var(--warning)' : 'var(--dim)', fontSize: 16 }} />}
            onClick={onSetDefault}
          />
          <Typography.Text strong style={{ fontSize: 15 }}>
            {source.label}
          </Typography.Text>
          <Typography.Text code>{source.prefix}:</Typography.Text>
          {source.plugin ? <Tag color="blue">{t('插件')}</Tag> : null}
          {source.linkOnly ? <Tag>{t('仅链接')}</Tag> : null}
        </Space>
      }
      extra={
        <Space>
          <Switch checked={source.enabled} onChange={onToggle} checkedChildren={t('启用')} />
        </Space>
      }
    >
      {source.plugin ? (
        <Space wrap style={{ marginBottom: 10 }}>
          {source.capabilities?.map((c) => (
            <Tag key={c} title={c}>
              {capabilityLabel(c)}
            </Tag>
          ))}
          {source.settingsUrl ? (
            <Button size="small" href={source.settingsUrl} target="_blank" rel="noreferrer">
              {t('打开插件设置')}
            </Button>
          ) : null}
        </Space>
      ) : (
        <Typography.Paragraph type="secondary">{t('由插件提供')}</Typography.Paragraph>
      )}

      <Collapse
        ghost
        items={[
          {
            key: 'proxy',
            label: source.proxy ? t('代理设置 · 已配置') : t('代理设置 · 未配置'),
            children: (
              <>
                <Space.Compact style={{ width: '100%' }}>
                  <Input
                    value={proxyInput}
                    spellCheck={false}
                    allowClear
                    placeholder={t('http://127.0.0.1:7890 或 socks5h://127.0.0.1:1080')}
                    onChange={(event) => setProxyInput(event.target.value)}
                    style={{ fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace', fontSize: 12.5 }}
                  />
                  <Button
                    type="primary"
                    loading={busy}
                    disabled={proxyInput.trim() === (source.proxy || '')}
                    onClick={() => void saveProxy()}
                  >
                    {t('保存代理')}
                  </Button>
                </Space.Compact>
                <Typography.Paragraph type="secondary" style={{ margin: '10px 0 0' }}>
                  {t('支持 http、https、socks5、socks5h，留空表示直连。配置后该音源的搜索、解析、下载、播放和封面请求都会走此代理。')}
                </Typography.Paragraph>
              </>
            ),
          },
        ]}
      />
    </Card>
  )
}
