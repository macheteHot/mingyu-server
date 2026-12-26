import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { DownOutlined, ReloadOutlined } from '@ant-design/icons'
import {
  Alert,
  App,
  AutoComplete,
  Button,
  Card,
  Col,
  Collapse,
  Descriptions,
  Flex,
  Input,
  Row,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd'
import { ApiError, api } from './api'
import HighPrecisionModelConfig from './HighPrecisionModelConfig'
import { t, useT } from './i18n'

type AIUsage = {
  requests: number
  promptTokens: number
  completionTokens: number
  totalTokens: number
  todayRequests: number
  todayTokens: number
}

const endpoints = [
  ['OpenAI', 'https://api.openai.com/v1'],
  ['DeepSeek', 'https://api.deepseek.com/v1'],
  ['OpenRouter', 'https://openrouter.ai/api/v1'],
  ['通义千问', 'https://dashscope.aliyuncs.com/compatible-mode/v1'],
  ['Ollama', 'http://localhost:11434/v1'],
]
const normalizeURL = (value: string) => value.trim().replace(/\/+$/, '')
const contains = (s: string, query: string) => s.toLowerCase().includes(query.trim().toLowerCase())

type AIBalance = {
  supported: boolean
  available: boolean
  currency?: string
  total?: string
  granted?: string
  toppedUp?: string
  spent?: string
  limit?: string
  error?: string
}

type AISettings = {
  enabled: boolean
  baseUrl: string
  model: string
  hasKey: boolean
  usage?: AIUsage
  balance?: AIBalance
}

function formatCount(n: number): string {
  return n.toLocaleString('zh-CN')
}

function formatMoney(currency: string | undefined, value: string | undefined): string {
  if (!value) return '—'
  const symbol = currency === 'CNY' ? '¥' : currency === 'USD' ? '$' : ''
  if (symbol) return symbol + value
  return `${value}${currency ? ' ' + currency : ''}`
}

function balanceText(balance: AIBalance | undefined): ReactNode {
  if (!balance) return '—'
  if (balance.error) return <Typography.Text type="secondary">{balance.error}</Typography.Text>
  if (!balance.supported) return <Typography.Text type="secondary">{t('该接口不支持余额查询')}</Typography.Text>
  return (
    <Space>
      {formatMoney(balance.currency, balance.total)}
      <Tag color={balance.available ? '#3aa76d' : '#ff6b6b'}>
        {balance.available ? t('可用') : t('不可用')}
      </Tag>
    </Space>
  )
}

type CleanResult = {
  artist: string
  title: string
  album: string
  year: number
  confidence: number
}

export default function AI() {
  const t = useT()
  const { message } = App.useApp()
  const [settings, setSettings] = useState<AISettings | null>(null)
  const [enabled, setEnabled] = useState(false)
  const [baseUrl, setBaseUrl] = useState('')
  const [model, setModel] = useState('')
  const [apiKey, setApiKey] = useState('')
  const [clearKey, setClearKey] = useState(false)
  const [busy, setBusy] = useState(false)
  const [toggling, setToggling] = useState(false)
  const [error, setError] = useState('')
  const [sample, setSample] = useState<CleanResult | null>(null)
  const [models, setModels] = useState<string[] | null>(null)
  const [modelError, setModelError] = useState('')
  const [fetching, setFetching] = useState(false)
  const [modelQuery, setModelQuery] = useState('')
  const [urlQuery, setURLQuery] = useState('')
  const pending = useRef<AbortController | null>(null)
  const sameEndpoint = normalizeURL(baseUrl) === settings?.baseUrl
  const canReuse = sameEndpoint && settings?.hasKey
  const choices = endpoints.slice()
  if (settings?.baseUrl && !choices.some(([, url]) => url === settings.baseUrl))
    choices.unshift([t('当前配置'), settings.baseUrl])
  const keyOptions = [
    ...(canReuse ? [{ value: 'saved', label: t('沿用已保存的 Key') }] : []),
    { value: 'clear', label: t('不使用 Key') },
  ]
  const ids = Array.from(
    new Set([...(models ?? []), ...(sameEndpoint && settings?.model ? [settings.model] : [])]),
  )
  const resetModels = useCallback(() => {
    pending.current?.abort()
    pending.current = null
    setModels(null)
    setModelError('')
    setFetching(false)
    setModelQuery('')
    setSample(null)
  }, [])
  useEffect(() => () => pending.current?.abort(), [])
  const fetchModels = async () => {
    if (!normalizeURL(baseUrl) || pending.current) return
    const controller = new AbortController()
    pending.current = controller
    setFetching(true)
    setModelError('')
    try {
      const result = await api<{ models: string[] }>('/api/admin/ai/models', {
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

  const apply = useCallback(
    (s: AISettings) => {
      resetModels()
      setURLQuery('')
      setSettings(s)
      setEnabled(s.enabled)
      setBaseUrl(s.baseUrl)
      setModel(s.model)
      setApiKey('')
      setClearKey(false)
    },
    [resetModels],
  )

  const load = useCallback(
    async (refreshUsage = false) => {
      try {
        const data = await api<AISettings>('/api/admin/ai')
        if (refreshUsage)
          setSettings((prev) => (prev ? { ...prev, usage: data.usage, balance: data.balance } : data))
        else apply(data)
        setError('')
      } catch (err) {
        setError(err instanceof ApiError ? err.message : t('无法读取设置'))
      }
    },
    [apply],
  )

  useEffect(() => {
    void load()
  }, [load])

  const toggleEnabled = async (next: boolean) => {
    if (!settings) return
    setToggling(true)
    setError('')
    setEnabled(next)
    try {
      const saved = await api<AISettings>('/api/admin/ai', {
        method: 'POST',
        body: JSON.stringify({
          enabled: next,
          baseUrl: settings.baseUrl,
          model: settings.model,
          apiKey: '',
          clearKey: false,
        }),
      })
      setSettings(saved)
      setEnabled(saved.enabled)
      message.success(saved.enabled ? t('已启用') : t('已禁用'))
    } catch (err) {
      setEnabled(settings.enabled)
      setError(err instanceof ApiError ? err.message : t('切换启用状态失败'))
    } finally {
      setToggling(false)
    }
  }

  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const next = await api<AISettings>('/api/admin/ai', {
        method: 'POST',
        body: JSON.stringify({ enabled, baseUrl, model, apiKey, clearKey }),
      })
      apply(next)
      message.success(t('已保存'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setBusy(false)
    }
  }

  const test = async () => {
    setBusy(true)
    setError('')
    setSample(null)
    try {
      const res = await api<{ ok: boolean; result?: CleanResult; error?: string }>(
        '/api/admin/ai/test',
        { method: 'POST', body: JSON.stringify({ baseUrl, model, apiKey, clearKey }) },
      )
      if (res.ok && res.result) {
        setSample(res.result)
        message.success(t('调用成功'))
      } else {
        setError(res.error || t('调用失败'))
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('调用失败'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
    <Row gutter={[16, 16]}>
      <Col xs={24} xl={12}>
        <Card
          title={t('普通模型')}
          style={{ height: '100%' }}
          extra={
            <Space wrap>
              <Tag color={enabled ? '#3aa76d' : 'default'}>{enabled ? t('已启用') : t('未启用')}</Tag>
              {settings?.hasKey ? <Tag color="#3aa76d">{t('已配置 API Key')}</Tag> : <Tag>{t('未配置 Key')}</Tag>}
              {model ? <Typography.Text type="secondary">{model}</Typography.Text> : null}
            </Space>
          }
        >
          <Flex vertical gap={10}>
            <Typography.Paragraph type="secondary" style={{ margin: 0, minHeight: 44 }}>
              {t('用于元数据刮削、歌词翻译与 AI 整理。配置 OpenAI 兼容接口后即可在上方操作。')}
            </Typography.Paragraph>
            {error ? <Alert type="error" showIcon message={error} /> : null}
            <Flex align="center" gap={12} wrap>
              <Typography.Text style={{ width: 96 }}>{t('启用')}</Typography.Text>
              <Switch checked={enabled} disabled={busy || toggling || !settings} onChange={(next) => void toggleEnabled(next)} />
              <Typography.Text type="secondary">
                {settings?.hasKey ? t('API Key 已配置') : t('API Key 尚未配置')}
              </Typography.Text>
            </Flex>
            <Flex align="center" gap={12} wrap>
              <Typography.Text style={{ width: 96 }}>{t('接口地址')}</Typography.Text>
              <AutoComplete
                style={{ flex: '1 1 320px', maxWidth: 520 }}
                value={baseUrl}
                disabled={busy || !settings}
                suffix={<DownOutlined />}
                allowClear
                placeholder={t('搜索服务商或输入接口地址')}
                options={choices
                  .filter(([name, url]) => contains(name + ' ' + url, urlQuery))
                  .map(([name, url]) => ({
                    value: url,
                    label: (
                      <div>
                        <strong>{t(name)}</strong>
                        <div className="ellipsis" style={{ fontSize: 12, color: 'var(--dim)' }}>
                          {url}
                        </div>
                      </div>
                    ),
                  }))}
                showSearch={{ filterOption: false, onSearch: setURLQuery }}
                onOpenChange={(open) => {
                  if (!open) setURLQuery('')
                }}
                onChange={(value = '') => {
                  if (normalizeURL(value) !== normalizeURL(baseUrl)) {
                    setApiKey('')
                    setClearKey(false)
                    resetModels()
                  }
                  setBaseUrl(value)
                }}
              />
            </Flex>
            <Flex align="center" gap={12} wrap>
              <Typography.Text style={{ width: 96 }}>API Key</Typography.Text>
              <AutoComplete
                style={{ flex: '1 1 320px', maxWidth: 520 }}
                value={apiKey}
                disabled={busy || !settings}
                options={keyOptions}
                showSearch={{
                  filterOption: (input, option) => contains(String(option?.label ?? ''), input),
                }}
                onChange={(value = '') => {
                  setApiKey(value)
                  setClearKey(false)
                  resetModels()
                }}
                onSelect={(choice) => {
                  setApiKey('')
                  setClearKey(choice === 'clear')
                  resetModels()
                }}
              >
                <Input.Password
                  autoComplete="new-password"
                  disabled={busy || !settings}
                  placeholder={
                    clearKey
                      ? t('不使用 Key')
                      : canReuse
                        ? t('已保存，留空沿用或输入新 Key')
                        : t('输入 API Key（可选）')
                  }
                />
              </AutoComplete>
            </Flex>
            <Flex align="center" gap={12} wrap>
              <Typography.Text style={{ width: 96 }}>{t('模型')}</Typography.Text>
              <Space.Compact style={{ flex: '1 1 320px', maxWidth: 520 }}>
                <AutoComplete
                  style={{ flex: 1, minWidth: 0 }}
                  value={model}
                  suffix={<DownOutlined />}
                  allowClear
                  disabled={busy || !settings}
                  placeholder={t('搜索或输入模型 ID')}
                  options={ids.filter((id) => contains(id, modelQuery)).map((value) => ({ value }))}
                  showSearch={{ filterOption: false, onSearch: setModelQuery }}
                  onFocus={(e) => {
                    if (e.target instanceof HTMLInputElement) e.target.select()
                    if (!models && !modelError) void fetchModels()
                  }}
                  onBlur={() => setModelQuery('')}
                  onChange={(value = '') => {
                    setModel(value)
                    setSample(null)
                  }}
                />
                <Button
                  icon={<ReloadOutlined />}
                  aria-label={t('刷新模型列表')}
                  title={t('刷新模型列表')}
                  loading={fetching}
                  disabled={!normalizeURL(baseUrl) || busy || !settings}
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
              <Space>
                <Button type="primary" loading={busy} disabled={!settings} onClick={() => void save()}>
                  {t('保存')}
                </Button>
                <Button onClick={() => void test()} disabled={busy || !settings}>
                  {t('测试')}
                </Button>
              </Space>
            </Flex>
          <Collapse
            items={[
              {
                key: 'usage',
                label: t('用量与余额'),
                extra: (
                  <Button
                    onClick={(event) => {
                      event.stopPropagation()
                      void load(!!settings)
                    }}
                    disabled={busy}
                    size="small"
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
                        { key: 'balance', label: t('余额'), children: balanceText(settings?.balance) },
                        ...(settings?.balance?.granted
                          ? [
                              {
                                key: 'granted',
                                label: t('赠送 / 充值'),
                                children: `${formatMoney(settings.balance.currency, settings.balance.granted)} / ${formatMoney(settings.balance.currency, settings.balance.toppedUp)}`,
                              },
                            ]
                          : []),
                        ...(settings?.balance?.spent
                          ? [
                              {
                                key: 'spent',
                                label: t('已用 / 额度'),
                                children: `${formatMoney(settings.balance.currency, settings.balance.spent)} / ${settings.balance.limit ? formatMoney(settings.balance.currency, settings.balance.limit) : '—'}`,
                              },
                            ]
                          : []),
                        {
                          key: 'total',
                          label: t('本机累计'),
                          children: settings?.usage
                            ? t('{0} 次 · {1} tokens', formatCount(settings.usage.requests), formatCount(settings.usage.totalTokens))
                            : '—',
                        },
                        {
                          key: 'io',
                          label: t('输入 / 输出'),
                          children: settings?.usage
                            ? `${formatCount(settings.usage.promptTokens)} / ${formatCount(settings.usage.completionTokens)} tokens`
                            : '—',
                        },
                        {
                          key: 'today',
                          label: t('今日'),
                          children: settings?.usage
                            ? t('{0} 次 · {1} tokens', formatCount(settings.usage.todayRequests), formatCount(settings.usage.todayTokens))
                            : '—',
                        },
                      ]}
                    />
                    <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0', fontSize: 12 }}>
                      {t('余额来自接口，用量为本机累计')}
                    </Typography.Paragraph>
                  </>
                ),
              },
            ]}
          />
          </Flex>
          {sample ? (
            <Card size="small" title={t('测试结果')} style={{ marginTop: 12 }}>
              <Descriptions
                column={1}
                size="small"
                items={[
                  {
                    key: 'input',
                    label: t('输入'),
                    children: (
                      <Typography.Text code>
                        周杰倫 Jay Chou【七里香 Orange Jasmine】-Official Music Video
                      </Typography.Text>
                    ),
                  },
                  { key: 'artist', label: t('艺人'), children: sample.artist || '—' },
                  { key: 'title', label: t('歌名'), children: sample.title || '—' },
                  { key: 'album', label: t('专辑'), children: sample.album || '—' },
                  { key: 'year', label: t('年份'), children: sample.year || '—' },
                  { key: 'confidence', label: t('置信度'), children: sample.confidence.toFixed(2) },
                ]}
              />
            </Card>
          ) : null}
        </Card>
      </Col>

      <Col xs={24} xl={12}>
        <HighPrecisionModelConfig />
      </Col>
    </Row>
    </>
  )
}
