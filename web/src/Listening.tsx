import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Empty,
  Flex,
  Input,
  Pagination,
  QRCode,
  Segmented,
  Spin,
  Typography,
} from 'antd'
import {
  CaretRightOutlined,
  DownOutlined,
  MobileOutlined,
  ReloadOutlined,
  UpOutlined,
} from '@ant-design/icons'
import { api } from './api'
import { useT } from './i18n'
import { Credits, Like, entityPath, useMusic } from './Music'
import { BatchPlay, QueueActions, usePlayer, type PlayerSong } from './player'
import { navigate } from './router'
import {
  coverUrl,
  playlistCoverUrl,
  toPlayerSongs,
  toPlaylistSummary,
  type V1Album,
  type V1Genre,
  type V1HomeResponse,
  type V1Page,
  type V1RadioStation,
  type V1Song,
} from './v1'

type Artist = { name: string; id: string; cover: string }
const songPage = (data: unknown) => toPlayerSongs((data as V1Page<V1Song>).items ?? [])
export function Artwork({ id, name, src }: { id?: string; name: string; src?: string }) {
  const url = src || (id ? coverUrl(id) : '')
  const [failed, setFailed] = useState('')
  return (
    <span className="mini-cover">
      {name.slice(0, 1)}
      {url && url !== failed && (
        <img src={url} loading="lazy" alt="" onError={() => setFailed(url)} />
      )}
    </span>
  )
}
function useList<T>(url: string, version = 0, select?: (data: unknown) => T[]) {
  const [rows, setRows] = useState<T[]>([]),
    [error, setError] = useState(''),
    [loading, setLoading] = useState(true)
  useEffect(() => {
    if (!url) return
    const c = new AbortController()
    setLoading(true)
    setError('')
    api<unknown>(url, { signal: c.signal })
      .then((data) => {
        if (!c.signal.aborted) setRows(select ? select(data) : (data as T[]))
      })
      .catch((e) => {
        if (!c.signal.aborted) setError(String(e))
      })
      .finally(() => {
        if (!c.signal.aborted) setLoading(false)
      })
    return () => c.abort()
  }, [url, version, select])
  return { rows, loading, error }
}
export function SongRows({
  songs,
  compact = false,
  page = 1,
}: {
  songs: PlayerSong[]
  compact?: boolean
  page?: number
}) {
  const t = useT()
  const { current, playing, play } = usePlayer()
  return (
    <div className={compact ? 'listen-grid' : ''}>
      {songs.slice((page - 1) * 50, page * 50).map((s, i) => (
        <div key={s.id} className={'listen-row' + (current?.id === s.id ? ' active' : '')}>
          <button
            className="art-play"
            aria-label={t('播放 {0}', s.title)}
            onClick={() => play(s, songs, (page - 1) * 50 + i)}
          >
            <Artwork id={s.cover} name={s.title} />
          </button>
          <div style={{ minWidth: 0, flex: 1 }}>
            <button
              className="track-name ellipsis"
              onClick={() => play(s, songs, (page - 1) * 50 + i)}
            >
              {current?.id === s.id && playing ? 'Ⅱ  ' : ''}
              {s.title}
            </button>
            <small className="ellipsis">
              <Credits song={s} />
            </small>
          </div>
          {!compact && !!s.played && (
            <small className="played-date">
              {new Date(s.played).toLocaleDateString()} · {t('{0} 次', s.count ?? 0)}
            </small>
          )}
          <Like song={s} />
          <QueueActions song={s} />
        </div>
      ))}
    </div>
  )
}
export function SmartList({ kind, title, more }: { kind: string; title: string; more?: string }) {
  const t = useT()
  const [version, change] = useState(0)
  const { rows, error, loading } = useList<PlayerSong>(
    `/api/v1/me/listening?kind=${encodeURIComponent(kind)}&limit=9`,
    version,
    songPage,
  )
  const { playList } = usePlayer()
  if (error) return <Alert message={error} type="error" />
  if (!rows.length) return null
  return (
    <section className="listen-section">
      <Flex align="center" gap={8} wrap>
        <h3>{title}</h3>
        <Button
          size="small"
          shape="circle"
          icon={<CaretRightOutlined />}
          aria-label={t('播放{0}', title)}
          onClick={() => playList(rows)}
        />
        <div style={{ flex: 1 }} />
        {more ? (
          <Button type="text" onClick={() => navigate(more)}>
            {t('查看全部 ›')}
          </Button>
        ) : (
          <Button
            type="text"
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => change((v) => v + 1)}
          >
            {t('换一批')}
          </Button>
        )}
      </Flex>
      <SongRows songs={rows} compact />
    </section>
  )
}
type AppHandoff = { code: string; serverUrl: string; expiresAt: string }
type AppHandoffTokenList = { items?: unknown[] } | unknown[]

