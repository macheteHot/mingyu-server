import { useEffect, useState } from 'react'
import { StarFilled, StarOutlined, PlayCircleOutlined, ReloadOutlined } from '@ant-design/icons'
import {
  Alert,
  Button,
  Card,
  Collapse,
  Drawer,
  Flex,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd'
import { api } from './api'
import { ResponsiveImg } from './ResponsiveImg'
import { useT } from './i18n'
import { artistText } from './ArtistLinks'
import { BatchPlay, QueueActions, usePlayer, type PlayerSong } from './player'
import { useMusic } from './Music'
import { notifySongsSaved } from './saveEvents'
import { SmartList } from './Listening'

type Song = Omit<PlayerSong, 'album' | 'local'> & { album?: string }
type Mix = {
  discover: boolean
  aiRecommendationEnabled: boolean
  cacheSongs: boolean
  running: boolean
  starred: Record<string, boolean>
  batches: { changed: string; note: string; songs: Song[]; hasLog?: boolean }[]
}

function hasDownloadingSong(mix: Mix) {
  return mix.batches.some((batch) =>
    batch.songs.some((song) => song.downloadState === 'downloading'),
  )
}

type Recording = {
  title: string
  uploader: string
  url: string
  duration: number
  selected: boolean
}
type Match = {
  artist: string
  title: string
  result: string
  source?: string
  localArtist?: string
  localTitle?: string
  reason?: string
  recordings?: Recording[]
}
type FMLog = {
  profile: string
  model: string
  modelMs: number
  elapsedMs: number
  promptTokens: number
  completionTokens: number
  totalTokens: number
  error?: string
  system: string
  input: string
  response: string
  matches: Match[]
  filler: number
  review?: {
    model: string
    system: string
    input: string
    response: string
    elapsedMs: number
    tokens: number
    error?: string
  }
}

const path = '/api/v1/fm'

export default function FM() {
  const t = useT()
  const music = useMusic()
  const { play, current } = usePlayer()
  const [mix, setMix] = useState<Mix>()
  const [selected, setSelected] = useState('')
  const [logDate, setLogDate] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (busy) return
    const controller = new AbortController()
    let timer: number | undefined
    async function load() {
      try {
        const result = await api<Mix>(path, { signal: controller.signal })
        setMix(result)
        if (result.running || hasDownloadingSong(result))
          timer = window.setTimeout(load, 2500)
      } catch (err) {
        if (!controller.signal.aborted) setError(String(err))
      }
    }
    void load()
    return () => {
      controller.abort()
      window.clearTimeout(timer)
    }
  }, [busy])

  async function update(body: object, latest = false) {
    setBusy(true)
    setError('')
    try {
      await api(path, { method: 'POST', body: JSON.stringify(body) })
      const saved = body as { id?: string; star?: boolean }
      if (saved.star && saved.id) notifySongsSaved([saved.id])
      music.refresh()
      if (latest) setSelected('')
    } catch (err) {
      setError(String(err))
    } finally {
      setBusy(false)
    }
  }

  async function updateCacheSongs(cacheSongs: boolean) {
    setBusy(true)
    setError('')
    try {
      const profile = await api<{ cacheSongs: boolean }>('/api/v1/me/preferences', {
        method: 'PATCH',
        body: JSON.stringify({ cacheSongs }),
      })
      setMix((prev) => (prev ? { ...prev, cacheSongs: profile.cacheSongs } : prev))
    } catch (err) {
      setError(String(err))
    } finally {
      setBusy(false)
    }
  }

  if (!mix) return error ? <Alert type="error" message={error} /> : <Spin />
  const batch = mix.batches.find((b) => b.changed === selected) ?? mix.batches[0]
  const songs = (batch?.songs || []).map((song) => ({
    ...song,
    album: song.album || t('AI推荐'),
    local: song.source === 'local',
  }))
  const start = (i: number) =>
    void play(songs[i], songs, i).catch(() => setError(t('无法播放，请检查音源')))

  return (
    <Flex vertical gap={16}>
      {error && <Alert showIcon type="error" message={error} />}
      <Card>
        <Flex align="center" gap={16} wrap="wrap" justify="space-between">
          <ResponsiveImg
            src={`${path}?cover=1`}
            width={86}
            height={86}
            alt={t('AI推荐')}
            className="fm-cover"
          />
          <Flex vertical gap={8} style={{ flex: '1 1 320px' }}>
            <Space wrap>
              <Typography.Text strong>{t('AI 发现')}</Typography.Text>
              <Switch
                aria-label={t('AI 发现')}
                checked={mix.discover}
                disabled={busy || mix.running || !mix.aiRecommendationEnabled}
                onChange={(discover) => void update({ discover }, true)}
              />
              {!mix.aiRecommendationEnabled && <Tag>{t('管理员未开启')}</Tag>}
            </Space>
            <Typography.Text type="secondary">
              {mix.aiRecommendationEnabled
                ? t(
                    '开启后，模型会根据常听和最近听过的歌曲、歌手、累计播放次数、最近播放日期与收藏状态分析偏好。最近 7 批的推荐日志仅本人可查看。试听不入库，点喜爱或加入普通歌单后下载到共享曲库。',
                  )
                : t('管理员尚未为你开启 AI 推荐，当前仅使用本地曲库推荐。')}
            </Typography.Text>
            <Space wrap>
              <Typography.Text strong>{t('缓存歌曲')}</Typography.Text>
              <Switch
                aria-label={t('缓存歌曲')}
                checked={mix.cacheSongs}
                disabled={busy}
                onChange={(cacheSongs) => void updateCacheSongs(cacheSongs)}
              />
            </Space>
            <Typography.Text type="secondary">
              {t('开启后，AI 推荐的临时歌曲会自动预先缓存，方便更快播放。')}
            </Typography.Text>
          </Flex>
          <Button
            icon={<ReloadOutlined />}
            loading={mix.running}
            disabled={busy}
            onClick={() => void update({ refresh: true }, true)}
          >
            {mix.running ? t('正在更新推荐') : t('换一批')}
          </Button>
        </Flex>
      </Card>
      <SmartList kind="radio" title={t('私人电台 · 常听歌手与新发现')} />
      <Card title={t('AI 推荐')}>
        {batch && (
          <Flex align="center" gap={12} wrap="wrap" style={{ marginBottom: 16 }}>
            <BatchPlay songs={songs} />
            <Select
              aria-label={t('推荐记录')}
              value={batch.changed}
              onChange={setSelected}
              style={{ minWidth: 220 }}
              options={mix.batches.map((b, i) => ({
                value: b.changed,
                label: `${i ? t('历史') : t('最新')} · ${new Date(b.changed).toLocaleString()}`,
              }))}
            />
            <Typography.Text type="secondary">
              {batch.note} · {t('{0} 首', songs.length)}
            </Typography.Text>
            {batch.hasLog && (
              <Button onClick={() => setLogDate(batch.changed)}>{t('推荐日志')}</Button>
            )}
          </Flex>
        )}
        <Table<PlayerSong>
          rowKey="id"
          dataSource={songs}
          pagination={false}
          size="small"
          locale={{ emptyText: t('曲库暂无可用歌曲，入库后可点击「换一批」') }}
          columns={[
            {
              title: t('歌曲'),
              render: (_, row, i) => (
                <Button
                  type="link"
                  style={{
                    maxWidth: '100%',
                    height: 'auto',
                    whiteSpace: 'normal',
                    textAlign: 'left',
                  }}
                  icon={<PlayCircleOutlined />}
                  onClick={() => start(i)}
                >
                  <span>
                    {current?.id === row.id ? t('正在播放 · ') : ''}
                    {row.title} · {artistText(row)}
                  </span>
                </Button>
              ),
            },
            {
              title: t('来源'),
              width: 100,
              render: (_, row) => {
                if (!row.local && music.liked(row.id)) {
                  return row.downloadState === 'downloading' ? (
                    <Tag>{t('下载中')}</Tag>
                  ) : (
                    <Button
                      size="small"
                      disabled={busy}
                      onClick={() => void update({ id: row.id, star: true })}
                    >
                      {t('重试入库')}
                    </Button>
                  )
                }
                return <Tag>{row.local ? t('曲库') : row.source}</Tag>
              },
            },
            {
              title: t('喜爱'),
              width: 60,
              render: (_, row) => (
                <Button
                  type="text"
                  disabled={busy}
                  aria-label={music.liked(row.id) ? t('取消喜爱') : t('喜爱')}
                  icon={
                    music.liked(row.id) ? (
                      <StarFilled style={{ color: 'var(--accent)' }} />
                    ) : (
                      <StarOutlined />
                    )
                  }
                  onClick={() => void update({ id: row.id, star: !music.liked(row.id) })}
                />
              ),
            },
            { title: '', width: 40, render: (_, s) => <QueueActions song={s} /> },
          ]}
        />
      </Card>
      {logDate && (
        <Drawer
          open
          size={720}
          title={`${t('推荐日志')} · ${new Date(logDate).toLocaleString()}`}
          onClose={() => setLogDate('')}
        >
          <RecommendationLog key={logDate} changed={logDate} />
        </Drawer>
      )}
    </Flex>
  )
}

