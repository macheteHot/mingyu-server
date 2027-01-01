import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Flex,
  Input,
  InputNumber,
  Modal,
  Space,
  Table,
  Tag,
  Typography,
  Upload,
} from 'antd'
import { AudioOutlined, DeleteOutlined, DownloadOutlined, ReloadOutlined, SearchOutlined, SwapOutlined, UploadOutlined } from '@ant-design/icons'
import { AdminCover } from './AdminCover'
import { ApiError, api } from './api'
import SpectrogramModal from './SpectrogramModal'
import { useT } from './i18n'

type LowBitrateSong = {
  id: string
  title: string
  artist: string
  album: string
  duration: number
  suffix: string
  bitRate: number
  size: number
  cover: string
  codec: string
  bitDepth: number
  sampleRate: number
  channels: number
  filePath: string
  fileMTime: number
  source: string
  originType: string
  originId: string
  originUrl: string
}

type LowBitrateList = {
  threshold: number
  songs: LowBitrateSong[]
  total: number
  page: number
  perPage: number
}

type ReplaceResult = {
  song: LowBitrateSong
  oldBitRate: number
  threshold: number
  clearedTranscode: number
  clearedPlayback: boolean
  lyricsRebuilt: boolean
}

type MergeResult = {
  song: LowBitrateSong
  oldTrackId: string
  oldBitRate: number
  threshold: number
  clearedTranscode: number
  clearedPlayback: boolean
  lyricsQueued: boolean
}

type LibrarySong = {
  id: string
  title: string
  artist: string
  album: string
  suffix: string
  bitRate: number
  duration: number
  size: number
}

type LibraryBrowse = {
  songs: LibrarySong[]
  total: number
}

const PAGE_SIZE = 30
const AUDIO_ACCEPT =
  '.mp3,.flac,.m4a,.mp4,.aac,.ogg,.oga,.opus,.wav,.aiff,.aif,.ape,.dsf,.dff'

