import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import { Button, InputNumber, Space, Typography, App, Popover } from 'antd'
import {
  ArrowDownOutlined,
  CheckOutlined,
  CloseOutlined,
  CommentOutlined,
  InfoCircleFilled,
  AudioOutlined,
  ReloadOutlined,
  TranslationOutlined,
  TeamOutlined,
  EyeOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { artistText } from './ArtistLinks'
import { t, useT } from './i18n'
import type { PlayerSong } from './queue'
import type {
  LyricRequestInfo,
  LyricRequestProgress,
  V1LyricCandidate,
  V1LyricCandidatesResponse,
  V1LyricRequestProgressResponse,
  V1LyricsResponse,
  V1SongProcessing,
} from './v1'
type Cue = { start: number; end: number; text: string }
export type WordLine = { start: number; words: Cue[] }
type LyricLine = {
  words?: Cue[]
  time: number
  texts: string[]
  align?: 'left' | 'right'
  singerName?: string
}

// convertLyrics maps the /api/v1 lyric layers onto the panel's line model:
// the main layer supplies timestamps, its stored offset and word cues, and the
// translation layer is matched by index (or by line start when both layers are
// timed). The stored offset is added to every effective cue timestamp.
function convertLyrics(data: V1LyricsResponse): {
  lines: LyricLine[]
  synced: boolean
  source: string
  offsetMs: number
} {
  const layers = data.layers ?? []
  if (!layers.length) return { lines: [], synced: false, source: '', offsetMs: 0 }
  const main = layers.find((layer) => layer.kind === 'main') ?? layers[0]
  const translation = layers.find((layer) => layer.kind === 'translation')
  const source = main.lang || ''
  const mainLines = main.lines ?? []
  if (!mainLines.length) return { lines: [], synced: false, source, offsetMs: 0 }
  const synced = Boolean(main.synced)
  const offsetMs = synced ? (main.offsetMs ?? 0) : 0
  const translated = new Map<number, string>()
  for (const line of translation?.lines ?? []) {
    if (!translated.has(line.startMs)) translated.set(line.startMs, line.text)
  }
  const cuesByIndex = new Map<number, Cue[]>()
  const cuesByStart = new Map<number, Cue[]>()
  for (const cueLine of main.cueLines ?? []) {
    const words = (cueLine.cues ?? []).map((cue) => ({
      start: cue.startMs + offsetMs,
      end: cue.endMs + offsetMs,
      text: cue.text,
    }))
    if (!words.length) continue
    cuesByIndex.set(cueLine.index, words)
    if (!cuesByStart.has(cueLine.startMs)) cuesByStart.set(cueLine.startMs, words)
  }
  const singerList = data.singers ?? []
  const singerById = new Map(singerList.map((singer) => [singer.id, singer]))
  const leadId = singerList.find((singer) => singer.role === 'lead')?.id ?? ''
  const multiSinger = singerList.length > 1
  const lines: LyricLine[] = mainLines.map((line, index) => {
    const tr = synced
      ? (translated.get(line.startMs) ?? translation?.lines[index]?.text)
      : translation?.lines[index]?.text
    const texts = [line.text]
    if (tr) texts.push(tr)
    const words = cuesByIndex.get(index) ?? (synced ? cuesByStart.get(line.startMs) : undefined)
    const singer = line.singerId ? singerById.get(line.singerId) : undefined
    let align: LyricLine['align']
    let singerName: string | undefined
    if (multiSinger && line.singerId) {
      const isLead = Boolean(leadId) && line.singerId === leadId
      align = isLead ? 'left' : 'right'
      if (!isLead && singerList.length >= 3 && singer?.name?.trim()) {
        singerName = singer.name.trim()
      }
    }
    return {
      time: synced ? (line.startMs + offsetMs) / 1000 : -1,
      texts,
      ...(words ? { words } : {}),
      ...(align ? { align } : {}),
      ...(singerName ? { singerName } : {}),
    }
  })
  if (synced) lines.sort((a, b) => a.time - b.time)
  return { lines, synced: synced && lines.length > 0, source, offsetMs }
}

// Keep real TTML/YRC timing when available. A line without one still gets a
// karaoke fill spread evenly over its own span, without persisting changes.
export function uniformTiming(
  text: string,
  startMs: number,
  nextStartMs?: number,
  totalDurationMs = 0,
): Cue[] {
  // Keep Latin words together when wrapping. Spaces and punctuation share
  // their neighbour's time rather than consuming a separate beat.
  const tokens = text.match(/[\p{Script=Latin}\d]+(?:['’\-][\p{Script=Latin}\d]+)*|.\p{M}*/gu) ?? []
  const parts: { text: string; weight: number }[] = []
  let prefix = ''
  let total = 0
  for (const token of tokens) {
    const weight = token.match(/[\p{L}\p{N}]/gu)?.length ?? 0
    if (weight) {
      parts.push({ text: prefix + token, weight })
      prefix = ''
      total += weight
    } else if (parts.length) parts[parts.length - 1].text += token
    else prefix += token
  }
  const end = nextStartMs ?? totalDurationMs
  const span = end > startMs ? end - startMs : Math.max(1400, total * 340)
  if (!total) return [{ text, start: startMs, end: startMs + span }]
  let elapsed = 0
  return parts.map(({ text, weight }) => {
    const start = startMs + (span * elapsed) / total
    elapsed += weight
    return { text, start, end: startMs + (span * elapsed) / total }
  })
}

const TEMP_LYRIC_STORAGE = 'mingyu:temp-lyric:'

function tempCandidateKey(candidate: V1LyricCandidate): string {
  return `${candidate.source}:${candidate.remoteId ?? ''}:${candidate.duration}`
}

function loadStoredTempLyric(songId: string): V1LyricCandidate | null {
  try {
    const raw = window.localStorage.getItem(TEMP_LYRIC_STORAGE + songId)
    if (!raw) return null
    const value = JSON.parse(raw) as Partial<V1LyricCandidate>
    if (typeof value?.source !== 'string' || typeof value?.content !== 'string' || !value.content.trim()) {
      return null
    }
    return {
      source: value.source,
      remoteId: typeof value.remoteId === 'string' ? value.remoteId : undefined,
      title: typeof value.title === 'string' ? value.title : undefined,
      artist: typeof value.artist === 'string' ? value.artist : undefined,
      album: typeof value.album === 'string' ? value.album : undefined,
      duration: typeof value.duration === 'number' ? value.duration : 0,
      synced: Boolean(value.synced),
      exact: Boolean(value.exact),
      content: value.content,
    }
  } catch {
    return null
  }
}

function saveStoredTempLyric(songId: string, candidate: V1LyricCandidate) {
  try {
    window.localStorage.setItem(TEMP_LYRIC_STORAGE + songId, JSON.stringify(candidate))
  } catch {
    /* storage may be unavailable or full */
  }
}

function clearStoredTempLyric(songId: string) {
  try {
    window.localStorage.removeItem(TEMP_LYRIC_STORAGE + songId)
  } catch {
    /* ignore storage failures */
  }
}

function formatCandidateDuration(seconds: number): string {
  const total = Math.max(0, Math.round(seconds || 0))
  const minutes = Math.floor(total / 60)
  return `${minutes}:${String(total % 60).padStart(2, '0')}`
}

// parseCandidateLyrics converts the full LRC or plain text returned by the
// candidate search into the panel's line model. The server has already
// normalized the text to LRC or plain lines.
function parseCandidateLyrics(candidate: V1LyricCandidate): {
  lines: LyricLine[]
  synced: boolean
  source: string
} {
  const content = candidate.content || ''
  const timed: LyricLine[] = []
  for (const raw of content.split(/\r?\n/)) {
    const stamp = /\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]/g
    const matches: RegExpExecArray[] = []
    let match: RegExpExecArray | null
    while ((match = stamp.exec(raw)) !== null) matches.push(match)
    if (!matches.length) continue
    const last = matches[matches.length - 1]
    const text = raw.slice(last.index + last[0].length).trim()
    if (!text) continue
    for (const item of matches) {
      const minutes = Number(item[1])
      const seconds = Number(item[2])
      const frac = item[3] ? Number(item[3].padEnd(3, '0').slice(0, 3)) : 0
      timed.push({ time: minutes * 60 + seconds + frac / 1000, texts: [text] })
    }
  }
  if (timed.length > 0) {
    timed.sort((a, b) => a.time - b.time)
    return { lines: timed, synced: true, source: candidate.source }
  }
  const lines = content
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
    .map((text) => ({ time: -1, texts: [text] }))
  return { lines, synced: false, source: candidate.source }
}

// Only the active line needs frame updates. Read the audio clock directly so
// stalls, pause, seeks and a changed playback rate cannot drift from the fill.
export function SungLine({
  words,
  audio,
  offset,
}: {
  words: Cue[]
  audio?: HTMLAudioElement | null
  offset: number
}) {
  const ref = useRef<HTMLSpanElement>(null)
  useEffect(() => {
    if (!audio || !ref.current) return
    const nodes = Array.from(ref.current.children) as HTMLElement[]
    const last = words.map(() => -1)
    let frame = 0
    const tick = () => {
      const ms = audio.currentTime * 1000 - offset
      words.forEach((w, i) => {
        const p = Math.min(1, Math.max(0, (ms - w.start) / (w.end - w.start)))
        if (p === last[i]) return
        last[i] = p
        const pct = p * 100
        nodes[i].style.setProperty('--fill', `${pct}%`)
        nodes[i].style.setProperty('--fill-end', `${p > 0 ? Math.min(100, pct + 18) : 0}%`)
        nodes[i].classList.toggle('singing', p > 0 && p < 1)
      })
      if (!audio.paused && !audio.ended) frame = requestAnimationFrame(tick)
    }
    const sync = () => {
      cancelAnimationFrame(frame)
      tick()
    }
    const events = ['playing', 'seeked', 'pause', 'timeupdate']
    events.forEach((event) => audio.addEventListener(event, sync))
    tick()
    return () => {
      cancelAnimationFrame(frame)
      events.forEach((event) => audio.removeEventListener(event, sync))
    }
  }, [words, audio, offset])
  return (
    <span className="sung" ref={ref}>
      {words.map((word, i) => (
        <span key={i}>{word.text}</span>
      ))}
    </span>
  )
}

type LyricOptions = { font: number; bilingual: boolean; karaoke: boolean; duet: boolean; noBlur: boolean }

const pollingStates = new Set(['waiting_approval', 'queued', 'waiting_model', 'processing'])

function needsTranslationRefresh(data: V1LyricsResponse): boolean {
  if (data.origin !== 'generated' || data.translationOrigin) return false
  if (data.translationState !== 'pending') return false
  return !(data.layers ?? []).some((layer) => layer.kind === 'translation')
}



function translationRequestLabel(state: string): string {
  switch (state) {
    case 'waiting_approval':
      return t('翻译等待管理员审批')
    case 'waiting_model':
      return t('翻译等待模型启用')
    case 'queued':
      return t('翻译排队中')
    case 'processing':
      return t('正在翻译')
    case 'failed':
      return t('翻译失败')
    case 'rejected':
      return t('翻译请求已驳回')
    default:
      return ''
  }
}

export default function PlayerLyricsPanel({
  audio,
  current,
  time,
  seek,
  onClose,
  options,
  onOptions,
  instrumental: instrumentalProp,
  onInstrumentalChange,
  externalReload,
}: {
  current: PlayerSong
  audio?: HTMLAudioElement | null
  time: number
  seek: (v: number) => void
  onClose: () => void
  options?: LyricOptions
  onOptions?: (value: LyricOptions) => void
  instrumental?: boolean
  onInstrumentalChange?: (value: boolean) => void
  externalReload?: number
}) {
  const t = useT()
  const { message } = App.useApp()
  const formatSource = (source: string) =>
    source === 'lrclib-local' ? t('本地数据库') : source
  const [lyrics, setLyrics] = useState<{
    lines: LyricLine[]
    synced: boolean
    source: string
  } | null>(null)
  const [lyricsLoading, setLyricsLoading] = useState(false)
  const [lyricsError, setLyricsError] = useState('')
  // offsetMs previews a timestamp shift before it is written back; savedOffsetMs
  // is the effective offset the server returned with the loaded layers.
  const [offsetMs, setOffsetMs] = useState(0)
  const [savedOffsetMs, setSavedOffsetMs] = useState(0)
  const [savingOffset, setSavingOffset] = useState(false)
  const activeRef = useRef<HTMLDivElement>(null)
  const panelRef = useRef<HTMLElement>(null)
  const [reload, setReload] = useState(0)
  const [menu, setMenu] = useState(false)
  const [meta, setMeta] = useState<{
    origin?: string
    instrumental: boolean
    authoritative: boolean
    version: string
    translationOrigin?: string
    translationRequest?: LyricRequestInfo
    request?: LyricRequestInfo
    progress?: LyricRequestProgress
  } | null>(null)
  const [translationWatch, setTranslationWatch] = useState<{ songId: string; key: number } | null>(
    null,
  )
  const [tempCandidates, setTempCandidates] = useState<V1LyricCandidate[]>([])
  const [tempLoading, setTempLoading] = useState(false)
  const [tempError, setTempError] = useState('')
  const [showTempPicker, setShowTempPicker] = useState(false)
  const [selectedTempKey, setSelectedTempKey] = useState('')
  const [tempReload, setTempReload] = useState(0)
  const currentIdRef = useRef(current?.id)
  useEffect(() => {
    currentIdRef.current = current?.id
  }, [current?.id])

  const applyLyrics = (data: V1LyricsResponse) => {
    const converted = convertLyrics(data)
    setLyrics(converted)
    setSavedOffsetMs(converted.offsetMs)
    onInstrumentalChange?.(Boolean(data.instrumental))
    setMeta({
      origin: data.origin,
      instrumental: Boolean(data.instrumental),
      authoritative: Boolean(data.authoritative),
      version: data.version ?? '',
      translationOrigin: data.translationOrigin,
      translationRequest: data.translationRequest,
      request: data.request,
      progress: undefined,
    })
  }

  // Load lyrics when the panel is open or the track changes. Temporary songs
  // search candidates on demand and keep the chosen candidate locally; pure
  // music tracks show the fixed state instead.
  useEffect(() => {
    if (!current) return
    let cancelled = false
    setLyrics(null)
    setMeta(null)
    setLyricsError('')
    setOffsetMs(0)
    setSavedOffsetMs(0)
    setTempCandidates([])
    setTempError('')
    setTempLoading(false)
    setShowTempPicker(false)
    setSelectedTempKey('')
    if (!current.local) {
      onInstrumentalChange?.(false)
      setLyricsLoading(false)
      const saved = loadStoredTempLyric(current.id)
      if (saved) {
        setLyrics(parseCandidateLyrics(saved))
        setSelectedTempKey(tempCandidateKey(saved))
        setShowTempPicker(false)
      } else {
        setShowTempPicker(true)
      }
      return
    }
    clearStoredTempLyric(current.id)
    if (instrumentalProp) {
      onInstrumentalChange?.(true)
      setLyricsLoading(false)
      return
    }
    setLyricsLoading(true)
    api<V1LyricsResponse>(`/api/v1/songs/${encodeURIComponent(current.id)}/lyrics`)
      .then((data) => {
        if (cancelled) return
        applyLyrics(data)
      })
      .catch((err) => {
        if (cancelled) return
        setLyricsError(err instanceof ApiError ? err.message : t('歌词读取失败'))
      })
      .finally(() => {
        if (!cancelled) setLyricsLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [current?.id, current?.local, current?.metadataPending, instrumentalProp, reload, externalReload])

  // Fetch the read-only candidate list for a temporary song. The server does
  // not cache or store candidates; the chosen candidate is kept locally below.
  useEffect(() => {
    if (!current || current.local || !showTempPicker) return
    let cancelled = false
    setTempLoading(true)
    setTempError('')
    api<V1LyricCandidatesResponse>(
      `/api/v1/songs/${encodeURIComponent(current.id)}/lyrics/candidates`,
    )
      .then((data) => {
        if (cancelled) return
        setTempCandidates(data.items ?? [])
      })
      .catch((err) => {
        if (cancelled) return
        setTempCandidates([])
        setTempError(err instanceof ApiError ? err.message : t('歌词读取失败'))
      })
      .finally(() => {
        if (!cancelled) setTempLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [current?.id, current?.local, showTempPicker, tempReload])

  // After a temporary song becomes local (or metadata cleanup finishes), the
  // backend may still be matching lyrics in the priority queue. Follow the
  // processing contract instead of assuming an immediate empty result means
  // the track has no lyrics.
  useEffect(() => {
    if (!current || !current.local || instrumentalProp) return
    if (lyricsLoading || lyricsError) return
    if (lyrics && lyrics.lines.length > 0) return
    const songId = current.id
    let cancelled = false
    let timer = 0
    let attempts = 0
    const check = async () => {
      if (cancelled) return
      try {
        const status = await api<V1SongProcessing>(
          `/api/v1/songs/${encodeURIComponent(songId)}/processing`,
        )
        if (cancelled) return
        const state = (status.lyrics?.state ?? '').toLowerCase()
        if (!['waiting_cleanup', 'queued', 'pending'].includes(state)) return
        attempts += 1
        if (attempts > 20) return
        timer = window.setTimeout(async () => {
          if (cancelled) return
          try {
            const full = await api<V1LyricsResponse>(
              `/api/v1/songs/${encodeURIComponent(songId)}/lyrics`,
            )
            if (cancelled) return
            if (convertLyrics(full).lines.length > 0) {
              applyLyrics(full)
              return
            }
          } catch {
            /* keep polling */
          }
          if (!cancelled) void check()
        }, 1500)
      } catch {
        /* ignore processing errors; another load will retry */
      }
    }
    void check()
    return () => {
      cancelled = true
      if (timer) window.clearTimeout(timer)
    }
  }, [
    current?.id,
    current?.local,
    current?.metadataPending,
    instrumentalProp,
    lyricsLoading,
    lyricsError,
    lyrics?.lines.length,
  ])

  const isTemporarySong = !current.local
  const isInstrumental = Boolean(meta?.instrumental) || Boolean(instrumentalProp)
  const hidesLyricModes = isTemporarySong || isInstrumental
  const requestState = meta?.request?.state ?? 'none'
  const pollActive = pollingStates.has(requestState)

  // Poll the lightweight request-progress endpoint while a high-precision
  // request is waiting or running; reload full lyrics only once it settles.
  useEffect(() => {
    if (!current?.id || !pollActive) return
    const songId = current.id
    let cancelled = false
    let inFlight = false
    let timer = 0
    const schedule = (delay: number) => {
      if (!cancelled) timer = window.setTimeout(() => void tick(), delay)
    }
    const tick = async () => {
      if (cancelled || inFlight) return
      inFlight = true
      try {
        const data = await api<V1LyricRequestProgressResponse>(
          `/api/v1/songs/${encodeURIComponent(songId)}/lyrics/request`,
        )
        if (cancelled) return
        const nextState = data.state || 'none'
        setMeta((prev) =>
          prev
            ? {
                ...prev,
                request: {
                  state: nextState,
                  canRequest: data.canRequest,
                  requestedByMe: data.requestedByMe,
                  message: data.message,
                  taskId: data.taskId,
                  issueId: data.issueId,
                } satisfies LyricRequestInfo,
                progress: data.progress,
              }
            : prev,
        )
        if (!pollingStates.has(nextState)) {
          const full = await api<V1LyricsResponse>(
            `/api/v1/songs/${encodeURIComponent(songId)}/lyrics`,
          )
          if (!cancelled) {
            applyLyrics(full)
            if (nextState === 'completed' && needsTranslationRefresh(full)) {
              setTranslationWatch({ songId, key: Date.now() })
            }
          }
          return
        }
        schedule(data.pollAfterMs && data.pollAfterMs > 0 ? data.pollAfterMs : 3000)
      } catch {
        schedule(3000)
      } finally {
        inFlight = false
      }
    }
    schedule(3000)
    return () => {
      cancelled = true
      if (timer) window.clearTimeout(timer)
    }
  }, [current?.id, pollActive])

  // Poll full lyrics while a per-language translation request waits for
  // approval/queueing or is being generated, so the translation layer appears
  // automatically once the worker finishes.
  const translationRequestState = meta?.translationRequest?.state ?? 'none'
  const translationActive = pollingStates.has(translationRequestState)
  useEffect(() => {
    if (!current?.id || !translationActive) return
    const songId = current.id
    let cancelled = false
    const timer = window.setInterval(() => {
      api<V1LyricsResponse>(`/api/v1/songs/${encodeURIComponent(songId)}/lyrics`)
        .then((data) => {
          if (!cancelled) applyLyrics(data)
        })
        .catch(() => {})
    }, 3000)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [current?.id, translationActive])

  // Translation runs right after the generated lyric is stored, so the task can
  // already be completed while the translation layer is still pending. Keep
  // refreshing the lyric briefly until it lands (bounded for failed/disabled
  // translation).
  useEffect(() => {
    if (!translationWatch || !current?.id || translationWatch.songId !== current.id) return
    const songId = translationWatch.songId
    let cancelled = false
    let attempts = 0
    let timer = 0
    const tick = async () => {
      if (cancelled) return
      attempts += 1
      try {
        const full = await api<V1LyricsResponse>(
          `/api/v1/songs/${encodeURIComponent(songId)}/lyrics`,
        )
        if (cancelled) return
        applyLyrics(full)
        if (!needsTranslationRefresh(full) || attempts >= 20) return
      } catch {
        if (attempts >= 20) return
      }
      timer = window.setTimeout(() => void tick(), 2000)
    }
    timer = window.setTimeout(() => void tick(), 2000)
    return () => {
      cancelled = true
      if (timer) window.clearTimeout(timer)
    }
  }, [translationWatch, current?.id])

  const active = useMemo(() => {
    if (!lyrics?.synced) return -1
    const offset = offsetMs / 1000
    let index = -1
    for (let i = 0; i < lyrics.lines.length; i += 1) {
      if (lyrics.lines[i].time + offset <= time + 0.1) index = i
      else break
    }
    return index
  }, [lyrics, time, offsetMs])

  const currentLine = lyrics?.lines[active]
  const nextStart = lyrics?.synced ? lyrics.lines[active + 1]?.time : undefined
  const activeWords = useMemo(() => {
    if (!currentLine) return undefined
    if (currentLine.words?.length) return currentLine.words
    return uniformTiming(
      currentLine.texts[0],
      currentLine.time * 1000,
      nextStart === undefined ? undefined : nextStart * 1000,
      current.duration * 1000 - offsetMs,
    )
  }, [currentLine, nextStart, current.duration, offsetMs])
  const sungEnd = currentLine?.words?.at(-1)?.end
  const gapStart = active < 0 ? 0 : sungEnd !== undefined ? sungEnd / 1000 : undefined
  const clock = time - offsetMs / 1000
  const interlude =
    nextStart !== undefined &&
    gapStart !== undefined &&
    nextStart - gapStart >= 5 &&
    clock >= gapStart &&
    clock < nextStart
  const introSeconds =
    lyrics?.synced && lyrics.lines.length > 0 && lyrics.lines[0].time >= 5
      ? Math.ceil(lyrics.lines[0].time)
      : 0
  const gapSecondsAfter = (index: number): number => {
    if (!lyrics?.synced) return 0
    const line = lyrics.lines[index]
    const next = lyrics.lines[index + 1]
    const end = line?.words?.at(-1)?.end
    if (!line || !next || end === undefined) return 0
    const span = next.time - end / 1000
    return span >= 5 ? Math.ceil(span) : 0
  }
  const lastLine = lyrics?.lines[lyrics.lines.length - 1]
  const lastEnd = lastLine?.words?.at(-1)?.end
  const trackDuration = current.duration > 0 ? current.duration : (audio?.duration ?? 0)
  const outroEndClock = trackDuration - offsetMs / 1000
  const outroSpan =
    lyrics?.synced && lastEnd !== undefined && trackDuration > 0
      ? outroEndClock - lastEnd / 1000
      : 0
  const outroSeconds = outroSpan >= 5 ? Math.ceil(outroSpan) : 0
  const outroActive =
    outroSeconds > 0 &&
    active === (lyrics?.lines.length ?? 0) - 1 &&
    clock >= (lastEnd ?? 0) / 1000 &&
    clock < outroEndClock
  const introRemaining =
    active < 0 && introSeconds > 0
      ? Math.max(1, Math.ceil((lyrics?.lines[0]?.time ?? 0) - clock))
      : 0
  const interludeRemaining =
    interlude && nextStart !== undefined ? Math.max(1, Math.ceil(nextStart - clock)) : 0
  const outroRemaining = outroActive ? Math.max(1, Math.ceil(outroEndClock - clock)) : 0

  const center = () => {
    const el = activeRef.current
    const box = el?.parentElement
    if (!el || !box) return
    box.scrollTo({
      top:
        box.scrollTop +
        el.getBoundingClientRect().top -
        box.getBoundingClientRect().top -
        (box.clientHeight - el.clientHeight) / 2,
      behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',
    })
  }
  useEffect(() => {
    const el = activeRef.current
    const box = el?.parentElement
    if (!el || !box) return
    const observer = new ResizeObserver(center)
    observer.observe(el)
    observer.observe(box)
    return () => observer.disconnect()
  }, [active, interlude, outroActive])

  // saveOffset sends the user's absolute target offset as their vote. The
  // server returns the effective offset on the next lyrics load, so the local
  // preview delta is reset after a save.
  const saveOffset = async () => {
    if (!current || !lyrics || offsetMs === 0) return
    const target = savedOffsetMs + offsetMs
    if (target < -60000 || target > 60000) {
      message.error(t('偏移超出范围'))
      return
    }
    setSavingOffset(true)
    try {
      const id = encodeURIComponent(current.id)
      await api(`/api/v1/songs/${id}/lyrics/offset`, {
        method: 'PUT',
        body: JSON.stringify({ offsetMs: target }),
      })
      const data = await api<V1LyricsResponse>(`/api/v1/songs/${id}/lyrics`)
      applyLyrics(data)
      setOffsetMs(0)
      message.success(t('时间轴已保存（总偏移 {0}{1}ms）', target > 0 ? '+' : '', target))
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('时间轴保存失败'))
    } finally {
      setSavingOffset(false)
    }
  }

  const font =
    options?.font ||
    (menu && panelRef.current
      ? Math.round(parseFloat(getComputedStyle(panelRef.current).fontSize))
      : 26)
  const toggle = (key: 'bilingual' | 'karaoke' | 'duet' | 'noBlur', label: string, icon: React.ReactNode) => {
    if (!options || !onOptions) return null
    const checked = options[key]
    return (
      <button
        aria-pressed={checked}
        onClick={() => onOptions({ ...options, [key]: !options[key] })}
      >
        {icon}
        {label}
        {checked && <CheckOutlined />}
      </button>
    )
  }
  const selectTempCandidate = (candidate: V1LyricCandidate) => {
    setLyrics(parseCandidateLyrics(candidate))
    setMeta(null)
    setLyricsError('')
    setOffsetMs(0)
    setSavedOffsetMs(0)
    setSelectedTempKey(tempCandidateKey(candidate))
    setShowTempPicker(false)
    saveStoredTempLyric(current.id, candidate)
  }
  const lyricLines = (
    <>
      {lyricsLoading ? (
        <Typography.Text type="secondary">{t('加载歌词…')}</Typography.Text>
      ) : null}
      {!lyricsLoading && lyricsError ? (
        <Typography.Text type="danger">{lyricsError}</Typography.Text>
      ) : null}
      {!lyricsLoading && !lyricsError && (!lyrics || lyrics.lines.length === 0) ? (
        <Typography.Text type="secondary">{t('暂无歌词')}</Typography.Text>
      ) : null}
      {!lyricsLoading && !lyricsError && introSeconds > 0 ? (
        <div
          ref={active < 0 ? activeRef : undefined}
          className={['lyric-line', 'gap-line', 'seekable', active < 0 ? 'active' : ''].join(' ')}
          onClick={() => seek(0)}
        >
          <span className="lyric-gap">
            {t('前奏 · {0}s', active < 0 && introRemaining > 0 ? introRemaining : introSeconds)}
          </span>
        </div>
      ) : null}
      {!lyricsLoading && !lyricsError && lyrics
        ? lyrics.lines.map((line, index) => {
            const lineActive = index === active && !interlude && !outroActive
            const gapAfter = gapSecondsAfter(index)
            const gapActive = index === active && interlude
            const gapEnd = line.words?.at(-1)?.end
            return (
            <Fragment key={`${line.time}-${index}`}>
              <div
                ref={lineActive ? activeRef : undefined}
                className={[
                  'lyric-line',
                  line.time >= 0 ? 'seekable' : '',
                  lineActive ? 'active' : '',
                ].join(' ')}
                style={options?.duet !== false && line.align ? { textAlign: line.align } : undefined}
                onClick={() => line.time >= 0 && seek(Math.max(0, line.time + offsetMs / 1000))}
              >
                {line.texts.map((text, part) => (
                  <div key={part} className={part === 0 ? 'lyric-main' : 'lyric-translation'}>
                    {options?.karaoke !== false &&
                    part === 0 &&
                    activeWords &&
                    lineActive &&
                    audio ? (
                      <SungLine words={activeWords} audio={audio} offset={offsetMs} />
                    ) : (
                      text
                    )}
                  </div>
                ))}
                {options?.duet !== false && line.singerName ? <div className="lyric-singer-name">{line.singerName}</div> : null}
              </div>
              {gapAfter > 0 ? (
                <div
                  ref={gapActive ? activeRef : undefined}
                  className={['lyric-line', 'gap-line', 'seekable', gapActive ? 'active' : ''].join(' ')}
                  onClick={() =>
                    gapEnd !== undefined && seek(Math.max(0, gapEnd / 1000 + offsetMs / 1000))
                  }
                >
                  <span className="lyric-gap">
                    {t('间奏 · {0}s', gapActive && interludeRemaining > 0 ? interludeRemaining : gapAfter)}
                  </span>
                </div>
              ) : null}
            </Fragment>
            )
          })
        : null}
      {!lyricsLoading && !lyricsError && outroSeconds > 0 ? (
        <div
          ref={outroActive ? activeRef : undefined}
          className={['lyric-line', 'gap-line', 'seekable', outroActive ? 'active' : ''].join(' ')}
          onClick={() =>
            lastEnd !== undefined && seek(Math.max(0, lastEnd / 1000 + offsetMs / 1000))
          }
        >
          <span className="lyric-gap">
            {t('尾奏 · {0}s', outroActive && outroRemaining > 0 ? outroRemaining : outroSeconds)}
          </span>
        </div>
      ) : null}
    </>
  )
  return (
    <section ref={panelRef} className="lyrics-panel" aria-label={t('歌词')}>
      {options && onOptions && (
        <div className="lyric-tools">
          <Popover
            trigger="click"
            placement="topRight"
            open={menu}
            onOpenChange={setMenu}
            arrow={false}
            classNames={{ root: 'lyric-popover' }}
            content={
              <div className="lyric-settings">
                <div className="lyric-size">
                  <button
                    disabled={font <= 16}
                    onClick={() => onOptions({ ...options, font: Math.max(16, font - 2) })}
                  >
                    <b>A</b>
                    {t('缩小')}
                  </button>
                  <button
                    aria-label={t('恢复自动字号')}
                    onClick={() => onOptions({ ...options, font: 0 })}
                  >
                    <b>ᴀA</b>
                    {font} px
                  </button>
                  <button
                    disabled={font >= 44}
                    onClick={() => onOptions({ ...options, font: Math.min(44, font + 2) })}
                  >
                    <b>A</b>
                    {t('放大')}
                  </button>
                </div>
                {!hidesLyricModes ? (
                  <>
                    <button
                      disabled={lyricsLoading}
                      onClick={() => {
                        setReload((n) => n + 1)
                        setMenu(false)
                      }}
                    >
                      <ReloadOutlined />
                      {t('重新加载歌词')}
                    </button>
                    {toggle('bilingual', t('显示翻译'), <TranslationOutlined />)}
                    {toggle('karaoke', t('逐字高亮'), <AudioOutlined />)}
                    {toggle('duet', t('对唱视图'), <TeamOutlined />)}
                  </>
                ) : null}
                {toggle('noBlur', t('无模糊背景'), <EyeOutlined />)}
                <small>{t('来源：{0}', lyrics?.source ? formatSource(lyrics.source) : t('未知'))}</small>
              </div>
            }
          >
            <button aria-label={t('歌词设置')}>
              <InfoCircleFilled />
            </button>
          </Popover>
          {active >= 0 && (
            <button aria-label={t('回到当前歌词')} onClick={center}>
              <ArrowDownOutlined />
            </button>
          )}
        </div>
      )}
      <header className="lyrics-head">
        <div style={{ minWidth: 0 }}>
          <Typography.Text strong ellipsis style={{ display: 'block' }}>
            {current.title}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
            {artistText(current, '')}
            {lyrics?.source ? ` · ${formatSource(lyrics.source)}` : ''}
            {currentLine ? ` · ${currentLine.words?.length ? t('逐字') : t('匀速')}` : ''}
          </Typography.Text>
        </div>
        <Button
          type="text"
          size="small"
          icon={<CloseOutlined />}
          onClick={() => onClose()}
          aria-label={t('关闭歌词')}
        />
      </header>
      {!hidesLyricModes &&
      meta?.translationRequest &&
      translationRequestState !== 'none' &&
      translationRequestState !== 'completed' ? (
        <div className="lyrics-request">
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {translationRequestLabel(translationRequestState)}
          </Typography.Text>
        </div>
      ) : null}
      {!hidesLyricModes && lyrics?.synced ? (
        <div className="lyrics-offset">
          <Space size={8}>
            <Button
              size="small"
              aria-label={t('歌词延后')}
              onClick={() => setOffsetMs((value) => Math.min(60000, value + 100))}
            >
              +
            </Button>
            <InputNumber
              size="small"
              value={offsetMs}
              min={-60000}
              max={60000}
              step={100}
              style={{ width: 112 }}
              addonAfter="ms"
              onChange={(value) => setOffsetMs(Math.round(Number(value ?? 0)))}
            />
            <Button
              size="small"
              aria-label={t('歌词提前')}
              onClick={() => setOffsetMs((value) => Math.max(-60000, value - 100))}
            >
              -
            </Button>
          </Space>
          <Space size={8}>
            {offsetMs !== 0 ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {t('预览中')}
              </Typography.Text>
            ) : null}
            <Button
              size="small"
              type="primary"
              disabled={offsetMs === 0}
              loading={savingOffset}
              onClick={() => void saveOffset()}
            >
              {t('保存')}
            </Button>
          </Space>
        </div>
      ) : null}
      <div
        className={lyrics && !lyrics.synced ? 'lyrics-scroll plain' : 'lyrics-scroll'}
        style={{ overflowY: 'auto', flex: 1, minHeight: 0 }}
      >
        {isTemporarySong ? (
          showTempPicker ? (
            <div className="lyrics-candidates">
              <div className="lyrics-candidates-head">
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('选择歌词')}
                </Typography.Text>
                <Space size={4}>
                  {lyrics ? (
                    <Button size="small" type="text" onClick={() => setShowTempPicker(false)}>
                      {t('返回歌词')}
                    </Button>
                  ) : null}
                  <Button
                    size="small"
                    type="text"
                    icon={<ReloadOutlined />}
                    loading={tempLoading}
                    onClick={() => setTempReload((n) => n + 1)}
                  >
                    {t('重新搜索')}
                  </Button>
                </Space>
              </div>
              {tempLoading ? (
                <Typography.Text type="secondary">{t('搜索歌词…')}</Typography.Text>
              ) : null}
              {!tempLoading && tempError ? (
                <Typography.Text type="danger">{tempError}</Typography.Text>
              ) : null}
              {!tempLoading && !tempError && tempCandidates.length === 0 ? (
                <Typography.Text type="secondary">{t('没有找到匹配的歌词')}</Typography.Text>
              ) : null}
              {!tempLoading && !tempError
                ? tempCandidates.map((candidate, index) => {
                    const key = tempCandidateKey(candidate)
                    return (
                      <button
                        key={`${key}-${index}`}
                        type="button"
                        className={
                          key === selectedTempKey ? 'lyric-candidate selected' : 'lyric-candidate'
                        }
                        onClick={() => selectTempCandidate(candidate)}
                      >
                        <span className="lyric-candidate-title">
                          {candidate.title || current.title}
                          {candidate.artist || artistText(current, '') ? (
                            <span className="lyric-candidate-artist">
                              {candidate.artist || artistText(current, '')}
                            </span>
                          ) : null}
                        </span>
                        <span className="lyric-candidate-meta">
                          <span>{formatSource(candidate.source)}</span>
                          {candidate.duration > 0 ? (
                            <span>{formatCandidateDuration(candidate.duration)}</span>
                          ) : null}
                          {current.duration > 0 && candidate.duration > 0 ? (
                            <span>
                              Δ{Math.abs(Math.round(candidate.duration - current.duration))}s
                            </span>
                          ) : null}
                          <span className={candidate.synced ? 'ok' : ''}>
                            {candidate.synced ? t('有时间轴') : t('无时间轴')}
                          </span>
                        </span>
                      </button>
                    )
                  })
                : null}
            </div>
          ) : lyrics ? (
            <>
              <div className="lyrics-temp-actions">
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('临时歌词')}
                </Typography.Text>
                <Button size="small" type="text" onClick={() => setShowTempPicker(true)}>
                  {t('更换歌词')}
                </Button>
              </div>
              {lyricLines}
            </>
          ) : (
            <div className="lyrics-state">
              <CommentOutlined />
              <Typography.Text strong>{t('暂无歌词')}</Typography.Text>
            </div>
          )
        ) : isInstrumental ? (
          <div className="lyrics-state instrumental">
            <Typography.Text strong>{t('纯音乐，请欣赏')}</Typography.Text>
          </div>
        ) : (
          lyricLines
        )}
      </div>
    </section>
  )
}
