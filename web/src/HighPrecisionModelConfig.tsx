import { useCallback, useEffect, useRef, useState } from 'react'
import { DownOutlined, ReloadOutlined } from '@ant-design/icons'
import { Alert, App, AutoComplete, Button, Card, Checkbox, Collapse, Descriptions, Flex, Input, Select, Space, Switch, Tag, Typography } from 'antd'
import { ApiError, api } from './api'
import { useT } from './i18n'

const normalizeURL = (value: string) => value.trim().replace(/\/+$/, '')
const contains = (s: string, query: string) => s.toLowerCase().includes(query.trim().toLowerCase())

type AudioUsage = {
  requests: number
  promptTokens: number
  completionTokens: number
  totalTokens: number
  todayRequests: number
  todayTokens: number
}

type ModelConfigPublic = {
  enabled: boolean
  baseUrl: string
  model: string
  protocol?: string
  prompt?: string
  hasKey: boolean
  usage?: AudioUsage
}

function formatCount(n: number): string {
  return n.toLocaleString('zh-CN')
}

export default function HighPrecisionModelConfig() {
  const t = useT()
  const { message } = App.useApp()
  const [model, setModel] = useState<ModelConfigPublic | null>(null)
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [toggling, setToggling] = useState(false)
  const [error, setError] = useState('')
  const [enabled, setEnabled] = useState(false)
  const [baseUrl, setBaseUrl] = useState('')
  const [modelName, setModelName] = useState('')
  const [protocol, setProtocol] = useState('chat')
  const [apiKey, setApiKey] = useState('')
  const [clearKey, setClearKey] = useState(false)
  const [models, setModels] = useState<string[] | null>(null)
  const [modelError, setModelError] = useState('')
  const [fetching, setFetching] = useState(false)
  const [modelQuery, setModelQuery] = useState('')
  const pending = useRef<AbortController | null>(null)
  const sameEndpoint = normalizeURL(baseUrl) === model?.baseUrl
  const ids = Array.from(
    new Set([...(models ?? []), ...(sameEndpoint && model?.model ? [model.model] : [])]),
  )
  const resetModels = useCallback(() => {
    pending.current?.abort()
    pending.current = null
    setModels(null)
    setModelError('')
    setFetching(false)
    setModelQuery('')
  }, [])
  useEffect(() => () => pending.current?.abort(), [])

  const fetchModels = async () => {
    if (!normalizeURL(baseUrl) || pending.current) return
    const controller = new AbortController()
    pending.current = controller
    setFetching(true)
    setModelError('')
    try {
      const result = await api<{ models: string[] }>('/api/admin/lyrics/model/models', {
        method: 'POST',
        signal: controller.signal,
        body: JSON.stringify({ baseUrl, apiKey, clearKey }),
      })
      if (!controller.signal.aborted) setModels(result.models)
    } catch (err) {
      if (!controller.signal.aborted)
        setModelError(err instanceof ApiError ? err.message : t('获取模型列表失败'))
    } finally {
      if (pending.current === controller) {
        pending.current = null
        setFetching(false)
      }
    }
  }

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const next = await api<ModelConfigPublic>('/api/admin/lyrics/model')
      setModel(next)
      setEnabled(Boolean(next.enabled))
      resetModels()
      setBaseUrl(next.baseUrl ?? '')
      setModelName(next.model ?? '')
      setProtocol(next.protocol === 'responses' ? 'responses' : 'chat')
      setApiKey('')
      setClearKey(false)
      setError('')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取模型配置'))
    } finally {
      setLoading(false)
    }
  }, [resetModels])

  useEffect(() => {
    void load()
  }, [load])

  const toggleEnabled = async (next: boolean) => {
    if (!model) return
    setToggling(true)
    setError('')
    setEnabled(next)
    try {
      const saved = await api<ModelConfigPublic>('/api/admin/lyrics/model', {
        method: 'POST',
        body: JSON.stringify({
          enabled: next,
          baseUrl: model.baseUrl,
          model: model.model,
          protocol: model.protocol || 'chat',
          prompt: model.prompt || '',
          apiKey: '',
          clearKey: false,
        }),
      })
      setModel((prev) => (prev ? { ...prev, ...saved, enabled: saved.enabled } : saved))
      setEnabled(Boolean(saved.enabled))
      message.success(saved.enabled ? t('已启用') : t('已禁用'))
    } catch (err) {
      setEnabled(model.enabled)
      setError(err instanceof ApiError ? err.message : t('切换启用状态失败'))
    } finally {
      setToggling(false)
    }
  }

  const save = async () => {
    setSaving(true)
    setError('')
    try {
      await api('/api/admin/lyrics/model', {
        method: 'POST',
        body: JSON.stringify({
          enabled,
          baseUrl: baseUrl.trim(),
          model: modelName.trim(),
          protocol,
          apiKey,
          clearKey,
        }),
      })
      message.success(t('高精度歌词模型配置已保存'))
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存模型配置失败'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card
      title={t('音频识别模型')}
      style={{ height: '100%' }}
      extra={
        <Space wrap>
          {model ? (
            <Tag color={model.enabled ? '#3aa76d' : 'default'}>
              {model.enabled ? t('已启用') : t('未启用')}
            </Tag>
          ) : null}
          {model?.hasKey ? <Tag color="#3aa76d">{t('已配置 API Key')}</Tag> : <Tag>{t('未配置 Key')}</Tag>}
          {model?.model ? <Typography.Text type="secondary">{model.model}</Typography.Text> : null}
          {model?.protocol ? (
            <Tag>{model.protocol === 'responses' ? 'Responses API' : 'Chat Completions'}</Tag>
          ) : null}
        </Space>
      }
    >
      <Flex vertical gap={10}>
        <Typography.Paragraph type="secondary" style={{ margin: 0, minHeight: 44 }}>
          {t('用于请求高精度歌词。')}
        </Typography.Paragraph>
        {error ? <Alert type="error" showIcon message={error} /> : null}
        <Flex align="center" gap={12} wrap>
          <Typography.Text style={{ width: 96 }}>{t('启用')}</Typography.Text>
          <Switch checked={enabled} disabled={loading || toggling || !model} onChange={(next) => void toggleEnabled(next)} />
          <Typography.Text type="secondary">
            {model ? (model.hasKey ? t('API Key 已配置') : t('API Key 尚未配置')) : t('加载中…')}
          </Typography.Text>
        </Flex>
        <Flex align="center" gap={12} wrap>
          <Typography.Text style={{ width: 96 }}>{t('接口地址')}</Typography.Text>
          <Input
            value={baseUrl}
            disabled={loading}
            placeholder="https://api.openai.com/v1"
            onChange={(event) => {
              if (normalizeURL(event.target.value) !== normalizeURL(baseUrl)) {
                setApiKey('')
                setClearKey(false)
                resetModels()
              }
              setBaseUrl(event.target.value)
            }}
            style={{ flex: '1 1 320px', maxWidth: 520 }}
          />
        </Flex>
        <Flex align="center" gap={12} wrap>
          <Typography.Text style={{ width: 96 }}>API Key</Typography.Text>
          <Input.Password
            value={apiKey}
            disabled={loading || clearKey}
            placeholder={model?.hasKey ? t('已配置，留空保持不变') : t('输入 API Key')}
            autoComplete="new-password"
            onChange={(event) => {
              setApiKey(event.target.value)
              setClearKey(false)
              resetModels()
            }}
            style={{ flex: '1 1 320px', maxWidth: 520 }}
          />
          <Checkbox
            checked={clearKey}
            disabled={loading || !model?.hasKey}
            onChange={(event) => {
              setClearKey(event.target.checked)
              if (event.target.checked) setApiKey('')
              resetModels()
            }}
          >
            {t('清空已保存的 Key')}
          </Checkbox>
        </Flex>
        <Flex align="center" gap={12} wrap>
          <Typography.Text style={{ width: 96 }}>{t('协议类型')}</Typography.Text>
          <Select
            value={protocol}
            disabled={loading}
            onChange={setProtocol}
            style={{ width: 260 }}
            options={[
              { value: 'chat', label: 'Chat Completions' },
              { value: 'responses', label: t('Responses API（GPT-6.3 等）') },
            ]}
          />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('Doubao 等用 Chat Completions；GPT-6.3 Astra 音频理解需要 Responses API')}
          </Typography.Text>
        </Flex>
        <Flex align="center" gap={12} wrap>
          <Typography.Text style={{ width: 96 }}>{t('模型')}</Typography.Text>
          <Space.Compact style={{ flex: '1 1 320px', maxWidth: 520 }}>
            <AutoComplete
              style={{ flex: 1, minWidth: 0 }}
              value={modelName}
              suffix={<DownOutlined />}
              disabled={loading}
              placeholder={t('搜索或输入模型 ID')}
              options={ids.filter((id) => contains(id, modelQuery)).map((value) => ({ value }))}
              showSearch={{ filterOption: false, onSearch: setModelQuery }}
              onFocus={(event) => {
                if (event.target instanceof HTMLInputElement) event.target.select()
                if (!models && !modelError) void fetchModels()
              }}
              onBlur={() => setModelQuery('')}
              onChange={(value = '') => setModelName(value)}
            />
            <Button
              icon={<ReloadOutlined />}
              aria-label={t('刷新模型列表')}
              title={t('刷新模型列表')}
              loading={fetching}
              disabled={loading || !normalizeURL(baseUrl)}
              onClick={() => void fetchModels()}
            />
          </Space.Compact>
        </Flex>
        {fetching || modelError || models ? (
          <Typography.Text type="secondary" style={{ marginLeft: 108, fontSize: 12 }}>
            {fetching
              ? t('正在获取模型列表…')
              : modelError
                ? t('{0}，仍可手动输入模型 ID。', modelError)
                : models?.length
                  ? t('已获取 {0} 个模型，可搜索或直接输入 ID。', models.length)
                  : t('接口未返回模型，可手动输入 ID。')}
          </Typography.Text>
        ) : null}
        <Flex align="center" gap={12} wrap>
          <Typography.Text style={{ width: 96 }} />
          <Button type="primary" loading={saving} onClick={() => void save()}>
            {t('保存音频识别模型')}
          </Button>
        </Flex>
        <Collapse
          items={[
            {
              key: 'usage',
              label: t('用量'),
              extra: (
                <Button
                  size="small"
                  onClick={(event) => {
                    event.stopPropagation()
                    void load()
                  }}
                >
                  {t('刷新')}
                </Button>
              ),
              children: (
                <>
                  <Descriptions
                    column={1}
                    size="small"
                    items={[
                      {
                        key: 'total',
                        label: t('本机累计'),
                        children: model?.usage
                          ? t('{0} 次 · {1} tokens', formatCount(model.usage.requests), formatCount(model.usage.totalTokens))
                          : '—',
                      },
                      {
                        key: 'io',
                        label: t('输入 / 输出'),
                        children: model?.usage
                          ? `${formatCount(model.usage.promptTokens)} / ${formatCount(model.usage.completionTokens)} tokens`
                          : '—',
                      },
                      {
                        key: 'today',
                        label: t('今日'),
                        children: model?.usage
                          ? t('{0} 次 · {1} tokens', formatCount(model.usage.todayRequests), formatCount(model.usage.todayTokens))
                          : '—',
                      },
                    ]}
                  />
                  <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0', fontSize: 12 }}>
                    {t('用量为本机累计的音频识别模型调用统计')}
                  </Typography.Paragraph>
                </>
              ),
            },
          ]}
        />
      </Flex>
    </Card>
  )
}