function formatDuration(seconds: number) {
  if (!seconds || seconds <= 0) return '—'
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

function formatSize(bytes: number) {
  if (!bytes || bytes <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB']
  let value = bytes
  let i = 0
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024
    i++
  }
  return `${value.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

function formatSample(song: LowBitrateSong) {
  const parts: string[] = []
  if (song.sampleRate > 0) {
    const khz = song.sampleRate / 1000
    parts.push(`${Number.isInteger(khz) ? khz : khz.toFixed(1)} kHz`)
  }
  if (song.bitDepth > 0) parts.push(`${song.bitDepth}-bit`)
  if (song.channels > 0) parts.push(`${song.channels}ch`)
  return parts.length ? parts.join(' · ') : '—'
}

export default function LowBitrate() {
  const t = useT()
  const { message, modal } = App.useApp()
  const [songs, setSongs] = useState<LowBitrateSong[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [threshold, setThreshold] = useState(320)
  const [thresholdDraft, setThresholdDraft] = useState<number | null>(320)
  const [savingThreshold, setSavingThreshold] = useState(false)
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [loading, setLoading] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [error, setError] = useState('')
  const [replacing, setReplacing] = useState('')
  const [merging, setMerging] = useState('')
  const [deleting, setDeleting] = useState('')
  const [spectrum, setSpectrum] = useState<LowBitrateSong | null>(null)
  const [reloadToken, setReloadToken] = useState(0)
  const seq = useRef(0)
  const [pickerSong, setPickerSong] = useState<LowBitrateSong | null>(null)
  const [pickerQuery, setPickerQuery] = useState('')
  const [pickerPage, setPickerPage] = useState(1)
  const [pickerSongs, setPickerSongs] = useState<LibrarySong[]>([])
  const [pickerTotal, setPickerTotal] = useState(0)
  const [pickerLoading, setPickerLoading] = useState(false)
  const [pickerError, setPickerError] = useState('')
  const pickerSeq = useRef(0)

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebounced(query.trim())
      setPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [query])

  useEffect(() => {
    setThresholdDraft(threshold)
  }, [threshold])

  const load = useCallback(async () => {
    const id = ++seq.current
    setLoading(true)
    setError('')
    const params = new URLSearchParams({
      page: String(page),
      perPage: String(PAGE_SIZE),
    })
    if (debounced) params.set('q', debounced)
    try {
      const next = await api<LowBitrateList>(
        `/api/admin/library/low-bitrate?${params.toString()}`,
      )
      if (id !== seq.current) return
      if ((next.songs ?? []).length === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setSongs(next.songs ?? [])
      setTotal(next.total)
      setThreshold(next.threshold)
    } catch (err) {
      if (id === seq.current) {
        setError(err instanceof ApiError ? err.message : t('无法读取低码率歌曲'))
      }
    } finally {
      if (id === seq.current) setLoading(false)
    }
  }, [page, debounced, reloadToken])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (!pickerSong) return
    const id = ++pickerSeq.current
    const timer = window.setTimeout(async () => {
      setPickerLoading(true)
      setPickerError('')
      const params = new URLSearchParams({
        kind: 'songs',
        page: String(pickerPage),
        perPage: '20',
      })
      if (pickerQuery.trim()) params.set('q', pickerQuery.trim())
      try {
        const next = await api<LibraryBrowse>(
          `/api/admin/library/browse?${params.toString()}`,
        )
        if (id !== pickerSeq.current) return
        setPickerSongs(next.songs ?? [])
        setPickerTotal(next.total)
      } catch (err) {
        if (id === pickerSeq.current) {
          setPickerError(err instanceof ApiError ? err.message : t('无法读取曲库歌曲'))
        }
      } finally {
        if (id === pickerSeq.current) setPickerLoading(false)
      }
    }, pickerQuery.trim() ? 250 : 0)
    return () => window.clearTimeout(timer)
  }, [pickerSong, pickerQuery, pickerPage])

  const saveThreshold = async () => {
    if (!thresholdDraft || thresholdDraft < 64 || thresholdDraft > 1024) {
      setError(t('阈值需在 64–1024 kbps 之间'))
      return
    }
    setSavingThreshold(true)
    setError('')
    try {
      const saved = await api<{ threshold: number }>(
        '/api/admin/library/low-bitrate/settings',
        {
          method: 'PUT',
          body: JSON.stringify({ threshold: thresholdDraft }),
        },
      )
      setThreshold(saved.threshold)
      setPage(1)
      setReloadToken((v) => v + 1)
      message.success(t('低码率阈值已保存'))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setSavingThreshold(false)
    }
  }

  const exportCsv = async () => {
    setExporting(true)
    setError('')
    try {
      const params = new URLSearchParams()
      if (debounced) params.set('q', debounced)
      const queryString = params.toString()
      const res = await fetch(
        `/api/admin/library/low-bitrate/export${queryString ? `?${queryString}` : ''}`,
        { credentials: 'same-origin' },
      )
      if (!res.ok) {
        let message = `HTTP ${res.status}`
        try {
          const data = (await res.json()) as { error?: unknown }
          if (typeof data?.error === 'string' && data.error) message = data.error
        } catch {
          // keep HTTP status fallback
        }
        throw new Error(message)
      }
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = `low-bitrate-${new Date().toISOString().slice(0, 19).replace(/[-:T]/g, '')}.csv`
      document.body.appendChild(link)
      link.click()
      link.remove()
      URL.revokeObjectURL(url)
      message.success(t('已导出 CSV'))
    } catch (err) {
      setError(err instanceof Error ? err.message : t('导出失败'))
    } finally {
      setExporting(false)
    }
  }

  const replaceSong = async (song: LowBitrateSong, file: File) => {
    setReplacing(song.id)
    setError('')
    try {
      const form = new FormData()
      form.append('file', file, file.name)
      const result = await api<ReplaceResult>(
        `/api/admin/library/low-bitrate/replace?id=${encodeURIComponent(song.id)}`,
        { method: 'POST', body: form },
      )
      const cacheText =
        result.clearedTranscode > 0
          ? t('已清理 {0} 个转码缓存', result.clearedTranscode)
          : t('缓存已清理')
      const detail = result.lyricsRebuilt ? `${cacheText} · ${t('歌词已重建')}` : cacheText
      message.success(
        t(
          '已替换「{0}」: {1} → {2} kbps · {3}',
          song.title,
          result.oldBitRate,
          result.song.bitRate,
          detail,
        ),
      )
      window.dispatchEvent(new CustomEvent('mingyu-song-updated', { detail: { id: song.id } }))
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

  const openLibraryPicker = (song: LowBitrateSong) => {
    pickerSeq.current++
    setPickerSong(song)
    setPickerQuery(song.title)
    setPickerPage(1)
    setPickerSongs([])
    setPickerTotal(0)
    setPickerError('')
  }

  const replaceFromLibrary = async (song: LowBitrateSong, source: LibrarySong) => {
    setMerging(song.id)
    setError('')
    try {
      const result = await api<MergeResult>(
        `/api/admin/library/low-bitrate/replace-from-library?id=${encodeURIComponent(song.id)}`,
        { method: 'POST', body: JSON.stringify({ sourceId: source.id }) },
      )
      const cacheText =
        result.clearedTranscode > 0
          ? t('已清理 {0} 个转码缓存', result.clearedTranscode)
          : t('缓存已清理')
      const lyricText = result.lyricsQueued
        ? t('旧歌词未迁移，已为新曲目重新匹配')
        : t('保留新曲目当前歌词')
      message.success(
        t(
          '已用「{0}」替换「{1}」: {2} → {3} kbps · {4} · {5}',
          source.title,
          song.title,
          result.oldBitRate,
          result.song.bitRate,
          cacheText,
          lyricText,
        ),
      )
      window.dispatchEvent(
        new CustomEvent('mingyu-song-updated', { detail: { id: result.song.id } }),
      )
      setPickerSong(null)
      setReloadToken((v) => v + 1)
    } catch (err) {
      const text = err instanceof ApiError ? err.message : t('替换失败')
      setError(text)
      message.error(text)
      throw err
    } finally {
      setMerging('')
    }
  }

  const confirmLibraryReplace = (song: LowBitrateSong, source: LibrarySong) => {
    modal.confirm({
      title: t('用库内曲目替换「{0}」？', song.title),
      content: (
        <Flex vertical gap={8}>
          <Typography.Text>
            {t('将使用「{0}」（{1} kbps）替换低码率曲目', source.title, source.bitRate)}
          </Typography.Text>
          <Typography.Text type="secondary">
            {t(
              '替换后保留选中曲目的 ID、文件与元数据；原曲目的歌单、收藏、播放历史等记录会合并到选中曲目，原低码率文件将被删除。歌词不会迁移，以选中曲目当前歌词为准，没有歌词时会重新匹配。',
            )}
          </Typography.Text>
        </Flex>
      ),
      okText: t('确认替换'),
      cancelText: t('取消'),
      onOk: () => replaceFromLibrary(song, source),
    })
  }

  const deleteSong = async (song: LowBitrateSong) => {
    setDeleting(song.id)
    setError('')
    try {
      await api(`/api/admin/library/track?id=${encodeURIComponent(song.id)}`, {
        method: 'DELETE',
      })
      message.success(t('已删除: {0}', song.title))
      window.dispatchEvent(new CustomEvent('mingyu-song-updated', { detail: { id: song.id } }))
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

  const confirmDelete = (song: LowBitrateSong) => {
    modal.confirm({
      title: t('从曲库删除「{0}」?', song.title),
      content: t('音频文件和封面会从磁盘删除，歌单和收藏中的记录也会移除。'),
      okText: t('删除'),
      cancelText: t('取消'),
      okButtonProps: { danger: true },
      onOk: () => deleteSong(song),
    })
  }

  const confirmReplace = (song: LowBitrateSong, file: File) => {
    modal.confirm({
      title: t('替换低码率歌曲「{0}」？', song.title),
      content: (
        <Flex vertical gap={8}>
          <Typography.Text>{t('将上传: {0}', file.name)}</Typography.Text>
          <Typography.Text type="secondary">
            {t(
              '替换后保留歌曲 ID、来源、收藏、歌单与收听次数；将重新解析歌曲信息并清理转码与播放缓存；歌词会重置为源歌词/普通歌词，高精度歌词、人工歌词与偏移全部作废并允许重新生成。',
            )}
          </Typography.Text>
        </Flex>
      ),
      okText: t('上传并替换'),
      cancelText: t('取消'),
      onOk: () => replaceSong(song, file),
    })
  }

  return (
    <Flex vertical gap={16}>
      <Card>
        <Flex justify="space-between" align="center" gap={12} wrap>
          <Space wrap>
            <Typography.Text>{t('低码率阈值')}</Typography.Text>
            <InputNumber
              min={64}
              max={1024}
              step={32}
              value={thresholdDraft}
              disabled={savingThreshold}
              onChange={(value) =>
                setThresholdDraft(typeof value === 'number' ? value : null)
              }
              addonAfter="kbps"
              style={{ width: 150 }}
            />
            <Button
              type="primary"
              loading={savingThreshold}
              disabled={
                !thresholdDraft ||
                thresholdDraft === threshold ||
                thresholdDraft < 64 ||
                thresholdDraft > 1024
              }
              onClick={() => void saveThreshold()}
            >
              {t('保存阈值')}
            </Button>
          </Space>
          <Space wrap>
            <Tag>{t('当前阈值 {0} kbps', threshold)}</Tag>
            <Tag color={total > 0 ? 'gold' : 'default'}>
              {t('共 {0} 首低码率歌曲', total)}
            </Tag>
          </Space>
        </Flex>
        <Alert
          style={{ marginTop: 14 }}
          type="info"
          showIcon
          message={t(
            '低于阈值的有损歌曲会列在这里。上传替换文件后保留歌曲 ID、来源、收藏、歌单与收听次数，重新探测并更新码率等信息，同时清理转码与播放缓存；歌词会重置为源歌词/普通歌词，高精度歌词、人工歌词与偏移全部作废并允许重新生成。',
          )}
        />
      </Card>

      <Card>
        <Flex justify="space-between" align="center" gap={12} wrap style={{ marginBottom: 16 }}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t('搜索歌曲名、歌手、专辑或 ID')}
            style={{ maxWidth: 360 }}
          />
          <Space wrap>
            <Button
              icon={<DownloadOutlined />}
              loading={exporting}
              onClick={() => void exportCsv()}
            >
              {t('导出 CSV')}
            </Button>
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => setReloadToken((v) => v + 1)}
            >
              {t('刷新')}
            </Button>
          </Space>
        </Flex>
        {error ? (
          <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} />
        ) : null}
        <Table<LowBitrateSong>
          rowKey="id"
          loading={loading}
          dataSource={songs}
          size="small"
          scroll={{ x: 1300 }}
          locale={{
            emptyText: debounced
              ? t('没有匹配的歌曲。')
              : t('曲库中没有低码率歌曲。'),
          }}
          pagination={{
            current: page,
            pageSize: PAGE_SIZE,
            total,
            showSizeChanger: false,
            onChange: setPage,
          }}
          columns={[
            {
              title: t('封面'),
              key: 'cover',
              width: 64,
              render: (_, song) => (
                <AdminCover id={song.cover} label={song.album || song.title} version={0} />
              ),
            },
            {
              title: t('标题'),
              key: 'title',
              width: 230,
              ellipsis: true,
              render: (_, song) => (
                <Flex vertical gap={2} style={{ minWidth: 0 }}>
                  <Typography.Text strong ellipsis style={{ maxWidth: 210 }}>
                    {song.title}
                  </Typography.Text>
                  <Typography.Text
                    type="secondary"
                    style={{ fontSize: 11 }}
                    ellipsis={{ tooltip: song.filePath }}
                  >
                    {song.filePath}
                  </Typography.Text>
                </Flex>
              ),
            },
            {
              title: t('歌手'),
              dataIndex: 'artist',
              key: 'artist',
              width: 150,
              ellipsis: true,
              render: (value?: string) => value || '—',
            },
            {
              title: t('专辑'),
              dataIndex: 'album',
              key: 'album',
              width: 160,
              ellipsis: true,
              render: (value?: string) => value || '—',
            },
            {
              title: t('来源'),
              key: 'source',
              width: 110,
              render: (_, song) => {
                const label = !song.source || song.source === 'local' ? t('本地') : song.source
                const tag = (
                  <Tag color={!song.source || song.source === 'local' ? undefined : 'blue'}>
                    {label}
                  </Tag>
                )
                return song.originUrl ? (
                  <Typography.Link href={song.originUrl} target="_blank" rel="noreferrer">
                    {tag}
                  </Typography.Link>
                ) : (
                  tag
                )
              },
            },
            {
              title: t('格式'),
              key: 'format',
              width: 120,
              render: (_, song) => (
                <Space size={4}>
                  <Tag>{song.suffix || '—'}</Tag>
                  {song.codec ? (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {song.codec}
                    </Typography.Text>
                  ) : null}
                </Space>
              ),
            },
            {
              title: t('码率'),
              dataIndex: 'bitRate',
              key: 'bitRate',
              width: 100,
              align: 'right',
              render: (value: number) => (
                <Tag color={value < 128 ? 'red' : 'gold'}>{value} kbps</Tag>
              ),
            },
            {
              title: t('采样率'),
              key: 'sample',
              width: 170,
              render: (_, song) => (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {formatSample(song)}
                </Typography.Text>
              ),
            },
            {
              title: t('时长'),
              dataIndex: 'duration',
              key: 'duration',
              width: 80,
              align: 'right',
              render: (value: number) => formatDuration(value),
            },
            {
              title: t('大小'),
              dataIndex: 'size',
              key: 'size',
              width: 90,
              align: 'right',
              render: (value: number) => formatSize(value),
            },
            {
              title: t('操作'),
              key: 'actions',
              width: 390,
              align: 'right',
              render: (_, song) => {
                const busyOther =
                  (Boolean(replacing) && replacing !== song.id) ||
                  (Boolean(merging) && merging !== song.id) ||
                  (Boolean(deleting) && deleting !== song.id)
                const busyAny = Boolean(replacing) || Boolean(merging) || Boolean(deleting)
                return (
                  <Space size={6}>
                    <Button
                      size="small"
                      icon={<AudioOutlined />}
                      onClick={() => setSpectrum(song)}
                    >
                      {t('频谱')}
                    </Button>
                    <Button
                      size="small"
                      icon={<SwapOutlined />}
                      loading={merging === song.id}
                      disabled={busyOther || busyAny}
                      onClick={() => openLibraryPicker(song)}
                    >
                      {t('库内替换')}
                    </Button>
                    <Upload
                      accept={AUDIO_ACCEPT}
                      showUploadList={false}
                      disabled={busyAny}
                      beforeUpload={(file) => {
                        if (!busyAny) confirmReplace(song, file as File)
                        return false
                      }}
                    >
                      <Button
                        size="small"
                        icon={<UploadOutlined />}
                        loading={replacing === song.id}
                        disabled={busyOther || busyAny}
                      >
                        {t('替换')}
                      </Button>
                    </Upload>
                    <Button
                      size="small"
                      danger
                      icon={<DeleteOutlined />}
                      loading={deleting === song.id}
                      disabled={busyOther || busyAny}
                      onClick={() => confirmDelete(song)}
                    >
                      {t('删除')}
                    </Button>
                  </Space>
                )
              },
            },
          ]}
        />
      </Card>
      <Modal
        open={Boolean(pickerSong)}
        title={pickerSong ? t('选择库内文件替换「{0}」', pickerSong.title) : ''}
        width={920}
        footer={null}
        destroyOnHidden
        onCancel={() => {
          if (!merging) {
            pickerSeq.current++
            setPickerSong(null)
          }
        }}
      >
        <Flex vertical gap={12}>
          <Typography.Text type="secondary">
            {t('选择曲库中的高码率曲目，用它替换并合并当前低码率曲目。')}
          </Typography.Text>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            value={pickerQuery}
            onChange={(event) => {
              setPickerQuery(event.target.value)
              setPickerPage(1)
            }}
            placeholder={t('搜索歌曲名或 ID')}
          />
          {pickerError ? <Alert type="error" showIcon message={pickerError} /> : null}
          <Table<LibrarySong>
            rowKey="id"
            size="small"
            loading={pickerLoading}
            dataSource={pickerSongs}
            locale={{ emptyText: t('没有匹配的歌曲。') }}
            pagination={{
              current: pickerPage,
              pageSize: 20,
              total: pickerTotal,
              showSizeChanger: false,
              onChange: setPickerPage,
            }}
            columns={[
              {
                title: t('标题'),
                dataIndex: 'title',
                key: 'title',
                ellipsis: true,
              },
              {
                title: t('歌手'),
                dataIndex: 'artist',
                key: 'artist',
                width: 130,
                ellipsis: true,
                render: (value?: string) => value || '—',
              },
              {
                title: t('专辑'),
                dataIndex: 'album',
                key: 'album',
                width: 160,
                ellipsis: true,
                render: (value?: string) => value || '—',
              },
              {
                title: t('格式'),
                key: 'format',
                width: 90,
                render: (_, item) => (
                  <Space size={4}>
                    <Tag>{item.suffix || '—'}</Tag>
                  </Space>
                ),
              },
              {
                title: t('码率'),
                dataIndex: 'bitRate',
                key: 'bitRate',
                width: 100,
                align: 'right',
                render: (value: number) => <Tag>{value} kbps</Tag>,
              },
              {
                title: t('时长'),
                dataIndex: 'duration',
                key: 'duration',
                width: 70,
                align: 'right',
                render: (value: number) => formatDuration(value),
              },
              {
                title: t('操作'),
                key: 'actions',
                width: 90,
                align: 'right',
                render: (_, item) =>
                  item.id === pickerSong?.id ? (
                    <Tag>{t('当前歌曲')}</Tag>
                  ) : (
                    <Button
                      size="small"
                      type="primary"
                      disabled={Boolean(merging)}
                      onClick={() => pickerSong && confirmLibraryReplace(pickerSong, item)}
                    >
                      {t('选择')}
                    </Button>
                  ),
              },
            ]}
          />
        </Flex>
      </Modal>
      <SpectrogramModal song={spectrum} onClose={() => setSpectrum(null)} />
    </Flex>
  )
}
