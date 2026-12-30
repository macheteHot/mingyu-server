import { useCallback, useEffect, useState } from 'react'
import { Alert, App, Button, Card, Flex, Space, Table, Tag, Typography, Upload } from 'antd'
import { DeleteOutlined, ReloadOutlined, StopOutlined, UploadOutlined } from '@ant-design/icons'
import { AdminCover } from './AdminCover'
import { ApiError, api } from './api'
import { useT } from './i18n'

type SongIssueReport = {
  userId: string
  username: string
  note: string
  createdAt: string
  updatedAt: string
}

type SongIssue = {
  id: string
  trackId: string
  trackTitle: string
  trackArtist: string
  trackAlbum: string
  albumId: string
  year: number
  duration: number
  filePath: string
  status: string
  createdAt: string
  updatedAt: string
  reportCount: number
  reporters: string
  reports: SongIssueReport[]
}

type ReplaceResult = {
  song: { id: string; title: string }
  clearedTranscode: number
  clearedPlayback: boolean
  clearedEvents: number
  clearedAnnotations: number
  lyricsReset: boolean
}

const AUDIO_ACCEPT =
  '.mp3,.flac,.m4a,.mp4,.aac,.ogg,.oga,.opus,.wav,.aiff,.aif,.ape,.dsf,.dff'

function formatDate(value: string) {
  if (!value) return '—'
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? value : d.toLocaleString()
}

