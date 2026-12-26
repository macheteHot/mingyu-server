import { useEffect, useMemo, useRef, useState } from 'react'
import { Button, InputNumber, Space, Typography, App, Popover } from 'antd'
import {
  ArrowDownOutlined,
  CheckOutlined,
  CloseOutlined,
  InfoCircleFilled,
  AudioOutlined,
  ReloadOutlined,
  SoundOutlined,
  ThunderboltOutlined,
  TranslationOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { t, useT } from './i18n'
import type { PlayerSong } from './queue'
import type {
  LyricRequestInfo,
  LyricRequestProgress,
  V1LyricRequestProgressResponse,
  V1LyricRequestResponse,
  V1LyricsResponse,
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
        nodes[i].style.setProperty('--fill', `${p * 100}%`)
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

type LyricOptions = { font: number; bilingual: boolean; karaoke: boolean }

const pollingStates = new Set(['waiting_approval', 'queued', 'waiting_model', 'processing'])

function needsTranslationRefresh(data: V1LyricsResponse): boolean {
  if (data.origin !== 'generated' || data.translationOrigin) return false
  if (data.translationState !== 'pending') return false
  return !(data.layers ?? []).some((layer) => layer.kind === 'translation')
}

function requestProgressLabel(state: string, progress?: LyricRequestProgress): string {
  const requestStageLabel: Record<string, string> = {
    starting: t('启动中'),
    probing: t('读取音频'),
    preparing_audio: t('准备音频'),
    separating: t('人声分离'),
    encoding: t('音频转码'),
    model: t('模型识别'),
  }
  switch (state) {
    case 'waiting_approval':
      return t('等待管理员审批')
    case 'waiting_model':
      return t('等待模型启用')
    case 'queued':
      return t('排队中')
    case 'processing':
      return progress?.stage ? (requestStageLabel[progress.stage] ?? progress.stage) : t('处理中')
    default:
      return ''
  }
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
  onInstrumentalChange,
}: {
  current: PlayerSong
  audio?: HTMLAudioElement | null
  time: number
  seek: (v: number) => void
  onClose: () => void
  options?: LyricOptions
  onOptions?: (value: LyricOptions) => void
  onInstrumentalChange?: (value: boolean) => void
}) {
  const t = useT()
  const { message } = App.useApp()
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
  const [instrumental, setInstrumental] = useState(false)
  const [savingInstrumental, setSavingInstrumental] = useState(false)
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
  const [requesting, setRequesting] = useState(false)
  const [translationWatch, setTranslationWatch] = useState<{ songId: string; key: number } | null>(
    null,
  )
  const currentIdRef = useRef(current?.id)
  useEffect(() => {
    currentIdRef.current = current?.id
  }, [current?.id])

  const applyLyrics = (data: V1LyricsResponse) => {
    const converted = convertLyrics(data)
    setLyrics(converted)
    setSavedOffsetMs(converted.offsetMs)
    const isInstrumental = Boolean(data.instrumental)
    setInstrumental(isInstrumental)
    onInstrumentalChange?.(isInstrumental)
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

  // Load lyrics when the panel is open or the track changes.
  useEffect(() => {
    if (!current) return
    let cancelled = false
    setLyrics(null)
    setMeta(null)
    setLyricsError('')
    setLyricsLoading(true)
    setRequesting(false)
    setOffsetMs(0)
    setSavedOffsetMs(0)
    setInstrumental(false)
    onInstrumentalChange?.(false)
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
  }, [current?.id, reload])

  const requestState = meta?.request?.state ?? 'none'
  const progressLabel = requestProgressLabel(requestState, meta?.progress)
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

  const requestHighPrecision = async () => {
    if (!current || requesting) return
    const songId = current.id
    setRequesting(true)
    try {
      const res = await api<V1LyricRequestResponse>(
        `/api/v1/songs/${encodeURIComponent(songId)}/lyrics/request`,
        {
          method: 'POST',
          body: JSON.stringify({ observedVersion: meta?.version ?? '' }),
        },
      )
      if (currentIdRef.current === songId) {
        setMeta((prev) => ({
          origin: prev?.origin,
          instrumental: prev?.instrumental ?? false,
          authoritative: prev?.authoritative ?? false,
          version: res.version ?? prev?.version ?? '',
          translationOrigin: prev?.translationOrigin,
          request: {
            state: res.state,
            canRequest: res.canRequest,
            requestedByMe: true,
            message: res.message,
            taskId: res.taskId,
            issueId: res.issueId,
          },
        }))
      }
      message.success(t('已请求'))
      try {
        const data = await api<V1LyricsResponse>(
          `/api/v1/songs/${encodeURIComponent(songId)}/lyrics`,
        )
        if (currentIdRef.current === songId) applyLyrics(data)
      } catch {
        // The request result is already shown; a later refresh can recover.
      }
    } catch {
      message.error(t('请求失败'))
    } finally {
      if (currentIdRef.current === songId) setRequesting(false)
    }
  }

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
  const countdown =
    nextStart !== undefined &&
    gapStart !== undefined &&
    nextStart - gapStart >= 5 &&
    clock >= gapStart &&
    clock < nextStart
      ? Math.ceil(nextStart - clock)
      : 0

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
  }, [active])

  const voteInstrumental = async (next: boolean) => {
    if (!current || !current.local) return
    setSavingInstrumental(true)
    try {
      const id = encodeURIComponent(current.id)
      await api(`/api/v1/songs/${id}/lyrics/instrumental`, {
        method: 'PUT',
        body: JSON.stringify({ instrumental: next }),
      })
      message.success(next ? t('已标记为纯音乐') : t('已取消纯音乐'))
      const data = await api<V1LyricsResponse>(`/api/v1/songs/${id}/lyrics`)
      applyLyrics(data)
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('纯音乐投票失败'))
    } finally {
      setSavingInstrumental(false)
    }
  }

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
  const toggle = (key: 'bilingual' | 'karaoke', label: string, icon: React.ReactNode) => {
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
                <small>{t('来源：{0}', lyrics?.source || t('未知'))}</small>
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
            {current.artist}
            {lyrics?.source ? ` · ${lyrics.source}` : ''}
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
      {current.local ? (
        <div className="lyrics-request">
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {instrumental ? t('当前标记为纯音乐') : t('这首歌是纯音乐吗？')}
          </Typography.Text>
          <Button
            size="small"
            icon={<SoundOutlined />}
            loading={savingInstrumental}
            onClick={() => void voteInstrumental(!instrumental)}
          >
            {instrumental ? t('取消纯音乐') : t('标记为纯音乐')}
          </Button>
        </div>
      ) : null}
      {meta?.translationRequest &&
      translationRequestState !== 'none' &&
      translationRequestState !== 'completed' ? (
        <div className="lyrics-request">
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {translationRequestLabel(translationRequestState)}
          </Typography.Text>
        </div>
      ) : null}
      {meta?.request &&
      !(meta.authoritative || meta.origin === 'manual') &&
      (meta.request.canRequest || requestState !== 'none') ? (
        <div className="lyrics-request">
          <Typography.Text
            type="secondary"
            style={{ fontSize: 12 }}
            title={meta.progress?.stageDetail || meta.request.message || undefined}
          >
            {requestState !== 'none'
              ? progressLabel
                ? t('已请求 · {0}', progressLabel)
                : t('已请求')
              : ''}
          </Typography.Text>
          {meta.request.canRequest ? (
            <Button
              size="small"
              type="primary"
              ghost
              icon={<ThunderboltOutlined />}
              loading={requesting}
              onClick={() => void requestHighPrecision()}
            >
              {t('请求高精度歌词')}
            </Button>
          ) : null}
        </div>
      ) : null}
      {lyrics?.synced ? (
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
        {lyricsLoading ? (
          <Typography.Text type="secondary">{t('加载歌词…')}</Typography.Text>
        ) : null}
        {!lyricsLoading && lyricsError ? (
          <Typography.Text type="danger">{lyricsError}</Typography.Text>
        ) : null}
        {!lyricsLoading && !lyricsError && (!lyrics || lyrics.lines.length === 0) ? (
          <Typography.Text type="secondary">{t('暂无歌词')}</Typography.Text>
        ) : null}
        {countdown > 0 && active < 0 && (
          <span className="lyric-gap">{t('前奏 · {0}s', countdown)}</span>
        )}
        {!lyricsLoading && !lyricsError && lyrics
          ? lyrics.lines.map((line, index) => (
              <div
                key={`${line.time}-${index}`}
                ref={index === active ? activeRef : undefined}
                className={[
                  'lyric-line',
                  line.time >= 0 ? 'seekable' : '',
                  index === active ? 'active' : '',
                ].join(' ')}
                style={line.align ? { textAlign: line.align } : undefined}
                onClick={() => line.time >= 0 && seek(Math.max(0, line.time + offsetMs / 1000))}
              >
                {line.texts.map((text, part) => (
                  <div key={part} className={part === 0 ? 'lyric-main' : 'lyric-translation'}>
                    {options?.karaoke !== false &&
                    part === 0 &&
                    activeWords &&
                    index === active &&
                    audio ? (
                      <SungLine words={activeWords} audio={audio} offset={offsetMs} />
                    ) : (
                      text
                    )}
                  </div>
                ))}
                {line.singerName ? <div className="lyric-singer-name">{line.singerName}</div> : null}
                {countdown > 0 && index === active && (
                  <span className="lyric-gap">{t('间奏 · {0}s', countdown)}</span>
                )}
              </div>
            ))
          : null}
      </div>
    </section>
  )
}
