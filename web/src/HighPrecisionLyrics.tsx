import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Divider,
  Dropdown,
  Flex,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  CopyOutlined,
  EllipsisOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import LyricUpload from './LyricUpload'
import { localSong, usePlayer } from './player'
import { t, useT } from './i18n'

type LyricTask = {
  id: string
  trackId: string
  trackTitle: string
  trackArtist: string
  status: string
  baseVersion: string
  resultVersion: string
  model: string
  promptVersion: string
  attempts: number
  requesterCount: number
  requesters: string[]
  errorCode: string
  errorDetail: string
  preprocess?: string
  fallbackReason?: string
  stage?: string
  stageDetail?: string
  stageUpdatedAt?: string
  stageDurationsMs?: Record<string, number>
  promptTokens?: number
  completionTokens?: number
  totalTokens?: number
  translationMs?: number
  createdAt: string
  updatedAt: string
  startedAt: string
  finishedAt: string
  nextAttemptAt: string
  leaseUntil: string
}

type LyricTranslationTask = {
  id: string
  trackId: string
  trackTitle: string
  trackArtist: string
  lang: string
  status: string
  baseVersion: string
  resultVersion: string
  model: string
  errorCode: string
  errorDetail: string
  attempts: number
  requesterCount: number
  requesters: string[]
  approvedBy: string
  rejectedBy: string
  createdAt: string
  updatedAt: string
  startedAt: string
  finishedAt: string
  nextAttemptAt: string
  leaseUntil: string
}

type LyricIssue = {
  id: string
  trackId: string
  trackTitle: string
  trackArtist: string
  version: string
  status: string
  reportCount: number
  reporters: string[]
  firstAt: string
  lastAt: string
  updatedAt: string
}

type LyricVersion = {
  id: string
  trackId: string
  version: string
  content: string
  source: string
  origin: string
  translationOrigin: string
  model: string
  manualBy: string
  note: string
  createdAt: string
  synced: boolean
  translated: boolean
}

