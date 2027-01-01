import { useCallback, useEffect, useRef, useState } from 'react'
import { App } from 'antd'
import { ApiError, api } from './api'
import { useT } from './i18n'
import {
  appendSongs,
  loadQueue,
  makeQueue,
  removeSong,
  toggleShuffle,
  type PlayerSong,
  type Queue,
  type Repeat,
} from './queue'
import { onSongsSaved } from './saveEvents'
import { coverUrl, toPlayerSong, type V1Song, type V1SongProcessing } from './v1'

function newEventId() {
  try {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID()
    }
  } catch {
    /* fall through to the random fallback */
  }
  return `evt-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
}

function read(key: string, fallback = 0) {
  try {
    const value = localStorage.getItem(key)
    return value === null || !Number.isFinite(Number(value)) ? fallback : Number(value)
  } catch {
    return fallback
  }
}
function save(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    /* quota or private browsing */
  }
}
function nowMs() {
  return typeof performance !== 'undefined' && typeof performance.now === 'function'
    ? performance.now()
    : Date.now()
}
function listenedSeconds(ms: number) {
  const clamped = Math.min(Math.max(ms, 0), 86400 * 1000)
  return Math.round(clamped) / 1000
}
export function usePlayback(username: string) {
  const t = useT()
  const key = `music.queue.v1:${username}`
  const { message } = App.useApp()
  const [queue, setQueue] = useState(() => loadQueue(key))
  const current = queue.songs[queue.order[queue.index]] ?? null
  const [error, setError] = useState('')
  const [playing, setPlaying] = useState(false)
  const [time, setTime] = useState(() => (current ? read(key + '.position') : 0))
  const [duration, setDuration] = useState(0)
  const [volume, setVolume] = useState(() => Math.min(1, Math.max(0, read(key + '.volume', 0.8))))
  const [muted, setMuted] = useState(false)
  const audioRef = useRef<HTMLAudioElement>(null)
  const loaded = useRef('')
  const reported = useRef(false)
  const eventId = useRef('')
  const failures = useRef(0)
  const serial = useRef(0)
  const savedAt = useRef(-1)
  const sessionId = useRef(newEventId()).current
  const listenSong = useRef('')
  const listenStarted = useRef(0)
  const listenedMs = useRef(0)
  const reportedMs = useRef(0)
  const currentRef = useRef(current)
  const followRequest = useRef<{ id: string; nonce: number } | null>(null)
  const [followSeq, setFollowSeq] = useState(0)
  useEffect(() => {
    currentRef.current = current
  }, [current])

  const patchSong = useCallback((id: string, patch: Partial<PlayerSong>) => {
    setQueue((q) => {
      let changed = false
      const songs = q.songs.map((song) => {
        if (song.id !== id) return song
        const keys = Object.keys(patch) as (keyof PlayerSong)[]
        if (keys.every((key) => song[key] === patch[key])) return song
        changed = true
        return { ...song, ...patch }
      })
      return changed ? { ...q, songs } : q
    })
  }, [])

  const replaceSong = useCallback((id: string, fresh: PlayerSong) => {
    setQueue((q) => {
      let changed = false
      const songs = q.songs.map((song) => {
        if (song.id !== id) return song
        const merged: PlayerSong = {
          ...song,
          ...fresh,
          originUrl: fresh.originUrl ?? song.originUrl,
          played: fresh.played ?? song.played,
          count: fresh.count ?? song.count,
        }
        if (JSON.stringify(song) === JSON.stringify(merged)) return song
        changed = true
        return merged
      })
      return changed ? { ...q, songs } : q
    })
  }, [])

  const refreshCurrentDetail = useCallback(
    async (id: string) => {
      if (!id) return
      try {
        const detail = await api<V1Song>(`/api/v1/songs/${encodeURIComponent(id)}`)
        replaceSong(id, toPlayerSong(detail))
      } catch {
        // The current song may be a temporary source item or was deleted.
      }
    },
    [replaceSong],
  )

  // Persisted queues keep old song DTOs (including cover ids) from when they
  // were queued. Refresh the current item when it changes and after returning
  // to the page or an explicit replacement/update event.
  useEffect(() => {
    const id = current?.id
    if (id) void refreshCurrentDetail(id)
  }, [current?.id, refreshCurrentDetail])

  useEffect(() => {
    const refresh = () => {
      const id = currentRef.current?.id
      if (id) void refreshCurrentDetail(id)
    }
    const onVisible = () => {
      if (document.visibilityState === 'visible') refresh()
    }
    const onUpdated = (event: Event) => {
      const detail = (event as CustomEvent<{ id?: string }>).detail
      const id = currentRef.current?.id
      if (id && (!detail?.id || detail.id === id)) refresh()
    }
    window.addEventListener('focus', refresh)
    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('mingyu-song-updated', onUpdated)
    return () => {
      window.removeEventListener('focus', refresh)
      document.removeEventListener('visibilitychange', onVisible)
      window.removeEventListener('mingyu-song-updated', onUpdated)
    }
  }, [refreshCurrentDetail])

  useEffect(
    () =>
      onSongsSaved((ids) => {
        const id = currentRef.current?.id
        if (!id || !ids.includes(id)) return
        followRequest.current = { id, nonce: Date.now() }
        setFollowSeq((n) => n + 1)
      }),
    [],
  )

  // Advancing through a large library only writes a small cursor, not every song.
  useEffect(() => {
    const { songs, order, shuffle } = queue
    try {
      localStorage.setItem(key, JSON.stringify({ songs, order, shuffle }))
    } catch {
      try {
        localStorage.removeItem(key)
      } catch {
        /* storage is disabled */
      }
      if (songs.length) message.warning(t('浏览器存储空间不足，当前队列仅在本页保留'))
    }
  }, [key, queue.songs, queue.order, queue.shuffle, message, t])
  useEffect(
    () => save(key + '.cursor', JSON.stringify({ index: queue.index, repeat: queue.repeat })),
    [key, queue.index, queue.repeat],
  )
  useEffect(() => {
    if (audioRef.current) audioRef.current.volume = volume
    save(key + '.volume', String(volume))
  }, [key, volume])

  const stopListenClock = useCallback(() => {
    if (!listenStarted.current) return
    listenedMs.current += Math.max(0, nowMs() - listenStarted.current)
    listenStarted.current = 0
  }, [])
  const currentListenedMs = useCallback(() => {
    return (
      listenedMs.current +
      (listenStarted.current ? Math.max(0, nowMs() - listenStarted.current) : 0)
    )
  }, [])
  const postScrobble = useCallback(
    (songID: string, id: string, completed: boolean, ms: number) => {
      void api('/api/v1/playback/scrobble', {
        method: 'POST',
        keepalive: true,
        body: JSON.stringify({
          songId: songID,
          playedAt: new Date().toISOString(),
          completed,
          eventId: id,
          listenedSec: listenedSeconds(ms),
        }),
      }).catch(() => {})
    },
    [],
  )
  // Report the active playback time accumulated since the last event. A
  // completed report only covers the time up to the scrobble threshold; the
  // remaining listening time goes out as its own non-counting event.
  const flushListen = useCallback(() => {
    stopListenClock()
    const songID = listenSong.current
    if (!songID) return
    const total = listenedMs.current
    const delta = total - reportedMs.current
    if (delta < 1000) return
    reportedMs.current = total
    postScrobble(songID, newEventId(), false, delta)
  }, [postScrobble, stopListenClock])

  const start = useCallback(
    (song: PlayerSong, offset = 0) => {
      const audio = audioRef.current
      if (!audio || !song) return
      const version = ++serial.current
      flushListen()
      listenSong.current = song.id
      listenStarted.current = 0
      listenedMs.current = 0
      reportedMs.current = 0
      setError('')
      setTime(offset)
      setDuration(0)
      reported.current = false
      eventId.current = newEventId()
      savedAt.current = Math.floor(offset)
      save(key + '.position', String(offset))
      loaded.current = song.id
      audio.src = `/api/v1/songs/${encodeURIComponent(song.id)}/stream?quality=original`
      if (offset > 0) {
        // Wait for metadata before seeking; setting currentTime on a not-yet-
        // loaded stream can trigger a non-zero Range request, which a
        // first-time transcode cannot answer until the full cache exists.
        const applyOffset = () => {
          if (version !== serial.current) return
          try {
            audio.currentTime = offset
          } catch {
            /* metadata not ready yet; play from the beginning */
          }
        }
        if (audio.readyState >= 1) applyOffset()
        else audio.addEventListener('loadedmetadata', applyOffset, { once: true })
      }
      void audio.play().catch((err) => {
        if (version === serial.current && err.name !== 'AbortError' && !audio.error) {
          setError(t('请点击播放继续'))
          setPlaying(false)
        }
      })
    },
    [key, flushListen, t],
  )
  const resume = useCallback(() => {
    const audio = audioRef.current
    if (!current || !audio) return
    if (loaded.current !== current.id || audio.error || audio.ended)
      start(current, audio.ended ? 0 : read(key + '.position'))
    else void audio.play().catch(() => setError(t('无法继续播放')))
  }, [current, key, start, t])
  const pause = useCallback(() => audioRef.current?.pause(), [])
  const toggle = useCallback(() => {
    if (audioRef.current?.paused) resume()
    else pause()
  }, [resume, pause])
  const seek = useCallback(
    (seconds: number) => {
      const audio = audioRef.current
      if (!audio || !Number.isFinite(seconds)) return
      const value = Math.max(
        0,
        Math.min(seconds, Number.isFinite(audio.duration) ? audio.duration : seconds),
      )
      if (loaded.current) audio.currentTime = value
      setTime(value)
      save(key + '.position', String(value))
    },
    [key],
  )
  const activate = useCallback(
    (q: Queue) => {
      setQueue(q)
      failures.current = 0
      if (q.order.length) start(q.songs[q.order[q.index]])
      else {
        const a = audioRef.current
        flushListen()
        listenSong.current = ''
        listenedMs.current = 0
        reportedMs.current = 0
        serial.current++
        loaded.current = ''
        a?.pause()
        a?.removeAttribute('src')
        a?.load()
        setPlaying(false)
        setError('')
        setTime(0)
        setDuration(0)
        save(key + '.position', '0')
      }
    },
    [start, key, flushListen],
  )
  const playList = useCallback(
    (songs: PlayerSong[], shuffle = false, index = 0) => {
      const usable = songs.filter((s) => s.source !== 'hint' && s.id)
      if (!usable.length) {
        message.info(t('没有可播放的歌曲'))
        return
      }
      const pos = songs.slice(0, index).filter((s) => s.source !== 'hint' && s.id).length
      activate(
        makeQueue(
          usable,
          shuffle,
          Math.min(pos, usable.length - 1),
          queue.repeat === 'one' ? 'off' : queue.repeat,
        ),
      )
    },
    [activate, message, queue.repeat, t],
  )
  const play = useCallback(
    async (song: PlayerSong, context?: PlayerSong[], index?: number) => {
      if (song.source === 'hint') return
      if (current?.id === song.id) {
        toggle()
        return
      }
      if (context) {
        playList(
          context,
          false,
          index ??
            Math.max(
              0,
              context.findIndex((s) => s.id === song.id),
            ),
        )
        return
      }
      const pos = queue.order.findIndex((i) => queue.songs[i].id === song.id)
      activate(
        pos >= 0
          ? { ...queue, index: pos }
          : { ...appendSongs(queue, [song], true), index: current ? queue.index + 1 : 0 },
      )
    },
    [activate, current, playList, queue, toggle],
  )
  const enqueue = useCallback(
    (songs: PlayerSong[], next = false) => {
      const usable = songs.filter((s) => s.source !== 'hint' && s.id)
      if (!usable.length) return
      setQueue((q) => appendSongs(q, usable, next))
      message.success(
        next
          ? t('{0} 首已设为接下来播放', usable.length)
          : t('{0} 首已加入队列', usable.length),
      )
    },
    [message, t],
  )
  const step = useCallback(
    (delta: number, ended = false) => {
      const n = queue.order.length
      if (!n) return
      if (ended && queue.repeat === 'one') {
        start(current)
        return
      }
      if (ended && queue.index === n - 1 && queue.repeat === 'off') {
        setPlaying(false)
        save(key + '.position', '0')
        return
      }
      activate({ ...queue, index: (queue.index + delta + n) % n })
    },
    [activate, current, key, queue, start],
  )
  function onError() {
    if (!loaded.current) return
    flushListen()
    setPlaying(false)
    setError(t('无法播放，请检查文件或音源'))
    if (
      ++failures.current >= Math.min(queue.order.length, 3) ||
      queue.index + 1 >= queue.order.length
    )
      return
    message.warning(t('跳过无法播放的歌曲：{0}', current.title))
    const index = queue.index + 1
    setQueue({ ...queue, index })
    start(queue.songs[queue.order[index]])
  }
  function onTimeUpdate() {
    const a = audioRef.current
    if (!a || !current || !loaded.current) return
    const sec = a.currentTime || 0
    setTime(sec)
    if (Math.floor(sec) !== savedAt.current) {
      savedAt.current = Math.floor(sec)
      save(key + '.position', String(sec))
    }
    if (
      !reported.current &&
      !a.seeking &&
      sec >= Math.min(30, (a.duration || current.duration || 60) / 2)
    ) {
      reported.current = true
      const id = eventId.current || newEventId()
      eventId.current = id
      const total = currentListenedMs()
      const delta = Math.max(0, total - reportedMs.current)
      reportedMs.current = total
      postScrobble(current.id, id, true, delta)
    }
  }
  useEffect(() => {
    const keyboard = (e: KeyboardEvent) => {
      if (
        !current ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        (e.target instanceof HTMLElement &&
          e.target.closest(
            'input,textarea,select,button,a,[role=slider],[contenteditable=true],.ant-select',
          ))
      )
        return
      if (e.code === 'Space') {
        e.preventDefault()
        if (!e.repeat) toggle()
      }
      if (e.code === 'ArrowRight' || e.code === 'ArrowLeft') {
        e.preventDefault()
        const dir = e.code === 'ArrowRight' ? 1 : -1
        if (e.shiftKey) step(dir)
        else seek((audioRef.current?.currentTime || 0) + dir * 5)
      }
    }
    window.addEventListener('keydown', keyboard)
    return () => window.removeEventListener('keydown', keyboard)
  }, [current, toggle, step, seek])
  useEffect(() => {
    if (!('mediaSession' in navigator) || typeof MediaMetadata === 'undefined') return
    const session = navigator.mediaSession
    session.metadata = current
      ? new MediaMetadata({
          title: current.title,
          artist: current.artist,
          album: current.album,
          artwork: current.cover ? [{ src: coverUrl(current.cover, undefined, 512, 512) }] : [],
        })
      : null
    const handlers: Partial<Record<MediaSessionAction, MediaSessionActionHandler>> = {
      play: resume,
      pause,
      previoustrack: () => step(-1),
      nexttrack: () => step(1),
      seekto: (d) => seek(d.seekTime ?? 0),
    }
    const actions = Object.keys(handlers) as MediaSessionAction[]
    for (const action of actions)
      try {
        session.setActionHandler(action, handlers[action]!)
      } catch {
        /* unsupported action */
      }
    return () => {
      for (const action of actions)
        try {
          session.setActionHandler(action, null)
        } catch {
          /* unsupported action */
        }
    }
  }, [current, resume, pause, step, seek])
  function remove(pos: number) {
    const q = removeSong(queue, pos)
    if (pos !== queue.index) {
      setQueue(q)
      return
    }
    if (playing || !q.order.length) {
      activate(q)
      return
    }
    flushListen()
    listenSong.current = ''
    listenedMs.current = 0
    reportedMs.current = 0
    loaded.current = ''
    audioRef.current?.removeAttribute('src')
    audioRef.current?.load()
    setTime(0)
    setDuration(0)
    setError('')
    save(key + '.position', '0')
    setQueue(q)
  }
  function repeat() {
    const modes: Repeat[] = ['off', 'all', 'one']
    setQueue({ ...queue, repeat: modes[(modes.indexOf(queue.repeat) + 1) % 3] })
  }
  useEffect(() => {
    if (!playing || !current) return
    const audio = audioRef.current
    if (!audio) return
    const report = (active: boolean) => {
      void api('/api/v1/playback/now-playing', {
        method: 'POST',
        keepalive: !active,
        body: JSON.stringify({
          songId: current.id,
          positionSec: audio.currentTime || 0,
          isPlaying: active,
          sessionId,
          client: 'web',
        }),
      }).catch(() => {})
    }
    const beat = () => report(!audio.paused && !audio.ended && audio.readyState >= 2)
    const stop = () => report(false)
    beat()
    const timer = window.setInterval(beat, 15000)
    audio.addEventListener('seeked', beat)
    window.addEventListener('pagehide', stop)
    return () => {
      clearInterval(timer)
      audio.removeEventListener('seeked', beat)
      window.removeEventListener('pagehide', stop)
      stop()
    }
  }, [current?.id, playing, sessionId])
  useEffect(() => {
    const flush = () => flushListen()
    window.addEventListener('pagehide', flush)
    return () => {
      window.removeEventListener('pagehide', flush)
      flushListen()
    }
  }, [flushListen])

  // Follow temporary-song ingestion and local metadata cleanup through the
  // unified /songs/{id}/processing contract. The stable so-p-... id becomes a
  // local song in place, so refreshing the queue item is enough to switch the
  // lyrics panel and player controls over without changing playback.
  useEffect(() => {
    if (!current) return
    const id = current.id
    const forced = followRequest.current?.id === id
    const auto = current.downloadState === 'downloading' || current.metadataPending === true
    if (!forced && !auto) return
    let cancelled = false
    let timer = 0
    let attempts = 0
    let replaced = false
    const clearFollow = () => {
      if (followRequest.current?.id === id) followRequest.current = null
    }
    const stop = () => {
      clearFollow()
      cancelled = true
      if (timer) window.clearTimeout(timer)
    }
    const schedule = (delay: number) => {
      if (!cancelled) timer = window.setTimeout(() => void tick(), delay)
    }
    const fetchDetail = async (): Promise<PlayerSong | null> => {
      try {
        const detail = await api<V1Song>(`/api/v1/songs/${encodeURIComponent(id)}`)
        if (cancelled) return null
        const fresh = toPlayerSong(detail)
        replaceSong(id, fresh)
        return fresh
      } catch {
        return null
      }
    }
    const tick = async () => {
      if (cancelled) return
      try {
        const status = await api<V1SongProcessing>(
          `/api/v1/songs/${encodeURIComponent(id)}/processing`,
        )
        if (cancelled) return
        const state = (status.state || '').toLowerCase()
        if (state === 'failed') {
          patchSong(id, { downloadState: 'failed' })
          stop()
          return
        }
        if (state === 'preview') {
          attempts += 1
          if (attempts >= 3) {
            stop()
            return
          }
          schedule(500)
          return
        }
        if (state === 'downloading') {
          patchSong(id, { downloadState: 'downloading' })
          schedule(Math.min(Math.max(status.retryAfterMs ?? 1500, 500), 5000))
          return
        }
        patchSong(id, { downloadState: undefined })
        if (!replaced) {
          const fresh = await fetchDetail()
          if (!fresh) {
            attempts += 1
            if (attempts >= 8) stop()
            else schedule(1000)
            return
          }
          replaced = true
        }
        if (state === 'indexing') {
          attempts += 1
          if (attempts >= 30) {
            stop()
            return
          }
          schedule(Math.min(Math.max(status.retryAfterMs ?? 1500, 500), 3000))
          return
        }
        if (status.metadataPending || state === 'metadata_pending') {
          attempts += 1
          if (attempts >= 30) {
            stop()
            return
          }
          const delay = status.shouldWait
            ? Math.min(Math.max(status.retryAfterMs ?? 1000, 300), 3000)
            : 2000
          schedule(delay)
          return
        }
        clearFollow()
        await fetchDetail()
      } catch (err) {
        if (cancelled) return
        if (err instanceof ApiError && [401, 403, 404].includes(err.status)) {
          stop()
          return
        }
        attempts += 1
        if (attempts >= 8) {
          stop()
          return
        }
        schedule(Math.min(1000 * attempts, 4000))
      }
    }
    schedule(forced ? 150 : 600)
    return () => {
      cancelled = true
      if (timer) window.clearTimeout(timer)
    }
  }, [current?.id, current?.local, current?.downloadState, current?.metadataPending, followSeq, patchSong, replaceSong])

  const audioProps = {
    ref: audioRef,
    muted,
    onTimeUpdate,
    onError,
    onEnded: () => {
      flushListen()
      step(1, true)
    },
    onPlaying: () => {
      if (!listenStarted.current) listenStarted.current = nowMs()
      failures.current = 0
      setPlaying(true)
      setError('')
    },
    onWaiting: () => stopListenClock(),
    onPause: () => {
      stopListenClock()
      setPlaying(false)
    },
    onDurationChange: () => {
      const v = audioRef.current?.duration
      setDuration(v && Number.isFinite(v) ? v : 0)
    },
  }
  return {
    audioProps,
    queue,
    current,
    play,
    playList,
    enqueue,
    seek,
    pause,
    time,
    duration,
    playing,
    error,
    volume,
    setVolume,
    muted,
    setMuted,
    toggle,
    step,
    repeat,
    remove,
    shuffle: () => setQueue(toggleShuffle(queue)),
    clear: () => activate(makeQueue([])),
    clearUpcoming: () => {
      const keep = new Set(queue.order.slice(0, queue.index + 1))
      const positions = new Map<number, number>()
      const songs = queue.songs.filter((_, id) => {
        if (!keep.has(id)) return false
        positions.set(id, positions.size)
        return true
      })
      setQueue({ ...queue, songs, order: [...keep].map(id => positions.get(id)!) })
    },
    jump: (index: number) => (index === queue.index ? toggle() : activate({ ...queue, index })),
  }
}
