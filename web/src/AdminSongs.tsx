import { useCallback, useEffect, useRef, useState } from 'react'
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
  Progress,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  AudioOutlined,
  DeleteOutlined,
  EditOutlined,
  LockOutlined,
  ReloadOutlined,
  SearchOutlined,
  UnlockOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { BulkEdit } from './Maintenance'
import SpectrogramModal from './SpectrogramModal'
import SongQualityTag from './SongQualityTag'
import { localSong, type PlayerSong } from './player'
import { coverUrl, type ArtistRef } from './v1'
import { ResponsiveImg } from './ResponsiveImg'
import { ArtistLinks } from './ArtistLinks'
import { AddedTime, useAdminLibrarySort } from './AdminLibrarySort'
import { useT } from './i18n'

type AdminSong = {
  id: string
  title: string
  artistId: string
  artist: string
  artists?: ArtistRef[]
  albumId: string
  album: string
  track: number
  disc: number
  year: number
  duration: number
  suffix: string
  bitRate: number
  size: number
  fileMTime: number
  createdAt: string
  source: string
  originType: string
  originId: string
  originUrl: string
  staged: boolean
  locked: boolean
  note: string
  cover: string
  qualityStatus?: string
  qualityVerdict?: string
}

type AudioQualityStatus = {
  enabled: boolean
  total: number
  queued: number
  running: number
  done: number
  failed: number
  verdicts: Record<string, number>
  currentTrack?: string
  currentTitle?: string
  currentArtist?: string
}

type SongList = {
  songs: AdminSong[]
  total: number
  page: number
  perPage: number
}

const PAGE_SIZE = 30

function SongCoverImage({ song, version }: { song: AdminSong; version: number }) {
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [song.cover, version])
  const letter = (song.album || song.title || '?').trim().slice(0, 1).toUpperCase()
  if (!song.cover || failed) {
    return <span className="admin-artist-avatar placeholder">{letter}</span>
  }
  return (
    <ResponsiveImg
      className="admin-artist-avatar"
      src={coverUrl(song.cover, version)}
      alt=""
      loading="lazy"
      onError={() => setFailed(true)}
    />
  )
}