type LyricTrackDetail = {
  track?: { id: string; title: string; artist: string; album: string; duration: number }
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

type UploadTrack = {
  id: string
  title: string
  artist: string
  album: string
  duration: number
}

const taskStatusColor: Record<string, string> = {
  waiting_approval: 'gold',
  queued: 'blue',
  processing: 'cyan',
  completed: '#52d6c7',
  failed: '#ff6b6b',
  cancelled: 'default',
  superseded: 'default',
}

function formatElapsed(iso?: string): string {
  if (!iso) return ''
  const started = new Date(iso).getTime()
  if (Number.isNaN(started)) return ''
  const seconds = Math.max(0, Math.floor((Date.now() - started) / 1000))
  if (seconds < 60) return `${seconds}s`
  const m = Math.floor(seconds / 60)
  const s = seconds % 60
  return `${m}m${s.toString().padStart(2, '0')}s`
}

function formatMs(ms?: number): string {
  if (typeof ms !== 'number' || ms <= 0) return '0s'
  if (ms < 1000) return `${ms}ms`
  const seconds = ms / 1000
  if (seconds < 60) return `${seconds.toFixed(1)}s`
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}m${s.toString().padStart(2, '0')}s`
}

function formatTokenCount(n?: number): string {
  if (!n) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

function taskProcessingDuration(task: LyricTask): string {
  if (!task.startedAt) return ''
  const started = new Date(task.startedAt).getTime()
  if (Number.isNaN(started)) return ''
  let end = Date.now()
  if (task.finishedAt) {
    const finished = new Date(task.finishedAt).getTime()
    if (!Number.isNaN(finished)) end = finished
  } else if (task.status !== 'processing') {
    return ''
  }
  return formatMs(Math.max(0, end - started))
}

function taskStageBreakdown(task: LyricTask): string[] {
  const d = task.stageDurationsMs ?? {}
  const parts: string[] = []
  if (typeof d.probing === 'number' && d.probing > 0) parts.push(t('读音频 {0}', formatMs(d.probing)))
  if (typeof d.preparing_audio === 'number' && d.preparing_audio > 0) parts.push(t('准备 {0}', formatMs(d.preparing_audio)))
  if (typeof d.separating === 'number' && d.separating > 0) parts.push(t('分离 {0}', formatMs(d.separating)))
  if (typeof d.encoding === 'number' && d.encoding > 0) parts.push(t('转码 {0}', formatMs(d.encoding)))
  if (typeof d.model === 'number' && d.model > 0) parts.push(t('模型 {0}', formatMs(d.model)))
  if (typeof task.translationMs === 'number' && task.translationMs > 0) {
    parts.push(t('翻译 {0}', formatMs(task.translationMs)))
  }
  return parts
}

const issueStatusColor: Record<string, string> = {
  open: 'gold',
  in_progress: 'blue',
  pending: 'gold',
  resolved: '#52d6c7',
  dismissed: 'default',
}

function formatWhen(iso?: string): string {
  if (!iso) return '—'
  const when = new Date(iso)
  if (Number.isNaN(when.getTime())) return '—'
  return when.toLocaleString('zh-CN', { hour12: false })
}

function OriginTag({ origin, authoritative }: { origin?: string; authoritative?: boolean }) {
  const t = useT()
  const originLabel: Record<string, string> = {
    scraped: t('获取'),
    generated: t('生成'),
    manual: t('人工'),
  }
  if (authoritative || origin === 'manual') {
    return <Tag color="green">{t('权威 · 人工')}</Tag>
  }
  if (!origin) return null
  return <Tag color={origin === 'generated' ? 'blue' : undefined}>{originLabel[origin] ?? origin}</Tag>
}

export default function HighPrecisionLyrics({
  onChanged,
  section = 'all',
}: {
  onChanged?: () => void
  section?: 'all' | 'issues'
}) {
  const t = useT()
  const issuesOnly = section === 'issues'
  const { message, modal } = App.useApp()
  const { current: activeSong, playing: activePlaying, play: listen } = usePlayer()
  const taskStatusLabel: Record<string, string> = {
    waiting_approval: t('等待审批'),
    queued: t('排队中'),
    processing: t('处理中'),
    completed: t('已完成'),
    failed: t('失败'),
    cancelled: t('已取消'),
    superseded: t('已失效'),
  }
  const preprocessLabel: Record<string, string> = {
    source_direct: t('源文件直传'),
    vocals_separated: t('人声分离'),
    source_fallback: t('源文件降级'),
  }
  const taskStageLabel: Record<string, string> = {
    starting: t('启动中'),
    probing: t('读取音频'),
    preparing_audio: t('准备音频'),
    separating: t('人声分离'),
    encoding: t('音频转码'),
    model: t('模型识别'),
  }
  const issueStatusLabel: Record<string, string> = {
    open: t('待处理'),
    in_progress: t('处理中'),
    pending: t('待处理'),
    resolved: t('已解决'),
    dismissed: t('已忽略'),
  }
  const [queueStatus, setQueueStatus] = useState('')
  const [tasks, setTasks] = useState<LyricTask[]>([])
  const [queueCounts, setQueueCounts] = useState<Record<string, number>>({})
  const [queueLoading, setQueueLoading] = useState(false)
  const [queueError, setQueueError] = useState('')
  const [taskAction, setTaskAction] = useState('')
  const [forceTrackId, setForceTrackId] = useState('')
  const [forcing, setForcing] = useState(false)

  const [translationStatus, setTranslationStatus] = useState('')
  const [translationTasks, setTranslationTasks] = useState<LyricTranslationTask[]>([])
  const [translationCounts, setTranslationCounts] = useState<Record<string, number>>({})
  const [translationLoading, setTranslationLoading] = useState(false)
  const [translationError, setTranslationError] = useState('')
  const [translationAction, setTranslationAction] = useState('')
  const [forceTranslationTrack, setForceTranslationTrack] = useState('')
  const [forceTranslationLang, setForceTranslationLang] = useState('en')
  const [forcingTranslation, setForcingTranslation] = useState(false)

  const [issueStatus, setIssueStatus] = useState('')
  const [issues, setIssues] = useState<LyricIssue[]>([])
  const [issuesLoading, setIssuesLoading] = useState(false)
  const [issuesError, setIssuesError] = useState('')
  const [issueAction, setIssueAction] = useState('')

  const [uploadTarget, setUploadTarget] = useState<UploadTrack | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailTrackId, setDetailTrackId] = useState('')
  const [detail, setDetail] = useState<LyricTrackDetail | null>(null)
  const [history, setHistory] = useState<LyricVersion[]>([])
  const [detailLoading, setDetailLoading] = useState(false)
  const [restoring, setRestoring] = useState('')

  const loadQueue = useCallback(async (silent = false) => {
    if (!silent) setQueueLoading(true)
    try {
      const q = queueStatus ? `?status=${encodeURIComponent(queueStatus)}` : ''
      const next = await api<{ tasks: LyricTask[]; counts: Record<string, number> }>(
        `/api/admin/lyrics/queue${q}`,
      )
      setTasks(next.tasks ?? [])
      setQueueCounts(next.counts ?? {})
      setQueueError('')
    } catch (err) {
      if (!silent) setQueueError(err instanceof ApiError ? err.message : t('无法读取生成队列'))
    } finally {
      if (!silent) setQueueLoading(false)
    }
  }, [queueStatus])

  const loadTranslationQueue = useCallback(async (silent = false) => {
    if (!silent) setTranslationLoading(true)
    try {
      const q = translationStatus ? `?status=${encodeURIComponent(translationStatus)}` : ''
      const next = await api<{ tasks: LyricTranslationTask[]; counts: Record<string, number> }>(
        `/api/admin/lyrics/translation-queue${q}`,
      )
      setTranslationTasks(next.tasks ?? [])
      setTranslationCounts(next.counts ?? {})
      setTranslationError('')
    } catch (err) {
      if (!silent) setTranslationError(err instanceof ApiError ? err.message : t('无法读取翻译队列'))
    } finally {
      if (!silent) setTranslationLoading(false)
    }
  }, [translationStatus])

  const loadIssues = useCallback(async () => {
    setIssuesLoading(true)
    try {
      const q = issueStatus ? `?status=${encodeURIComponent(issueStatus)}` : ''
      const next = await api<{ issues: LyricIssue[] }>(`/api/admin/lyrics/issues${q}`)
      setIssues(next.issues ?? [])
      setIssuesError('')
    } catch (err) {
      setIssuesError(err instanceof ApiError ? err.message : t('无法读取人工处理队列'))
    } finally {
      setIssuesLoading(false)
    }
  }, [issueStatus])

  useEffect(() => {
    if (!issuesOnly) void loadQueue()
  }, [loadQueue, issuesOnly])

  useEffect(() => {
    if (!issuesOnly) void loadTranslationQueue()
  }, [loadTranslationQueue, issuesOnly])

  const hasActiveTranslationTasks = translationTasks.some(
    (task) => task.status === 'processing' || task.status === 'queued' || task.status === 'waiting_approval',
  )

  useEffect(() => {
    if (issuesOnly || !hasActiveTranslationTasks) return
    const timer = window.setInterval(() => {
      void loadTranslationQueue(true)
    }, 3000)
    return () => window.clearInterval(timer)
  }, [hasActiveTranslationTasks, loadTranslationQueue, issuesOnly])

  const hasActiveTasks = tasks.some(
    (task) => task.status === 'processing' || task.status === 'queued' || task.status === 'waiting_approval',
  )

  useEffect(() => {
    if (issuesOnly || !hasActiveTasks) return
    const timer = window.setInterval(() => {
      void loadQueue(true)
    }, 3000)
    return () => window.clearInterval(timer)
  }, [hasActiveTasks, loadQueue, issuesOnly])

  useEffect(() => {
    void loadIssues()
  }, [loadIssues])

  const refreshAll = () => {
    if (!issuesOnly) {
      void loadQueue()
      void loadTranslationQueue()
    }
    void loadIssues()
    onChanged?.()
  }

  const taskAct = async (task: LyricTask, action: 'approve' | 'reject') => {
    const key = `${action}:${task.id}`
    setTaskAction(key)
    setQueueError('')
    try {
      await api(`/api/admin/lyrics/queue/${action}`, {
        method: 'POST',
        body: JSON.stringify({ taskId: task.id }),
      })
      message.success(action === 'approve' ? t('已通过生成任务') : t('已驳回生成任务'))
      refreshAll()
    } catch (err) {
      setQueueError(err instanceof ApiError ? err.message : t('操作失败'))
    } finally {
      setTaskAction('')
    }
  }

  const forceGenerate = async (trackId: string) => {
    const id = trackId.trim()
    if (!id) {
      message.warning(t('请输入歌曲 ID'))
      return
    }
    setForcing(true)
    setQueueError('')
    try {
      await api('/api/admin/lyrics/queue/force', {
        method: 'POST',
        body: JSON.stringify({ trackId: id }),
      })
      message.success(t('已加入强制生成队列'))
      setForceTrackId('')
      refreshAll()
    } catch (err) {
      setQueueError(err instanceof ApiError ? err.message : t('强制生成失败'))
    } finally {
      setForcing(false)
    }
  }

  const translationAct = async (task: LyricTranslationTask, action: 'approve' | 'reject') => {
    const key = `${action}:${task.id}`
    setTranslationAction(key)
    setTranslationError('')
    try {
      await api(`/api/admin/lyrics/translation-queue/${action}`, {
        method: 'POST',
        body: JSON.stringify({ taskId: task.id }),
      })
      message.success(action === 'approve' ? t('已通过翻译任务') : t('已驳回翻译任务'))
      refreshAll()
    } catch (err) {
      setTranslationError(err instanceof ApiError ? err.message : t('操作失败'))
    } finally {
      setTranslationAction('')
    }
  }

  const deleteTranslationTask = async (task: LyricTranslationTask) => {
    setTranslationAction(`delete:${task.id}`)
    try {
      await api('/api/admin/lyrics/translation-queue/delete', {
        method: 'POST',
        body: JSON.stringify({ taskId: task.id }),
      })
      message.success(t('已删除任务记录'))
      refreshAll()
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('删除失败'))
    } finally {
      setTranslationAction('')
    }
  }

  const forceTranslate = async (trackId: string, lang: string) => {
    const id = trackId.trim()
    const code = lang.trim()
    if (!id || !code) {
      message.warning(t('请输入歌曲 ID 和语言'))
      return
    }
    setForcingTranslation(true)
    setTranslationError('')
    try {
      await api('/api/admin/lyrics/translation-queue/force', {
        method: 'POST',
        body: JSON.stringify({ trackId: id, lang: code }),
      })
      message.success(t('已加入强制翻译队列'))
      setForceTranslationTrack('')
      refreshAll()
    } catch (err) {
      setTranslationError(err instanceof ApiError ? err.message : t('强制翻译失败'))
    } finally {
      setForcingTranslation(false)
    }
  }

  const resolveIssue = async (issue: LyricIssue, status: 'resolved' | 'dismissed') => {
    const key = `${status}:${issue.id}`
    setIssueAction(key)
    setIssuesError('')
    try {
      await api('/api/admin/lyrics/issues/resolve', {
        method: 'POST',
        body: JSON.stringify({ issueId: issue.id, status }),
      })
      message.success(status === 'resolved' ? t('已标记解决') : t('已忽略该问题'))
      refreshAll()
    } catch (err) {
      setIssuesError(err instanceof ApiError ? err.message : t('处理失败'))
    } finally {
      setIssueAction('')
    }
  }

  const setInstrumental = async (
    issue: LyricIssue,
    decision: 'not_instrumental' | 'instrumental',
  ) => {
    const key = `${decision}:${issue.id}`
    setIssueAction(key)
    setIssuesError('')
    try {
      await api('/api/admin/lyrics/instrumental', {
        method: 'POST',
        body: JSON.stringify({ trackId: issue.trackId, decision }),
      })
      message.success(decision === 'not_instrumental' ? t('已纠正为非纯音乐') : t('已标记为疑似纯音乐'))
      refreshAll()
    } catch (err) {
      setIssuesError(err instanceof ApiError ? err.message : t('操作失败'))
    } finally {
      setIssueAction('')
    }
  }

  const openDetail = async (trackId: string) => {
    setDetailTrackId(trackId)
    setDetailOpen(true)
    setDetail(null)
    setHistory([])
    setDetailLoading(true)
    try {
      const [nextDetail, nextHistory] = await Promise.all([
        api<LyricTrackDetail>(`/api/admin/lyrics/track?id=${encodeURIComponent(trackId)}`),
        api<{ versions: LyricVersion[] }>(
          `/api/admin/lyrics/history?trackId=${encodeURIComponent(trackId)}`,
        ),
      ])
      setDetail(nextDetail)
      setHistory(nextHistory.versions ?? [])
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('无法读取歌词详情'))
    } finally {
      setDetailLoading(false)
    }
  }

  const restoreVersion = async (versionId: string) => {
    if (!detailTrackId) return
    setRestoring(versionId)
    try {
      await api('/api/admin/lyrics/history/restore', {
        method: 'POST',
        body: JSON.stringify({ trackId: detailTrackId, versionId }),
      })
      message.success(t('已恢复历史版本'))
      await openDetail(detailTrackId)
      refreshAll()
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('恢复失败'))
    } finally {
      setRestoring('')
    }
  }

  const uploadTrack = (trackId: string, title: string, artist: string) => {
    setUploadTarget({ id: trackId, title, artist, album: '', duration: 0 })
  }

  const copyTrackId = async (trackId: string) => {
    try {
      await navigator.clipboard.writeText(trackId)
      message.success(t('已复制歌曲 ID'))
    } catch {
      message.error(t('复制失败'))
    }
  }

  const copyTaskError = async (task: LyricTask) => {
    const full = [task.errorCode, task.errorDetail].filter(Boolean).join(': ')
    try {
      await navigator.clipboard.writeText(t('请求时间：{0}\n{1}', formatWhen(task.createdAt), full))
      message.success(t('已复制错误信息'))
    } catch {
      message.error(t('复制失败'))
    }
  }

  const deleteTask = async (task: LyricTask) => {
    setTaskAction(`delete:${task.id}`)
    try {
      await api('/api/admin/lyrics/queue/delete', {
        method: 'POST',
        body: JSON.stringify({ taskId: task.id }),
      })
      message.success(t('已删除任务记录'))
      refreshAll()
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('删除失败'))
    } finally {
      setTaskAction('')
    }
  }

  const countsText = Object.entries(queueCounts)
    .filter(([, count]) => count > 0)
    .map(([status, count]) => `${taskStatusLabel[status] ?? status} ${count}`)
    .join(' · ')

  const taskColumns = [
    {
      title: t('状态'),
      dataIndex: 'status',
      key: 'status',
      width: 100,
      render: (value: string) => (
        <Tag color={taskStatusColor[value] ?? 'default'}>{taskStatusLabel[value] ?? value}</Tag>
      ),
    },
    {
      title: t('阶段'),
      key: 'stage',
      width: 110,
      render: (_: unknown, task: LyricTask) => {
        if (task.status !== 'processing') {
          return <Typography.Text type="secondary">—</Typography.Text>
        }
        const stage = task.stage || 'starting'
        const label = taskStageLabel[stage] ?? stage
        const elapsed = formatElapsed(task.stageUpdatedAt || task.startedAt)
        const tip = [task.stageDetail, elapsed ? t('已用 {0}', elapsed) : ''].filter(Boolean).join('\n')
        const tag = <Tag color="processing" style={{ marginInlineEnd: 0 }}>{label}</Tag>
        return tip ? (
          <Tooltip title={<span style={{ whiteSpace: 'pre-line' }}>{tip}</span>}>{tag}</Tooltip>
        ) : tag
      },
    },
    {
      title: t('歌曲'),
      key: 'track',
      width: 210,
      render: (_: unknown, task: LyricTask) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Flex align="center" gap={2}>
            <Typography.Text strong ellipsis={{ tooltip: task.trackTitle || task.trackId }}>
              {task.trackTitle || task.trackId}
            </Typography.Text>
            <Tooltip title={t('复制歌曲 ID')}>
              <Button
                size="small"
                type="text"
                icon={<CopyOutlined />}
                style={{ paddingInline: 4, height: 20, width: 22 }}
                onClick={() => void copyTrackId(task.trackId)}
              />
            </Tooltip>
          </Flex>
          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
            {task.trackArtist || t('未知艺人')}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('请求'),
      key: 'requesters',
      width: 150,
      render: (_: unknown, task: LyricTask) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Typography.Text>{t('{0} 人', task.requesterCount ?? 0)}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
            {(task.requesters ?? []).join('、') || '—'}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('模型 / 版本'),
      key: 'model',
      width: 150,
      render: (_: unknown, task: LyricTask) => {
        const shortVersion = task.baseVersion ? task.baseVersion.slice(0, 8) : ''
        const versionTip = task.baseVersion ? t('基于版本 {0}', task.baseVersion) : t('无基础歌词版本')
        return (
          <Flex vertical style={{ lineHeight: 1.35 }}>
            <Typography.Text ellipsis={{ tooltip: task.model || '—' }}>{task.model || '—'}</Typography.Text>
            <Tooltip title={versionTip}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {task.attempts ? t('尝试 {0} 次', task.attempts) : '—'}
                {shortVersion ? ` · ${shortVersion}` : ''}
              </Typography.Text>
            </Tooltip>
          </Flex>
        )
      },
    },
    {
      title: t('耗时'),
      key: 'duration',
      width: 100,
      render: (_: unknown, task: LyricTask) => {
        const duration = taskProcessingDuration(task)
        const parts = taskStageBreakdown(task)
        if (!duration && !parts.length) {
          return <Typography.Text type="secondary">—</Typography.Text>
        }
        const detail = [duration ? t('总耗时：{0}', duration) : '', ...parts].filter(Boolean).join('\n')
        const text = (
          <Typography.Text style={{ fontSize: 12, whiteSpace: 'nowrap' }} ellipsis>
            {duration || '—'}
          </Typography.Text>
        )
        return detail === duration ? (
          text
        ) : (
          <Tooltip title={<span style={{ whiteSpace: 'pre-line' }}>{detail}</span>}>{text}</Tooltip>
        )
      },
    },
    {
      title: 'Token',
      key: 'tokens',
      width: 110,
      render: (_: unknown, task: LyricTask) => {
        const tokens = task.totalTokens || task.promptTokens || task.completionTokens
        if (!tokens) {
          return <Typography.Text type="secondary">—</Typography.Text>
        }
        const detail = t(
          '总计 {0} / 输入 {1} / 输出 {2}',
          task.totalTokens ?? 0,
          task.promptTokens ?? 0,
          task.completionTokens ?? 0,
        )
        return (
          <Tooltip title={detail}>
            <Typography.Text style={{ fontSize: 12, whiteSpace: 'nowrap' }} ellipsis>
              {formatTokenCount(tokens)} token
            </Typography.Text>
          </Tooltip>
        )
      },
    },
    {
      title: t('预处理'),
      key: 'preprocess',
      width: 110,
      render: (_: unknown, task: LyricTask) => {
        const value = task.preprocess ?? ''
        if (!value) return <Typography.Text type="secondary">—</Typography.Text>
        const label = preprocessLabel[value] ?? value
        const color = value === 'source_fallback' ? 'orange' : value === 'source_direct' ? 'blue' : 'green'
        const tag = <Tag color={color}>{label}</Tag>
        return task.fallbackReason ? <Tooltip title={task.fallbackReason}>{tag}</Tooltip> : tag
      },
    },
    {
      title: t('错误摘要'),
      key: 'error',
      width: 160,
      render: (_: unknown, task: LyricTask) => {
        const full = [task.errorCode, task.errorDetail].filter(Boolean).join(': ')
        if (!full) return <Typography.Text type="secondary">—</Typography.Text>
        return (
          <Flex align="center" gap={4} style={{ minWidth: 0 }}>
            <Typography.Text
              type="danger"
              style={{
                flex: 1,
                minWidth: 0,
                fontSize: 12,
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {full}
            </Typography.Text>
            <Button
              size="small"
              type="text"
              icon={<CopyOutlined />}
              title={t('复制错误信息')}
              aria-label={t('复制错误信息')}
              style={{ paddingInline: 4, height: 20, width: 22, flex: 'none' }}
              onClick={() => void copyTaskError(task)}
            />
          </Flex>
        )
      },
    },
    {
      title: t('时间'),
      key: 'time',
      width: 160,
      render: (_: unknown, task: LyricTask) => {
        const duration = taskProcessingDuration(task)
        const detail = [
          t('创建：{0}', formatWhen(task.createdAt)),
          t('开始：{0}', formatWhen(task.startedAt)),
          t('完成：{0}', formatWhen(task.finishedAt)),
          duration ? t('处理时长：{0}', duration) : '',
        ]
          .filter(Boolean)
          .join('\n')
        return (
          <Tooltip title={<span style={{ whiteSpace: 'pre-line' }}>{detail}</span>}>
            <Typography.Text
              type="secondary"
              style={{ fontSize: 12, whiteSpace: 'nowrap' }}
              ellipsis
            >
              {formatWhen(task.startedAt || task.createdAt)}
            </Typography.Text>
          </Tooltip>
        )
      },
    },
    {
      title: t('操作'),
      key: 'actions',
      width: 240,
      render: (_: unknown, task: LyricTask) => (
        <Space size={4} wrap>
          {task.status === 'waiting_approval' ? (
            <>
              <Button
                size="small"
                type="primary"
                loading={taskAction === `approve:${task.id}`}
                onClick={() => void taskAct(task, 'approve')}
              >
                {t('通过')}
              </Button>
              <Button
                size="small"
                danger
                loading={taskAction === `reject:${task.id}`}
                onClick={() => void taskAct(task, 'reject')}
              >
                {t('驳回')}
              </Button>
            </>
          ) : null}
          <Button
            size="small"
            icon={<UploadOutlined />}
            title={t('上传高精度歌词')}
            onClick={() => uploadTrack(task.trackId, task.trackTitle, task.trackArtist)}
          >
            {t('上传')}
          </Button>
          {task.status !== 'processing' ? (
            <Popconfirm
              title={t('删除该任务记录？')}
              description={t('不会删除已生成的歌词，仅移除任务记录。')}
              okText={t('删除')}
              cancelText={t('取消')}
              okButtonProps={{ danger: true }}
              onConfirm={() => void deleteTask(task)}
            >
              <Button size="small" danger loading={taskAction === `delete:${task.id}`}>
                {t('删除')}
              </Button>
            </Popconfirm>
          ) : null}
        </Space>
      ),
    },
  ]

  const translationCountsText = Object.entries(translationCounts)
    .filter(([, count]) => count > 0)
    .map(([status, count]) => `${taskStatusLabel[status] ?? status} ${count}`)
    .join(' · ')

  const translationColumns = [
    {
      title: t('状态'),
      dataIndex: 'status',
      key: 'status',
      width: 100,
      render: (value: string) => (
        <Tag color={taskStatusColor[value] ?? 'default'}>{taskStatusLabel[value] ?? value}</Tag>
      ),
    },
    {
      title: t('翻译语言'),
      dataIndex: 'lang',
      key: 'lang',
      width: 100,
      render: (value: string) => <Tag color="blue">{value}</Tag>,
    },
    {
      title: t('歌曲'),
      key: 'track',
      width: 220,
      render: (_: unknown, task: LyricTranslationTask) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Typography.Text strong ellipsis={{ tooltip: task.trackTitle || task.trackId }}>
            {task.trackTitle || task.trackId}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
            {task.trackArtist || t('未知艺人')} · {task.trackId}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('请求'),
      key: 'requesters',
      width: 150,
      render: (_: unknown, task: LyricTranslationTask) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Typography.Text>{t('{0} 人', task.requesterCount ?? 0)}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
            {(task.requesters ?? []).join('、') || '—'}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('错误摘要'),
      key: 'error',
      width: 180,
      render: (_: unknown, task: LyricTranslationTask) => {
        const full = [task.errorCode, task.errorDetail].filter(Boolean).join(': ')
        if (!full) return <Typography.Text type="secondary">—</Typography.Text>
        return (
          <Typography.Text type="danger" style={{ fontSize: 12 }} ellipsis={{ tooltip: full }}>
            {full}
          </Typography.Text>
        )
      },
    },
    {
      title: t('时间'),
      key: 'time',
      width: 160,
      render: (_: unknown, task: LyricTranslationTask) => (
        <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
          {formatWhen(task.createdAt)}
        </Typography.Text>
      ),
    },
    {
      title: t('操作'),
      key: 'actions',
      width: 220,
      render: (_: unknown, task: LyricTranslationTask) => (
        <Space size={4} wrap>
          {task.status === 'waiting_approval' ? (
            <>
              <Button
                size="small"
                type="primary"
                loading={translationAction === `approve:${task.id}`}
                onClick={() => void translationAct(task, 'approve')}
              >
                {t('通过')}
              </Button>
              <Button
                size="small"
                danger
                loading={translationAction === `reject:${task.id}`}
                onClick={() => void translationAct(task, 'reject')}
              >
                {t('驳回')}
              </Button>
            </>
          ) : null}
          {task.status !== 'processing' ? (
            <Popconfirm
              title={t('删除该任务记录？')}
              description={t('不会删除已生成的翻译，仅移除任务记录。')}
              okText={t('删除')}
              cancelText={t('取消')}
              okButtonProps={{ danger: true }}
              onConfirm={() => void deleteTranslationTask(task)}
            >
              <Button size="small" danger loading={translationAction === `delete:${task.id}`}>
                {t('删除')}
              </Button>
            </Popconfirm>
          ) : null}
        </Space>
      ),
    },
  ]

  const issueColumns = [
    {
      title: t('播放'),
      key: 'play',
      width: 56,
      render: (_: unknown, issue: LyricIssue) => {
        const playingThis = activePlaying && activeSong?.id === issue.trackId
        return (
          <Tooltip title={playingThis ? t('暂停') : t('播放 {0}', issue.trackTitle || issue.trackId)}>
            <Button
              size="small"
              type="text"
              shape="circle"
              aria-label={playingThis ? t('暂停') : t('播放 {0}', issue.trackTitle || issue.trackId)}
              icon={playingThis ? <PauseCircleOutlined /> : <PlayCircleOutlined />}
              onClick={() =>
                void listen(
                  localSong({
                    id: issue.trackId,
                    title: issue.trackTitle,
                    artist: issue.trackArtist,
                    album: '',
                    duration: 0,
                  }),
                )
              }
            />
          </Tooltip>
        )
      },
    },
    {
      title: t('歌曲'),
      key: 'track',
      render: (_: unknown, issue: LyricIssue) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Flex align="center" gap={4}>
            <Typography.Text strong>{issue.trackTitle || issue.trackId}</Typography.Text>
            <Tooltip title={t('复制歌曲 ID')}>
              <Button
                size="small"
                type="text"
                icon={<CopyOutlined />}
                aria-label={t('复制歌曲 ID')}
                style={{ paddingInline: 4, height: 20, width: 22 }}
                onClick={() => void copyTrackId(issue.trackId)}
              />
            </Tooltip>
          </Flex>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {issue.trackArtist || t('未知艺人')} · {issue.trackId}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      key: 'status',
      width: 90,
      render: (value: string) => (
        <Tag color={issueStatusColor[value] ?? 'default'}>
          {issueStatusLabel[value] ?? value}
        </Tag>
      ),
    },
    {
      title: t('请求'),
      key: 'reports',
      width: 150,
      render: (_: unknown, issue: LyricIssue) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Typography.Text>{t('{0} 次报告', issue.reportCount ?? 0)}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
            {(issue.reporters ?? []).join('、') || '—'}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('时间'),
      key: 'time',
      width: 340,
      render: (_: unknown, issue: LyricIssue) => (
        <Flex vertical style={{ lineHeight: 1.35 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
            {formatWhen(issue.firstAt)} ~ {formatWhen(issue.lastAt)}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: t('操作'),
      key: 'actions',
      width: 260,
      render: (_: unknown, issue: LyricIssue) => {
        const issueBusy = issueAction.endsWith(`:${issue.id}`)
        return (
          <Space size={4} wrap>
            <Button
              size="small"
              type="primary"
              icon={<UploadOutlined />}
              onClick={() => uploadTrack(issue.trackId, issue.trackTitle, issue.trackArtist)}
            >
              {t('上传高精度歌词')}
            </Button>
            <Dropdown
              trigger={['click']}
              menu={{
                items: [
                  { key: 'detail', label: t('查看/历史') },
                  { type: 'divider' },
                  { key: 'resolved', label: t('标记解决'), disabled: issueBusy },
                  { key: 'dismissed', label: t('忽略'), disabled: issueBusy },
                  { key: 'force', label: t('强制重新生成'), disabled: issueBusy },
                  { type: 'divider' },
                  { key: 'not_instrumental', label: t('非纯音乐'), disabled: issueBusy },
                  { key: 'instrumental', label: t('疑似纯音乐'), disabled: issueBusy },
                ],
                onClick: ({ key }) => {
                  if (key === 'detail') void openDetail(issue.trackId)
                  else if (key === 'resolved') void resolveIssue(issue, 'resolved')
                  else if (key === 'dismissed') void resolveIssue(issue, 'dismissed')
                  else if (key === 'not_instrumental') {
                    void setInstrumental(issue, 'not_instrumental')
                  } else if (key === 'instrumental') {
                    void setInstrumental(issue, 'instrumental')
                  } else if (key === 'force') {
                    modal.confirm({
                      title: t('强制重新生成高精度歌词？'),
                      okText: t('强制生成'),
                      cancelText: t('取消'),
                      onOk: () => forceGenerate(issue.trackId),
                    })
                  }
                },
              }}
            >
              <Button size="small" icon={<EllipsisOutlined />}>
                {t('更多')}
              </Button>
            </Dropdown>
          </Space>
        )
      },
    },
  ]

  return (
    <Card
      title={issuesOnly ? t('错误歌词处理') : t('高精度歌词')}
      style={{ marginTop: 16 }}
      extra={
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={issuesOnly ? issuesLoading : queueLoading || translationLoading || issuesLoading}
          onClick={refreshAll}
        >
          {t('刷新')}
        </Button>
      }
    >
      {!issuesOnly ? (
      <>
      <Flex vertical gap={10}>
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Space wrap>
            <Typography.Text strong>{t('待审批 / 生成任务')}</Typography.Text>
            {countsText ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {countsText}
              </Typography.Text>
            ) : null}
          </Space>
          <Space wrap>
            <Select
              size="small"
              style={{ width: 130 }}
              value={queueStatus}
              onChange={setQueueStatus}
              options={[
                { value: '', label: t('全部状态') },
                ...Object.entries(taskStatusLabel).map(([value, label]) => ({ value, label })),
              ]}
            />
            <Input
              size="small"
              style={{ width: 160 }}
              placeholder={t('歌曲 ID')}
              value={forceTrackId}
              onChange={(event) => setForceTrackId(event.target.value)}
              onPressEnter={() => void forceGenerate(forceTrackId)}
            />
            <Button
              size="small"
              loading={forcing}
              onClick={() => void forceGenerate(forceTrackId)}
            >
              {t('强制生成')}
            </Button>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={queueLoading}
              onClick={() => void loadQueue()}
            >
              {t('刷新队列')}
            </Button>
          </Space>
        </Flex>
        {queueError ? <Alert type="error" showIcon message={queueError} /> : null}
        <Table<LyricTask>
          rowKey="id"
          size="small"
          loading={queueLoading}
          dataSource={tasks}
          columns={taskColumns}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          tableLayout="fixed"
          scroll={{ x: 1560 }}
        />
      </Flex>

      <Divider style={{ margin: '16px 0' }} />

      <Flex vertical gap={10}>
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Space wrap>
            <Typography.Text strong>{t('歌词翻译队列')}</Typography.Text>
            {translationCountsText ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {translationCountsText}
              </Typography.Text>
            ) : null}
          </Space>
          <Space wrap>
            <Select
              size="small"
              style={{ width: 130 }}
              value={translationStatus}
              onChange={setTranslationStatus}
              options={[
                { value: '', label: t('全部状态') },
                ...Object.entries(taskStatusLabel).map(([value, label]) => ({ value, label })),
              ]}
            />
            <Input
              size="small"
              style={{ width: 150 }}
              placeholder={t('歌曲 ID')}
              value={forceTranslationTrack}
              onChange={(event) => setForceTranslationTrack(event.target.value)}
              onPressEnter={() => void forceTranslate(forceTranslationTrack, forceTranslationLang)}
            />
            <Input
              size="small"
              style={{ width: 80 }}
              placeholder="en"
              value={forceTranslationLang}
              onChange={(event) => setForceTranslationLang(event.target.value)}
            />
            <Button
              size="small"
              loading={forcingTranslation}
              onClick={() => void forceTranslate(forceTranslationTrack, forceTranslationLang)}
            >
              {t('强制翻译')}
            </Button>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={translationLoading}
              onClick={() => void loadTranslationQueue()}
            >
              {t('刷新队列')}
            </Button>
          </Space>
        </Flex>
        {translationError ? <Alert type="error" showIcon message={translationError} /> : null}
        <Table<LyricTranslationTask>
          rowKey="id"
          size="small"
          loading={translationLoading}
          dataSource={translationTasks}
          columns={translationColumns}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          tableLayout="fixed"
          scroll={{ x: 1200 }}
        />
      </Flex>
      </>
      ) : null}

      <Divider style={{ margin: issuesOnly ? '0 0 16px' : '16px 0' }} />

      <Flex vertical gap={10}>
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Typography.Text strong>{t('人工补充 / 处理队列')}</Typography.Text>
          <Space wrap>
            <Select
              size="small"
              style={{ width: 130 }}
              value={issueStatus}
              onChange={setIssueStatus}
              options={[
                { value: '', label: t('全部状态') },
                { value: 'open', label: t('待处理') },
                { value: 'in_progress', label: t('处理中') },
                { value: 'resolved', label: t('已解决') },
                { value: 'dismissed', label: t('已忽略') },
              ]}
            />
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={issuesLoading}
              onClick={() => void loadIssues()}
            >
              {t('刷新问题')}
            </Button>
          </Space>
        </Flex>
        {issuesError ? <Alert type="error" showIcon message={issuesError} /> : null}
        <Table<LyricIssue>
          rowKey="id"
          size="small"
          loading={issuesLoading}
          dataSource={issues}
          columns={issueColumns}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          scroll={{ x: 1200 }}
        />
      </Flex>

      {uploadTarget ? (
        <LyricUpload
          track={uploadTarget}
          onCancel={() => setUploadTarget(null)}
          onUploaded={(msg) => {
            setUploadTarget(null)
            message.success(msg)
            refreshAll()
          }}
        />
      ) : null}

      <Modal
        title={t('歌词详情与历史版本')}
        open={detailOpen}
        onCancel={() => setDetailOpen(false)}
        footer={<Button onClick={() => setDetailOpen(false)}>{t('关闭')}</Button>}
        width={760}
        destroyOnHidden
      >
        {detailLoading ? (
          <Typography.Text type="secondary">{t('加载中…')}</Typography.Text>
        ) : detail ? (
          <Flex vertical gap={12}>
            <Descriptions
              size="small"
              column={{ xs: 1, sm: 2 }}
              items={[
                {
                  key: 'track',
                  label: t('歌曲'),
                  children: `${detail.track?.artist || t('未知艺人')} · ${detail.track?.title || detailTrackId}`,
                },
                {
                  key: 'origin',
                  label: t('来源'),
                  children: (
                    <Space size={4}>
                      <OriginTag origin={detail.origin} authoritative={detail.authoritative} />
                      {detail.authoritative ? <Tag color="green">{t('权威')}</Tag> : <Tag>{t('非权威')}</Tag>}
                    </Space>
                  ),
                },
                { key: 'version', label: t('版本'), children: detail.version || '—' },
                { key: 'translation', label: t('翻译来源'), children: detail.translationOrigin || '—' },
                { key: 'model', label: t('模型'), children: detail.model || '—' },
                {
                  key: 'manual',
                  label: t('人工操作'),
                  children: detail.manualBy
                    ? `${detail.manualBy}${detail.manualAt ? ` · ${formatWhen(detail.manualAt)}` : ''}`
                    : '—',
                },
              ]}
            />
            <div>
              <Typography.Text strong>{t('当前歌词摘要')}</Typography.Text>
              <pre className="lrc-plain" style={{ maxHeight: 180, overflow: 'auto' }}>
                {detail.content
                  ? detail.content
                      .split('\n')
                      .slice(0, 12)
                      .join('\n')
                  : t('暂无歌词')}
              </pre>
            </div>
            <div>
              <Typography.Text strong>{t('历史版本')}</Typography.Text>
              <Table<LyricVersion>
                rowKey="id"
                size="small"
                pagination={{ pageSize: 5, hideOnSinglePage: true }}
                dataSource={history}
                columns={[
                  {
                    title: t('版本'),
                    dataIndex: 'version',
                    key: 'version',
                    width: 110,
                    render: (value: string, version: LyricVersion) => (
                      <Space size={4} wrap>
                        <Typography.Text style={{ fontSize: 12 }}>{value}</Typography.Text>
                        <OriginTag origin={version.origin} />
                      </Space>
                    ),
                  },
                  {
                    title: t('来源 / 模型'),
                    key: 'source',
                    width: 150,
                    render: (_: unknown, version: LyricVersion) => (
                      <Typography.Text style={{ fontSize: 12 }}>
                        {[version.source, version.model, version.manualBy]
                          .filter(Boolean)
                          .join(' · ') || '—'}
                      </Typography.Text>
                    ),
                  },
                  {
                    title: t('时间 / 摘要'),
                    key: 'content',
                    render: (_: unknown, version: LyricVersion) => (
                      <Flex vertical style={{ lineHeight: 1.35 }}>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {formatWhen(version.createdAt)}
                          {version.note ? ` · ${version.note}` : ''}
                        </Typography.Text>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                          {version.content
                            ?.split('\n')
                            .filter((line) => line.trim())
                            .slice(0, 2)
                            .join(' / ') || '—'}
                        </Typography.Text>
                      </Flex>
                    ),
                  },
                  {
                    title: t('操作'),
                    key: 'action',
                    width: 80,
                    render: (_: unknown, version: LyricVersion) => (
                      <Popconfirm
                        title={t('恢复该历史版本？')}
                        okText={t('恢复')}
                        cancelText={t('取消')}
                        onConfirm={() => void restoreVersion(version.id)}
                      >
                        <Button
                          size="small"
                          loading={restoring === version.id}
                          disabled={Boolean(restoring)}
                        >
                          {t('恢复')}
                        </Button>
                      </Popconfirm>
                    ),
                  },
                ]}
              />
            </div>
          </Flex>
        ) : (
          <Typography.Text type="secondary">{t('暂无详情')}</Typography.Text>
        )}
      </Modal>
    </Card>
  )
}
