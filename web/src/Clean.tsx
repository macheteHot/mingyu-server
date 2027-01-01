import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd'
import {
  CheckCircleFilled,
  DeleteOutlined,
  EditOutlined,
  FilterOutlined,
  HolderOutlined,
  PauseCircleOutlined,
  PictureOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  RobotOutlined,
  SearchOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { AdminCover } from './AdminCover'
import { AlbumCoverLookup } from './AlbumCoverLookup'
import { ArtistAvatarLookup } from './ArtistAvatarLookup'
import { ArtistLinks } from './ArtistLinks'
import { ResponsiveImg } from './ResponsiveImg'
import { BatchPlay, localSong, usePlayer } from './player'
import { setQueryParams, useQueryNumber, useQueryParam } from './router'
import type { ArtistRef } from './v1'
import { useT } from './i18n'

type CleanCandidate = {
  id: string
  title: string
  artist: string
  artists?: ArtistRef[]
  album: string
  source: string
  url: string
  suffix: string
  duration: number
  year: number
  locked: boolean
  cleaned: boolean
}

type CleanList = {
  items: CleanCandidate[]
  total: number
  page: number
  perPage: number
}

type MetadataSource = {
  id: string
  label: string
  enabled: boolean
}

type CleanStatus = {
  pending: number
  newPending: number
  backlog: number
  autoNew: boolean
  backlogMode: 'manual' | 'low'
  running: boolean
  total: number
  done: number
  lastRun?: string
  lastCount: number
  lastError?: string
}

type CleanSettings = {
  autoNew: boolean
  backlogMode: 'manual' | 'low'
  batchSize: number
}

type EditForm = {
  title: string
  artist: string
  album: string
  year: number
}

type ForceForm = {
  title: string
  artist: string
  album: string
  year: number
}

type ForceResult = {
  title: string
  artist: string
  album: string
  year: number
}

type ForceMetadataCandidate = {
  source: string
  sourceLabel: string
  id?: string
  title: string
  artist: string
  album: string
  albumArtist?: string
  year: number
  trackNumber?: number
  discNumber?: number
  duration?: number
  genre?: string
  label?: string
  isrc?: string
  upc?: string
  language?: string
  pageUrl?: string
  coverUrl?: string
  lyrics?: string
}

type ForcePreview = {
  token: string
  trackId: string
  model: ForceResult
  candidates: ForceMetadataCandidate[]
}

type CleanView = 'pending' | 'manual' | 'sources' | 'artistCovers' | 'albumCovers'

type ArtistCoverItem = {
  id: string
  name: string
  cover: string
  songCount: number
  albumCount: number
  lastAttempt?: string
  cooldownUntil?: string
  status: 'ready' | 'cooldown' | 'pending'
}

type AlbumCoverItem = {
  id: string
  name: string
  artist: string
  cover: string
  songCount: number
  year: number
  status: 'placeholder' | 'failed' | 'pending'
}

type CoverStatusResponse = {
  artist: {
    total: number
    withCover: number
    missing: number
    pending: number
    ready: number
    cooldown: number
    available: boolean
    plugins: string[]
    retryDays: number
    batchSize: number
    items: ArtistCoverItem[]
  }
  album: {
    total: number
    withCover: number
    missing: number
    pending: number
    failed: number
    available: boolean
    sources: string[]
    batchSize: number
    items: AlbumCoverItem[]
  }
}

type AudioSourceOption = {
  name: string
  label: string
  prefix: string
}

type CleanFilters = {
  title: string
  artist: string
  album: string
  albumArtist: string
  genre: string
  year: number
  sources: string[]
  status: string
}

const emptyForm: EditForm = { title: '', artist: '', album: '', year: 0 }
const emptyForce: ForceForm = { title: '', artist: '', album: '', year: 0 }
const emptyFilters: CleanFilters = {
  title: '',
  artist: '',
  album: '',
  albumArtist: '',
  genre: '',
  year: 0,
  sources: [],
  status: '',
}

function normalizeFilters(filters: CleanFilters): CleanFilters {
  return {
    title: filters.title.trim(),
    artist: filters.artist.trim(),
    album: filters.album.trim(),
    albumArtist: filters.albumArtist.trim(),
    genre: filters.genre.trim(),
    year: filters.year || 0,
    sources: filters.sources,
    status: filters.status,
  }
}

function sameFilters(a: CleanFilters, b: CleanFilters) {
  return (
    a.title === b.title &&
    a.artist === b.artist &&
    a.album === b.album &&
    a.albumArtist === b.albumArtist &&
    a.genre === b.genre &&
    a.year === b.year &&
    a.status === b.status &&
    a.sources.join('\u0000') === b.sources.join('\u0000')
  )
}

function hasAnyFilter(filters: CleanFilters) {
  return Boolean(
    filters.title ||
      filters.artist ||
      filters.album ||
      filters.albumArtist ||
      filters.genre ||
      filters.year ||
      filters.status ||
      filters.sources.length,
  )
}

function enabledFirst<T extends { enabled: boolean }>(list: T[]): T[] {
  return [...list.filter((item) => item.enabled), ...list.filter((item) => !item.enabled)]
}

function formatDateTime(value?: string) {
  if (!value) return '—'
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? value : d.toLocaleString()
}

function formatDuration(seconds?: number) {
  if (!seconds || seconds <= 0) return ''
  const total = Math.round(seconds)
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, '0')}`
}

function previewCoverSrc(candidate: ForceMetadataCandidate) {
  if (!candidate.coverUrl) return ''
  const params = new URLSearchParams({ source: candidate.source, url: candidate.coverUrl })
  return `/api/admin/ai/clean/cover?${params.toString()}`
}

function PreviewCover({ src, fallback }: { src?: string; fallback: ReactNode }) {
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [src])
  return (
    <span className="clean-preview-cover">
      {src && !failed ? (
        <ResponsiveImg src={src} alt="" loading="lazy" onError={() => setFailed(true)} />
      ) : (
        <span className="clean-preview-cover-fallback">{fallback}</span>
      )}
    </span>
  )
}

function PreviewCard({
  selected,
  onSelect,
  cover,
  sourceTag,
  title,
  artist,
  meta,
  details,
  model,
}: {
  selected: boolean
  onSelect: () => void
  cover: ReactNode
  sourceTag: ReactNode
  title: string
  artist: string
  meta: string
  details?: string
  model?: boolean
}) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={selected}
      className={`clean-preview-card${selected ? ' selected' : ''}${model ? ' model' : ''}`}
      onClick={onSelect}
    >
      {cover}
      <span className="clean-preview-body">
        <span className="clean-preview-tags">{sourceTag}</span>
        <strong className="clean-preview-title">{title || '—'}</strong>
        <span className="clean-preview-artist">{artist || '—'}</span>
        <span className="clean-preview-meta">{meta || '—'}</span>
        {details ? <span className="clean-preview-details">{details}</span> : null}
      </span>
      {selected ? <CheckCircleFilled className="clean-preview-check" /> : null}
    </button>
  )
}

export default function Clean() {
  const t = useT()
  const { message } = App.useApp()
  const [list, setList] = useState<CleanList | null>(null)
  const [viewParam] = useQueryParam('view', 'pending')
  const view: CleanView =
    viewParam === 'manual' ||
    viewParam === 'sources' ||
    viewParam === 'artistCovers' ||
    viewParam === 'albumCovers'
      ? viewParam
      : 'pending'
  const [page, setPage] = useQueryNumber('page', 1)
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [filters, setFilters] = useState<CleanFilters>(emptyFilters)
  const [debouncedFilters, setDebouncedFilters] = useState<CleanFilters>(emptyFilters)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [audioSources, setAudioSources] = useState<AudioSourceOption[]>([])
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState<CleanCandidate | null>(null)
  const [form, setForm] = useState<EditForm>(emptyForm)
  const [saving, setSaving] = useState(false)
  const [deleting, setDeleting] = useState('')
  const [error, setError] = useState('')
  const [status, setStatus] = useState<CleanStatus | null>(null)
  const [cleanSettings, setCleanSettings] = useState<CleanSettings>({
    autoNew: true,
    backlogMode: 'manual',
    batchSize: 20,
  })
  const [savingCleanSettings, setSavingCleanSettings] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [starting, setStarting] = useState(false)
  const [ingesting, setIngesting] = useState(false)
  const [sources, setSources] = useState<MetadataSource[]>([])
  const [savingSources, setSavingSources] = useState(false)
  const [forceTarget, setForceTarget] = useState<CleanCandidate | null>(null)
  const [force, setForce] = useState<ForceForm>(emptyForce)
  const [forceStage, setForceStage] = useState<'form' | 'preview'>('form')
  const [forcePreview, setForcePreview] = useState<ForcePreview | null>(null)
  const [forceChoice, setForceChoice] = useState<number | null>(null)
  const [forceError, setForceError] = useState('')
  const [previewing, setPreviewing] = useState(false)
  const [forcing, setForcing] = useState(false)
  const [dragSource, setDragSource] = useState<number | null>(null)
  const [coverStatus, setCoverStatus] = useState<CoverStatusResponse | null>(null)
  const [coverBusy, setCoverBusy] = useState('')
  const [coverError, setCoverError] = useState('')
  const seq = useRef(0)
  const prevRunning = useRef(false)
  const { current, playing, play } = usePlayer()

  const loadCoverStatus = useCallback(async () => {
    try {
      setCoverStatus(await api<CoverStatusResponse>('/api/admin/ai/clean/cover-status'))
      setCoverError('')
    } catch (err) {
      setCoverError(err instanceof ApiError ? err.message : t('无法读取封面补全状态'))
    }
  }, [t])

  useEffect(() => {
    if (view !== 'artistCovers' && view !== 'albumCovers') return
    void loadCoverStatus()
    const timer = window.setInterval(() => void loadCoverStatus(), 5000)
    return () => window.clearInterval(timer)
  }, [view, loadCoverStatus])

  const runCoverBackfill = async (target: 'artists' | 'albums', retryCooldown = false) => {
    setCoverBusy(`${target}:${retryCooldown ? 'retry' : 'run'}`)
    setCoverError('')
    try {
      const res = await api<{
        status: CoverStatusResponse
        clearedAttempts: number
        resetMisses: number
      }>('/api/admin/ai/clean/cover-status', {
        method: 'POST',
        body: JSON.stringify({ target, retryCooldown }),
      })
      setCoverStatus(res.status)
      message.success(
        retryCooldown
          ? t('已重置冷却并开始重新补全')
          : t('已触发自动补全'),
      )
    } catch (err) {
      const text = err instanceof ApiError ? err.message : t('操作失败')
      setCoverError(text)
      message.error(text)
    } finally {
      setCoverBusy('')
    }
  }

  const loadList = useCallback(async () => {
    if (
      view === 'sources' ||
      view === 'artistCovers' ||
      view === 'albumCovers'
    ) {
      return
    }
    const id = ++seq.current
    const params = new URLSearchParams({ page: String(page) })
    if (view === 'pending') {
      params.set('status', 'pending')
    } else if (view === 'manual') {
      if (debouncedFilters.status) params.set('status', debouncedFilters.status)
      if (debouncedFilters.title) params.set('title', debouncedFilters.title)
      if (debouncedFilters.artist) params.set('artist', debouncedFilters.artist)
      if (debouncedFilters.album) params.set('album', debouncedFilters.album)
      if (debouncedFilters.albumArtist) params.set('albumArtist', debouncedFilters.albumArtist)
      if (debouncedFilters.genre) params.set('genre', debouncedFilters.genre)
      if (debouncedFilters.year) params.set('year', String(debouncedFilters.year))
      debouncedFilters.sources.forEach((source) => params.append('source', source))
    }
    if (debounced) params.set('q', debounced)
    setBusy(true)
    try {
      const next = await api<CleanList>(`/api/admin/ai/clean/tracks?${params.toString()}`)
      if (id !== seq.current) return
      if (next.items.length === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setList(next)
      setError('')
    } catch (err) {
      if (id === seq.current) {
        setError(err instanceof ApiError ? err.message : t('无法读取曲目'))
      }
    } finally {
      if (id === seq.current) setBusy(false)
    }
  }, [view, page, debounced, debouncedFilters, t, setPage])

  useEffect(() => {
    void loadList()
  }, [loadList])

  const loadStatus = useCallback(async () => {
    try {
      setStatus(await api<CleanStatus>('/api/admin/ai/clean'))
    } catch {
      // the batch card is optional
    }
  }, [])

  useEffect(() => {
    void loadStatus()
  }, [loadStatus])

  const loadSources = useCallback(async () => {
    try {
      const res = await api<{ sources: MetadataSource[] }>('/api/admin/ai/clean/sources')
      setSources(res.sources || [])
    } catch {
      // optional settings card
    }
  }, [])

  useEffect(() => {
    void loadSources()
  }, [loadSources])

  const loadCleanSettings = useCallback(async () => {
    try {
      setCleanSettings(await api<CleanSettings>('/api/admin/ai/clean/settings'))
    } catch {
      // optional automatic cleanup settings
    }
  }, [])

  useEffect(() => {
    void loadCleanSettings()
  }, [loadCleanSettings])

  const saveCleanSettings = async (next: CleanSettings) => {
    setSavingCleanSettings(true)
    try {
      const saved = await api<CleanSettings>('/api/admin/ai/clean/settings', {
        method: 'POST',
        body: JSON.stringify(next),
      })
      setCleanSettings(saved)
      void loadStatus()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存刮削设置失败'))
    } finally {
      setSavingCleanSettings(false)
    }
  }

  useEffect(() => {
    void api<{ sources: AudioSourceOption[] }>('/api/admin/sources')
      .then((res) => setAudioSources(res.sources || []))
      .catch(() => {
        // source filter options are optional
      })
  }, [])

  const saveSources = async (next: MetadataSource[]) => {
    setSavingSources(true)
    try {
      const res = await api<{ sources: MetadataSource[] }>('/api/admin/ai/clean/sources', {
        method: 'POST',
        body: JSON.stringify({ sources: next }),
      })
      setSources(res.sources || [])
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存刮削来源失败'))
    } finally {
      setSavingSources(false)
    }
  }

  const toggleSource = (id: string, enabled: boolean) => {
    void saveSources(enabledFirst(sources.map((src) => (src.id === id ? { ...src, enabled } : src))))
  }

  const moveSource = (from: number, to: number) => {
    if (from === to) return
    const ordered = enabledFirst(sources)
    const enabled = ordered.filter((src) => src.enabled)
    if (from < 0 || to < 0 || from >= enabled.length || to >= enabled.length) return
    const [moved] = enabled.splice(from, 1)
    enabled.splice(to, 0, moved)
    void saveSources([...enabled, ...ordered.filter((src) => !src.enabled)])
  }

  const orderedSources = enabledFirst(sources)

  useEffect(() => {
    if (!status?.running) return
    const timer = window.setInterval(() => void loadStatus(), 2000)
    return () => window.clearInterval(timer)
  }, [status?.running, loadStatus])

  useEffect(() => {
    if (prevRunning.current && !status?.running) {
      void loadList()
    }
    prevRunning.current = Boolean(status?.running)
  }, [status?.running, loadList])

  const changeView = (next: string) => {
    setSelected(new Set())
    setQuery('')
    setDebounced('')
    setFilters(emptyFilters)
    setDebouncedFilters(emptyFilters)
    setAdvancedOpen(false)
    setError('')
    setQueryParams({ view: next === 'pending' ? null : next, page: null })
  }

  const startAll = async () => {
    setStarting(true)
    setError('')
    try {
      const next = await api<CleanStatus>('/api/admin/ai/clean', { method: 'POST' })
      setStatus(next)
      message.success(next.running ? t('全部刮削已开始') : t('已有刮削任务在运行'))
      setSelected(new Set())
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法启动刮削'))
    } finally {
      setStarting(false)
    }
  }

  const startSelected = async () => {
    if (selected.size === 0) return
    setStarting(true)
    setError('')
    try {
      const ids = [...selected]
      const next = await api<CleanStatus>('/api/admin/ai/clean/tracks', {
        method: 'POST',
        body: JSON.stringify({ ids }),
      })
      setStatus(next)
      message.success(next.running ? t('已开始刮削 {0} 首', ids.length) : t('已有刮削任务在运行'))
      setSelected(new Set())
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法启动刮削'))
    } finally {
      setStarting(false)
    }
  }

  const ingestSelected = async () => {
    if (selected.size === 0) return
    setIngesting(true)
    setError('')
    try {
      const ids = [...selected]
      const res = await api<{ locked: number }>('/api/admin/ai/clean/ingest', {
        method: 'POST',
        body: JSON.stringify({ ids }),
      })
      message.success(t('已入库所选 {0} 首', res.locked))
      setSelected(new Set())
      await Promise.all([loadList(), loadStatus()])
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('批量入库失败'))
    } finally {
      setIngesting(false)
    }
  }

  const openForce = (song: CleanCandidate) => {
    setForceTarget(song)
    setForce(emptyForce)
    setForceStage('form')
    setForcePreview(null)
    setForceChoice(null)
    setForceError('')
    setError('')
  }

  const closeForce = () => {
    setForceTarget(null)
    setForce(emptyForce)
    setForceStage('form')
    setForcePreview(null)
    setForceChoice(null)
    setForceError('')
  }

  const backToForceForm = () => {
    setForceStage('form')
    setForcePreview(null)
    setForceChoice(null)
    setForceError('')
  }

  const previewForce = async () => {
    if (!forceTarget || previewing) return
    setPreviewing(true)
    setForceError('')
    try {
      const res = await api<{
        ok: boolean
        preview?: ForcePreview
        error?: string
      }>('/api/admin/ai/clean/track/preview', {
        method: 'POST',
        body: JSON.stringify({
          id: forceTarget.id,
          title: force.title.trim(),
          artist: force.artist.trim(),
          album: force.album.trim(),
          year: force.year || 0,
        }),
      })
      if (!res.ok || !res.preview) {
        throw new Error(res.error || t('预览刮削失败'))
      }
      const candidates = res.preview.candidates || []
      setForcePreview({ ...res.preview, candidates })
      setForceChoice(candidates.length === 0 ? -1 : candidates.length === 1 ? 0 : null)
      setForceStage('preview')
    } catch (err) {
      setForceError(err instanceof ApiError || err instanceof Error ? err.message : t('预览刮削失败'))
    } finally {
      setPreviewing(false)
    }
  }

  const forceClean = async () => {
    if (!forceTarget || !forcePreview) return
    if (forceChoice === null) {
      setForceError(t('请选择一个刮削结果'))
      return
    }
    setForcing(true)
    setForceError('')
    try {
      const res = await api<{
        ok: boolean
        result?: { artist: string; title: string; album: string; year: number }
        error?: string
      }>('/api/admin/ai/clean/track', {
        method: 'POST',
        body: JSON.stringify({
          id: forceTarget.id,
          token: forcePreview.token,
          selection: forceChoice,
        }),
      })
      if (!res.ok) {
        throw new Error(res.error || t('强制刮削失败'))
      }
      message.success(
        t(
          '已强制刮削: {0} · {1}',
          res.result?.artist || forceTarget.artist,
          res.result?.title || forceTarget.title,
        ),
      )
      closeForce()
      void loadList()
      void loadStatus()
    } catch (err) {
      setForceError(err instanceof ApiError || err instanceof Error ? err.message : t('强制刮削失败'))
    } finally {
      setForcing(false)
    }
  }

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebounced(query.trim())
      const next = normalizeFilters(filters)
      setDebouncedFilters((prev) => (sameFilters(prev, next) ? prev : next))
      setPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [query, filters, setPage])

  const startEdit = (song: CleanCandidate) => {
    setEditing(song)
    setForm({
      title: song.title,
      artist: song.artist,
      album: song.album,
      year: song.year,
    })
    setError('')
  }

  const saveEdit = async () => {
    if (!editing) return
    const title = form.title.trim()
    const artist = form.artist.trim()
    if (!title || !artist) {
      setError(t('歌名和艺人不能为空'))
      return
    }
    setSaving(true)
    setError('')
    try {
      const url = `/api/admin/library/track?id=${encodeURIComponent(editing.id)}`
      if (editing.locked) {
        await api(url, { method: 'PUT', body: JSON.stringify({ locked: false }) })
      }
      await api(url, {
        method: 'PUT',
        body: JSON.stringify({
          title,
          artist,
          album: form.album.trim(),
          year: form.year,
        }),
      })
      message.success(t('已保存: {0} · {1}', artist, title))
      setEditing(null)
      await loadList()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const playSong = (song: CleanCandidate) => {
    void play(localSong(song), list?.items.map(localSong)).catch(() =>
      setError(t('无法播放,请确认文件还在')),
    )
  }

  const deleteSong = async (song: CleanCandidate) => {
    setDeleting(song.id)
    setError('')
    try {
      await api(`/api/admin/library/track?id=${encodeURIComponent(song.id)}`, { method: 'DELETE' })
      message.success(t('已删除: {0}', song.title))
      await loadList()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('删除失败'))
    } finally {
      setDeleting('')
    }
  }

  const columns = [
    { title: t('歌名'), dataIndex: 'title', key: 'title', ellipsis: true },
    {
      title: t('艺人'),
      dataIndex: 'artist',
      key: 'artist',
      width: 140,
      ellipsis: true,
      render: (_: string, song: CleanCandidate) => <ArtistLinks credit={song} />,
    },
    {
      title: t('专辑'),
      dataIndex: 'album',
      key: 'album',
      width: 150,
      ellipsis: true,
      render: (value: string) => value || '—',
    },
    {
      title: t('年份'),
      dataIndex: 'year',
      key: 'year',
      width: 70,
      align: 'right' as const,
      render: (value: number) => value || '—',
    },
    {
      title: t('来源'),
      key: 'source',
      width: 90,
      render: (_: unknown, song: CleanCandidate) =>
        song.url ? (
          <Typography.Link href={song.url} target="_blank" rel="noreferrer">
            {song.source || t('打开')}
          </Typography.Link>
        ) : (
          <Typography.Text type="secondary">{song.source || '—'}</Typography.Text>
        ),
    },
    {
      title: t('状态'),
      key: 'status',
      width: 100,
      render: (_: unknown, song: CleanCandidate) =>
        song.locked ? (
          <Tag color="#52d6c7">{t('已锁定')}</Tag>
        ) : song.cleaned ? (
          <Tag color="blue">{t('已刮削')}</Tag>
        ) : (
          <Tag>{t('待刮削')}</Tag>
        ),
    },
    {
      title: t('操作'),
      key: 'actions',
      width: view === 'manual' ? 280 : 200,
      align: 'right' as const,
      render: (_: unknown, song: CleanCandidate) => (
        <Space size={6}>
          {song.locked ? (
            <Button
              size="small"
              shape="circle"
              title={current?.id === song.id ? t('暂停 / 继续') : t('临时播放')}
              icon={
                current?.id === song.id && playing ? (
                  <PauseCircleOutlined style={{ color: '#52d6c7' }} />
                ) : (
                  <PlayCircleOutlined style={{ color: '#52d6c7' }} />
                )
              }
              onClick={() => playSong(song)}
            />
          ) : null}
          <Button size="small" icon={<EditOutlined />} onClick={() => startEdit(song)}>
            {t('编辑')}
          </Button>
          {view === 'manual' ? (
            <Button size="small" icon={<ThunderboltOutlined />} onClick={() => openForce(song)}>
              {t('强制刮削')}
            </Button>
          ) : null}
          <Popconfirm
            title={t('从曲库删除「{0}」?', song.title)}
            description={t('音频文件和封面会从磁盘删除，歌单和收藏中的记录也会移除。')}
            okText={t('删除')}
            cancelText={t('取消')}
            okButtonProps={{ danger: true }}
            onConfirm={() => void deleteSong(song)}
          >
            <Button size="small" danger icon={<DeleteOutlined />} loading={deleting === song.id}>
              {t('删除')}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <>
      <Card size="small" style={{ marginBottom: 16 }} styles={{ body: { padding: '0 16px' } }}>
        <Tabs
          activeKey={view}
          onChange={changeView}
          items={[
            { key: 'pending', label: t('待刮削') },
            { key: 'manual', label: t('手动管理') },
            { key: 'sources', label: t('刮削来源与设置') },
            { key: 'artistCovers', label: t('歌手头像') },
            { key: 'albumCovers', label: t('专辑封面') },
          ]}
          tabBarStyle={{ marginBottom: 0 }}
        />
      </Card>

      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} /> : null}

      {view === 'artistCovers' || view === 'albumCovers' ? (
        <Flex vertical gap={16}>
          {coverError ? <Alert type="error" showIcon message={coverError} /> : null}
          {view === 'artistCovers' ? (
          <Card
            title={t('歌手头像补全')}
            extra={
              <Space size={6} wrap>
                <Button
                  size="small"
                  type="primary"
                  loading={coverBusy === 'artists:run'}
                  disabled={Boolean(coverBusy) || !coverStatus?.artist.available}
                  onClick={() => void runCoverBackfill('artists')}
                >
                  {t('立即补全可用头像')}
                </Button>
                <Button
                  size="small"
                  loading={coverBusy === 'artists:retry'}
                  disabled={Boolean(coverBusy) || !coverStatus?.artist.available}
                  onClick={() => void runCoverBackfill('artists', true)}
                >
                  {t('清除冷却并重试')}
                </Button>
              </Space>
            }
          >
            <Descriptions
              size="small"
              column={{ xs: 1, sm: 2, lg: 3 }}
              items={[
                { key: 'total', label: t('歌手总数'), children: coverStatus?.artist.total ?? '—' },
                { key: 'with', label: t('已有头像'), children: coverStatus?.artist.withCover ?? '—' },
                { key: 'missing', label: t('缺少头像'), children: coverStatus?.artist.missing ?? '—' },
                { key: 'pending', label: t('待刮削'), children: coverStatus?.artist.pending ?? '—' },
                { key: 'ready', label: t('可立即补全'), children: coverStatus?.artist.ready ?? '—' },
                {
                  key: 'cooldown',
                  label: t('失败冷却中'),
                  children: t('{0} 位（{1} 天）', coverStatus?.artist.cooldown ?? 0, coverStatus?.artist.retryDays ?? 7),
                },
                {
                  key: 'plugin',
                  label: t('头像插件'),
                  children: coverStatus?.artist.available
                    ? (coverStatus.artist.plugins || []).join('、')
                    : t('未配置 artist.avatar 插件'),
                },
              ]}
            />
            <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: 10 }}>
              {t('启动、曲库变化、刮削完成和手动锁定后自动补全；仅刮削完成的歌手进入队列，失败后冷却 {0} 天，每批最多 {1} 位。下方列出缺少头像的歌手，也可单独手动查找。', coverStatus?.artist.retryDays ?? 7, coverStatus?.artist.batchSize ?? 20)}
            </Typography.Paragraph>
            <Table<ArtistCoverItem>
              rowKey="id"
              size="small"
              pagination={{ pageSize: 20, showSizeChanger: false }}
              dataSource={coverStatus?.artist.items ?? []}
              locale={{ emptyText: t('所有歌手都有头像。') }}
              scroll={{ x: 760 }}
              columns={[
                {
                  title: t('封面'),
                  key: 'cover',
                  width: 64,
                  render: (_, item) => (
                    <AdminCover id={item.cover} label={item.name} version={0} />
                  ),
                },
                { title: t('歌手'), dataIndex: 'name', key: 'name', ellipsis: true },
                { title: t('歌曲'), dataIndex: 'songCount', key: 'songCount', width: 74, align: 'right' },
                { title: t('专辑'), dataIndex: 'albumCount', key: 'albumCount', width: 74, align: 'right' },
                {
                  title: t('状态'),
                  key: 'status',
                  width: 150,
                  render: (_, item) =>
                    item.status === 'pending' ? (
                      <Tag>{t('待刮削')}</Tag>
                    ) : item.status === 'cooldown' ? (
                      <Tag color="orange">{t('冷却至 {0}', formatDateTime(item.cooldownUntil))}</Tag>
                    ) : (
                      <Tag color="blue">{t('待补全')}</Tag>
                    ),
                },
                {
                  title: t('操作'),
                  key: 'actions',
                  width: 120,
                  align: 'right',
                  render: (_, item) => (
                    <ArtistAvatarLookup
                      artist={{ id: item.id, name: item.name }}
                      onApplied={() => void loadCoverStatus()}
                      size="small"
                    />
                  ),
                },
              ]}
            />
          </Card>
          ) : null}
          {view === 'albumCovers' ? (
          <Card
            title={t('专辑封面补全')}
            extra={
              <Space size={6} wrap>
                <Button
                  size="small"
                  type="primary"
                  loading={coverBusy === 'albums:run'}
                  disabled={Boolean(coverBusy) || !coverStatus?.album.available}
                  onClick={() => void runCoverBackfill('albums')}
                >
                  {t('立即补全缺失封面')}
                </Button>
                <Button
                  size="small"
                  loading={coverBusy === 'albums:retry'}
                  disabled={Boolean(coverBusy) || !coverStatus?.album.available}
                  onClick={() => void runCoverBackfill('albums', true)}
                >
                  {t('重置失败并重试')}
                </Button>
              </Space>
            }
          >
            <Descriptions
              size="small"
              column={{ xs: 1, sm: 2, lg: 3 }}
              items={[
                { key: 'total', label: t('专辑总数'), children: coverStatus?.album.total ?? '—' },
                { key: 'with', label: t('已有封面'), children: coverStatus?.album.withCover ?? '—' },
                { key: 'missing', label: t('占位待补全'), children: coverStatus?.album.missing ?? '—' },
                { key: 'pending', label: t('待刮削'), children: coverStatus?.album.pending ?? '—' },
                { key: 'failed', label: t('补全失败'), children: coverStatus?.album.failed ?? '—' },
                {
                  key: 'sources',
                  label: t('元数据来源'),
                  children: coverStatus?.album.available
                    ? (coverStatus.album.sources || []).join('、')
                    : t('未配置启用的 metadata.search 插件'),
                },
              ]}
            />
            <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: 10 }}>
              {t('启动、曲库变化、刮削完成和手动锁定后自动使用元数据插件补全占位封面；仅刮削完成的专辑进入队列，每批最多 {0} 张；失败会标记为补全失败，需重试时手动重置。', coverStatus?.album.batchSize ?? 20)}
            </Typography.Paragraph>
            <Table<AlbumCoverItem>
              rowKey="id"
              size="small"
              pagination={{ pageSize: 20, showSizeChanger: false }}
              dataSource={coverStatus?.album.items ?? []}
              locale={{ emptyText: t('所有专辑都有封面。') }}
              scroll={{ x: 760 }}
              columns={[
                {
                  title: t('封面'),
                  key: 'cover',
                  width: 64,
                  render: (_, item) => (
                    <AdminCover id={item.cover} label={item.name} version={0} />
                  ),
                },
                { title: t('专辑'), dataIndex: 'name', key: 'name', ellipsis: true },
                { title: t('歌手'), dataIndex: 'artist', key: 'artist', ellipsis: true },
                { title: t('歌曲'), dataIndex: 'songCount', key: 'songCount', width: 74, align: 'right' },
                {
                  title: t('状态'),
                  key: 'status',
                  width: 110,
                  render: (_, item) =>
                    item.status === 'failed' ? (
                      <Tag color="red">{t('补全失败')}</Tag>
                    ) : item.status === 'pending' ? (
                      <Tag>{t('待刮削')}</Tag>
                    ) : (
                      <Tag color="gold">{t('占位封面')}</Tag>
                    ),
                },
                {
                  title: t('操作'),
                  key: 'actions',
                  width: 120,
                  align: 'right',
                  render: (_, item) => (
                    <AlbumCoverLookup
                      album={{ id: item.id, name: item.name, artist: item.artist }}
                      onApplied={() => void loadCoverStatus()}
                      size="small"
                    />
                  ),
                },
              ]}
            />
          </Card>
          ) : null}
        </Flex>
      ) : null}

      {view === 'sources' ? (
        <Card title={t('刮削设置')}>
          <Flex gap={24} wrap align="flex-start">
            <div style={{ flex: '1 1 260px', minWidth: 240 }}>
              <Typography.Title level={5} style={{ marginTop: 0 }}>
                {t('AI 模型清洗')}
              </Typography.Title>
              <Typography.Paragraph type="secondary" style={{ marginBottom: 8 }}>
                {t('刮削结果仅保存到曲库数据库，不修改音频文件。可在「模型」页面配置模型。')}
              </Typography.Paragraph>
              <Typography.Text type="secondary">
                {t('待刮削: {0} 首', status?.pending ?? '—')}
              </Typography.Text>
              <Flex vertical gap={10} style={{ marginTop: 16 }}>
                <Flex align="center" justify="space-between" gap={12}>
                  <div>
                    <Typography.Text strong>{t('自动刮削队列')}</Typography.Text>
                    <Typography.Text
                      type="secondary"
                      style={{ display: 'block', fontSize: 12, marginTop: 2 }}
                    >
                      {t('新曲和本地曲库入库后自动加入队列；正在播放的曲目会优先处理，模型未启用时队列暂停。')}
                    </Typography.Text>
                  </div>
                  <Switch
                    checked={cleanSettings.autoNew}
                    loading={savingCleanSettings}
                    onChange={(checked) =>
                      void saveCleanSettings({ ...cleanSettings, autoNew: checked })
                    }
                  />
                </Flex>
                <Flex align="center" justify="space-between" gap={12}>
                  <div>
                    <Typography.Text strong>{t('每批刮削数量')}</Typography.Text>
                    <Typography.Text
                      type="secondary"
                      style={{ display: 'block', fontSize: 12, marginTop: 2 }}
                    >
                      {t('每批提交给模型并写回的曲目数（8–100，默认 20）；正在播放的曲目始终单首优先。')}
                    </Typography.Text>
                  </div>
                  <InputNumber
                    min={8}
                    max={100}
                    precision={0}
                    value={cleanSettings.batchSize}
                    disabled={savingCleanSettings}
                    style={{ width: 88 }}
                    onChange={(value) => {
                      if (typeof value !== 'number') return
                      setCleanSettings((prev) => ({ ...prev, batchSize: value }))
                    }}
                    onBlur={() => {
                      const size = Math.min(100, Math.max(8, Math.round(cleanSettings.batchSize || 20)))
                      setCleanSettings((prev) => ({ ...prev, batchSize: size }))
                      void saveCleanSettings({ ...cleanSettings, batchSize: size })
                    }}
                  />
                </Flex>
                {status ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {t('队列中 {0} 首', status.pending)}
                  </Typography.Text>
                ) : null}
              </Flex>
            </div>
            <div style={{ flex: '2 1 420px', minWidth: 300 }}>
              <Flex justify="space-between" align="center" wrap gap={8}>
                <Typography.Title level={5} style={{ marginTop: 0 }}>
                  {t('元数据来源优先级')}
                </Typography.Title>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('模型清洗后按顺序查询，用于补全专辑、年份和封面；全部关闭或为空时跳过元数据补全')}
                </Typography.Text>
              </Flex>
              <Flex vertical gap={8}>
                {orderedSources.map((src, index) => (
                  <Flex key={src.id} align="center" gap={10}>
                    <div
                      style={{
                        width: 22,
                        flexShrink: 0,
                        textAlign: 'right',
                        color: 'var(--dim)',
                        fontSize: 13,
                        fontWeight: 600,
                        userSelect: 'none',
                      }}
                    >
                      {src.enabled ? index + 1 : ''}
                    </div>
                    <Flex
                      draggable={src.enabled && !savingSources}
                      onDragStart={(event) => {
                        if (!src.enabled) return
                        setDragSource(index)
                        event.dataTransfer.effectAllowed = 'move'
                      }}
                      onDragOver={(event) => {
                        if (dragSource !== null && src.enabled) event.preventDefault()
                      }}
                      onDrop={(event) => {
                        if (dragSource === null || !src.enabled) return
                        event.preventDefault()
                        moveSource(dragSource, index)
                        setDragSource(null)
                      }}
                      onDragEnd={() => setDragSource(null)}
                      justify="space-between"
                      align="center"
                      gap={12}
                      wrap
                      style={{
                        flex: 1,
                        minWidth: 0,
                        padding: '8px 12px',
                        border: '1px solid var(--border)',
                        borderRadius: 8,
                        opacity: src.enabled ? 1 : 0.55,
                        cursor: src.enabled ? 'grab' : 'default',
                      }}
                    >
                      <Space wrap>
                        {src.enabled ? <HolderOutlined style={{ color: 'var(--dim)' }} /> : null}
                        {src.enabled ? null : <Tag>{t('已关闭')}</Tag>}
                        <Typography.Text strong>{src.label || src.id}</Typography.Text>
                        <Tag>{t('插件')}</Tag>
                      </Space>
                      <Space size={4}>
                        <Switch
                          checked={src.enabled}
                          disabled={savingSources}
                          onChange={(checked) => toggleSource(src.id, checked)}
                        />
                      </Space>
                    </Flex>
                  </Flex>
                ))}
                {sources.length === 0 ? (
                  <Alert
                    type="info"
                    showIcon
                    message={t('还没有可用的元数据来源（插件需实现 metadata.search）；没有来源时刮削会跳过元数据补全，只保留模型清洗结果')}
                  />
                ) : null}
              </Flex>
            </div>
          </Flex>
        </Card>
      ) : null}

      {view === 'pending' ? (
        <>
          <Card title={t('批量刮削')} style={{ marginBottom: 16 }}>
            <Descriptions
              column={1}
              size="small"
              items={[
                { key: 'pending', label: t('待刮削'), children: status ? t('{0} 首', status.pending) : '—' },
                {
                  key: 'state',
                  label: t('状态'),
                  children: status?.running ? (
                    <Typography.Text type="success">{t('刮削中…')}</Typography.Text>
                  ) : status?.lastError ? (
                    <Typography.Text type="danger">{status.lastError}</Typography.Text>
                  ) : (
                    t('空闲')
                  ),
                },
                ...(status?.running
                  ? [
                      {
                        key: 'progress',
                        label: t('进度'),
                        children: `${status.done} / ${status.total || '…'}`,
                      },
                    ]
                  : []),
                ...(status?.lastRun
                  ? [
                      {
                        key: 'last',
                        label: t('上次'),
                        children: t('{0} · 刮削 {1} 首', new Date(status.lastRun).toLocaleString(), status.lastCount),
                      },
                    ]
                  : []),
              ]}
            />
            <Space wrap style={{ marginTop: 12 }}>
              <Button
                type="primary"
                onClick={() => void startAll()}
                disabled={starting || status?.running || !status?.pending}
              >
                {t('全部刮削')}
              </Button>
              <Button
                onClick={() => void startSelected()}
                disabled={starting || ingesting || status?.running || selected.size === 0}
              >
                {t('刮削所选')}{selected.size > 0 ? ` (${selected.size})` : ''}
              </Button>
              <Popconfirm
                title={t('将所选曲目视为已刮削并入库？')}
                description={t('仅标记为已刮削并锁定，不修改当前歌曲信息。入库后会进入正常曲库流程。')}
                okText={t('入库')}
                cancelText={t('取消')}
                disabled={selected.size === 0}
                onConfirm={() => void ingestSelected()}
              >
                <Button
                  loading={ingesting}
                  disabled={ingesting || starting || selected.size === 0}
                >
                  {t('批量入库')}{selected.size > 0 ? ` (${selected.size})` : ''}
                </Button>
              </Popconfirm>
              <Button icon={<ReloadOutlined />} onClick={() => void loadStatus()} disabled={status?.running}>
                {t('刷新')}
              </Button>
            </Space>
            <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0' }}>
              {t('「全部刮削」处理所有待刮削曲目;勾选表格可以只刮削选中的曲目。刮削会更新曲库数据库并锁定曲目。未刮削的曲目视为尚未进入曲库，不会出现在搜索、播放和其他补全流程中；也可以勾选后「批量入库」直接视为已刮削。')}
            </Typography.Paragraph>
          </Card>
          <Card>
            <Flex align="center" justify="space-between" gap={12} wrap style={{ marginBottom: 12 }}>
              <div>
                <Typography.Title level={5} style={{ margin: 0 }}>
                  {t('待刮削')}
                </Typography.Title>
                <Typography.Paragraph type="secondary" style={{ margin: '4px 0 0' }}>
                  {t('仅显示模型尚未刮削的待处理曲目；刮削完成后会从待刮削中消失并锁定。')}
                </Typography.Paragraph>
              </div>
              <Button icon={<ReloadOutlined />} onClick={() => void loadList()} loading={busy}>
                {t('刷新')}
              </Button>
            </Flex>
            <Table<CleanCandidate>
              rowKey="id"
              loading={busy && !list}
              dataSource={list?.items ?? []}
              size="small"
              scroll={{ x: 900 }}
              locale={{ emptyText: t('没有符合条件的曲目') }}
              rowSelection={{
                selectedRowKeys: [...selected],
                onChange: (keys) => setSelected(new Set(keys as string[])),
              }}
              pagination={{
                current: page,
                pageSize: list?.perPage ?? 50,
                total: list?.total ?? 0,
                showSizeChanger: false,
                onChange: setPage,
              }}
              columns={columns}
            />
          </Card>
        </>
      ) : null}

      {view === 'manual' ? (
        <Card>
          <Flex vertical gap={10} style={{ marginBottom: 12 }}>
            <Flex align="center" gap={8} wrap>
              <Input
                allowClear
                value={query}
                prefix={<SearchOutlined style={{ color: 'var(--dim)' }} />}
                placeholder={t('搜索歌名、艺人、专辑、来源、ID、流派、路径…')}
                onChange={(event) => setQuery(event.target.value)}
                style={{ flex: '1 1 280px', minWidth: 220 }}
              />
              <Select
                mode="multiple"
                allowClear
                maxTagCount="responsive"
                value={filters.sources}
                placeholder={t('来源')}
                options={audioSources.map((source) => ({
                  value: source.name,
                  label:
                    source.label && source.prefix
                      ? `${source.label} (${source.prefix})`
                      : source.label || source.prefix || source.name,
                }))}
                onChange={(values) =>
                  setFilters((prev) => ({ ...prev, sources: values as string[] }))
                }
                style={{ minWidth: 160, flex: '0 1 220px' }}
              />
              <Select
                allowClear
                value={filters.status || undefined}
                placeholder={t('状态')}
                options={[
                  { value: 'pending', label: t('待刮削') },
                  { value: 'cleaned', label: t('已刮削') },
                  { value: 'locked', label: t('已锁定') },
                ]}
                onChange={(value) =>
                  setFilters((prev) => ({ ...prev, status: (value as string) || '' }))
                }
                style={{ width: 130 }}
              />
              <Button
                icon={<FilterOutlined />}
                type={
                  advancedOpen ||
                  Boolean(
                    filters.title ||
                      filters.artist ||
                      filters.album ||
                      filters.albumArtist ||
                      filters.genre ||
                      filters.year,
                  )
                    ? 'primary'
                    : 'default'
                }
                onClick={() => setAdvancedOpen((open) => !open)}
              >
                {t('高级筛选')}
                {[
                  filters.title,
                  filters.artist,
                  filters.album,
                  filters.albumArtist,
                  filters.genre,
                  filters.year,
                ].filter(Boolean).length
                  ? ` (${[
                      filters.title,
                      filters.artist,
                      filters.album,
                      filters.albumArtist,
                      filters.genre,
                      filters.year,
                    ].filter(Boolean).length})`
                  : ''}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => void loadList()} loading={busy}>
                {t('刷新')}
              </Button>
            </Flex>
            {advancedOpen ? (
              <Flex
                align="center"
                gap={8}
                wrap
                style={{
                  padding: '10px 12px',
                  border: '1px solid var(--border)',
                  borderRadius: 10,
                  background: '#ffffff04',
                }}
              >
                <Input
                  allowClear
                  value={filters.title}
                  placeholder={t('歌名')}
                  onChange={(event) =>
                    setFilters((prev) => ({ ...prev, title: event.target.value }))
                  }
                  style={{ flex: '1 1 140px', minWidth: 120 }}
                />
                <Input
                  allowClear
                  value={filters.artist}
                  placeholder={t('艺人')}
                  onChange={(event) =>
                    setFilters((prev) => ({ ...prev, artist: event.target.value }))
                  }
                  style={{ flex: '1 1 140px', minWidth: 120 }}
                />
                <Input
                  allowClear
                  value={filters.album}
                  placeholder={t('专辑')}
                  onChange={(event) =>
                    setFilters((prev) => ({ ...prev, album: event.target.value }))
                  }
                  style={{ flex: '1 1 140px', minWidth: 120 }}
                />
                <Input
                  allowClear
                  value={filters.albumArtist}
                  placeholder={t('专辑艺人')}
                  onChange={(event) =>
                    setFilters((prev) => ({ ...prev, albumArtist: event.target.value }))
                  }
                  style={{ flex: '1 1 140px', minWidth: 120 }}
                />
                <Input
                  allowClear
                  value={filters.genre}
                  placeholder={t('流派')}
                  onChange={(event) =>
                    setFilters((prev) => ({ ...prev, genre: event.target.value }))
                  }
                  style={{ flex: '1 1 120px', minWidth: 110 }}
                />
                <InputNumber
                  min={0}
                  max={9999}
                  value={filters.year || null}
                  placeholder={t('年份')}
                  onChange={(value) =>
                    setFilters((prev) => ({ ...prev, year: Number(value) || 0 }))
                  }
                  style={{ width: 100 }}
                />
                <Button
                  onClick={() => {
                    setFilters(emptyFilters)
                    setQuery('')
                  }}
                >
                  {t('清空筛选')}
                </Button>
              </Flex>
            ) : null}
          </Flex>
          <Typography.Paragraph type="secondary">
            {t('支持关键词综合搜索，以及按来源、状态、歌名、艺人、专辑、专辑艺人、流派、年份筛选；可对单条记录执行强制刮削并补充歌曲信息。')}
          </Typography.Paragraph>
          <BatchPlay
            songs={(list?.items ?? []).filter((s) => s.locked).map(localSong)}
            label={t('播放本页')}
          />
          <Table<CleanCandidate>
            rowKey="id"
            loading={busy && !list}
            dataSource={list?.items ?? []}
            size="small"
            scroll={{ x: 1000 }}
            locale={{
              emptyText:
                debounced || hasAnyFilter(debouncedFilters)
                  ? t('没有匹配的曲目')
                  : t('没有符合条件的曲目'),
            }}
            pagination={{
              current: page,
              pageSize: list?.perPage ?? 50,
              total: list?.total ?? 0,
              showSizeChanger: false,
              onChange: setPage,
            }}
            columns={columns}
          />
        </Card>
      ) : null}

      <Modal
        title={t('编辑歌曲信息')}
        open={Boolean(editing)}
        onCancel={() => setEditing(null)}
        onOk={() => void saveEdit()}
        confirmLoading={saving}
        okText={t('保存')}
        cancelText={t('取消')}
        destroyOnHidden
      >
        <Form layout="vertical">
          <Form.Item label={t('歌名')}>
            <Input
              autoFocus
              value={form.title}
              onChange={(event) => setForm({ ...form, title: event.target.value })}
            />
          </Form.Item>
          <Form.Item label={t('艺人')}>
            <Input
              value={form.artist}
              onChange={(event) => setForm({ ...form, artist: event.target.value })}
            />
          </Form.Item>
          <Form.Item label={t('专辑')}>
            <Input
              value={form.album}
              onChange={(event) => setForm({ ...form, album: event.target.value })}
            />
          </Form.Item>
          <Form.Item label={t('年份')}>
            <InputNumber
              min={0}
              max={9999}
              value={form.year || null}
              onChange={(value) => setForm({ ...form, year: Number(value) || 0 })}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Form>
        {editing?.locked ? (
          <Typography.Text type="secondary">{t('这首已锁定,保存时会自动解锁并重新锁定。')}</Typography.Text>
        ) : null}
        {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
      </Modal>

      <Modal
        title={forceTarget ? t('强制刮削: {0}', forceTarget.title) : t('强制刮削')}
        open={Boolean(forceTarget)}
        onCancel={closeForce}
        onOk={() => void (forceStage === 'form' ? previewForce() : forceClean())}
        confirmLoading={previewing || forcing}
        okText={forceStage === 'form' ? t('预览刮削结果') : t('确认刮削')}
        okButtonProps={{ disabled: forceStage === 'preview' && forceChoice === null }}
        cancelText={t('取消')}
        width={760}
        destroyOnHidden
      >
        {forceTarget ? (
          <Typography.Paragraph type="secondary">
            <ArtistLinks credit={forceTarget} /> · {forceTarget.title}
          </Typography.Paragraph>
        ) : null}
        {forceStage === 'form' ? (
          <>
            <Form layout="vertical">
              <Form.Item label={t('歌曲名（可选）')}>
                <Input
                  allowClear
                  value={force.title}
                  placeholder={forceTarget?.title ?? ''}
                  onChange={(event) => setForce({ ...force, title: event.target.value })}
                />
              </Form.Item>
              <Form.Item label={t('歌手（可选）')}>
                <Input
                  allowClear
                  value={force.artist}
                  placeholder={forceTarget?.artist ?? ''}
                  onChange={(event) => setForce({ ...force, artist: event.target.value })}
                />
              </Form.Item>
              <Form.Item label={t('专辑（可选）')}>
                <Input
                  allowClear
                  value={force.album}
                  placeholder={forceTarget?.album ?? ''}
                  onChange={(event) => setForce({ ...force, album: event.target.value })}
                />
              </Form.Item>
              <Form.Item label={t('年份（可选）')}>
                <InputNumber
                  min={0}
                  max={9999}
                  value={force.year || null}
                  placeholder={forceTarget?.year ? String(forceTarget.year) : undefined}
                  onChange={(value) => setForce({ ...force, year: Number(value) || 0 })}
                  style={{ width: '100%' }}
                />
              </Form.Item>
            </Form>
            <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
              {t('填写的歌曲名、歌手、专辑、年份会作为清洗和元数据补全依据，并覆盖模型对应字段；留空的字段沿用模型结果。')}
            </Typography.Paragraph>
            <Typography.Paragraph type="secondary" style={{ margin: '8px 0 0' }}>
              {t('点击「预览刮削结果」后会先展示清洗结果和元数据匹配项，确认后才保存到曲库数据库。')}
            </Typography.Paragraph>
          </>
        ) : forcePreview ? (
          <>
            <Flex align="center" justify="space-between" gap={12} wrap style={{ marginBottom: 12 }}>
              <div>
                <Typography.Title level={5} style={{ margin: 0 }}>
                  {t('选择一个刮削结果')}
                </Typography.Title>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('确认后才会保存曲库信息和封面')}
                </Typography.Text>
              </div>
              <Button size="small" onClick={backToForceForm}>
                {t('返回修改')}
              </Button>
            </Flex>
            {forcePreview.candidates.length > 1 && forceChoice === null ? (
              <Alert
                type="warning"
                showIcon
                message={t('返回了多个匹配结果，请手动选择要使用的刮削结果。')}
                style={{ marginBottom: 12 }}
              />
            ) : null}
            {forcePreview.candidates.length === 0 ? (
              <Alert
                type="info"
                showIcon
                message={t('没有匹配的元数据结果，将直接使用模型清洗结果。')}
                style={{ marginBottom: 12 }}
              />
            ) : null}
            <div
              className="clean-preview-grid"
              role="radiogroup"
              aria-label={t('选择一个刮削结果')}
            >
              {forcePreview.candidates.map((candidate, index) => (
                <PreviewCard
                  key={`${candidate.source}:${index}`}
                  selected={forceChoice === index}
                  onSelect={() => setForceChoice(index)}
                  cover={
                    <PreviewCover
                      src={previewCoverSrc(candidate)}
                      fallback={<PictureOutlined />}
                    />
                  }
                  sourceTag={
                    <>
                      <Tag color="blue" style={{ margin: 0 }}>
                        {candidate.sourceLabel || candidate.source}
                      </Tag>
                      {candidate.lyrics ? (
                        <Tag style={{ margin: 0 }}>{t('含歌词')}</Tag>
                      ) : null}
                    </>
                  }
                  title={candidate.title}
                  artist={candidate.artist}
                  meta={[
                    candidate.album,
                    candidate.year ? String(candidate.year) : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                  details={[
                    formatDuration(candidate.duration),
                    candidate.discNumber ? t('碟 {0}', candidate.discNumber) : '',
                    candidate.trackNumber ? t('曲目 {0}', candidate.trackNumber) : '',
                    candidate.albumArtist && candidate.albumArtist !== candidate.artist
                      ? t('专辑艺人: {0}', candidate.albumArtist)
                      : '',
                    candidate.genre,
                    candidate.label,
                    candidate.language,
                    candidate.isrc ? `ISRC ${candidate.isrc}` : '',
                    candidate.upc ? `UPC ${candidate.upc}` : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                />
              ))}
              <PreviewCard
                model
                selected={forceChoice === -1}
                onSelect={() => setForceChoice(-1)}
                cover={<PreviewCover fallback={<RobotOutlined />} />}
                sourceTag={
                  <Tag color="purple" style={{ margin: 0 }}>
                    {t('模型')}
                  </Tag>
                }
                title={forcePreview.model.title}
                artist={forcePreview.model.artist}
                meta={[
                  forcePreview.model.album,
                  forcePreview.model.year ? String(forcePreview.model.year) : '',
                ]
                  .filter(Boolean)
                  .join(' · ')}
              />
            </div>
          </>
        ) : null}
        {forceError ? (
          <Alert type="error" showIcon message={forceError} style={{ marginTop: 12 }} />
        ) : null}
      </Modal>
    </>
  )
}
