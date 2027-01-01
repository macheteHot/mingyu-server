import {
  createContext,
  useContext,
  useMemo,
  useState,
  useEffect,
  useLayoutEffect,
  useCallback,
  useRef,
  type ReactNode,
} from 'react'
import { flushSync } from 'react-dom'
import { Credits, Like, useMusic, entityPath } from './Music'
import { artistText } from './ArtistLinks'
import { navigate, useLocation } from './router'
import { copyText } from './clipboard'
import { Popover, Select } from 'antd'
import { App, Button, Dropdown, Empty, Flex, Slider, Tooltip } from 'antd'
import {
  AudioOutlined,
  DownOutlined,
  FullscreenOutlined,
  FullscreenExitOutlined,
  SettingOutlined,
  CommentOutlined,
  HistoryOutlined,
  FolderAddOutlined,
  CaretRightOutlined,
  CloseOutlined,
  CustomerServiceOutlined,
  DeleteOutlined,
  EllipsisOutlined,
  FileTextOutlined,
  OrderedListOutlined,
  PauseOutlined,
  PlusOutlined,
  SoundOutlined,
  StepBackwardOutlined,
  StepForwardOutlined,
  StopOutlined,
  SwapOutlined,
  SyncOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import { usePlayback } from './usePlayback'
import { useHover } from './useHover'
import type { PlayerSong } from './queue'
import PlayerLyricsPanel from './PlayerLyrics'
import SpectrogramModal, { type SpectrogramSong } from './SpectrogramModal'
import { api } from './api'
import { useT } from './i18n'
import { ResponsiveImg } from './ResponsiveImg'
import { coverUrl, toPlayerSongs, type V1LyricRequestResponse, type V1LyricsResponse, type V1Page, type V1Song } from './v1'

export type { PlayerSong } from './queue'
export { localSong } from './queue'
type Playback = ReturnType<typeof usePlayback>
type PlayerControls = { audioRef: Playback['audioProps']['ref'] } & Pick<
  Playback,
  'play' | 'playList' | 'enqueue' | 'current' | 'playing' | 'seek' | 'pause'
> & {
  instrumental: boolean
  savingInstrumental: boolean
  instrumentalOverrides: Record<string, boolean>
  voteInstrumentalSong: (song: PlayerSong, next: boolean) => Promise<boolean | null>
  requestHighPrecisionSong: (song: PlayerSong) => Promise<void>
  openSpectrogram: (song: SpectrogramSong) => void
}
const PlayerContext = createContext<PlayerControls | null>(null)
const ClockContext = createContext({ time: 0, duration: 0 })
export const useClock = () => useContext(ClockContext)
export function usePlayer() {
  const player = useContext(PlayerContext)
  if (!player) throw new Error('Missing PlayerProvider')
  return player
}
function clock(t: number) {
  return `${Math.floor(t / 60)}:${String(Math.floor(t % 60)).padStart(2, '0')}`
}
export async function libraryQueue(params: Record<string, string> = {}) {
  const query = new URLSearchParams(params)
  query.set('limit', '20000')
  const page = await api<V1Page<V1Song>>(`/api/v1/player/queue?${query.toString()}`)
  return toPlayerSongs(page.items)
}
export function QueueActions({ song, remove }: { song: PlayerSong; remove?: () => void }) {
  const t = useT()
  const {
    enqueue,
    current,
    instrumental,
    instrumentalOverrides,
    savingInstrumental,
    voteInstrumentalSong,
    requestHighPrecisionSong,
    openSpectrogram,
  } = usePlayer()
  const music = useMusic(),
    { message } = App.useApp()
  const origin = song.originUrl || ''
  const markedInstrumental =
    current?.id === song.id ? instrumental : (instrumentalOverrides[song.id] ?? Boolean(song.instrumental))
  async function run(key: string) {
    if (key === 'remove') remove?.()
    if (key === 'next' || key === 'end') enqueue([song], key === 'next')
    if (key === 'like') music.star(song)
    if (key === 'instrumental-vote') {
      await voteInstrumentalSong(song, !markedInstrumental)
      return
    }
    if (key === 'precision-lyrics') {
      await requestHighPrecisionSong(song)
      return
    }
    if (key === 'spectrum') {
      openSpectrogram({ id: song.id, title: song.title, fileMTime: song.fileMTime })
      return
    }
    if (key === 'list') music.add([song])
    if (key === 'artist' || key === 'album') {
      const id = key === 'artist' ? song.artistId : song.albumId
      navigate(
        id ? entityPath(key, id) : `/library?tab=${key}s&${key}sQ=${encodeURIComponent(song[key])}`,
      )
    }
    if (key === 'copy') {
      await copyText(song.id)
      message.success(t('已复制歌曲 ID'))
    }
    if (key === 'info' || key === 'lyrics') music.inspect(song, key === 'lyrics')
    if (key === 'origin') {
      if (origin) window.open(origin, '_blank', 'noopener,noreferrer')
      else music.inspect(song)
    }
  }
  return (
    <span onClick={(e) => e.stopPropagation()}>
      <Dropdown
        trigger={['click']}
        menu={{
          items: [
            ...(remove
              ? [{ key: 'remove', label: t('移出队列'), icon: <DeleteOutlined />, danger: true }]
              : []),
            {
              key: 'like',
              label: music.liked(song.id) ? t('取消喜欢') : t('添加到我喜欢'),
            },
            ...(song.local
              ? [
                  {
                    key: 'instrumental-vote',
                    label: markedInstrumental ? t('取消纯音乐标记') : t('标记为纯音乐'),
                    icon: <InstrumentalNoteIcon marked={markedInstrumental} />,
                    disabled: savingInstrumental,
                  },
                ]
              : []),
            ...(song.local && !markedInstrumental
              ? [{ key: 'precision-lyrics', label: t('请求高精度歌词'), icon: <ThunderboltOutlined /> }]
              : []),
            ...(song.local
              ? [{ key: 'spectrum', label: t('频谱'), icon: <AudioOutlined /> }]
              : []),
            { key: 'next', label: t('下一首播放'), icon: <StepForwardOutlined /> },
            { key: 'end', label: t('加入队列'), icon: <PlusOutlined /> },
            { key: 'list', label: t('添加到歌单') },
            { type: 'divider' },
            ...(song.artist ? [{ key: 'artist', label: t('查看歌手') }] : []),
            ...(song.album && song.album !== 'AI推荐' ? [{ key: 'album', label: t('查看专辑') }] : []),
            { key: 'info', label: t('歌曲信息') },
            { key: 'lyrics', label: t('查看歌词') },
            { key: 'copy', label: t('复制歌曲 ID') },
            ...(origin ? [{ key: 'origin', label: t('打开原始链接') }] : []),
          ],
          onClick: ({ key, domEvent }) => {
            domEvent.stopPropagation()
            void run(key).catch(() => message.error(t('操作失败')))
          },
        }}
      >
        <Button
          size="small"
          type="text"
          aria-label={t('{0} 的播放选项', song.title)}
          icon={<EllipsisOutlined />}
        />
      </Dropdown>
    </span>
  )
}
export function BatchPlay({
  songs,
  load,
  label,
  disabled = false,
}: {
  songs?: PlayerSong[]
  load?: () => Promise<PlayerSong[]>
  label?: string
  disabled?: boolean
}) {
  const t = useT()
  const { playList, enqueue } = usePlayer()
  const music = useMusic()
  const { message } = App.useApp()
  const [busy, setBusy] = useState('')
  async function run(action: string) {
    setBusy(action)
    try {
      const list = load ? await load() : (songs ?? [])
      if (!list.length) {
        message.info(t('没有可播放的歌曲'))
        return
      }
      if (action === 'playlist') music.add(list)
      else if (action === 'add') enqueue(list)
      else playList(list, action === 'shuffle')
    } catch {
      message.error(t('加载歌曲失败，请重试'))
    } finally {
      setBusy('')
    }
  }
  const off = disabled || !!busy || (!load && !songs?.length)
  const playLabel = label ?? t('播放全部')
  return (
    <Flex gap={8} wrap align="center" className="batch-play">
      <Button
        shape="round"
        type="primary"
        icon={<CaretRightOutlined />}
        disabled={off}
        loading={busy === 'play'}
        onClick={() => void run('play')}
      >
        {playLabel}
      </Button>
      <Button
        shape="round"
        icon={<SwapOutlined />}
        disabled={off}
        loading={busy === 'shuffle'}
        onClick={() => void run('shuffle')}
      >
        {t('随机播放')}
      </Button>
      <Button
        shape="round"
        icon={<PlusOutlined />}
        disabled={off}
        loading={busy === 'add'}
        onClick={() => void run('add')}
      >
        {t('加入队列')}
      </Button>
      <Button
        shape="round"
        disabled={off}
        loading={busy === 'playlist'}
        onClick={() => run('playlist')}
      >
        {t('添加到歌单')}
      </Button>
    </Flex>
  )
}
function QueuePanel({ p, close }: { p: Playback; close?: () => void }) {
  const t = useT()
  const music = useMusic()
  const { songs, order, index } = p.queue
  const [all, setAll] = useState(!!close)
  const list = useRef<HTMLDivElement>(null)
  const start = all ? 0 : index + 1
  const rowHeight = 64
  const [first, setFirst] = useState(0)
  const from = Math.max(start, Math.min(order.length - 1, start + first) - 10)
  const locate = useCallback(() => {
    const box = list.current
    if (!box) return
    box.scrollTop = all ? (index + 0.5) * rowHeight - box.clientHeight / 2 : 0
    setFirst(Math.floor(box.scrollTop / rowHeight))
  }, [all, index])
  useLayoutEffect(locate, [locate])
  const save = () =>
    music.add(
      order.map((i) => songs[i]),
      true,
    )
  return (
    <section className="lyrics-panel queue-panel" aria-label={t('播放队列')}>
      {!close && (
        <div className="queue-modes">
          <Button
            aria-label={t('随机播放')}
            aria-pressed={p.queue.shuffle}
            disabled={order.length < 2}
            onClick={p.shuffle}
            icon={<SwapOutlined />}
          />
          <Button
            aria-label={{ off: t('顺序播放'), all: t('列表循环'), one: t('单曲循环') }[p.queue.repeat]}
            aria-pressed={p.queue.repeat !== 'off'}
            onClick={p.repeat}
            icon={
              <span className="repeat-icon">
                <SyncOutlined />
                {p.queue.repeat === 'one' && <sup>1</sup>}
              </span>
            }
          />
          <Button
            aria-label={t('存为歌单')}
            onClick={save}
            icon={<FolderAddOutlined />}
          />
          <Button
            aria-label={all ? t('仅看待播') : t('查看全部队列')}
            aria-pressed={all}
            onClick={() => setAll(!all)}
            icon={<HistoryOutlined />}
          />
        </div>
      )}
      {close ? (
        <header className="lyrics-head">
          <strong>{t('播放队列 · {0}', order.length)}</strong>
          <Button
            size="small"
            type="text"
            disabled={!order.length}
            onClick={save}
          >
            {t('存为歌单')}
          </Button>
          <Button size="small" type="text" disabled={!order.length} onClick={locate}>
            {t('定位当前')}
          </Button>
          <Button type="text" size="small" disabled={!order.length} onClick={p.clear}>
            {t('清空')}
          </Button>
          <Button
            type="text"
            size="small"
            aria-label={t('关闭队列')}
            icon={<CloseOutlined />}
            onClick={close}
          />
        </header>
      ) : (
        <header className="queue-title">
          <strong>
            {all ? t('播放队列') : t('接下来播放')} · {order.length - start}
          </strong>
          <Button type="text" disabled={index + 1 >= order.length} onClick={p.clearUpcoming}>
            {t('清空待播')}
          </Button>
        </header>
      )}
      {order.length <= start ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={all ? t('队列为空') : t('暂无待播歌曲')}
        />
      ) : (
        <div
          className="queue-scroll"
          ref={list}
          onScroll={(e) => setFirst(Math.floor(e.currentTarget.scrollTop / rowHeight))}
        >
          <div style={{ height: (order.length - start) * rowHeight, position: 'relative' }}>
            {order.slice(from, from + 48).map((id, i) => {
              const pos = from + i
              const song = songs[id]
              return (
                <div
                  className={'queue-row' + (pos === index ? ' active' : '')}
                  key={id}
                  style={{
                    position: 'absolute',
                    top: (pos - start) * rowHeight,
                    left: 0,
                    right: 0,
                    height: rowHeight,
                  }}
                >
                  <button className="track-pick" onClick={() => p.jump(pos)}>
                    <span className="mini-cover">
                      <CustomerServiceOutlined />
                      {song.cover && (
                        <ResponsiveImg
                          loading="lazy"
                          src={coverUrl(song.cover)}
                          alt=""
                        />
                      )}
                      {pos === index && p.playing && <PauseOutlined className="queue-playing" />}
                    </span>
                    <span className="ellipsis">
                      {song.title}
                      <small className="ellipsis">{artistText(song, t('未知艺人'))}</small>
                    </span>
                  </button>
                  <QueueActions song={song} remove={() => p.remove(pos)} />
                </div>
              )
            })}
          </div>
        </div>
      )}
    </section>
  )
}
// A small original single-note SVG: an outline note for marking pure music
// and the same note with a diagonal slash for removing the mark.
function InstrumentalNoteIcon({ marked }: { marked: boolean }) {
  return (
    <svg
      className="instrumental-note-icon"
      width="1em"
      height="1em"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M10.2 18.2V4.8c2.7.6 4.8 2.2 5.9 4.4v3.3c-1.3-2.2-3.3-3.5-5.9-4" fill="currentColor" />
      <ellipse cx="7.4" cy="18.2" rx="3.1" ry="2.3" transform="rotate(-18 7.4 18.2)" fill="currentColor" />
      {marked ? <path d="M4.5 4.5l15 15" fill="none" /> : null}
    </svg>
  )
}

