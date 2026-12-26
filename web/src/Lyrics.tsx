import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Collapse,
  Descriptions,
  Drawer,
  Flex,
  Form,
  Input,
  Popconfirm,
  Progress,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  type TableColumnsType,
  Tabs,
  Tag,
  Typography,
} from 'antd'
import {
  CopyOutlined,
  HolderOutlined,
  DeleteOutlined,
  EditOutlined,
  FieldTimeOutlined,
  ReloadOutlined,
  SearchOutlined,
  SoundOutlined,
  SyncOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { BatchPlay, localSong, usePlayer, QueueActions } from './player'
import {
  PlayCircleOutlined as ListenIcon,
  PauseCircleOutlined as PauseIcon,
} from '@ant-design/icons'
import { copyText } from './clipboard'
import LyricUpload from './LyricUpload'
import HighPrecisionLyrics from './HighPrecisionLyrics'
import { setQueryParams, useQueryNumber, useQueryParam } from './router'
import { useT } from './i18n'

type LyricRow = {
  id: string
  title: string
  artist: string
  album: string
  duration: number
  source: string
  state: string
  lyricSource: string
  instrumental: boolean
  synced: boolean
  wordSynced?: boolean
  translated: boolean
  bilingual: boolean
  needsTranslation: boolean
  formats: string[]
  locked: boolean
  origin?: string
  authoritative?: boolean
  version?: string
}

type LyricProvider = {
  id: string
  label: string
  kind: string
  enabled: boolean
}

type LyricSettings = {
  auto: boolean
  translate: boolean
  providers: LyricProvider[]
}

type LyricStatus = {
  running: boolean
  scanned: number
  found: number
  missing: number
  failed: number
  translated: number
  translatedTotal?: number
  shared: number
  replaced?: number
  kept?: number
  unsynced?: number
  currentTitle?: string
  currentArtist?: string
  currentPhase?: string
  cooldowns?: Record<string, string>
  counts?: Record<string, number>
  pending?: number
  pendingTranslate?: number
  lastRun?: string
  lastError?: string
}

type LyricList = {
  items: LyricRow[]
  total: number
  page: number
  perPage: number
  counts: Record<string, number>
  settings: LyricSettings
  status: LyricStatus
}

type LyricFilters = {
  q: string
  lyrics: '' | 'yes' | 'no'
  translation: '' | 'translated' | 'pending' | 'none'
  synced: '' | 'yes' | 'no' | 'word' | 'line'
}

const emptyFilters: LyricFilters = { q: '', lyrics: '', translation: '', synced: '' }

type Candidate = {
  words?: import('./PlayerLyrics').WordLine[]
  source: string
  remoteId?: string
  title?: string
  artist?: string
  album?: string
  duration: number
  synced: boolean
  exact: boolean
  content: string
}

type LyricDetail = {
  track: LyricRow
  content: string
  source: string
  synced: boolean
  bilingual?: boolean
  updatedAt?: string
  origin?: string
  authoritative?: boolean
  version?: string
  translationOrigin?: string
  model?: string
  manualBy?: string
  manualAt?: string
}

type LyricVersion = {
  id: string
  trackId: string
  version: string
  content: string
  source: string
  origin: string
  translationOrigin?: string
  model?: string
  manualBy?: string
  note?: string
  createdAt: string
  synced: boolean
  translated: boolean
}

type MatchRecord = {
  id: number
  trackId: string
  title: string
  artist: string
  provider: string
  local: boolean
  source: string
  remoteId: string
  result: string
  durationDiff: number
  detail: string
  createdAt: string
}

type Tab = '' | 'pending' | 'none' | 'missing' | 'done' | 'failed'
type LyricView = 'library' | 'sources' | 'tasks' | 'generate'

const stateColor: Record<string, string> = {
  done: '#3aa76d',
  pending: 'gold',
  none: 'default',
  missing: 'default',
  failed: '#ff6b6b',
}

function formatDuration(seconds: number): string {
  if (!seconds) return '—'
  const m = Math.floor(seconds / 60)
  const s = Math.round(seconds % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

function formatWhen(iso?: string): string {
  if (!iso) return '—'
  const when = new Date(iso)
  if (Number.isNaN(when.getTime())) return '—'
  return when.toLocaleString('zh-CN', { hour12: false })
}

function preview(content: string): string {
  return content
    .split('\n')
    .map((line) => line.replace(/\[[^\]]*\]/g, '').trim())
    .filter((line) => line !== '')
    .slice(0, 3)
    .join('\n')
}

const defaultSettings: LyricSettings = {
  auto: false,
  translate: false,
  providers: [],
}

function enabledFirst<T extends { enabled: boolean }>(list: T[]): T[] {
  return [...list.filter((item) => item.enabled), ...list.filter((item) => !item.enabled)]
}

export default function Lyrics() {
  const t = useT()
  const tabs: { id: Tab; label: string }[] = [
    { id: 'pending', label: t('待补') },
    { id: 'none', label: t('未尝试') },
    { id: 'missing', label: t('未匹配') },
    { id: 'failed', label: t('失败') },
    { id: 'done', label: t('有歌词') },
    { id: '', label: t('全部') },
  ]
  const stateLabel: Record<string, string> = {
    done: t('有歌词'),
    pending: t('待补'),
    none: t('未尝试'),
    missing: t('未匹配'),
    failed: t('失败'),
  }
  const lyricFormatLabel: Record<string, string> = {
    lrc: 'LRC',
    ttml: 'TTML',
    yaml: 'YAML',
    tag: t('内嵌'),
  }
  const matchProviderLabel: Record<string, string> = {
    'lrclib-local': t('本地数据库'),
    share: t('同曲共享'),
  }
  const matchResultLabel: Record<string, string> = {
    matched: t('命中'),
    shared: t('共享'),
    missing: t('未找到'),
    'no-synced': t('保留原歌词'),
    'local-miss': t('本地未命中'),
    failed: t('失败'),
  }
  const sourceLabel: Record<string, string> = {
    manual: t('手动'),
    upload: t('上传'),
    tag: t('内嵌标签'),
    file: t('本地文件'),
    instrumental: t('纯音乐'),
  }
  const originTagLabel: Record<string, string> = {
    manual: t('权威'),
    generated: t('生成'),
    scraped: t('获取'),
  }
  const { message, modal } = App.useApp()
  const [searchForm] = Form.useForm<LyricFilters>()
  const [list, setList] = useState<LyricList | null>(null)
  const { current: activeSong, playing: activePlaying, play: listen } = usePlayer()
  const [picked, setPicked] = useState<string[]>([])
  const selectedSongs = (list?.items ?? []).filter((t) => picked.includes(t.id))
  const [tabParam] = useQueryParam('tab', 'pending')
  const tab: Tab =
    tabParam === 'all'
      ? ''
      : tabs.some((item) => item.id === tabParam)
        ? (tabParam as Tab)
        : 'pending'
  const [viewParam] = useQueryParam('view', 'library')
  const view: LyricView =
    viewParam === 'sources' || viewParam === 'tasks' || viewParam === 'generate' ? viewParam : 'library'
  const [page, setPage] = useQueryNumber('page', 1)
  const [pageSize] = useQueryNumber('pageSize', 20)
  const [filters, setFilters] = useState<LyricFilters>(emptyFilters)
  const [loading, setLoading] = useState(false)
  const [matchesOpen, setMatchesOpen] = useState(true)
  const seq = useRef(0)
  const [settings, setSettings] = useState<LyricSettings | null>(null)
  const [savingSettings, setSavingSettings] = useState(false)
  const [error, setError] = useState('')
  const [progressOpen, setProgressOpen] = useState(false)
  const [dragProvider, setDragProvider] = useState<number | null>(null)
  const [matches, setMatches] = useState<MatchRecord[]>([])
  const [matchesError, setMatchesError] = useState('')

  const [matchTarget, setMatchTarget] = useState<LyricRow | null>(null)
  const [matchForm, setMatchForm] = useState({ title: '', artist: '', album: '', duration: 0 })
  const [candidates, setCandidates] = useState<Candidate[] | null>(null)
  const [searching, setSearching] = useState(false)
  const [searchError, setSearchError] = useState('')
  const [applying, setApplying] = useState('')

  const [editor, setEditor] = useState<{
    row: LyricRow
    content: string
    source: string
    synced: boolean
    bilingual: boolean
    origin?: string
    authoritative?: boolean
    version?: string
    translationOrigin?: string
    model?: string
    manualBy?: string
    manualAt?: string
  } | null>(null)
  const [history, setHistory] = useState<LyricVersion[]>([])
  const [restoring, setRestoring] = useState('')
  const [uploadTarget, setUploadTarget] = useState<LyricRow | null>(null)
  const [content, setContent] = useState('')
  const [saving, setSaving] = useState(false)
  const [loadingEditor, setLoadingEditor] = useState(false)
  const [clearing, setClearing] = useState('')
  const [instrumentalSaving, setInstrumentalSaving] = useState('')

  const status = list?.status
  const running = Boolean(status?.running)

  const loadList = useCallback(async () => {
    const id = ++seq.current
    const q = filters.q.trim()
    setLoading(true)
    try {
      // A pasted track reference is an exact lookup, not a text filter.
      if (/^so-/i.test(q) || /^[a-z0-9]{1,12}:\S/i.test(q)) {
        const detail = await api<LyricDetail>(`/api/admin/lyrics/track?id=${encodeURIComponent(q)}`)
        if (id !== seq.current) return
        setList((prev) => {
          const base: LyricList = prev ?? {
            items: [],
            total: 0,
            page: 1,
            perPage: pageSize,
            counts: {},
            settings: defaultSettings,
            status: {
              running: false,
              scanned: 0,
              found: 0,
              missing: 0,
              failed: 0,
              translated: 0,
              shared: 0,
            },
          }
          return { ...base, items: [detail.track], total: 1, page: 1, perPage: pageSize }
        })
        setError('')
        return
      }

      const sp = new URLSearchParams({ page: String(page), perPage: String(pageSize) })
      if (tab) sp.set('state', tab)
      if (q) sp.set('q', q)
      if (filters.lyrics) sp.set('lyrics', filters.lyrics)
      if (filters.translation) sp.set('translation', filters.translation)
      if (filters.synced) sp.set('synced', filters.synced)
      const next = await api<LyricList>(`/api/admin/lyrics?${sp.toString()}`)
      if (id !== seq.current) return
      if (next.items.length === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setList(next)
      setSettings(next.settings)
      setError('')
    } catch (err) {
      if (id === seq.current) {
        setError(err instanceof ApiError ? err.message : t('无法读取歌词列表'))
      }
    } finally {
      if (id === seq.current) setLoading(false)
    }
  }, [page, pageSize, tab, filters])

  useEffect(() => {
    void loadList()
  }, [loadList])

  const loadRef = useRef(loadList)
  useEffect(() => {
    loadRef.current = loadList
  }, [loadList])

  // Clicking a title copies the track id (so-… or prefix:id) for use in API
  // calls and search.
  const copyID = async (id: string) => {
    await copyText(id)
    message.success(t('已复制 {0}', id))
  }

  const loadMatches = useCallback(async () => {
    try {
      setMatches(await api<MatchRecord[]>('/api/admin/lyrics/matches?limit=100'))
      setMatchesError('')
    } catch (err) {
      setMatchesError(err instanceof ApiError ? err.message : t('无法读取匹配记录'))
    }
  }, [])

  useEffect(() => {
    void loadMatches()
    const timer = window.setInterval(() => void loadMatches(), 10000)
    return () => window.clearInterval(timer)
  }, [loadMatches])

  // Live progress over SSE; the rows are reloaded when a run starts or ends.
  useEffect(() => {
    let wasRunning = false
    const source = new EventSource('/api/admin/lyrics/events')
    source.onmessage = (event) => {
      let next: LyricStatus
      try {
        next = JSON.parse(event.data) as LyricStatus
      } catch {
        return
      }
      setList((prev) =>
        prev ? { ...prev, status: next, counts: next.counts ?? prev.counts } : prev,
      )
      if (next.running && !wasRunning) setProgressOpen(true)
      if (!next.running && wasRunning) void loadRef.current()
      wasRunning = next.running
    }
    return () => source.close()
  }, [])

  const startBackfill = async () => {
    setError('')
    try {
      const started = await api<LyricStatus>('/api/admin/lyrics/backfill', {
        method: 'POST',
        body: JSON.stringify({ retryMissing: tab === 'missing' }),
      })
      message.success(
        started.running ? t('补全任务已开始,可在下方查看进度') : t('已有任务在运行,请稍候'),
      )
      setProgressOpen(true)
      void loadList()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法启动补全'))
    }
  }

  const startSyncedRefetch = () => {
    modal.confirm({
      title: t('补全歌词时间轴'),
      content: t(
        '将重新匹配 {0} 首没有时间轴的歌词。只有拿到带时间轴的歌词才会替换，拿不到就保留原来的歌词。',
        status?.unsynced ?? 0,
      ),
      okText: t('开始'),
      cancelText: t('取消'),
      onOk: async () => {
        setError('')
        try {
          const started = await api<LyricStatus>('/api/admin/lyrics/synced', {
            method: 'POST',
            body: '{}',
          })
          message.success(
            started.running ? t('时间轴补全已开始，可在补全进度查看') : t('已有任务在运行，请稍候'),
          )
          setProgressOpen(true)
          void loadList()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : t('无法启动时间轴补全'))
        }
      },
    })
  }

  const saveSettings = async (next: LyricSettings) => {
    setSavingSettings(true)
    setError('')
    try {
      const saved = await api<LyricSettings>('/api/admin/lyrics/settings', {
        method: 'POST',
        body: JSON.stringify(next),
      })
      setSettings(saved)
      message.success(t('歌词设置已保存'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存设置失败'))
    } finally {
      setSavingSettings(false)
    }
  }

  const saveProviders = (providers: LyricProvider[]) => {
    if (!settings) return
    void saveSettings({ ...settings, providers })
  }

  const toggleProvider = (id: string, enabled: boolean) => {
    if (!settings) return
    saveProviders(enabledFirst(settings.providers.map((p) => (p.id === id ? { ...p, enabled } : p))))
  }

  const moveProvider = (from: number, to: number) => {
    if (!settings || from === to) return
    const ordered = enabledFirst(settings.providers)
    const enabled = ordered.filter((p) => p.enabled)
    if (from < 0 || to < 0 || from >= enabled.length || to >= enabled.length) return
    const [moved] = enabled.splice(from, 1)
    enabled.splice(to, 0, moved)
    saveProviders([...enabled, ...ordered.filter((p) => !p.enabled)])
  }

  const orderedProviders = settings ? enabledFirst(settings.providers) : []

  const openMatch = (row: LyricRow) => {
    setMatchTarget(row)
    setMatchForm({ title: row.title, artist: row.artist, album: row.album, duration: row.duration })
    setCandidates(null)
    setSearchError('')
    void runSearch(row, {
      title: row.title,
      artist: row.artist,
      album: row.album,
      duration: row.duration,
    })
  }

  const runSearch = async (row: LyricRow, form = matchForm) => {
    setSearching(true)
    setSearchError('')
    try {
      const res = await api<{ items: Candidate[]; error?: string }>('/api/admin/lyrics/search', {
        method: 'POST',
        body: JSON.stringify({
          trackId: row.id,
          title: form.title,
          artist: form.artist,
          album: form.album,
          duration: form.duration,
          limit: 8,
        }),
      })
      setCandidates(res.items)
      if (res.error) setSearchError(res.error)
    } catch (err) {
      setSearchError(err instanceof ApiError ? err.message : t('搜索失败'))
      setCandidates([])
    } finally {
      setSearching(false)
    }
  }

  const applyCandidate = async (candidate: Candidate) => {
    if (!matchTarget) return
    setApplying(candidate.source + ':' + (candidate.remoteId ?? ''))
    setError('')
    try {
      await api(`/api/admin/lyrics/track?id=${encodeURIComponent(matchTarget.id)}`, {
        method: 'POST',
        body: JSON.stringify({
          source: candidate.source,
          remoteId: candidate.remoteId ?? '',
          content: candidate.content,
          words: candidate.words,
        }),
      })
      message.success(
        t(
          '已保存歌词: {0} · {1}({2})',
          matchTarget.artist,
          matchTarget.title,
          sourceLabel[candidate.source] ?? candidate.source,
        ),
      )
      setMatchTarget(null)
      setCandidates(null)
      void loadList()
    } catch (err) {
      setSearchError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setApplying('')
    }
  }

  const openEditor = async (row: LyricRow) => {
    setEditor({ row, content: '', source: '', synced: false, bilingual: false })
    setHistory([])
    setContent('')
    setLoadingEditor(true)
    setError('')
    try {
      const [detail, versions] = await Promise.all([
        api<LyricDetail>(`/api/admin/lyrics/track?id=${encodeURIComponent(row.id)}`),
        api<{ versions: LyricVersion[] }>(
          `/api/admin/lyrics/history?trackId=${encodeURIComponent(row.id)}`,
        ).catch(() => ({ versions: [] as LyricVersion[] })),
      ])
      setContent(detail.content)
      setHistory(versions.versions ?? [])
      setEditor({
        row,
        content: detail.content,
        source: detail.source,
        synced: detail.synced,
        bilingual: Boolean(detail.bilingual),
        origin: detail.origin,
        authoritative: detail.authoritative,
        version: detail.version,
        translationOrigin: detail.translationOrigin,
        model: detail.model,
        manualBy: detail.manualBy,
        manualAt: detail.manualAt,
      })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取歌词'))
      setEditor(null)
    } finally {
      setLoadingEditor(false)
    }
  }

  const restoreHistory = async (versionId: string) => {
    if (!editor) return
    setRestoring(versionId)
    setError('')
    try {
      await api('/api/admin/lyrics/history/restore', {
        method: 'POST',
        body: JSON.stringify({ trackId: editor.row.id, versionId }),
      })
      message.success(t('已恢复历史版本'))
      const row = editor.row
      await openEditor(row)
      void loadList()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('恢复失败'))
    } finally {
      setRestoring('')
    }
  }

  const saveEditor = async () => {
    if (!editor) return
    const text = content.trim()
    if (!text) {
      setError(t('歌词内容为空'))
      return
    }
    setSaving(true)
    setError('')
    try {
      await api(`/api/admin/lyrics/track?id=${encodeURIComponent(editor.row.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ content: text }),
      })
      message.success(t('已保存手动歌词: {0} · {1}', editor.row.artist, editor.row.title))
      setEditor(null)
      void loadList()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const setInstrumental = async (row: LyricRow, next: boolean) => {
    setInstrumentalSaving(row.id)
    setError('')
    try {
      await api('/api/admin/lyrics/instrumental', {
        method: 'POST',
        body: JSON.stringify({
          trackId: row.id,
          decision: next ? 'instrumental' : 'not_instrumental',
          apply: true,
        }),
      })
      message.success(
        next
          ? t('已标记为纯音乐: {0} · {1}', row.artist, row.title)
          : t('已取消纯音乐: {0} · {1}', row.artist, row.title),
      )
      void loadList()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setInstrumentalSaving('')
    }
  }

  const clearLyrics = (row: LyricRow) => {
    modal.confirm({
      title: t('清除歌词'),
      content: t(
        '清除「{0}」的歌词？同名的歌词文件(.lrc/.ttml/.yaml)也会删除。',
        row.title,
      ),
      okText: t('清除'),
      cancelText: t('取消'),
      okButtonProps: { danger: true },
      onOk: async () => {
        setClearing(row.id)
        setError('')
        try {
          await api(`/api/admin/lyrics/track?id=${encodeURIComponent(row.id)}`, {
            method: 'DELETE',
          })
          message.success(t('已清除歌词: {0} · {1}', row.artist, row.title))
          void loadList()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : t('清除失败'))
        } finally {
          setClearing('')
        }
      },
    })
  }

  const counts = list?.counts ?? {}
  const cooldowns = list?.status.cooldowns ?? {}
  const cooldownNames = Object.keys(cooldowns)
  const totalAll = tabs
    .filter((item) => item.id !== '')
    .reduce((sum, item) => sum + (counts[item.id] ?? 0), 0)

  const translatedDone = status?.translatedTotal ?? 0
  const translatedPending = status?.pendingTranslate ?? 0
  const translatePercent = Math.round(
    (translatedDone / Math.max(translatedDone + translatedPending, 1)) * 100,
  )
  const tabItems = tabs.map((item) => {
    const n = item.id === '' ? totalAll : (counts[item.id] ?? 0)
    return { key: item.id || 'all', label: n > 0 ? `${item.label} ${n}` : item.label }
  })

  const columns: TableColumnsType<LyricRow> = [
    {
      title: t('播放'),
      key: 'play',
      width: 78,
      render: (_, song) => (
        <>
          <Button
            type="text"
            size="small"
            shape="circle"
            aria-label={t('播放 {0}', song.title)}
            icon={activePlaying && activeSong?.id === song.id ? <PauseIcon /> : <ListenIcon />}
            onClick={() => void listen(localSong(song), list?.items.map(localSong))}
          />
          <QueueActions song={localSong(song)} />
        </>
      ),
    },
    {
      title: t('歌名'),
      dataIndex: 'title',
      width: 200,
      ellipsis: true,
      render: (_, row) => (
        <Button
          type="link"
          size="small"
          icon={<CopyOutlined />}
          title={t('点击复制 ID：{0}', row.id)}
          onClick={() => void copyID(row.id)}
          style={{ padding: 0 }}
        >
          <span className="ellipsis" style={{ display: 'inline-block', maxWidth: 170 }}>
            {row.title}
          </span>
        </Button>
      ),
    },
    {
      title: t('艺人'),
      dataIndex: 'artist',
      width: 120,
      ellipsis: true,
      render: (_, row) => row.artist || '—',
    },
    {
      title: t('专辑'),
      dataIndex: 'album',
      width: 130,
      ellipsis: true,
      render: (_, row) => row.album || '—',
    },
    {
      title: t('时长'),
      dataIndex: 'duration',
      width: 70,
      align: 'right',
      render: (_, row) => formatDuration(row.duration),
    },
    {
      title: t('状态'),
      key: 'state',
      width: 170,
      render: (_, row) => (
        <Space size={4} wrap>
          <Tag color={stateColor[row.state] ?? 'default'}>{stateLabel[row.state] ?? row.state}</Tag>
          {row.state === 'done' ? (
            <Tag
              color={
                row.bilingual
                  ? '#3aa76d'
                  : row.translated || !row.needsTranslation
                    ? 'default'
                    : 'gold'
              }
            >
              {row.bilingual
                ? t('有翻译')
                : row.translated || !row.needsTranslation
                  ? t('无需翻译')
                  : t('待翻译')}
            </Tag>
          ) : null}
        </Space>
      ),
    },
    {
      title: t('歌词来源'),
      key: 'lyricSource',
      width: 130,
      render: (_, row) => (
        <Space size={4} wrap>
          {row.origin ? (
            <Tag color={row.origin === 'manual' ? 'green' : row.origin === 'generated' ? 'blue' : undefined}>
              {originTagLabel[row.origin] ?? row.origin}
            </Tag>
          ) : row.authoritative ? (
            <Tag color="green">{t('权威')}</Tag>
          ) : null}
          <Typography.Text type="secondary">
            {row.lyricSource
              ? (sourceLabel[row.lyricSource] ?? row.lyricSource)
              : (sourceLabel[row.source] ?? row.source ?? '—')}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('格式'),
      key: 'formats',
      width: 130,
      render: (_, row) => {
        const plain = row.state === 'done' && !row.synced
        const formats = row.formats ?? []
        if (!plain && formats.length === 0) return '—'
        return (
          <Space size={4} wrap>
            {plain ? <Tag color="gold">{t('无时间轴')}</Tag> : null}
            {row.synced && (
              <Tag color={row.wordSynced ? 'cyan' : undefined}>
                {row.wordSynced ? t('逐字') : t('逐行')}
              </Tag>
            )}
            {formats.map((format) => (
              <Tag key={format}>{lyricFormatLabel[format] ?? format}</Tag>
            ))}
          </Space>
        )
      },
    },
    {
      title: t('操作'),
      key: 'actions',
      width: 205,
      align: 'right',
      fixed: 'right',
      render: (_, row) => (
        <Space size={6}>
          <Button
            size="small"
            icon={<SearchOutlined />}
            title={t('手动匹配')}
            aria-label={t('匹配')}
            onClick={() => openMatch(row)}
          />
          <Button
            size="small"
            icon={<UploadOutlined />}
            title={t('上传高精度歌词')}
            aria-label={t('上传高精度歌词')}
            onClick={() => setUploadTarget(row)}
          />
          <Button
            size="small"
            icon={<EditOutlined />}
            title={t('编辑歌词')}
            aria-label={t('编辑')}
            onClick={() => void openEditor(row)}
          />
          <Popconfirm
            title={row.instrumental ? t('取消纯音乐') : t('标记为纯音乐')}
            description={
              row.instrumental
                ? t('将清除纯音乐歌词，恢复普通歌词匹配。')
                : t('将歌词替换为纯音乐提示，并禁止高精度歌词请求。')
            }
            okText={row.instrumental ? t('取消纯音乐') : t('标记为纯音乐')}
            cancelText={t('取消')}
            onConfirm={() => void setInstrumental(row, !row.instrumental)}
          >
            <Button
              size="small"
              type={row.instrumental ? 'primary' : 'default'}
              icon={<SoundOutlined />}
              title={row.instrumental ? t('取消纯音乐') : t('标记为纯音乐')}
              aria-label={row.instrumental ? t('取消纯音乐') : t('标记为纯音乐')}
              loading={instrumentalSaving === row.id}
            />
          </Popconfirm>
          <Popconfirm
            title={t('清除「{0}」的歌词?', row.title)}
            description={t('同名的歌词文件(.lrc/.ttml/.yaml)也会删除。')}
            okText={t('清除')}
            cancelText={t('取消')}
            okButtonProps={{ danger: true }}
            disabled={row.state !== 'done'}
            onConfirm={() => void clearLyrics(row)}
          >
            <Button
              size="small"
              danger
              icon={<DeleteOutlined />}
              title={t('清除歌词')}
              aria-label={t('清除')}
              disabled={row.state !== 'done'}
              loading={clearing === row.id}
            />
          </Popconfirm>
        </Space>
      ),
    },
  ]

  const matchColumns: TableColumnsType<MatchRecord> = [
    {
      title: t('时间'),
      dataIndex: 'createdAt',
      width: 170,
      render: (_, record) => (
        <Typography.Text type="secondary">{formatWhen(record.createdAt)}</Typography.Text>
      ),
    },
    {
      title: t('曲目'),
      key: 'track',
      render: (_, record) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Typography.Text strong>{record.title || record.trackId}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {record.artist || t('未知艺人')}
            {record.source ? ` · ${sourceLabel[record.source] ?? record.source}` : ''}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('来源'),
      key: 'provider',
      width: 130,
      render: (_, record) =>
        record.provider ? (
          <Tag>{matchProviderLabel[record.provider] ?? record.provider}</Tag>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        ),
    },
    {
      title: t('结果'),
      key: 'result',
      width: 100,
      render: (_, record) => (
        <Tag
          color={
            record.result === 'matched' || record.result === 'shared'
              ? '#3aa76d'
              : record.result === 'failed'
                ? '#ff6b6b'
                : 'default'
          }
          title={record.detail || undefined}
        >
          {matchResultLabel[record.result] ?? record.result}
        </Tag>
      ),
    },
    {
      title: t('时长差'),
      dataIndex: 'durationDiff',
      width: 90,
      align: 'right',
      render: (_, record) => (
        <Typography.Text type="secondary">
          {record.durationDiff > 0 ? `${record.durationDiff}s` : '—'}
        </Typography.Text>
      ),
    },
  ]

  return (
    <>
      <Card size="small" style={{ marginBottom: 16 }} styles={{ body: { padding: '0 16px' } }}>
        <Tabs
          activeKey={view}
          onChange={(key) => setQueryParams({ view: key === 'library' ? null : key })}
          items={[
            { key: 'library', label: t('歌词曲目') },
            { key: 'sources', label: t('歌词来源与设置') },
            { key: 'tasks', label: t('补全任务') },
            { key: 'generate', label: t('高精度歌词') },
          ]}
          tabBarStyle={{ marginBottom: 0 }}
        />
      </Card>

      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} /> : null}

      {view === 'library' ? (
        <Card title={t('歌词曲目')}>
          <Tabs
            activeKey={tab || 'all'}
            onChange={(key) => {
              setQueryParams({ tab: key, page: null })
            }}
            items={tabItems}
            tabBarExtraContent={
              <Button icon={<ReloadOutlined />} onClick={() => void loadList()} loading={loading}>
                {t('刷新')}
              </Button>
            }
          />

          <Form<LyricFilters>
            form={searchForm}
            layout="inline"
            initialValues={{ q: '' }}
            onFinish={(values) => {
              setFilters({
                q: String(values.q ?? '').trim(),
                lyrics: values.lyrics ?? '',
                translation: values.translation ?? '',
                synced: values.synced ?? '',
              })
              setPage(1)
            }}
            style={{ margin: '4px 0 16px', rowGap: 10 }}
          >
            <Form.Item name="q" label={t('关键词')}>
              <Input
                allowClear
                placeholder={t('搜索歌名 / 艺人 / 专辑,或粘贴曲目 ID')}
                style={{ width: 'min(300px, calc(100vw - 150px))' }}
              />
            </Form.Item>
            <Form.Item name="lyrics" label={t('歌词')}>
              <Select
                allowClear
                placeholder={t('全部')}
                style={{ width: 120 }}
                options={[
                  { value: 'yes', label: t('有歌词') },
                  { value: 'no', label: t('无歌词') },
                ]}
              />
            </Form.Item>
            <Form.Item name="translation" label={t('翻译')}>
              <Select
                allowClear
                placeholder={t('全部')}
                style={{ width: 130 }}
                options={[
                  { value: 'translated', label: t('已翻译') },
                  { value: 'pending', label: t('待翻译') },
                  { value: 'none', label: t('无需翻译') },
                ]}
              />
            </Form.Item>
            <Form.Item name="synced" label={t('时间轴')}>
              <Select
                allowClear
                placeholder={t('全部')}
                style={{ width: 120 }}
                options={[
                  { value: 'yes', label: t('有时间轴') },
                  { value: 'word', label: t('逐字 {0}', counts.word || 0) },
                  { value: 'line', label: t('仅逐行') },
                  { value: 'no', label: t('无时间轴') },
                ]}
              />
            </Form.Item>
            <Form.Item>
              <Space>
                <Button type="primary" htmlType="submit">
                  {t('查询')}
                </Button>
                <Button
                  onClick={() => {
                    searchForm.resetFields()
                    setFilters(emptyFilters)
                    setPage(1)
                  }}
                >
                  {t('重置')}
                </Button>
              </Space>
            </Form.Item>
          </Form>

          <BatchPlay
            songs={(selectedSongs.length ? selectedSongs : (list?.items ?? [])).map(localSong)}
            label={selectedSongs.length ? t('播放本页所选') : t('播放本页')}
          />
          <Table<LyricRow>
            rowSelection={{
              selectedRowKeys: selectedSongs.map((t) => t.id),
              onChange: (keys) => setPicked(keys.map(String)),
            }}
            rowKey="id"
            dataSource={list?.items ?? []}
            columns={columns}
            loading={loading}
            size="small"
            scroll={{ x: 1085 }}
            pagination={{
              current: page,
              pageSize,
              total: list?.total ?? 0,
              showSizeChanger: true,
              pageSizeOptions: [20, 50, 100],
              onChange: (nextPage, nextSize) => {
                setQueryParams({
                  page: nextPage === 1 ? null : nextPage,
                  pageSize: nextSize === 20 ? null : nextSize,
                })
              },
            }}
            locale={{
              emptyText:
                filters.q || filters.lyrics || filters.translation || filters.synced
                  ? t('没有匹配的曲目')
                  : t('没有符合条件的曲目'),
            }}
          />
        </Card>
      ) : null}

      {view === 'sources' ? (
        <>
          <Card title={t('歌词设置')} style={{ marginBottom: 16 }}>
            <Flex gap={24} wrap align="flex-start">
              <div style={{ flex: '1 1 280px', minWidth: 260 }}>
                <Typography.Title level={5} style={{ marginTop: 0 }}>
                  {t('自动任务')}
                </Typography.Title>
                {settings ? (
                  <Flex vertical gap={12}>
                    <Flex justify="space-between" align="center" gap={12}>
                      <div>
                        <Typography.Text>{t('下载后自动补全')}</Typography.Text>
                        <Typography.Paragraph type="secondary" style={{ margin: '2px 0 0', fontSize: 12 }}>
                          {t('新歌入库后自动匹配歌词并补全时间轴')}
                        </Typography.Paragraph>
                      </div>
                      <Switch
                        checked={settings.auto}
                        disabled={savingSettings}
                        onChange={(checked) => void saveSettings({ ...settings, auto: checked })}
                      />
                    </Flex>
                    <Flex justify="space-between" align="center" gap={12}>
                      <div>
                        <Typography.Text>{t('外文自动翻译')}</Typography.Text>
                        <Typography.Paragraph type="secondary" style={{ margin: '2px 0 0', fontSize: 12 }}>
                          {t('使用配置的模型把外文歌词翻译为双语')}
                        </Typography.Paragraph>
                      </div>
                      <Switch
                        checked={settings.translate}
                        disabled={savingSettings}
                        onChange={(checked) => void saveSettings({ ...settings, translate: checked })}
                      />
                    </Flex>
                  </Flex>
                ) : (
                  <Typography.Text type="secondary">{t('加载中…')}</Typography.Text>
                )}
              </div>

              <div style={{ flex: '2 1 420px', minWidth: 280 }}>
                <Flex justify="space-between" align="center" wrap gap={8}>
                  <Typography.Title level={5} style={{ marginTop: 0 }}>
                    {t('歌词来源优先级')}
                  </Typography.Title>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {t('按从上到下顺序依次匹配，关闭的来源会被跳过')}
                  </Typography.Text>
                </Flex>
                <Flex vertical gap={8}>
                  {orderedProviders.map((provider, index) => (
                    <Flex key={provider.id} align="center" gap={10}>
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
                        {provider.enabled ? index + 1 : ''}
                      </div>
                      <Flex
                        draggable={provider.enabled && !savingSettings}
                        onDragStart={(event) => {
                          if (!provider.enabled) return
                          setDragProvider(index)
                          event.dataTransfer.effectAllowed = 'move'
                        }}
                        onDragOver={(event) => {
                          if (dragProvider !== null && provider.enabled) event.preventDefault()
                        }}
                        onDrop={(event) => {
                          if (dragProvider === null || !provider.enabled) return
                          event.preventDefault()
                          moveProvider(dragProvider, index)
                          setDragProvider(null)
                        }}
                        onDragEnd={() => setDragProvider(null)}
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
                          opacity: provider.enabled ? 1 : 0.55,
                          cursor: provider.enabled ? 'grab' : 'default',
                        }}
                      >
                        <Space wrap>
                          {provider.enabled ? (
                            <HolderOutlined style={{ color: 'var(--dim)' }} />
                          ) : null}
                          {provider.enabled ? null : <Tag>{t('已关闭')}</Tag>}
                          <Typography.Text strong>{provider.label || provider.id}</Typography.Text>
                          <Tag>{provider.kind === 'local' ? t('本地数据库') : t('插件')}</Tag>
                        </Space>
                        <Space size={4}>
                          <Switch
                            checked={provider.enabled}
                            disabled={savingSettings}
                            onChange={(checked) => toggleProvider(provider.id, checked)}
                          />
                        </Space>
                      </Flex>
                    </Flex>
                  ))}
                  {settings && settings.providers.length === 0 ? (
                    <Alert
                      type="info"
                      showIcon
                      message={t('还没有可用的歌词来源，请先在「插件」页添加实现了 lyrics.search 的插件（或放置本地 LRCLIB dump）')}
                    />
                  ) : null}
                </Flex>
              </div>
            </Flex>
          </Card>

          {cooldownNames.length > 0 ? (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 12 }}
              message={t(
                '歌词来源限流冷却中: {0} 后自动恢复;也可以在歌词设置里调整来源顺序或关闭它。',
                cooldownNames
                  .map(
                    (name) =>
                      `${sourceLabel[name] ?? name} ${new Date(cooldowns[name]).toLocaleTimeString(
                        'zh-CN',
                        {
                          hour: '2-digit',
                          minute: '2-digit',
                        },
                      )}`,
                  )
                  .join(t('、')),
              )}
            />
          ) : null}
        </>
      ) : null}

      {view === 'tasks' ? (
        <>
          <Card title={t('补全任务')} style={{ marginBottom: 16 }}>
            <Space wrap>
              <Button
                type="primary"
                icon={<SyncOutlined />}
                loading={running}
                onClick={() => void startBackfill()}
              >
                {running ? t('补全中…') : t('开始补全')}
              </Button>
              <Button icon={<FieldTimeOutlined />} disabled={running} onClick={startSyncedRefetch}>
                {t('补全时间轴')}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => void loadMatches()} loading={loading}>
                {t('刷新')}
              </Button>
            </Space>
            <Typography.Paragraph type="secondary" style={{ margin: '10px 0 0' }}>
              {t('补全会按设定顺序依次匹配歌词来源，并处理外文翻译。')}
            </Typography.Paragraph>
          </Card>
          <Card title={t('补全进度')} style={{ marginBottom: 16 }}>
                  <Collapse
                    activeKey={progressOpen ? ['progress'] : []}
                    onChange={(keys) => setProgressOpen(keys.includes('progress'))}
                    items={[
                      {
                        key: 'progress',
                        label: (
                          <Space wrap>
                            <span>{t('补全进度')}</span>
                            {running ? (
                              <Typography.Text type="success">{t('· 进行中')}</Typography.Text>
                            ) : (
                              <Typography.Text type="secondary">{t('· 空闲')}</Typography.Text>
                            )}
                            {status?.lastRun ? (
                              <Typography.Text type="secondary">
                                {t('· 上次 {0}', formatWhen(status.lastRun))}
                              </Typography.Text>
                            ) : null}
                          </Space>
                        ),
                        children: status ? (
                          <Flex vertical gap={10}>
                            {running && status.currentTitle ? (
                              <Typography.Text>
                                {t('正在处理:')} <strong>{status.currentTitle}</strong>
                                {status.currentArtist ? (
                                  <Typography.Text type="secondary"> · {status.currentArtist}</Typography.Text>
                                ) : null}
                                <Typography.Text type="secondary">
                                  {' · '}
                                  {status.currentPhase === 'translate'
                                    ? t('翻译')
                                    : status.currentPhase === 'share'
                                      ? t('同曲共享')
                                      : status.currentPhase === 'words'
                                        ? t('补逐字歌词')
                                        : status.currentPhase === 'resync'
                                          ? t('补时间轴')
                                          : t('匹配')}
                                </Typography.Text>
                              </Typography.Text>
                            ) : null}
                            <Descriptions
                              column={{ xs: 2, sm: 3, lg: 7 }}
                              size="small"
                              items={[
                                { key: 'scanned', label: t('本轮已处理'), children: status.scanned },
                                { key: 'pending', label: t('队列剩余'), children: status.pending ?? 0 },
                                { key: 'found', label: t('命中'), children: status.found },
                                { key: 'shared', label: t('同曲共享'), children: status.shared },
                                { key: 'replaced', label: t('补全时间轴'), children: status.replaced ?? 0 },
                                { key: 'kept', label: t('保留原歌词'), children: status.kept ?? 0 },
                                { key: 'translated', label: t('翻译'), children: status.translated },
                                { key: 'missing', label: t('未匹配'), children: status.missing },
                                { key: 'failed', label: t('失败'), children: status.failed },
                              ]}
                            />
                            <Space wrap>
                              <Typography.Text type="secondary">{t('翻译判定')}</Typography.Text>
                              <Progress percent={translatePercent} size="small" style={{ width: 180, margin: 0 }} />
                              <Typography.Text type="secondary">
                                {t('已判定 {0} · 待判定 {1}', translatedDone, translatedPending)}
                              </Typography.Text>
                            </Space>
                            {status.lastError ? (
                              <Alert type="error" showIcon message={t('上次错误: {0}', status.lastError)} />
                            ) : null}
                            <Typography.Text type="secondary">
                              {t('后台每 4 分钟跑一轮:先补歌词,再处理外文翻译;05:00 再补一轮。点「开始补全」可立即执行。')}
                            </Typography.Text>
                          </Flex>
                        ) : null,
                      },
                    ]}
                  />
          </Card>
              <Collapse
                style={{ marginTop: 16 }}
                activeKey={matchesOpen ? ['matches'] : []}
                onChange={(keys) => setMatchesOpen(keys.includes('matches'))}
                items={[
                  {
                    key: 'matches',
                    label: (
                      <Space>
                        {t('匹配记录')}
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {t('最近 100 次 · 每 10 秒刷新')}
                        </Typography.Text>
                      </Space>
                    ),
                    children: (
                      <Flex vertical gap={8}>
                        <Flex justify="space-between" align="center" wrap gap={8}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {t('区分本地 dump / 插件 / 同曲共享。')}
                          </Typography.Text>
                          <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadMatches()}>
                            {t('刷新')}
                          </Button>
                        </Flex>
                        {matchesError ? <Alert type="error" showIcon message={matchesError} /> : null}
                        <div style={{ maxHeight: 420, overflowY: 'auto' }}>
                          <Table<MatchRecord>
                            rowKey="id"
                            columns={matchColumns}
                            dataSource={matches}
                            pagination={false}
                            size="small"
                            scroll={{ x: 700 }}
                          />
                        </div>
                      </Flex>
                    ),
                  },
                ]}
              />
        </>
      ) : null}

      {view === 'generate' ? (
        <Card title={t('高精度歌词')}>
              <HighPrecisionLyrics onChanged={() => void loadList()} />
        </Card>
      ) : null}

      <Drawer
        title={t('手动匹配歌词')}
        open={Boolean(matchTarget)}
        onClose={() => {
          if (!applying) setMatchTarget(null)
        }}
        size={640}
        mask={false}
        zIndex={20}
        destroyOnHidden
        styles={{ body: { paddingBottom: 76 } }}
        extra={
          <Space>
            <Button onClick={() => setMatchTarget(null)} disabled={Boolean(applying)}>
              {t('关闭')}
            </Button>
            <Button
              type="primary"
              icon={<SearchOutlined />}
              loading={searching}
              onClick={() => {
                if (matchTarget) void runSearch(matchTarget)
              }}
            >
              {t('搜索歌词')}
            </Button>
          </Space>
        }
      >
        {matchTarget ? (
          <>
            <Typography.Paragraph type="secondary">
              {t('当前曲目:')} {matchTarget.artist || t('未知艺人')} · {matchTarget.title}(
              {formatDuration(matchTarget.duration)})
              {matchTarget.state === 'done'
                ? matchTarget.synced
                  ? t(' · 当前歌词有时间轴')
                  : t(' · 当前歌词无时间轴')
                : ''}
            </Typography.Paragraph>
            <Flex gap={8} wrap style={{ marginBottom: 12 }}>
              <Input
                addonBefore={t('歌名')}
                value={matchForm.title}
                onChange={(event) => setMatchForm({ ...matchForm, title: event.target.value })}
                style={{ flex: '1 1 220px' }}
              />
              <Input
                addonBefore={t('艺人')}
                value={matchForm.artist}
                onChange={(event) => setMatchForm({ ...matchForm, artist: event.target.value })}
                style={{ flex: '1 1 180px' }}
              />
              <Input
                addonBefore={t('专辑')}
                value={matchForm.album}
                onChange={(event) => setMatchForm({ ...matchForm, album: event.target.value })}
                style={{ flex: '1 1 200px' }}
              />
            </Flex>

            {searchError ? (
              <Alert type="error" showIcon message={searchError} style={{ marginBottom: 10 }} />
            ) : null}
            {!searching && candidates && candidates.length === 0 && !searchError ? (
              <Typography.Text type="secondary">
                {t('没有找到候选歌词,可以调整歌名或艺人后再试。')}
              </Typography.Text>
            ) : null}
            {candidates && candidates.length > 0 ? (
              <Flex vertical gap={10} style={{ maxHeight: '60vh', overflowY: 'auto' }}>
                {candidates.map((candidate) => {
                  const key = candidate.source + ':' + (candidate.remoteId ?? '')
                  return (
                    <Card key={key} size="small">
                      <Flex justify="space-between" align="center" gap={8} wrap>
                        <Space wrap>
                          <Tag>{sourceLabel[candidate.source] ?? candidate.source}</Tag>
                          <Typography.Text strong>{candidate.title || '—'}</Typography.Text>
                          {candidate.artist ? (
                            <Typography.Text type="secondary">· {candidate.artist}</Typography.Text>
                          ) : null}
                        </Space>
                        <Typography.Text type="secondary">
                          {formatDuration(candidate.duration)}
                          {matchForm.duration > 0
                            ? ` · Δ${Math.abs(candidate.duration - matchForm.duration)}s`
                            : ''}
                        </Typography.Text>
                      </Flex>
                      <Space wrap size={8} style={{ margin: '8px 0' }}>
                        <Tag color={candidate.exact ? '#3aa76d' : 'default'}>
                          {candidate.exact ? t('时长匹配') : t('时长不符')}
                        </Tag>
                        <Tag color={candidate.synced ? '#3aa76d' : 'gold'}>
                          {candidate.synced ? t('有时间轴') : t('无时间轴')}
                        </Tag>
                        {candidate.album ? (
                          <Typography.Text type="secondary">{candidate.album}</Typography.Text>
                        ) : null}
                      </Space>
                      <Typography.Paragraph
                        type="secondary"
                        style={{
                          margin: '0 0 8px',
                          fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace',
                          fontSize: 12,
                          whiteSpace: 'pre-wrap',
                        }}
                      >
                        {preview(candidate.content)}
                      </Typography.Paragraph>
                      <Button
                        type="primary"
                        size="small"
                        loading={applying === key}
                        onClick={() => void applyCandidate(candidate)}
                      >
                        {t('应用')}
                      </Button>
                    </Card>
                  )
                })}
              </Flex>
            ) : null}
          </>
        ) : null}
      </Drawer>

      <Drawer
        title={t('编辑歌词')}
        open={Boolean(editor)}
        onClose={() => {
          if (!saving) setEditor(null)
        }}
        size={560}
        mask={false}
        zIndex={20}
        destroyOnHidden
        styles={{ body: { paddingBottom: 76 } }}
        extra={
          <Space>
            <Button onClick={() => setEditor(null)} disabled={saving}>
              {t('取消')}
            </Button>
            <Button type="primary" loading={saving} onClick={() => void saveEditor()}>
              {t('保存')}
            </Button>
          </Space>
        }
      >
        {editor ? (
          <>
            <Typography.Paragraph type="secondary">
              {editor.row.artist || t('未知艺人')} · {editor.row.title}
              {editor.source
                ? t(' · 当前来源: {0}', sourceLabel[editor.source] ?? editor.source)
                : ''}
              {editor.origin
                ? t(' · 来源类型: {0}', originTagLabel[editor.origin] ?? editor.origin)
                : ''}
              {editor.authoritative ? t(' · 权威') : ''}
              {editor.version ? t(' · 版本 {0}', editor.version) : ''}
              {editor.synced ? t(' · 有时间轴') : t(' · 无时间轴')}
              {editor.bilingual ? t(' · 已含译文') : ''}
            </Typography.Paragraph>
            {loadingEditor ? (
              <Flex justify="center" style={{ padding: 24 }}>
                <Spin />
              </Flex>
            ) : (
              <Input.TextArea
                rows={18}
                value={content}
                onChange={(event) => setContent(event.target.value)}
                placeholder={t('支持 LRC 时间轴,例如 [00:12.34]歌词;纯文本也可以')}
                style={{
                  fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace',
                  fontSize: 12.5,
                }}
              />
            )}
            {error ? (
              <Alert type="error" showIcon message={error} style={{ marginTop: 10 }} />
            ) : null}
            {!loadingEditor && history.length > 0 ? (
              <div style={{ marginTop: 14 }}>
                <Typography.Text strong>{t('历史版本')}</Typography.Text>
                <Flex
                  vertical
                  gap={6}
                  style={{ marginTop: 6, maxHeight: 200, overflowY: 'auto' }}
                >
                  {history.map((version) => (
                    <Flex
                      key={version.id}
                      align="center"
                      justify="space-between"
                      gap={8}
                      style={{
                        padding: '6px 8px',
                        border: '1px solid var(--border)',
                        borderRadius: 6,
                      }}
                    >
                      <Flex vertical style={{ minWidth: 0, lineHeight: 1.35 }}>
                        <Space size={4} wrap>
                          {version.origin ? (
                            <Tag
                              color={
                                version.origin === 'manual'
                                  ? 'green'
                                  : version.origin === 'generated'
                                    ? 'blue'
                                    : undefined
                              }
                            >
                              {originTagLabel[version.origin] ?? version.origin}
                            </Tag>
                          ) : null}
                          <Typography.Text style={{ fontSize: 12 }}>
                            {version.version}
                          </Typography.Text>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {formatWhen(version.createdAt)}
                          </Typography.Text>
                        </Space>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                          {[version.source, version.model, version.manualBy]
                            .filter(Boolean)
                            .join(' · ') || '—'}
                          {version.note ? ` · ${version.note}` : ''}
                        </Typography.Text>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                          {preview(version.content) || '—'}
                        </Typography.Text>
                      </Flex>
                      <Popconfirm
                        title={t('恢复该历史版本？')}
                        okText={t('恢复')}
                        cancelText={t('取消')}
                        disabled={Boolean(restoring)}
                        onConfirm={() => void restoreHistory(version.id)}
                      >
                        <Button
                          size="small"
                          loading={restoring === version.id}
                          disabled={Boolean(restoring)}
                        >
                          {t('恢复')}
                        </Button>
                      </Popconfirm>
                    </Flex>
                  ))}
                </Flex>
              </div>
            ) : null}
          </>
        ) : null}
      </Drawer>

      {uploadTarget ? (
        <LyricUpload
          track={uploadTarget}
          onCancel={() => setUploadTarget(null)}
          onUploaded={(msg) => {
            setUploadTarget(null)
            message.success(t('{0};外文歌词会在后台翻译成双语', msg))
            void loadList()
          }}
        />
      ) : null}
    </>
  )
}
