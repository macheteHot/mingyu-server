import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Empty,
  Flex,
  Input,
  List,
  Segmented,
  Space,
  Typography,
} from 'antd'
import {
  InfoCircleOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  SearchOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { useT } from './i18n'
import { BatchPlay, QueueActions, usePlayer, type PlayerSong } from './player'
import { Credits, Like, useMusic, entityPath } from './Music'
import { Artwork } from './Listening'
import { navigate, setQueryParams, useQueryParam } from './router'
import { toPlayerSong, type V1SearchResponse } from './v1'
type Match = { id: string; name: string; artist?: string; cover: string; songCount: number }

type Song = PlayerSong

type SourceScope = string

export default function Search() {
  const t = useT()
  const [pluginScopes, setPluginScopes] = useState<{ id: string; label: string }[]>([])
  const scopes: { id: SourceScope; label: string }[] = [
    { id: '', label: t('自动') },
    ...pluginScopes,
    { id: 'all', label: t('全部') },
  ]
  useEffect(() => {
    void api<{ sources?: { name: string; label: string; enabled: boolean; linkOnly?: boolean }[] }>(
      '/api/v1/search/sources',
    )
      .then((res) =>
        setPluginScopes(
          (res.sources ?? [])
            .filter((src) => src.enabled && !src.linkOnly)
            .map((src) => ({ id: src.name, label: src.label || src.name })),
        ),
      )
      .catch(() => {})
  }, [])
  const music = useMusic(),
    demo = music.demoMode,
    historyKey = 'music.search.' + music.username
  const [initial] = useQueryParam('q', '')
  const [query, setQuery] = useState(initial)
  const [history, setHistory] = useState<string[]>(() => {
    try {
      const data = JSON.parse(localStorage.getItem(historyKey) || '[]')
      return Array.isArray(data) ? data : []
    } catch {
      return []
    }
  })
  const remember = (q: string) => {
    if (q.includes('://')) return
    const next = q ? [q, ...history.filter((s) => s !== q && !q.startsWith(s))].slice(0, 10) : []
    setHistory(next)
    try {
      localStorage.setItem(historyKey, JSON.stringify(next))
    } catch {}
  }
  const [tab, setTab] = useState('all'),
    [artists, setArtists] = useState<Match[]>([]),
    [albums, setAlbums] = useState<Match[]>([])
  const [sourceScope, setSourceScope] = useState<SourceScope>('')
  useEffect(() => {
    if (sourceScope && !scopes.some((item) => item.id === sourceScope)) setSourceScope('')
  }, [pluginScopes, sourceScope])
  const [results, setSongs] = useState<Song[]>([])
  const songs = results.filter(
    (s) =>
      tab === 'all' || (tab === 'local' && s.local) || (tab === 'online' && s.source !== 'local'),
  )
  const [picked, setPicked] = useState<string[]>([])
  const playable = songs.filter((s) => s.source !== 'hint')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [started, setStarted] = useState(false)
  const [composing, setComposing] = useState(false)
  const abortRef = useRef<AbortController | null>(null)
  const timerRef = useRef<number | null>(null)
  const composingRef = useRef(false)
  const { current, playing, play } = usePlayer()

  const clearDebounce = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }, [])

  const run = useCallback(
    async (value: string) => {
      const q = value.trim()
      if (!searchReady(q)) return
      if (tab === 'artist' || tab === 'album') {
        setQueryParams({ q }, { replace: true })
        setStarted(true)
        return
      }
      clearDebounce()
      abortRef.current?.abort()
      const controller = new AbortController()
      abortRef.current = controller
      setBusy(true)
      setError('')
      try {
        const source = demo
          ? 'local'
          : tab === 'local'
            ? 'local'
            : tab === 'online'
              ? 'all'
              : sourceScope || 'auto'
        const params = new URLSearchParams({
          query: q,
          source,
          types: 'songs',
          limit: '100',
        })
        const res = await api<V1SearchResponse>(`/api/v1/search?${params.toString()}`, {
          signal: controller.signal,
        })
        if (controller.signal.aborted) return
        const rows: Song[] = []
        ;(res.items ?? []).forEach((entry, i) => {
          if (entry.kind === 'song') {
            rows.push(toPlayerSong(entry.item))
          } else if (entry.kind === 'hint') {
            rows.push({
              id: `hint:${i}`,
              title: entry.item.message || entry.item.title,
              artist: '',
              album: '',
              duration: 0,
              source: 'hint',
              local: false,
            })
          }
        })
        setSongs([...new Map(rows.map((s) => [s.id, s])).values()])
        if (!q.includes('://')) setQueryParams({ q }, { replace: true })
        setPicked([])
        setStarted(true)
      } catch (err) {
        if (controller.signal.aborted) return
        setError(err instanceof ApiError ? err.message : t('搜索失败'))
      } finally {
        if (abortRef.current === controller) {
          abortRef.current = null
          setBusy(false)
        }
      }
    },
    [clearDebounce, demo, sourceScope, tab],
  )

  useEffect(() => {
    setPicked([])
    setArtists([])
    setAlbums([])
    if (composing || sourceScope || !query.trim() || query.includes('://'))
      return
    const c = new AbortController()
    const timer = window.setTimeout(() => {
      for (const kind of ['artists', 'albums'] as const) {
        void api<{ artists: Match[]; albums: Match[] }>(
          `/api/v1/library/browse?kind=${kind}&perPage=60&q=${encodeURIComponent(query.trim())}`,
          { signal: c.signal },
        )
          .then((r) => {
            if (!c.signal.aborted) (kind === 'artists' ? setArtists : setAlbums)(r[kind])
          })
          .catch(() => {})
      }
    }, 230)
    return () => {
      c.abort()
      clearTimeout(timer)
    }
  }, [query, composing, sourceScope])
  useEffect(() => {
    if (!started || busy || !query.trim() || composing) return
    const timer = setTimeout(() => remember(query.trim()), 1400)
    return () => clearTimeout(timer)
  }, [query, started, busy, composing])
  useEffect(() => {
    if (composing) return
    const q = query.trim()
    if (!searchReady(q)) {
      setStarted(false)
      setSongs([])
      setQueryParams({ q: null }, { replace: true })
      clearDebounce()
      abortRef.current?.abort()
      return
    }
    clearDebounce()
    abortRef.current?.abort()
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null
      void run(q)
    }, 450)
    return clearDebounce
  }, [query, composing, run, clearDebounce])

  useEffect(
    () => () => {
      clearDebounce()
      abortRef.current?.abort()
    },
    [clearDebounce],
  )

  const effective = query.trim()
  const matches = (type: 'artist' | 'album', rows: Match[]) => {
    if (!rows.length || (tab !== 'all' && tab !== type)) return null
    const label = type === 'artist' ? t('歌手') : t('专辑')
    return (
      <section>
        <Flex align="center" justify="space-between">
          <h3>
            {label}
            {type === 'artist' && rows[0]?.name === query.trim()
              ? ` · ${t('最佳匹配')}`
              : ''}
          </h3>
          <Button
            type="text"
            onClick={() =>
              navigate(`/library?tab=${type}s&${type}sQ=${encodeURIComponent(query.trim())}`)
            }
          >
            {t('查看全部 ›')}
          </Button>
        </Flex>
        <div className={'listen-shelf ' + (type === 'artist' ? 'artists' : '')}>
          {rows.slice(0, tab === 'all' ? 6 : 60).map((r) => (
            <button key={r.id} onClick={() => navigate(entityPath(type, r.id))}>
              <Artwork id={r.cover} name={r.name} />
              <span className="ellipsis">{r.name}</span>
              <small className="ellipsis">
                {r.artist && r.artist + ' · '}
                {t('{0} 首', r.songCount)}
              </small>
            </button>
          ))}
        </div>
      </section>
    )
  }

  const start = (song: Song) => {
    if (song.source === 'hint') {
      setError(song.title)
      return
    }
    setError('')
    void play(song, playable).catch(() => setError(t('无法播放,请确认音源可用')))
  }

  return (
    <>
      <Card style={{ marginBottom: 16 }}>
        {!demo ? (
          <Flex align="center" gap={12} wrap style={{ marginBottom: 14 }}>
            <Typography.Text type="secondary">{t('范围')}</Typography.Text>
            <Segmented
              value={sourceScope}
              onChange={(value) => {
                setSourceScope(value as SourceScope)
                setTab('all')
              }}
              options={scopes.map((item) => ({ label: item.label, value: item.id }))}
            />
          </Flex>
        ) : null}

        <form
          onSubmit={(event) => {
            event.preventDefault()
            if (composingRef.current) return
            if (!searchReady(effective)) {
              if (query.trim()) setError(t('请输入要搜索的关键词'))
              return
            }
            remember(effective)
            void run(effective)
          }}
        >
          <Flex gap={10} wrap>
            <Input
              size="large"
              allowClear
              prefix={<SearchOutlined />}
              placeholder={
                sourceScope
                  ? t(
                      '在「{0}」里搜索',
                      scopes.find((p) => p.id === sourceScope)?.label ?? '',
                    )
                  : t('输入关键词自动搜索')
              }
              value={query}
              onChange={(event) => {
                setQuery(event.target.value)
                if (!event.target.value) setTab('all')
                if (error) setError('')
              }}
              onCompositionStart={() => {
                composingRef.current = true
                setComposing(true)
              }}
              onCompositionEnd={() => {
                composingRef.current = false
                setComposing(false)
              }}
              style={{ flex: 1, minWidth: 220 }}
            />
            <Button type="primary" size="large" htmlType="submit" loading={busy}>
              {t('搜索')}
            </Button>
          </Flex>
        </form>
        {!query && history.length > 0 && (
          <Flex wrap align="center" gap={6} style={{ marginTop: 14 }}>
            <Typography.Text type="secondary">{t('最近搜索')}</Typography.Text>
            {history.map((h) => (
              <Button
                size="small"
                key={h}
                onClick={() => {
                  setSourceScope('')
                  setQuery(h)
                }}
              >
                {h}
              </Button>
            ))}
            <Button size="small" type="text" onClick={() => remember('')}>
              {t('清空记录')}
            </Button>
          </Flex>
        )}
        {!!query && !!(artists.length + albums.length) && (
          <Flex wrap gap={4} style={{ marginTop: 8 }}>
            {Array.from(new Set([...artists, ...albums].map((m) => m.name)))
              .filter((n) => n !== query)
              .slice(0, 4)
              .map((name) => (
                <Button type="text" size="small" key={name} onClick={() => setQuery(name)}>
                  {name}
                </Button>
              ))}
          </Flex>
        )}

        {query.trim() && !searchReady(effective) ? (
          <Typography.Paragraph type="secondary" style={{ margin: '10px 0 0' }}>
            {t('输入关键词后自动搜索。')}
          </Typography.Paragraph>
        ) : null}
        {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}

      </Card>

      <Card>
        {query && !sourceScope && (
          <Flex wrap gap={6} style={{ marginBottom: 12 }}>
            {Object.entries({
              all: t('综合'),
              local: t('歌曲'),
              artist: t('歌手'),
              album: t('专辑'),
              ...(demo ? {} : { online: t('音源') }),
            }).map(([key, label]) => (
              <Button
                key={key}
                type={tab === key ? 'primary' : 'text'}
                onClick={() => {
                  setTab(key)
                  setPicked([])
                }}
              >
                {label}
              </Button>
            ))}
          </Flex>
        )}
        {matches('artist', artists)}
        {matches('album', albums)}
        {playable.length > 0 && (
          <Flex align="center" gap={12} wrap>
            <BatchPlay
              songs={picked.length ? playable.filter((s) => picked.includes(s.id)) : playable}
              label={
                picked.length
                  ? t('播放所选 · {0}', picked.length)
                  : t('播放全部 · {0}', playable.length)
              }
            />
            <Checkbox
              checked={picked.length === playable.length}
              indeterminate={picked.length > 0 && picked.length < playable.length}
              onChange={(e) => setPicked(e.target.checked ? playable.map((s) => s.id) : [])}
            >
              {t('全选')}
            </Checkbox>
          </Flex>
        )}
        {tab === 'artist' || tab === 'album' ? (
          (tab === 'artist' ? artists : albums).length ? null : (
            <Empty description={t('没有匹配结果')} />
          )
        ) : !started ? (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={t('输入关键词开始搜索,点结果即可播放')}
          />
        ) : songs.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('没有结果')} />
        ) : (
          <List
            key={effective}
            dataSource={songs}
            rowKey="id"
            pagination={{ pageSize: 50, showSizeChanger: false, hideOnSinglePage: true }}
            renderItem={(song) => {
              const hint = song.source === 'hint'
              const active = current?.id === song.id
              return (
                <List.Item
                  className="music-item"
                  onClick={() => start(song)}
                  style={{
                    cursor: hint ? 'default' : 'pointer',
                    opacity: hint ? 0.65 : 1,
                    background: active ? 'var(--accent-soft)' : undefined,
                    padding: '8px 10px',
                  }}
                >
                  {!hint && (
                    <Checkbox
                      style={{ marginRight: 12 }}
                      aria-label={t('选择 {0}', song.title)}
                      checked={picked.includes(song.id)}
                      onClick={(e) => e.stopPropagation()}
                      onChange={(e) =>
                        setPicked(
                          e.target.checked
                            ? [...picked, song.id]
                            : picked.filter((id) => id !== song.id),
                        )
                      }
                    />
                  )}
                  <List.Item.Meta
                    avatar={
                      <Button
                        type="text"
                        shape="circle"
                        disabled={hint}
                        icon={
                          hint ? (
                            <InfoCircleOutlined />
                          ) : active && playing ? (
                            <PauseCircleOutlined style={{ color: '#3aa76d' }} />
                          ) : (
                            <PlayCircleOutlined style={{ color: '#3aa76d' }} />
                          )
                        }
                      />
                    }
                    title={
                      <Typography.Text
                        ellipsis
                        style={{ maxWidth: '100%', color: active ? '#3aa76d' : undefined }}
                      >
                        {song.title}
                      </Typography.Text>
                    }
                    description={
                      <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                        <Credits song={song} />
                      </Typography.Text>
                    }
                  />
                  <Space size={12}>
                    {!hint && (
                      <>
                        <Like song={song} />
                        <QueueActions song={song} />
                      </>
                    )}
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {song.local ? t('已入库') : song.source}
                    </Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {formatDuration(song.duration)}
                    </Typography.Text>
                  </Space>
                </List.Item>
              )
            }}
          />
        )}
      </Card>
    </>
  )
}

// searchReady rejects only an empty query: any non-empty text is a literal
// search and source selection goes through the separate source parameter.
function searchReady(raw: string): boolean {
  return raw.trim().length > 0
}

function formatDuration(seconds: number): string {
  if (!seconds || seconds <= 0) return '—'
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}