export function PlayerProvider({
  children,
  username,
}: {
  children: ReactNode
  username: string
}) {
  const t = useT()
  const { message } = App.useApp()
  const p = usePlayback(username)
  const [volumeSupported] = useState(() => {
    const probe = new Audio()
    probe.volume = 0.5
    return probe.volume === 0.5
  })
  const output = p.audioProps.ref.current as
    (HTMLAudioElement & { webkitShowPlaybackTargetPicker?: () => void }) | null
  const canHover = useHover()
  const { current, playing, play, playList, enqueue, pause, seek, time, duration, queue } = p
  const [panel, show] = useState<'lyrics' | 'queue' | null>(null)
  const [expanded, expand] = useState(false),
    [view, setView] = useState<'lyrics' | 'queue' | 'art'>('lyrics'),
    [minutes, setMinutes] = useState(0),
    [lyricOptions, setLyricOptions] = useState({
      font: 0,
      bilingual: true,
      karaoke: true,
      duet: true,
      noBlur: false,
    })
  const [instrumental, setInstrumental] = useState(false)
  const [spectrumSong, setSpectrumSong] = useState<SpectrogramSong | null>(null)
  const [instrumentalOverrides, setInstrumentalOverrides] = useState<Record<string, boolean>>({})
  const [savingInstrumental, setSavingInstrumental] = useState(false)
  const [lyricsReload, setLyricsReload] = useState(0)
  const currentIdRef = useRef(current?.id)
  useEffect(() => {
    currentIdRef.current = current?.id
  }, [current?.id])
  const voteInstrumentalSong = async (song: PlayerSong, next: boolean): Promise<boolean | null> => {
    if (!song.local || savingInstrumental) return null
    const songId = song.id
    setSavingInstrumental(true)
    try {
      await api(`/api/v1/songs/${encodeURIComponent(songId)}/lyrics/instrumental`, {
        method: 'PUT',
        body: JSON.stringify({ instrumental: next }),
      })
      setInstrumentalOverrides((prev) => ({ ...prev, [songId]: next }))
      if (currentIdRef.current === songId) {
        setInstrumental(next)
        setLyricsReload((n) => n + 1)
      }
      message.success(next ? t('已标记为纯音乐') : t('已取消纯音乐'))
      return next
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('纯音乐投票失败'))
      return null
    } finally {
      setSavingInstrumental(false)
    }
  }
  const requestHighPrecisionSong = async (song: PlayerSong) => {
    if (!song.local) return
    const songId = song.id
    try {
      const id = encodeURIComponent(songId)
      const data = await api<V1LyricsResponse>(`/api/v1/songs/${id}/lyrics`)
      if (data.instrumental) {
        message.info(t('纯音乐，请欣赏'))
        return
      }
      if (data.authoritative || data.origin === 'manual' || data.request?.canRequest === false) {
        message.info(data.request?.message || t('当前无法请求高精度歌词'))
        return
      }
      const res = await api<V1LyricRequestResponse>(`/api/v1/songs/${id}/lyrics/request`, {
        method: 'POST',
        body: JSON.stringify({ observedVersion: data.version ?? '' }),
      })
      message.success(res.message?.trim() || t('已请求'))
      if (currentIdRef.current === songId) setLyricsReload((n) => n + 1)
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('请求高精度歌词失败'))
    }
  }
  const controls = useMemo(
    () => ({
      current,
      playing,
      play,
      playList,
      enqueue,
      pause,
      seek,
      audioRef: p.audioProps.ref,
      instrumental,
      savingInstrumental,
      instrumentalOverrides,
      voteInstrumentalSong,
      requestHighPrecisionSong,
      openSpectrogram: setSpectrumSong,
    }),
    [
      current,
      playing,
      play,
      playList,
      enqueue,
      pause,
      seek,
      instrumental,
      savingInstrumental,
      instrumentalOverrides,
    ],
  )
  useEffect(() => {
    if (!current?.local) {
      setInstrumental(false)
      return
    }
    let cancelled = false
    api<{ instrumental?: boolean }>(`/api/v1/songs/${encodeURIComponent(current.id)}`)
      .then((song) => {
        if (!cancelled) setInstrumental(Boolean(song.instrumental))
      })
      .catch(() => {
        if (!cancelled) setInstrumental(false)
      })
    return () => {
      cancelled = true
    }
  }, [current?.id, current?.local])
  const coverColors = useRef(new Map<string, string>())
  const [edgeColor, setEdgeColor] = useState('#0f2e38')
  const cover = current?.cover
  const nextCover = queue.songs[queue.order[queue.index + 1]]?.cover
  const previousCover = queue.songs[queue.order[queue.index - 1]]?.cover
  const sheetRef = useRef<HTMLElement | null>(null)
  const location = useLocation()
  const [full, setFull] = useState(false)
  // Match the page canvas and browser chrome to the solid edge of the cover wash.
  useLayoutEffect(() => {
    if (!expanded) return
    const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
    const original = meta?.content
    const root = document.documentElement.style
    const previous = root.backgroundColor
    const bodyColor = document.body.style.backgroundColor
    return () => {
      if (meta) meta.content = original || ''
      root.backgroundColor = previous
      document.body.style.backgroundColor = bodyColor
      root.removeProperty('--player-ambient')
    }
  }, [expanded])
  // Only restore the app theme on dismissal. A reset between tracks can leave
  // standalone Safari displaying an intermediate color in the status bar.
  useLayoutEffect(() => {
    if (!expanded) return
    const apply = (color: string) => {
      setEdgeColor(color)
      const root = document.documentElement.style
      root.setProperty('--player-ambient', color)
      root.backgroundColor = color
      document.body.style.backgroundColor = color
      const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
      if (meta && meta.content !== color) meta.content = color
    }
    const cache = coverColors.current
    const fallback = '#0f2e38'
    if (!cover) apply(fallback)
    else if (cache.has(cover)) apply(cache.get(cover)!)
    else if (!document.documentElement.style.getPropertyValue('--player-ambient')) apply(fallback)

    const sample = (img: HTMLImageElement, id: string) => {
      const fail = () => {
        if (id === cover) apply(fallback)
      }
      try {
        const size = 12
        const canvas = document.createElement('canvas')
        canvas.width = size
        canvas.height = size
        const ctx = canvas.getContext('2d', { willReadFrequently: true })
        if (!ctx) return fail()
        ctx.drawImage(img, 0, 0, size, size)
        const data = ctx.getImageData(0, 0, size, size).data
        let r = 0,
          g = 0,
          b = 0,
          total = 0
        for (let i = 0; i < data.length; i += 4) {
          const weight = data[i + 3] / 255
          r += data[i] * weight
          g += data[i + 1] * weight
          b += data[i + 2] * weight
          total += weight
        }
        if (!total) return fail()
        // Approximate the blurred backdrop's brightness(0.56), opacity and wash.
        const channel = (value: number) =>
          Math.min(255, Math.round((value / total) * 0.4))
            .toString(16)
            .padStart(2, '0')
        const color = `#${channel(r)}${channel(g)}${channel(b)}`
        if (cache.size >= 64) cache.delete(cache.keys().next().value!)
        cache.set(id, color)
        if (id === cover) apply(color)
      } catch {
        fail()
      }
    }
    // Sample the actual backdrop on load, and warm just the adjacent tracks.
    const pending: HTMLImageElement[] = []
    for (const id of new Set([cover, nextCover, previousCover])) {
      if (!id || cache.has(id)) continue
      const img =
        id === cover
          ? sheetRef.current?.querySelector<HTMLImageElement>('.immersive-bg')
          : new Image()
      if (!img) continue
      if (id !== cover) {
        img.fetchPriority = 'low'
        img.src = coverUrl(id, undefined, 64, 64)
      }
      if (img.complete && img.naturalWidth) sample(img, id)
      else {
        img.onload = () => sample(img, id)
        img.onerror = () => {
          if (id === cover) apply(fallback)
        }
        pending.push(img)
      }
    }
    return () => {
      for (const img of pending) img.onload = img.onerror = null
    }
  }, [expanded, cover, nextCover, previousCover])
  useEffect(() => {
    const sync = () => setFull(!!document.fullscreenElement)
    sync()
    document.addEventListener('fullscreenchange', sync)
    return () => document.removeEventListener('fullscreenchange', sync)
  }, [])
  useEffect(() => {
    expand(false)
    show(null)
  }, [location.split('?')[0]])
  useEffect(() => {
    if (!minutes) return
    const timer = window.setTimeout(() => {
      pause()
      setMinutes(0)
    }, minutes * 60000)
    return () => clearTimeout(timer)
  }, [minutes, pause])
  useEffect(() => {
    if (!current) expand(false)
  }, [current])
  useEffect(() => {
    if (!expanded) return
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (panel) show(null)
        else expand(false)
      }
    }
    document.addEventListener('keydown', key)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = prev
      document.removeEventListener('keydown', key)
    }
  }, [expanded, panel])
  useEffect(() => {
    if (!expanded && document.fullscreenElement === document.documentElement)
      void document.exitFullscreen().catch(() => {})
  }, [expanded])
  const motion = useRef<Animation | null>(null)
  const settle = useCallback((open: boolean) => {
    const el = sheetRef.current
    if (!el) return
    const from = el.getBoundingClientRect().top
    motion.current?.cancel()
    const to = open ? 0 : el.offsetHeight
    el.dataset.moving = ''
    el.style.transform = `translate3d(0, ${to}px, 0)`
    const duration = matchMedia('(prefers-reduced-motion: reduce)').matches
      ? 0
      : Math.min(300, 140 + Math.abs(to - from) * 0.2)
    const animation = el.animate(
      [{ transform: `translate3d(0, ${from}px, 0)` }, { transform: el.style.transform }],
      { duration, easing: 'cubic-bezier(.22,.8,.28,1)' },
    )
    motion.current = animation
    animation.onfinish = () => {
      if (motion.current !== animation) return
      motion.current = null
      el.style.transform = ''
      delete el.dataset.moving
      if (!open) {
        expand(false)
        show(null)
      }
    }
  }, [])
  const openPlayer = useCallback(() => {
    flushSync(() => {
      show(null)
      expand(true)
    })
    const el = sheetRef.current
    if (el) el.style.transform = 'translate3d(0, 100%, 0)'
  }, [])
  // Keep the initiating bar mounted: touch events stay on their original target.
  const bindDrag = useCallback(
    (el: HTMLElement, opening: boolean) => {
      let active = false
      let started = false
      let touchId = -1
      let startX = 0
      let startY = 0
      let lastY = 0
      let lastTime = 0
      let offset = 0
      let velocity = 0
      let origin = 0

      const onStart = (e: TouchEvent) => {
        if (e.touches.length !== 1) return onCancel()
        if (opening && sheetRef.current) return
        const touch = e.touches[0]
        const target = e.target as Element | null
        if (target?.closest('.ant-slider')) return
        const scroller = target?.closest('.big-lyrics .lyrics-scroll, .queue-scroll')
        if (scroller && scroller.scrollTop > 1) return
        touchId = touch.identifier
        startX = touch.clientX
        startY = touch.clientY
        lastY = touch.clientY
        lastTime = performance.now()
        offset = 0
        velocity = 0
        started = false
        active = true
      }
      const onMove = (e: TouchEvent) => {
        if (!active) return
        let touch: Touch | undefined
        for (let i = 0; i < e.touches.length; i += 1) {
          if (e.touches[i].identifier === touchId) {
            touch = e.touches[i]
            break
          }
        }
        if (!touch) return
        const dy = touch.clientY - startY
        const dx = touch.clientX - startX
        if (!started) {
          const travel = opening ? -dy : dy
          if (travel > 5 && travel > Math.abs(dx)) {
            if (opening) openPlayer()
            const sheet = sheetRef.current
            if (!sheet) return
            origin = sheet.getBoundingClientRect().top
            sheet.dataset.moving = ''
            motion.current?.cancel()
            motion.current = null
            started = true
          } else if (Math.abs(dx) > 5 || travel < -5) {
            active = false
            return
          } else {
            return
          }
        }
        if (e.cancelable) e.preventDefault()
        const sheet = sheetRef.current
        if (!sheet) return
        offset = Math.max(0, Math.min(sheet.offsetHeight, origin + dy))
        sheet.style.transform = `translate3d(0, ${offset}px, 0)`
        const now = performance.now()
        if (now > lastTime) {
          velocity = velocity * 0.3 + (0.7 * (touch.clientY - lastY)) / (now - lastTime)
          lastY = touch.clientY
          lastTime = now
        }
      }
      const onEnd = (e: TouchEvent) => {
        if (!active) return
        active = false
        if (!started) return
        if (e.cancelable) e.preventDefault()
        if (performance.now() - lastTime > 90) velocity = 0
        const distance = opening ? origin - offset : offset - origin
        const commit = distance > Math.min(108, window.innerHeight * 0.14)
        settle(Math.abs(velocity) > 0.45 ? velocity < 0 : commit === opening)
      }
      const onCancel = () => {
        if (!active) return
        active = false
        if (started) settle(!opening)
      }

      el.addEventListener('touchstart', onStart, { passive: true })
      el.addEventListener('touchmove', onMove, { passive: false })
      el.addEventListener('touchend', onEnd, { passive: false })
      el.addEventListener('touchcancel', onCancel, { passive: true })
      return () => {
        el.removeEventListener('touchstart', onStart)
        el.removeEventListener('touchmove', onMove)
        el.removeEventListener('touchend', onEnd)
        el.removeEventListener('touchcancel', onCancel)
      }
    },
    [openPlayer, settle],
  )
  const hasCurrent = !!current
  const barRef = useCallback(
    (el: HTMLElement | null) => {
      if (el && hasCurrent) return bindDrag(el, true)
    },
    [bindDrag, hasCurrent],
  )
  useLayoutEffect(() => {
    if (!expanded || !sheetRef.current) return
    const unbind = bindDrag(sheetRef.current, false)
    return () => {
      motion.current?.cancel()
      motion.current = null
      unbind()
    }
  }, [expanded, bindDrag])
  const openPanel = (target: 'lyrics' | 'queue') => {
    if (current && matchMedia('(max-width: 760px)').matches) {
      setView(target)
      openPlayer()
      settle(true)
    } else {
      show(panel === target ? null : target)
    }
  }
  const total = duration || current?.duration || 0
  const repeatLabel = { off: t('顺序播放'), all: t('列表循环'), one: t('单曲循环') }[queue.repeat]
  const action = (
    label: string,
    icon: ReactNode,
    click: () => void,
    active = false,
    disabled = !current,
  ) => {
    const button = (
      <Button
        type="text"
        shape="circle"
        disabled={disabled}
        className={active ? 'lit' : ''}
        aria-label={label}
        icon={icon}
        onClick={click}
      />
    )
    return canHover ? <Tooltip title={label}>{button}</Tooltip> : button
  }
  return (
    <PlayerContext.Provider value={controls}>
      <ClockContext.Provider value={{ time, duration }}>{children}</ClockContext.Provider>
      <audio {...p.audioProps} />
      <SpectrogramModal song={spectrumSong} onClose={() => setSpectrumSong(null)} />
      {expanded && current && (
        <section
          ref={sheetRef}
          className={(view === 'art' ? 'immersive no-lyrics' : 'immersive') + (lyricOptions.noBlur ? ' no-blur' : '')}
          aria-label={t('正在播放')}
        >
          {current.cover && (
            <ResponsiveImg
              key={current.cover}
              className="immersive-bg"
              src={coverUrl(current.cover)}
              alt=""
            />
          )}
          <button className="sheet-handle" aria-label={t('收起播放器')} onClick={() => settle(false)}>
            <DownOutlined />
          </button>
          <Flex className="immersive-top" align="center" gap={8}>
            <span style={{ flex: 1 }} />
            {action(
              view === 'lyrics' ? t('关闭歌词') : t('显示歌词'),
              <CommentOutlined />,
              () => setView(view === 'lyrics' ? 'art' : 'lyrics'),
              view === 'lyrics',
            )}
            <Popover
              trigger="click"
              placement="bottomRight"
              content={
                <Flex vertical gap={8} style={{ width: 170 }}>
                  {t('睡眠定时')}
                  <Select
                    aria-label={t('睡眠定时')}
                    value={minutes}
                    onChange={setMinutes}
                    options={[0, 15, 30, 45, 60, 90].map((value) => ({
                      label: value ? t('{0} 分钟后暂停', value) : t('睡眠定时'),
                      value,
                    }))}
                  />
                  {output?.webkitShowPlaybackTargetPicker && (
                    <Button onClick={() => output.webkitShowPlaybackTargetPicker?.()}>
                      {t('隔空播放')}
                    </Button>
                  )}
                  {document.fullscreenEnabled && (
                    <Button
                      type="text"
                      aria-label={full ? t('退出全屏') : t('全屏')}
                      icon={full ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
                      onClick={() =>
                        void (
                          document.fullscreenElement
                            ? document.exitFullscreen()
                            : document.documentElement.requestFullscreen()
                        ).catch(() => {})
                      }
                    >
                      {full ? t('退出全屏') : t('全屏')}
                    </Button>
                  )}
                </Flex>
              }
            >
              <Button
                type="text"
                shape="circle"
                aria-label={t('播放设置')}
                icon={<SettingOutlined />}
              />
            </Popover>
            {action(
              t('播放队列'),
              <OrderedListOutlined />,
              () => setView(view === 'queue' ? 'art' : 'queue'),
              view === 'queue',
            )}
          </Flex>
          <div className="immersive-body">
            <div className="immersive-info">
              <div className="big-art">
                {current.cover ? (
                  <ResponsiveImg
                    src={coverUrl(current.cover)}
                    alt={current.album}
                  />
                ) : (
                  <CustomerServiceOutlined />
                )}
              </div>
              <div className="stage-meta">
                <div style={{ minWidth: 0, flex: 1 }}>
                  <h2 className="ellipsis">{current.title}</h2>
                  <div className="ellipsis">
                    <Credits song={current} />
                  </div>
                </div>
                {instrumental ? (
                  <Tooltip title={t('取消纯音乐标记')}>
                    <button
                      type="button"
                      className="instrumental-mark active"
                      aria-label={t('取消纯音乐标记')}
                      aria-pressed="true"
                      disabled={savingInstrumental}
                      onClick={() => void voteInstrumentalSong(current, false)}
                    >
                      <InstrumentalNoteIcon marked={false} />
                    </button>
                  </Tooltip>
                ) : null}
                <Like song={current} />
                <QueueActions song={current} />
              </div>
              <div className="stage-controls">
                <Slider
                  aria-label={t('播放进度')}
                  min={0}
                  max={Math.max(total, 1)}
                  step={0.1}
                  disabled={!total}
                  value={Math.min(time, total)}
                  onChange={seek}
                  tooltip={{ formatter: (v) => clock(Number(v)) }}
                />
                <div className="stage-time">
                  <span>{clock(time)}</span>
                  <span>{p.error || (minutes ? t('定时 {0} 分钟', minutes) : '')}</span>
                  <span>−{clock(Math.max(0, total - time))}</span>
                </div>
                <div className="stage-transport">
                  {action(
                    t('随机播放'),
                    <SwapOutlined />,
                    p.shuffle,
                    queue.shuffle,
                    queue.order.length < 2,
                  )}
                  {action(t('上一首'), <StepBackwardOutlined />, () => p.step(-1))}
                  {action(
                    playing ? t('暂停') : t('播放'),
                    playing ? <PauseOutlined /> : <CaretRightOutlined />,
                    p.toggle,
                  )}
                  {action(t('下一首'), <StepForwardOutlined />, () => p.step(1))}
                  {action(
                    repeatLabel,
                    <span className="repeat-icon">
                      <SyncOutlined />
                      {queue.repeat === 'one' && <sup>1</sup>}
                    </span>,
                    p.repeat,
                    queue.repeat !== 'off',
                  )}
                </div>
                <div className={volumeSupported ? 'stage-volume adjustable' : 'stage-volume'}>
                  {action(
                    p.muted ? t('取消静音') : t('静音'),
                    p.muted ? <StopOutlined /> : <SoundOutlined />,
                    () => p.setMuted(!p.muted),
                  )}
                  <Slider
                    aria-label={t('音量')}
                    max={1}
                    step={0.01}
                    value={p.muted ? 0 : p.volume}
                    onChange={(v) => {
                      p.setMuted(false)
                      p.setVolume(v)
                    }}
                    tooltip={{ formatter: (v) => `${Math.round(Number(v) * 100)}%` }}
                  />
                  <SoundOutlined aria-hidden />
                </div>
              </div>
            </div>
            {view === 'queue' && (
              <div className="stage-queue">
                <QueuePanel p={p} />
              </div>
            )}
            {view === 'lyrics' && (
              <div
                className={
                  'big-lyrics' + (lyricOptions.bilingual ? '' : ' original')
                }
                style={{ fontSize: lyricOptions.font || undefined }}
              >
                <PlayerLyricsPanel
                  key={current.id}
                  audio={p.audioProps.ref.current}
                  current={current}
                  time={time}
                  seek={seek}
                  options={lyricOptions}
                  onOptions={setLyricOptions}
                  instrumental={instrumental}
                  onInstrumentalChange={setInstrumental}
                  externalReload={lyricsReload}
                  onClose={() => expand(false)}
                />
              </div>
            )}
          </div>
        </section>
      )}
      {/* WebKit may retain the first edge sample of a viewport-sized fixed sheet.
          Give each tint its own short, opaque fixed box outside the moving sheet. */}
      {expanded && current && (
        <div
          key={edgeColor}
          className="player-status-bar"
          style={{ backgroundColor: edgeColor }}
          aria-hidden="true"
        />
      )}
      <footer className="player-bar" ref={barRef} inert={expanded}>
        <div className="player-meta">
          <button
            className="player-open"
            aria-label={t('展开播放器')}
            disabled={!current}
            onClick={() => {
              openPlayer()
              settle(true)
            }}
          >
            <span className="mini-cover">
              <CustomerServiceOutlined />
              {current?.cover && (
                <ResponsiveImg
                  key={current.cover}
                  src={coverUrl(current.cover)}
                  alt=""
                  onError={(e) => (e.currentTarget.hidden = true)}
                />
              )}
            </span>
            <span style={{ minWidth: 0 }}>
              <strong className="ellipsis">{current?.title || t('未在播放')}</strong>
              <small className="ellipsis" style={{ color: p.error ? 'var(--danger)' : undefined }}>
                {p.error ||
                  (current
                    ? [artistText(current), current.album].filter(Boolean).join(' · ')
                    : t('选择一首歌开始播放'))}
              </small>
            </span>
          </button>
          {current && (
            <>
              <Like song={current} />
              <QueueActions song={current} />
            </>
          )}
        </div>
        <div className="player-controls">
          <div className="transport">
            {action(
              queue.shuffle ? t('关闭随机播放') : t('开启随机播放'),
              <SwapOutlined />,
              p.shuffle,
              queue.shuffle,
              queue.order.length < 2,
            )}
            {action(t('上一首'), <StepBackwardOutlined />, () => p.step(-1))}
            <Button
              type="primary"
              shape="circle"
              size="large"
              disabled={!current}
              aria-label={playing ? t('暂停') : t('播放')}
              onClick={p.toggle}
              icon={playing ? <PauseOutlined /> : <CaretRightOutlined />}
            />
            {action(t('下一首'), <StepForwardOutlined />, () => p.step(1))}
            {action(
              repeatLabel,
              <span className="repeat-icon">
                <SyncOutlined />
                {queue.repeat === 'one' && <sup>1</sup>}
              </span>,
              p.repeat,
              queue.repeat !== 'off',
            )}
          </div>
          <div className="timeline">
            <span className="player-time">{clock(time)}</span>
            <Slider
              style={{ flex: 1, margin: 0 }}
              min={0}
              max={Math.max(total, 1)}
              step={0.1}
              disabled={!total}
              value={Math.min(time, total)}
              onChange={seek}
              tooltip={{ formatter: (v) => clock(Number(v)) }}
            />
            <span className="player-time">{clock(total)}</span>
          </div>
        </div>
        <div className="player-tools">
          <div className="player-volume">
            {action(
              p.muted ? t('取消静音') : t('静音'),
              p.muted ? <StopOutlined /> : <SoundOutlined />,
              () => p.setMuted(!p.muted),
              false,
              false,
            )}
            <Slider
              style={{ width: 68, margin: 0 }}
              min={0}
              max={1}
              step={0.01}
              value={p.muted ? 0 : p.volume}
              onChange={(v) => {
                p.setMuted(false)
                p.setVolume(v)
              }}
              tooltip={{ formatter: (v) => `${Math.round(Number(v) * 100)}%` }}
            />
          </div>
          {action(
            t('歌词'),
            <FileTextOutlined />,
            () => openPanel('lyrics'),
            panel === 'lyrics',
          )}
          <Button
            aria-label={t('播放队列')}
            type="text"
            className={panel === 'queue' ? 'lit' : ''}
            icon={<OrderedListOutlined />}
            onClick={() => openPanel('queue')}
          >
            {queue.order.length}
          </Button>
        </div>
      </footer>
      {panel === 'queue' && <QueuePanel p={p} close={() => show(null)} />}
      {panel === 'lyrics' && current && (
        <PlayerLyricsPanel
          key={current.id}
          audio={p.audioProps.ref.current}
          current={current}
          time={time}
          seek={seek}
          onClose={() => show(null)}
        />
      )}
    </PlayerContext.Provider>
  )
}