function formatDuration(seconds: number) {
  if (!seconds || seconds <= 0) return '—'
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

export default function AdminSongs() {
  const t = useT()
  const { message } = App.useApp()
  const [songs, setSongs] = useState<AdminSong[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const { sort, order, control } = useAdminLibrarySort('songs', setPage)
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [qualityFilter, setQualityFilter] = useState('')
  const [qualityStatus, setQualityStatus] = useState<AudioQualityStatus | null>(null)
  const [togglingQuality, setTogglingQuality] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [coverVersion, setCoverVersion] = useState(0)
  const [picked, setPicked] = useState<PlayerSong[]>([])
  const [editing, setEditing] = useState<AdminSong | null>(null)
  const [form, setForm] = useState({ title: '', artist: '', album: '', year: 0, note: '' })
  const [saving, setSaving] = useState(false)
  const [locking, setLocking] = useState('')
  const [deleting, setDeleting] = useState('')
  const [spectrum, setSpectrum] = useState<AdminSong | null>(null)
  const seq = useRef(0)

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebounced(query.trim())
      setPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [query])

  const load = useCallback(async () => {
    const id = ++seq.current
    setLoading(true)
    setError('')
    const params = new URLSearchParams({
      kind: 'songs',
      page: String(page),
      perPage: String(PAGE_SIZE),
      sort, order,
    })
    if (debounced) params.set('q', debounced)
    if (qualityFilter) params.set('audioQuality', qualityFilter)
    try {
      const next = await api<SongList>(`/api/admin/library/browse?${params.toString()}`)
      if (id !== seq.current) return
      if ((next.songs ?? []).length === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setSongs(next.songs ?? [])
      setTotal(next.total)
    } catch (err) {
      if (id === seq.current) {
        setError(err instanceof ApiError ? err.message : t('无法读取曲库内容'))
      }
    } finally {
      if (id === seq.current) setLoading(false)
    }
  }, [page, debounced, qualityFilter, sort, order])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    let cancelled = false
    const tick = () => {
      api<AudioQualityStatus>('/api/admin/library/quality/status')
        .then((next) => {
          if (!cancelled) setQualityStatus(next)
        })
        .catch(() => {})
    }
    tick()
    const timer = window.setInterval(tick, 3000)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [])

  const toggleQualityDetection = async (enabled: boolean) => {
    setTogglingQuality(true)
    try {
      await api('/api/admin/library/quality/settings', {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      })
      setQualityStatus((prev) => (prev ? { ...prev, enabled } : prev))
      message.success(enabled ? t('已启用音频质检') : t('已关闭音频质检'))
    } catch (err) {
      message.error(err instanceof ApiError ? err.message : t('音频质检设置失败'))
    } finally {
      setTogglingQuality(false)
    }
  }

  const refresh = () => {
    void load()
  }

  const openEdit = (song: AdminSong) => {
    if (song.locked) {
      message.warning(t('曲目已锁定，请先解锁再编辑'))
      return
    }
    setEditing(song)
    setForm({
      title: song.title,
      artist: song.artist,
      album: song.album,
      year: song.year,
      note: song.note,
    })
    setError('')
  }

  const saveEdit = async () => {
    if (!editing) return
    const title = form.title.trim()
    const artist = form.artist.trim()
    if (!title || !artist) {
      setError(t('标题和歌手不能为空'))
      return
    }
    setSaving(true)
    setError('')
    try {
      await api(`/api/admin/library/track?id=${encodeURIComponent(editing.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          title,
          artist,
          album: form.album.trim(),
          year: Number(form.year) || 0,
          note: form.note.trim(),
        }),
      })
      message.success(t('已保存'))
      setEditing(null)
      setCoverVersion((v) => v + 1)
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const toggleLock = async (song: AdminSong) => {
    setLocking(song.id)
    setError('')
    try {
      await api(`/api/admin/library/track?id=${encodeURIComponent(song.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ locked: !song.locked }),
      })
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('锁定设置失败'))
    } finally {
      setLocking('')
    }
  }

  const deleteSong = async (song: AdminSong) => {
    setDeleting(song.id)
    setError('')
    try {
      await api(`/api/admin/library/track?id=${encodeURIComponent(song.id)}`, { method: 'DELETE' })
      message.success(t('已删除: {0}', song.title))
      setCoverVersion((v) => v + 1)
      await load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('删除失败'))
    } finally {
      setDeleting('')
    }
  }

  return (
    <Card>
      <Flex justify="space-between" align="center" gap={12} wrap style={{ marginBottom: 16 }}>
        <Space wrap>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t('搜索歌曲名、歌手、专辑或 ID')}
            style={{ maxWidth: 360 }}
          />
          {control}
          <Select
            value={qualityFilter}
            onChange={(value) => {
              setQualityFilter(value)
              setPage(1)
            }}
            style={{ width: 170 }}
            options={[
              { value: '', label: t('全部质检标签') },
              { value: 'pending', label: t('待检测') },
              { value: 'genuine', label: t('真无损 / 正常') },
              { value: 'suspicious', label: t('疑似') },
              { value: 'fake_lossless', label: t('疑似假无损') },
              { value: 'fake_bitrate', label: t('疑似假高码率') },
              { value: 'upsampled', label: t('疑似升频') },
              { value: 'fake_bitdepth', label: t('疑似假位深') },
              { value: 'low_bitrate', label: t('低码率') },
              { value: 'failed', label: t('检测失败') },
            ]}
          />
        </Space>
        <Space wrap>
          {picked.length > 0 ? (
            <>
              <Typography.Text type="secondary">
                {t('已选 {0} 首', picked.length)}
              </Typography.Text>
              <BulkEdit
                picked={picked}
                refresh={() => {
                  setPicked([])
                  refresh()
                }}
              />
              <Button type="text" onClick={() => setPicked([])}>
                {t('取消选择')}
              </Button>
            </>
          ) : null}
          <Button icon={<ReloadOutlined />} loading={loading} onClick={refresh}>
            {t('刷新')}
          </Button>
        </Space>
      </Flex>
      {qualityStatus ? (
        <Card size="small" style={{ marginBottom: 12 }}>
          <Flex vertical gap={8}>
            <Flex justify="space-between" align="center" wrap gap={8}>
              <Space size={10} wrap>
                <Typography.Text strong>{t('音频质检')}</Typography.Text>
                <Switch
                  checked={qualityStatus.enabled}
                  loading={togglingQuality}
                  onChange={(checked) => void toggleQualityDetection(checked)}
                />
                <Typography.Text type="secondary">
                  {qualityStatus.enabled ? t('音频质检已启用') : t('音频质检默认关闭')}
                </Typography.Text>
              </Space>
              {qualityStatus.enabled && qualityStatus.total > 0 ? (
                <Typography.Text type="secondary">
                  {t('{0} / {1}', qualityStatus.done, qualityStatus.total)}
                </Typography.Text>
              ) : null}
            </Flex>
            {qualityStatus.enabled ? (
              qualityStatus.total > 0 ? (
                <>
                  <Progress
                    percent={Math.round((qualityStatus.done / qualityStatus.total) * 100)}
                    status={qualityStatus.running > 0 ? 'active' : 'normal'}
                    showInfo={false}
                  />
                  <Space wrap size={6}>
                    <Tag>{t('待检测 {0}', qualityStatus.queued)}</Tag>
                    <Tag color="processing">{t('检测中 {0}', qualityStatus.running)}</Tag>
                    <Tag color="green">{t('已完成 {0}', qualityStatus.done)}</Tag>
                    {qualityStatus.failed > 0 ? <Tag color="red">{t('失败 {0}', qualityStatus.failed)}</Tag> : null}
                    {(qualityStatus.verdicts.suspicious ?? 0) > 0 ? (
                      <Tag color="gold">{t('疑似 {0}', qualityStatus.verdicts.suspicious)}</Tag>
                    ) : null}
                    {(qualityStatus.verdicts.fake_lossless ?? 0) > 0 ? (
                      <Tag color="red">{t('假无损 {0}', qualityStatus.verdicts.fake_lossless)}</Tag>
                    ) : null}
                    {(qualityStatus.verdicts.upsampled ?? 0) > 0 ? (
                      <Tag color="red">{t('升频 {0}', qualityStatus.verdicts.upsampled)}</Tag>
                    ) : null}
                    {(qualityStatus.verdicts.fake_bitdepth ?? 0) > 0 ? (
                      <Tag color="red">{t('假位深 {0}', qualityStatus.verdicts.fake_bitdepth)}</Tag>
                    ) : null}
                    {(qualityStatus.verdicts.fake_bitrate ?? 0) > 0 ? (
                      <Tag color="red">{t('假高码率 {0}', qualityStatus.verdicts.fake_bitrate)}</Tag>
                    ) : null}
                  </Space>
                  {qualityStatus.running > 0 && qualityStatus.currentTitle ? (
                    <Typography.Text type="secondary" ellipsis>
                      {t('正在检测：{0}', qualityStatus.currentTitle)}
                    </Typography.Text>
                  ) : null}
                </>
              ) : (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('开启后后台将自动扫描现有歌曲，并自动检测新入库歌曲')}
                </Typography.Text>
              )
            ) : (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {t('默认关闭；开启后后台会自动扫描现有歌曲并检测新入库歌曲')}
              </Typography.Text>
            )}
          </Flex>
        </Card>
      ) : null}
      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} /> : null}
      <Table<AdminSong>
        rowKey="id"
        loading={loading}
        dataSource={songs}
        size="small"
        scroll={{ x: 1370 }}
        rowSelection={{
          preserveSelectedRowKeys: true,
          selectedRowKeys: picked.map((song) => song.id),
          onChange: (_, rows) => setPicked(rows.map(localSong)),
        }}
        locale={{
          emptyText: debounced ? t('没有匹配的歌曲。') : t('曲库还是空的。'),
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
            render: (_, song) => <SongCoverImage song={song} version={coverVersion} />,
          },
          {
            title: t('标题'),
            key: 'title',
            width: 220,
            ellipsis: true,
            render: (_, song) => (
              <Space size={6}>
                <Typography.Text strong ellipsis style={{ maxWidth: 180 }}>
                  {song.title}
                </Typography.Text>
                {song.staged ? <Tag color="gold">{t('待自动整理')}</Tag> : null}
                <SongQualityTag
                  quality={{
                    status: song.qualityStatus,
                    verdict: song.qualityVerdict,
                  }}
                />
              </Space>
            ),
          },
          {
            title: t('歌手'),
            dataIndex: 'artist',
            key: 'artist',
            width: 150,
            ellipsis: true,
            render: (_, song) => <ArtistLinks credit={song} />,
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
            title: t('年份'),
            dataIndex: 'year',
            key: 'year',
            width: 70,
            align: 'right',
            render: (value?: number) => value || '—',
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
            title: t('入库时间'),
            dataIndex: 'createdAt',
            width: 190,
            render: (value: string) => <AddedTime value={value} />,
          },
          {
            title: t('备注'),
            dataIndex: 'note',
            key: 'note',
            width: 160,
            ellipsis: true,
            render: (value?: string) =>
              value ? (
                <Tooltip title={value}>
                  <Typography.Text type="secondary">{value}</Typography.Text>
                </Tooltip>
              ) : (
                '—'
              ),
          },
          {
            title: t('操作'),
            key: 'actions',
            width: 320,
            align: 'right',
            render: (_, song) => (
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
                  icon={<EditOutlined />}
                  onClick={() => openEdit(song)}
                  disabled={saving}
                  title={song.locked ? t('先解锁再编辑') : t('编辑')}
                >
                  {t('编辑')}
                </Button>
                <Button
                  size="small"
                  icon={song.locked ? <UnlockOutlined /> : <LockOutlined />}
                  onClick={() => void toggleLock(song)}
                  loading={locking === song.id}
                >
                  {song.locked ? t('解锁') : t('锁定')}
                </Button>
                <Popconfirm
                  title={t('从曲库删除「{0}」?', song.title)}
                  description={t('音频文件和封面会从磁盘删除，歌单和收藏中的记录也会移除。')}
                  okText={t('删除')}
                  cancelText={t('取消')}
                  okButtonProps={{ danger: true }}
                  onConfirm={() => void deleteSong(song)}
                >
                  <Button
                    size="small"
                    danger
                    icon={<DeleteOutlined />}
                    loading={deleting === song.id}
                  >
                    {t('删除')}
                  </Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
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
          <Form.Item label={t('标题')}>
            <Input
              autoFocus
              value={form.title}
              onChange={(event) => setForm({ ...form, title: event.target.value })}
            />
          </Form.Item>
          <Form.Item label={t('歌手')}>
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
          <Form.Item label={t('备注')}>
            <Input.TextArea
              rows={3}
              value={form.note}
              onChange={(event) => setForm({ ...form, note: event.target.value })}
            />
          </Form.Item>
        </Form>
        {editing ? (
          <Descriptions size="small" column={1} style={{ marginTop: 8 }}>
            <Descriptions.Item label="ID">
              <Typography.Text code>{editing.id}</Typography.Text>
            </Descriptions.Item>
          </Descriptions>
        ) : null}
      </Modal>
      <SpectrogramModal song={spectrum} onClose={() => setSpectrum(null)} />
    </Card>
  )
}
