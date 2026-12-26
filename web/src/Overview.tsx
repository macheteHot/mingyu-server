import { useCallback, useEffect, useState } from 'react'
import { Card, Col, Descriptions, Row, Statistic, Typography } from 'antd'
import { Downloads } from './Listening'
import { api } from './api'
import { useT } from './i18n'
import type { Section } from './Layout'

type LibraryStatus = {
  path: string
  scanning: boolean
  tracks: number
  albums: number
  artists: number
  lastError: string
}

type AISettings = { enabled: boolean; baseUrl: string; model: string; hasKey: boolean }

type SourceView = {
  name: string
  label: string
  enabled: boolean
}

type Props = { onNavigate: (s: Section) => void; admin: boolean }

export default function Overview({ onNavigate, admin }: Props) {
  const t = useT()
  const [library, setLibrary] = useState<LibraryStatus | null>(null)
  const [ai, setAI] = useState<AISettings | null>(null)
  const [sources, setSources] = useState<SourceView[]>([])

  const load = useCallback(async () => {
    const [l, a, s] = await Promise.allSettled([
      api<LibraryStatus>('/api/admin/library'),
      admin ? api<AISettings>('/api/admin/ai') : null,
      admin ? api<{ sources: SourceView[] }>('/api/admin/sources') : null,
    ])
    if (l.status === 'fulfilled') setLibrary(l.value)
    if (a.status === 'fulfilled') setAI(a.value)
    if (s.status === 'fulfilled' && s.value) setSources(s.value.sources ?? [])
  }, [admin])

  useEffect(() => {
    void load()
  }, [load])

  const enabled = sources.filter((s) => s.enabled)
  const apiURL = `${window.location.origin}/api/v1`

  return (
    <>
      <Downloads />
      {admin && (
        <>
          <Row gutter={[16, 16]} style={{ marginBottom: 16 }}>
            <Col xs={24} sm={12} xl={8}>
              <Card hoverable onClick={() => onNavigate('libraryAdmin')}>
                <Statistic title={t('曲库')} value={library?.tracks ?? '—'} suffix={t('首')} />
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {library
                    ? t('{0} 专辑 · {1} 艺人', library.albums, library.artists)
                    : t('加载中…')}
                </Typography.Text>
              </Card>
            </Col>

            <Col xs={24} sm={12} xl={8}>
              <Card hoverable onClick={() => onNavigate('sources')}>
                <Statistic title={t('音源')} value={enabled.length} suffix={`/ ${sources.length}`} />
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {sources.length === 0 ? t('暂无音源') : t('已启用 {0} 个音源', enabled.length)}
                </Typography.Text>
              </Card>
            </Col>

            <Col xs={24} sm={12} xl={8}>
              <Card hoverable onClick={() => onNavigate('ai')}>
                <Statistic
                  title={t('模型刮削')}
                  value={
                    ai?.enabled
                      ? ai.hasKey
                        ? t('已启用')
                        : t('缺少 Key')
                      : t('未启用')
                  }
                  styles={{
                    content: {
                      fontSize: 22,
                      color: ai?.enabled && ai.hasKey ? '#6fcf8b' : undefined,
                    },
                  }}
                />
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {ai?.model || t('未配置模型')}
                </Typography.Text>
              </Card>
            </Col>
          </Row>
        </>
      )}
      <Row gutter={[16, 16]}>
        <Col xs={24} xl={12}>
          <Card title={t('客户端接入')}>
            <Descriptions
              column={1}
              size="small"
              items={[
                {
                  key: 'server',
                  label: t('服务器地址'),
                  children: <Typography.Text code>{window.location.origin}</Typography.Text>,
                },
                {
                  key: 'api',
                  label: t('API 根路径'),
                  children: <Typography.Text code>{apiURL}</Typography.Text>,
                },
                {
                  key: 'auth',
                  label: t('认证方式'),
                  children: (
                    <Typography.Text code>
                      {t('Authorization: Bearer 或 X-API-Key')}
                    </Typography.Text>
                  ),
                },
                {
                  key: 'token',
                  label: t('客户端令牌'),
                  children: (
                    <>
                      {t('在')}{' '}
                      <Typography.Link onClick={() => onNavigate('profile')}>
                        {t('个人信息')}
                      </Typography.Link>{' '}
                      {t('页生成')}
                    </>
                  ),
                },
              ]}
            />
          </Card>
        </Col>

        <Col xs={24} xl={12}>
          <Card title={t('曲库')}>
            <Descriptions
              column={1}
              size="small"
              items={[
                {
                  key: 'path',
                  label: t('目录'),
                  children: <Typography.Text code>{library?.path ?? '—'}</Typography.Text>,
                },
                {
                  key: 'status',
                  label: t('状态'),
                  children: library?.scanning ? (
                    <Typography.Text type="success">{t('扫描中…')}</Typography.Text>
                  ) : library?.lastError ? (
                    <Typography.Text type="danger">{library.lastError}</Typography.Text>
                  ) : (
                    t('空闲')
                  ),
                },
              ]}
            />
          </Card>
        </Col>
      </Row>
    </>
  )
}
