import { useCallback, useEffect, useState } from 'react'
import { Alert, App, Button, Card, Descriptions, Flex, Space, Spin, Typography } from 'antd'
import { ReloadOutlined, ScanOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { useT } from './i18n'

type OrganizeStatus = {
  running: boolean
  moved: number
  skipped: number
  failed: number
  lastRun?: string
  lastError?: string
}


type LibraryStatus = {
  path: string
  scanning: boolean
  tracks: number
  albums: number
  artists: number
  freeBytes: number
  totalBytes: number
  minFreeBytes: number
  lastScan: string
  lastError: string
  organizing: boolean
  lastOrganize?: OrganizeStatus
}

function formatBytes(n: number) {
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

function formatDate(value?: string) {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString()
}

export default function LibraryAdmin() {
  const t = useT()
  const { message, modal } = App.useApp()
  const [status, setStatus] = useState<LibraryStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [covering, setCovering] = useState(false)
  const [error, setError] = useState('')

  const loadStatus = useCallback(async () => {
    try {
      setStatus(await api<LibraryStatus>('/api/admin/library'))
      setError('')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取曲库状态'))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadStatus()
  }, [loadStatus])

  useEffect(() => {
    const source = new EventSource('/api/admin/library/events')
    source.onmessage = (event) => {
      try {
        setStatus(JSON.parse(event.data) as LibraryStatus)
      } catch {
        // malformed frame; EventSource reconnects on its own
      }
    }
    return () => source.close()
  }, [])

  const scan = async () => {
    setBusy(true)
    setError('')
    try {
      setStatus(await api<LibraryStatus>('/api/admin/library', { method: 'POST' }))
      message.success(t('已开始扫描'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('扫描失败'))
    } finally {
      setBusy(false)
    }
  }

  const refresh = async () => {
    setBusy(true)
    await loadStatus()
    setBusy(false)
  }

  const backfillCovers = async () => {
    setCovering(true)
    setError('')
    try {
      const res = await api<{ fetched: number; skipped: number; failed: number }>(
        '/api/admin/library/covers',
        { method: 'POST' },
      )
      message.success(
        t('补封面:处理 {0} 首,跳过 {1},失败 {2}', res.fetched, res.skipped, res.failed),
      )
      await loadStatus()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('补封面失败'))
    } finally {
      setCovering(false)
    }
  }

  const organizeLibrary = async () => {
    modal.confirm({
      title: t('整理全部曲库'),
      content: t(
        '新下载的歌曲会自动归档。手动整理将同时移动本地音乐，按「歌手 / 专辑 / 曲目」存放，保留曲目 ID、播放列表和收藏。确定继续？',
      ),
      okText: t('开始整理'),
      cancelText: t('取消'),
      onOk: async () => {
        setError('')
        try {
          // The server runs the rewrite in the background; the status stream
          // reports progress when it ends.
          await api('/api/admin/library/organize', { method: 'POST' })
          await loadStatus()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : t('整理曲库失败'))
        }
      },
    })
  }

  const low = Boolean(status && status.minFreeBytes > 0 && status.freeBytes < status.minFreeBytes)

  return (
    <Flex vertical gap={16}>
      <Card>
        {loading && <Spin />}
        <Space wrap>
          <Button
            type="primary"
            icon={<ScanOutlined />}
            onClick={() => void scan()}
            loading={busy || status?.scanning}
            disabled={status?.organizing}
          >
            {status?.scanning ? t('扫描中…') : t('重新扫描')}
          </Button>
          <Button
            onClick={() => void backfillCovers()}
            loading={covering}
            disabled={busy || status?.scanning || status?.organizing}
          >
            {t('补封面')}
          </Button>
          <Button
            onClick={() => void organizeLibrary()}
            disabled={busy || status?.scanning || status?.organizing}
          >
            {status?.organizing ? t('整理中…') : t('整理全部曲库')}
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => void refresh()} loading={busy}>
            {t('刷新')}
          </Button>
        </Space>

        {status ? (
          <Flex vertical gap={10} style={{ marginTop: 16 }}>
            <Descriptions
              size="small"
              column={{ xs: 1, sm: 2, lg: 3 }}
              items={[
                { key: 'tracks', label: t('曲目'), children: t('{0} 首', status.tracks) },
                { key: 'albums', label: t('专辑'), children: t('{0} 张', status.albums) },
                { key: 'artists', label: t('艺人'), children: t('{0} 位', status.artists) },
                {
                  key: 'disk',
                  label: t('磁盘'),
                  children: `${t(
                    '{0} 可用 / {1}',
                    formatBytes(status.freeBytes),
                    formatBytes(status.totalBytes),
                  )}${
                    status.minFreeBytes > 0
                      ? ` · ${t('下限 {0}', formatBytes(status.minFreeBytes))}`
                      : ''
                  }`,
                },
                {
                  key: 'scan',
                  label: t('扫描'),
                  children: status.scanning ? (
                    t('扫描中…')
                  ) : status.lastError ? (
                    <Typography.Text type="danger">{status.lastError}</Typography.Text>
                  ) : (
                    t('上次扫描 {0}', formatDate(status.lastScan))
                  ),
                },
                {
                  key: 'organize',
                  label: t('整理'),
                  children: !status.lastOrganize
                    ? '—'
                    : status.lastOrganize.lastError ? (
                        <Typography.Text type="danger">
                          {t('整理失败: {0}', status.lastOrganize.lastError)}
                        </Typography.Text>
                      ) : (
                        t(
                          '{0} · 移动 {1} / 跳过 {2} / 失败 {3}',
                          formatDate(status.lastOrganize.lastRun),
                          status.lastOrganize.moved,
                          status.lastOrganize.skipped,
                          status.lastOrganize.failed,
                        )
                      ),
                },
              ]}
            />
            <Typography.Text code>{status.path}</Typography.Text>
            {low ? (
              <Alert
                type="warning"
                message={t('磁盘可用空间低于下限，新歌只播不存')}
                showIcon
              />
            ) : null}
          </Flex>
        ) : null}
        {error && <Alert style={{ marginTop: 12 }} type="error" showIcon message={error} />}
      </Card>

    </Flex>
  )
}