function AppHandoffCard() {
  const t = useT()
  const [linked, setLinked] = useState<boolean | null>(null)
  const [open, setOpen] = useState(false)
  const [handoff, setHandoff] = useState<AppHandoff | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [now, setNow] = useState(() => Date.now())

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const res = await api<AppHandoff>('/api/v1/auth/app-handoff', {
        method: 'POST',
      })
      setHandoff(res)
      setNow(Date.now())
    } catch (err) {
      setHandoff(null)
      setError(err instanceof Error ? err.message : t('生成登录二维码失败'))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    api<AppHandoffTokenList>('/api/v1/me/tokens')
      .then((data) => {
        const items = Array.isArray(data) ? data : (data.items ?? [])
        if (cancelled) return
        setLinked(items.length > 0)
        setOpen(items.length === 0)
      })
      .catch(() => {
        if (cancelled) return
        setLinked(false)
        setOpen(true)
      })
    return () => {
      cancelled = true
    }
  }, [])

  useEffect(() => {
    if (open && !handoff && !loading) void load()
    // `loading` is intentionally omitted so a failed attempt does not loop.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, handoff, load])

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])

  if (linked === null) return null

  const expiresAt = handoff ? Date.parse(handoff.expiresAt) : 0
  const remaining = expiresAt ? Math.max(0, Math.ceil((expiresAt - now) / 1000)) : 0
  const expired = !handoff || remaining <= 0
  const link = handoff
    ? `mingyu://login?server=${encodeURIComponent(handoff.serverUrl)}&code=${encodeURIComponent(handoff.code)}`
    : ''

  return (
    <Card
      style={{
        marginBottom: 16,
        borderColor: 'var(--border, #2a3542)',
        background:
          'radial-gradient(circle at 0% 0%, rgba(97,229,193,.10), transparent 46%), var(--panel, #141a23)',
      }}
      styles={{ body: { padding: open ? 20 : '12px 20px' } }}
    >
      <Flex align="center" justify="space-between" gap={12} wrap>
        <Flex vertical gap={2}>
          <Typography.Text strong style={{ fontSize: 16 }}>
            {t('在鸣玉 App 中打开')}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {linked
              ? t('已连接客户端，需要扫码登录时展开')
              : t('请使用 iPhone 相机扫描二维码，在鸣玉 App 中登录')}
          </Typography.Text>
        </Flex>
        <Button
          type="text"
          icon={open ? <UpOutlined /> : <DownOutlined />}
          onClick={() => setOpen((v) => !v)}
        >
          {open ? t('收起') : t('展开')}
        </Button>
      </Flex>
      {open ? (
        <Flex align="center" gap={20} wrap style={{ marginTop: 16 }}>
          <div
            className="qr-image"
            style={{
              flex: 'none',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            {expired ? (
              <Typography.Text type="secondary" style={{ textAlign: 'center', padding: 12 }}>
                {loading ? t('生成中…') : t('二维码已过期\n请刷新')}
              </Typography.Text>
            ) : (
              <div style={{ position: 'relative', width: 160, height: 160 }}>
                <QRCode
                  value={link}
                  size={160}
                  errorLevel="H"
                  bordered={false}
                  color="#000000"
                  bgColor="#ffffff"
                />
                <img
                  src="/qr-logo.svg"
                  alt=""
                  style={{
                    position: 'absolute',
                    top: '50%',
                    left: '50%',
                    width: 40,
                    height: 40,
                    transform: 'translate(-50%, -50%)',
                    pointerEvents: 'none',
                  }}
                />
              </div>
            )}
          </div>
          <Flex vertical gap={8} style={{ flex: 1, minWidth: 240 }}>
            <Typography.Text>
              {t('请使用 iPhone 相机扫描二维码，在鸣玉 App 中登录。')}
            </Typography.Text>
            <Typography.Text type="secondary">
              {loading
                ? t('正在生成登录二维码…')
                : expired
                  ? t('二维码已过期，请刷新后重新扫码')
                  : t('二维码 {0} 秒内有效，仅可使用一次', remaining)}
            </Typography.Text>
            <Flex gap={8} wrap>
              {expired ? (
                <Button type="primary" icon={<MobileOutlined />} disabled>
                  {t('打开 App')}
                </Button>
              ) : (
                <Button type="primary" icon={<MobileOutlined />} href={link}>
                  {t('打开 App')}
                </Button>
              )}
              <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void load()}>
                {t('刷新二维码')}
              </Button>
            </Flex>
            {error ? <Alert type="error" showIcon message={error} /> : null}
          </Flex>
        </Flex>
      ) : null}
    </Card>
  )
}