function RecommendationLog({ changed }: { changed: string }) {
  const t = useT()
  const [log, setLog] = useState<FMLog>()
  const [error, setError] = useState('')
  useEffect(() => {
    const controller = new AbortController()
    void api<FMLog>(`${path}?log=${encodeURIComponent(changed)}`, { signal: controller.signal })
      .then(setLog)
      .catch((err) => {
        if (!controller.signal.aborted) setError(String(err))
      })
    return () => controller.abort()
  }, [changed])
  if (error) return <Alert type="error" message={error} />
  if (!log) return <Spin />
  const local = log.matches.filter((m) => m.source === 'local').length
  const online = log.matches.filter((m) => m.source && m.source !== 'local').length
  return (
    <Flex vertical gap={16}>
      <Typography.Text type="secondary">
        {log.model} · {t('模型用时 {0} 秒', (log.modelMs / 1000).toFixed(1))} ·{' '}
        {t('总用时 {0} 秒', (log.elapsedMs / 1000).toFixed(1))}
        <br />
        {log.totalTokens
          ? t(
              'Token：{0}（输入 {1} / 输出 {2}）',
              log.totalTokens,
              log.promptTokens,
              log.completionTokens,
            )
          : t('模型未返回 Token 用量')}
      </Typography.Text>
      {log.error && <Alert type="warning" message={log.error} />}
      {log.review && (
        <Typography.Text type="secondary">
          {t(
            '其中版本复核：{0} · {1} 秒 · {2} Token',
            log.review.model,
            (log.review.elapsedMs / 1000).toFixed(1),
            log.review.tokens || t('未报告'),
          )}
        </Typography.Text>
      )}
      {log.review?.error && <Alert type="warning" message={log.review.error} />}
      {log.profile && (
        <Card size="small" title={t('音乐偏好分析')}>
          {log.profile}
        </Card>
      )}
      <Space wrap>
        <Tag>{t('候选 {0}', log.matches.length)}</Tag>
        <Tag color="green">{t('命中曲库 {0}', local)}</Tag>
        <Tag color="blue">{t('音源匹配 {0}', online)}</Tag>
        <Tag>{t('本地补充 {0}', log.filler)}</Tag>
      </Space>
      <Collapse
        items={[
          [t('系统提示词'), log.system],
          [t('发送给模型的听歌记录'), log.input],
          [t('模型原始回复'), log.response],
          ...(log.review
            ? [
                [t('版本复核提示词'), log.review.system],
                [t('复核候选'), log.review.input],
                [t('复核原始回复'), log.review.response],
              ]
            : []),
        ].map(([label, text]) => ({
          key: label,
          label,
          children: (
            <pre
              style={{
                whiteSpace: 'pre-wrap',
                overflowWrap: 'anywhere',
                maxHeight: 360,
                overflowY: 'auto',
              }}
            >
              {text || t('无内容')}
            </pre>
          ),
        }))}
      />
      <Table<Match & { index: number }>
        size="small"
        pagination={false}
        rowKey="index"
        dataSource={log.matches.map((m, i) => ({ ...m, index: i + 1 }))}
        expandable={{
          rowExpandable: (m) => Boolean(m.recordings?.length),
          expandedRowRender: (m) => (
            <Flex vertical gap={10}>
              {m.reason && <Typography.Text>{m.reason}</Typography.Text>}
              {m.recordings?.map((r) => (
                <div key={r.url}>
                  {r.selected && m.source && <Tag color="green">{t('已选')}</Tag>}
                  <Typography.Link href={r.url} target="_blank" rel="noopener noreferrer">
                    {r.title}
                  </Typography.Link>
                  <div>
                    <Typography.Text type="secondary">
                      {t(
                        '艺人：{0} · {1} 秒',
                        r.uploader || t('未知'),
                        r.duration,
                      )}
                    </Typography.Text>
                  </div>
                </div>
              ))}
            </Flex>
          ),
        }}
        columns={[
          { title: '#', dataIndex: 'index', width: 44 },
          {
            title: t('候选歌曲'),
            render: (_, m) => (
              <>
                <div>
                  {m.title} · {m.artist}
                </div>
                {m.localTitle && (m.localTitle !== m.title || m.localArtist !== m.artist) && (
                  <Typography.Text type="secondary">
                    {t('曲库：{0} · {1}', m.localTitle, m.localArtist ?? '')}
                  </Typography.Text>
                )}
              </>
            ),
          },
          {
            title: t('筛选结果'),
            render: (_, m) => {
              if (!m.source) return m.result
              if (m.source !== 'local')
                return (
                  <Tag color="blue">
                    {m.result === 'AI 复核通过' ? m.result : t('音源命中')} · {m.source}
                  </Tag>
                )
              return (
                <Tag color={m.result === '本地模糊命中' ? 'gold' : 'green'}>
                  {m.result === '已选入' ? t('命中曲库') : m.result}
                </Tag>
              )
            },
          },
        ]}
      />
    </Flex>
  )
}