export default function SongIssues() {
  const t = useT()
  const { message, modal } = App.useApp()
  const [items, setItems] = useState<SongIssue[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [replacing, setReplacing] = useState('')
  const [deleting, setDeleting] = useState('')
  const [resolving, setResolving] = useState('')
  const [reloadToken, setReloadToken] = useState(0)

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const res = await api<{ items: SongIssue[] }>(
        '/api/admin/library/song-issues?status=open',
      )
      setItems(res.items ?? [])
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('无法读取错误歌曲上报'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    void load()
  }, [load, reloadToken])

  const replaceSong = async (issue: SongIssue, file: File) => {
    setReplacing(issue.id)
    setError('')
    try {
      const form = new FormData()
      form.append('file', file, file.name)
      const res = await api<ReplaceResult>(
        `/api/admin/library/song-issues/replace?id=${encodeURIComponent(issue.trackId)}`,
        { method: 'POST', body: form },
      )
      message.success(
        t(
          '已替换「{0}」：清空 {1} 条收听记录、{2} 个播放计数，歌词已重置',
          res.song?.title || issue.trackTitle,
          res.clearedEvents,
          res.clearedAnnotations,
        ),
      )
      window.dispatchEvent(
        new CustomEvent('mingyu-song-updated', { detail: { id: issue.trackId } }),
      )
      setReloadToken((v) => v + 1)
    } catch (err) {
      const text = err instanceof ApiError ? err.message : t('替换失败')
      setError(text)
      message.error(text)
      throw err
    } finally {
      setReplacing('')
    }
  }

  const deleteSong = async (issue: SongIssue) => {
    setDeleting(issue.id)
    setError('')
    try {
      await api(`/api/admin/library/track?id=${encodeURIComponent(issue.trackId)}`, {
        method: 'DELETE',
      })
      message.success(t('已删除: {0}', issue.trackTitle))
      window.dispatchEvent(
        new CustomEvent('mingyu-song-updated', { detail: { id: issue.trackId } }),
      )
      setReloadToken((v) => v + 1)
    } catch (err) {
      const text = err instanceof ApiError ? err.message : t('删除失败')
      setError(text)
      message.error(text)
      throw err
    } finally {
      setDeleting('')
    }
  }

  const dismiss = async (issue: SongIssue) => {
    setResolving(issue.id)
    setError('')
    try {
      await api('/api/admin/library/song-issues', {
        method: 'POST',
        body: JSON.stringify({ id: issue.id, status: 'dismissed' }),
      })
      message.success(t('已忽略该上报'))
      setReloadToken((v) => v + 1)
    } catch (err) {
      const text = err instanceof ApiError ? err.message : t('操作失败')
      setError(text)
      message.error(text)
    } finally {
      setResolving('')
    }
  }

  const confirmReplace = (issue: SongIssue, file: File) => {
    modal.confirm({
      title: t('替换错误歌曲「{0}」？', issue.trackTitle),
      content: (
        <Flex vertical gap={8}>
          <Typography.Text>{t('将上传: {0}', file.name)}</Typography.Text>
          <Typography.Text type="secondary">
            {t(
              '只替换音频文件，保留当前歌曲信息、歌曲 ID、歌单与收藏；会清空所有用户对这首歌的收听记录，重置歌词并重新匹配，清理转码、播放缓存和频谱图。',
            )}
          </Typography.Text>
        </Flex>
      ),
      okText: t('上传并替换'),
      cancelText: t('取消'),
      onOk: () => replaceSong(issue, file),
    })
  }

  const confirmDelete = (issue: SongIssue) => {
    modal.confirm({
      title: t('删除错误歌曲「{0}」？', issue.trackTitle),
      content: t('音频文件会被删除，这首歌会从曲库、歌单、收藏和所有用户的收听记录中移除，无法恢复。'),
      okText: t('删除'),
      cancelText: t('取消'),
      okButtonProps: { danger: true },
      onOk: () => deleteSong(issue),
    })
  }

  return (
    <Flex vertical gap={16}>
      <Card>
        <Alert
          type="info"
          showIcon
          message={t(
            '客户端上报的歌曲错误会列在这里。替换只换音频不改元数据，会清空所有用户对这首歌的收听记录，保留歌单与收藏，并重置歌词和缓存状态；删除为硬删除，会移除歌曲、歌单/收藏关联和收听记录。',
          )}
        />
        <Flex justify="flex-end" style={{ marginTop: 14 }}>
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => setReloadToken((v) => v + 1)}
          >
            {t('刷新')}
          </Button>
        </Flex>
      </Card>
      <Card>
        {error ? (
          <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} />
        ) : null}
        <Table<SongIssue>
          rowKey="id"
          loading={loading}
          dataSource={items}
          size="small"
          scroll={{ x: 1100 }}
          locale={{ emptyText: t('暂无错误歌曲上报。') }}
          pagination={{ pageSize: 30, showSizeChanger: false }}
          columns={[
            {
              title: t('封面'),
              key: 'cover',
              width: 64,
              render: (_, issue) => (
                <AdminCover
                  id={issue.albumId}
                  label={issue.trackAlbum || issue.trackTitle}
                  version={0}
                />
              ),
            },
            {
              title: t('歌曲'),
              key: 'song',
              width: 260,
              render: (_, issue) => (
                <Flex vertical gap={2} style={{ minWidth: 0 }}>
                  <Typography.Text strong ellipsis style={{ maxWidth: 240 }}>
                    {issue.trackTitle || '—'}
                  </Typography.Text>
                  <Typography.Text
                    type="secondary"
                    style={{ fontSize: 11 }}
                    ellipsis={{ tooltip: issue.filePath }}
                  >
                    {issue.trackId} · {issue.filePath || '—'}
                  </Typography.Text>
                </Flex>
              ),
            },
            {
              title: t('歌手 / 专辑'),
              key: 'meta',
              width: 190,
              render: (_, issue) => (
                <Flex vertical gap={2}>
                  <Typography.Text ellipsis>{issue.trackArtist || '—'}</Typography.Text>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                    {issue.trackAlbum || '—'}
                    {issue.year ? ` · ${issue.year}` : ''}
                  </Typography.Text>
                </Flex>
              ),
            },
            {
              title: t('上报'),
              key: 'reports',
              render: (_, issue) => (
                <Flex vertical gap={4}>
                  <Space size={4} wrap>
                    <Tag color="red">{t('{0} 人上报', issue.reportCount)}</Tag>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {formatDate(issue.updatedAt)}
                    </Typography.Text>
                  </Space>
                  {issue.reports?.map((report) => (
                    <Typography.Text key={report.userId} style={{ fontSize: 12 }}>
                      {report.username || report.userId}
                      {report.note ? `：${report.note}` : ''}
                    </Typography.Text>
                  ))}
                </Flex>
              ),
            },
            {
              title: t('操作'),
              key: 'actions',
              width: 250,
              align: 'right',
              render: (_, issue) => (
                <Space size={6}>
                  <Upload
                    accept={AUDIO_ACCEPT}
                    showUploadList={false}
                    disabled={Boolean(replacing) || Boolean(deleting) || Boolean(resolving)}
                    beforeUpload={(file) => {
                      if (!replacing && !deleting && !resolving) {
                        confirmReplace(issue, file as File)
                      }
                      return false
                    }}
                  >
                    <Button
                      size="small"
                      type="primary"
                      icon={<UploadOutlined />}
                      loading={replacing === issue.id}
                    >
                      {t('替换音频')}
                    </Button>
                  </Upload>
                  <Button
                    size="small"
                    icon={<StopOutlined />}
                    loading={resolving === issue.id}
                    disabled={Boolean(replacing) || Boolean(deleting)}
                    onClick={() => void dismiss(issue)}
                  >
                    {t('忽略')}
                  </Button>
                  <Button
                    size="small"
                    danger
                    icon={<DeleteOutlined />}
                    loading={deleting === issue.id}
                    disabled={Boolean(replacing) || Boolean(resolving)}
                    onClick={() => confirmDelete(issue)}
                  >
                    {t('删除')}
                  </Button>
                </Space>
              ),
            },
          ]}
        />
      </Card>
    </Flex>
  )
}