function AlbumShelf({ title, albums }: { title: string; albums: V1Album[] }) {
  const t = useT()
  if (!albums.length) return null
  return (
    <section className="listen-section">
      <h3>{title}</h3>
      <div className="listen-shelf">
        {albums.map((album) => (
          <button key={album.id} onClick={() => navigate(entityPath('album', album.id))}>
            <Artwork name={album.name} src={album.coverArt ? coverUrl(album.coverArt) : ''} />
            <span className="ellipsis">{album.name}</span>
            <small className="ellipsis">{album.artist || t('未知')}</small>
          </button>
        ))}
      </div>
    </section>
  )
}

function Home() {
  const t = useT()
  const m = useMusic(),
    { current, playing, play, playList } = usePlayer()
  const [home, setHome] = useState<V1HomeResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [refresh, setRefresh] = useState(0)
  const [stationBusy, setStationBusy] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    api<V1HomeResponse>(`/api/v1/home${refresh > 0 ? '?refresh=1' : ''}`, {
      signal: controller.signal,
    })
      .then((data) => {
        if (!controller.signal.aborted) setHome(data)
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError(String(err))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [refresh, m.version])

  const recommended = toPlayerSongs(home?.recommendedSongs)
  const lists = (home?.playlists ?? []).map(toPlaylistSummary)
  const artists: Artist[] = (home?.radio.stations ?? [])
    .filter((station) => station.kind === 'artist')
    .map((station) => ({
      id: station.id.startsWith('artist:') ? station.id.slice('artist:'.length) : station.id,
      name: station.title,
      cover: station.cover,
    }))
  const radios = (home?.radio.stations ?? []).filter(
    (station) => station.kind === 'fm' || station.kind === 'random',
  )

  async function playStation(station: V1RadioStation) {
    if (stationBusy) return
    if (station.kind === 'fm') {
      navigate('/fm')
      return
    }
    setStationBusy(station.id)
    try {
      const data = await api<{ items?: V1Song[] }>(
        `/api/v1/radio/stations/${encodeURIComponent(station.id)}/tracks?limit=50`,
      )
      const songs = toPlayerSongs(data.items ?? [])
      if (songs.length) playList(songs)
    } catch (err) {
      setError(String(err))
    } finally {
      setStationBusy('')
    }
  }

  function playGenre(genre: V1Genre) {
    void playStation({
      id: `genre:${genre.name}`,
      kind: 'genre',
      title: genre.name,
      subtitle: t('曲风电台'),
      cover: genre.coverArt ?? '',
      refreshable: true,
    })
  }

  function start() {
    if (!recommended.length) navigate('/search')
    else playList(recommended)
  }

  const hour = new Date().getHours()
  return (
    <>
      <div className="mix-hero">
        <div className="mix-art" aria-hidden>
          <div className="sleeve" />
          <div className="disc" />
        </div>
        <div className="mix-copy">
          <span className="eyebrow">
            <i /> MINGYU · FOR YOU
          </span>
          <h1>
            {hour < 6
              ? t('夜深了')
              : hour < 12
                ? t('上午好')
                : hour < 18
                  ? t('下午好')
                  : t('晚上好')}
            ，{m.username}
          </h1>
          <p>
            {current
              ? `${t(playing ? '正在播放' : '上次听到')} · ${current.title} — ${current.artist}`
              : t('从曲库中挑选常听歌手的作品，也听听新歌。')}
          </p>
          <Flex gap={10} wrap>
            {current && (
              <Button shape="round" type="primary" onClick={() => play(current)}>
                {playing ? t('暂停') : t('继续播放')}
              </Button>
            )}
            <Button shape="round" type={current ? 'default' : 'primary'} onClick={start}>
              {t('随心听')}
            </Button>
            <Button shape="round" onClick={() => navigate('/fm')}>
              {t('私人 FM')}
            </Button>
            <Button shape="round" onClick={() => navigate('/favorites')}>
              {t('我喜欢')}
            </Button>
          </Flex>
        </div>
      </div>
      <AppHandoffCard />
      {error ? <Alert message={error} type="error" /> : null}
      {loading && !home ? (
        <Spin style={{ marginTop: 24 }} />
      ) : home ? (
        <>
          {!!recommended.length && (
            <section className="listen-section">
              <Flex align="center" gap={8} wrap>
                <h3>{t('为你推荐')}</h3>
                <Button
                  size="small"
                  shape="circle"
                  icon={<CaretRightOutlined />}
                  aria-label={t('播放{0}', t('为你推荐'))}
                  onClick={() => playList(recommended)}
                />
                <div style={{ flex: 1 }} />
                <Button
                  type="text"
                  icon={<ReloadOutlined />}
                  loading={loading}
                  onClick={() => setRefresh((value) => value + 1)}
                >
                  {t('换一批')}
                </Button>
              </Flex>
              <SongRows songs={recommended} compact />
            </section>
          )}
          <AlbumShelf title={t('最近入库')} albums={home.albums.newest} />
          <AlbumShelf title={t('随机专辑')} albums={home.albums.random} />
          <AlbumShelf title={t('最近常听')} albums={home.albums.recent} />
          <AlbumShelf title={t('常听专辑')} albums={home.albums.frequent} />
          {!!artists.length && (
            <>
              <h3>{t('常听歌手')}</h3>
              <div className="listen-shelf artists">
                {artists.map((artist) => (
                  <button key={artist.id} onClick={() => navigate(entityPath('artist', artist.id))}>
                    <Artwork name={artist.name} src={artist.cover ? coverUrl(artist.cover) : ''} />
                    <span className="ellipsis">{artist.name}</span>
                  </button>
                ))}
              </div>
            </>
          )}
          {!!home.genres.length && (
            <section className="listen-section">
              <h3>{t('曲风')}</h3>
              <div className="listen-shelf">
                {home.genres.map((genre) => (
                  <button
                    key={genre.name}
                    disabled={stationBusy === `genre:${genre.name}`}
                    onClick={() => playGenre(genre)}
                  >
                    <Artwork
                      name={genre.name}
                      src={genre.coverArt ? coverUrl(genre.coverArt) : ''}
                    />
                    <span className="ellipsis">{genre.name}</span>
                    <small className="ellipsis">{t('{0} 首', genre.songCount)}</small>
                  </button>
                ))}
              </div>
            </section>
          )}
          {!!radios.length && (
            <section className="listen-section">
              <h3>{t('电台')}</h3>
              <div className="listen-shelf">
                {radios.map((station) => (
                  <button
                    key={station.id}
                    disabled={stationBusy === station.id}
                    onClick={() => void playStation(station)}
                  >
                    <Artwork
                      name={station.kind === 'fm' ? t('私人 FM') : t('随机漫游')}
                      src={station.cover ? coverUrl(station.cover) : ''}
                    />
                    <span className="ellipsis">
                      {station.kind === 'fm' ? t('私人 FM') : t('随机漫游')}
                    </span>
                    <small className="ellipsis">
                      {station.kind === 'fm' ? t('AI 推荐') : t('曲库随机播放')}
                    </small>
                  </button>
                ))}
              </div>
            </section>
          )}
          <Flex justify="space-between" align="center">
            <h3>{t('我的歌单')}</h3>
            <Button type="text" onClick={() => navigate('/playlists')}>
              {t('查看全部 ›')}
            </Button>
          </Flex>
          <div className="listen-shelf">
            <button onClick={() => m.add([], true)}>
              <Artwork name="＋" />
              {t('新建歌单')}
            </button>
            {lists.map((p) => (
              <button key={p.id} onClick={() => navigate('/playlists?id=' + p.id)}>
                <Artwork name={p.name} src={p.hasCover ? playlistCoverUrl(p.id, p.revision) : ''} />
                <span className="ellipsis">{p.name}</span>
              </button>
            ))}
          </div>
        </>
      ) : null}
    </>
  )
}
export default function Listening({ section }: { section: 'history' | 'favorites' | 'overview' }) {
  if (section === 'overview') return <Home />
  return <Collection section={section} />
}
function Collection({ section }: { section: string }) {
  const t = useT()
  const music = useMusic(),
    [kind, setKind] = useState(section),
    [q, setQ] = useState(''),
    [page, setPage] = useState(1),
    [v, reload] = useState(0)
  const { rows, loading, error } = useList<PlayerSong>(
    `/api/v1/me/listening?kind=${encodeURIComponent(kind)}&limit=20000`,
    v,
    songPage,
  )
  const songs = rows.filter(
    (s) =>
      (kind !== 'favorites' || music.liked(s.id)) &&
      [s.title, s.artist, s.album].join(' ').toLowerCase().includes(q.trim().toLowerCase()),
  )
  const activePage = Math.min(page, Math.max(1, Math.ceil(songs.length / 50)))
  return (
    <Card>
      <Flex gap={12} wrap align="center" style={{ marginBottom: 16 }}>
        {section === 'history' && (
          <Segmented
            value={kind}
            options={[
              { label: t('最近播放'), value: 'history' },
              { label: t('常听排行'), value: 'frequent' },
              { label: t('还没听过'), value: 'unplayed' },
            ]}
            onChange={(v) => {
              setKind(v)
              setPage(1)
              setQ('')
            }}
          />
        )}
        <Input
          allowClear
          style={{ maxWidth: 300 }}
          placeholder={t('搜索歌曲、歌手或专辑')}
          value={q}
          onChange={(e) => {
            setQ(e.target.value)
            setPage(1)
          }}
        />
        <Button
          icon={<ReloadOutlined />}
          onClick={() => {
            music.refresh()
            reload((v) => v + 1)
          }}
        >
          {t('刷新')}
        </Button>
      </Flex>
      {error ? (
        <Alert type="error" message={error} />
      ) : loading ? (
        <Spin />
      ) : !songs.length ? (
        <Empty
          description={
            q
              ? t('没有匹配的歌曲')
              : kind === 'favorites'
                ? t('点击歌曲旁的爱心，收藏喜欢的音乐')
                : t('这里暂时没有歌曲')
          }
        />
      ) : (
        <>
          <BatchPlay songs={songs} label={t('播放全部 · {0}', songs.length)} />
          <SongRows songs={songs} page={activePage} />
          <Pagination
            hideOnSinglePage
            current={activePage}
            pageSize={50}
            showSizeChanger={false}
            total={songs.length}
            onChange={setPage}
          />
        </>
      )}
    </Card>
  )
}

export function Downloads() {
  const t = useT()
  const [v, refresh] = useState(0)
  const { rows, error } = useList<{ ref: string; state: string }>(
    '/api/admin/player/music?kind=downloads',
    v,
  )
  useEffect(() => {
    const timer = window.setInterval(() => refresh((n) => n + 1), 5000)
    return () => clearInterval(timer)
  }, [])
  return (
    <Card title={t('下载任务')} style={{ marginBottom: 16 }}>
      {!rows.length && (
        <Typography.Text type="secondary">{error || t('当前没有下载任务')}</Typography.Text>
      )}
      {rows.map((r) => (
        <p key={r.ref}>
          {r.state} · {r.ref}
        </p>
      ))}
    </Card>
  )
}
