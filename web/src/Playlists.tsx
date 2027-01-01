import { useCallback, useEffect, useState, useRef } from 'react'
import { ArtistLinks, Credits, Entity, useMusic } from './Music'
import { useQueryParam } from './router'
import { SmartPlaylists } from './SmartPlaylists'
import {
  Alert,
  Input,
  App,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Space,
  Spin,
  Table,
  Tag,
  Popconfirm,
  Typography,
  Upload,
} from 'antd'
import {
  DeleteOutlined,
  EditOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import { squareJpeg } from './image'
import { BatchPlay, localSong, QueueActions, usePlayer } from './player'
import type { PlaylistEntry } from './types'
import {
  deletePlaylist,
  getPlaylist,
  listPlaylists,
  playlistCoverSrc,
  playlistError,
  removePlaylistCover,
  removePlaylistEntries,
  updatePlaylist,
  uploadPlaylistCover,
  type PlaylistDetailView,
  type PlaylistEntryView,
  type PlaylistSummaryView,
} from './v1-playlists'
import { useT } from './i18n'
import { ResponsiveImg } from './ResponsiveImg'

// Playlist covers are shown small in the grid and medium in the detail header,
// so 512px is plenty and keeps the uploaded JPEG tiny.
const COVER_SIZE = 512

function playlistSong(entry: PlaylistEntry) {
  const base = localSong(entry)
  return entry.source && entry.source !== 'local'
    ? { ...base, source: entry.source, local: false }
    : base
}

export default function Playlists() {
  const t = useT()
  const music = useMusic(),
    [requested, selectPlaylist] = useQueryParam('id', '')
  const [nameDraft, setNameDraft] = useState<string | null>(null)
  const [renaming, setRenaming] = useState(false)
  const cancelEditRef = useRef(false)
  const generation = useRef(0)
  const { message } = App.useApp()
  const [items, setItems] = useState<PlaylistSummaryView[]>([])
  const [detail, setDetail] = useState<PlaylistDetailView | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [bust, setBust] = useState(0)
  const { current, playing, play } = usePlayer()
  const [picked, setPicked] = useState<number[]>([])
  useEffect(() => setPicked([]), [detail?.id, detail?.changedAt])
  useEffect(() => setNameDraft(null), [detail?.id])

  const coverURL = (p: { id: string; coverVersion: number }) => playlistCoverSrc(p, bust)

  const loadList = useCallback(async (): Promise<PlaylistSummaryView[]> => {
    try {
      const next = await listPlaylists()
      setItems(next)
      setError('')
      return next
    } catch (err) {
      setError(playlistError(err, t('无法读取播放列表')))
      return []
    } finally {
      setLoading(false)
    }
  }, [])

  const open = useCallback(async (id: string) => {
    const seq = ++generation.current
    setError('')
    try {
      const result = await getPlaylist(id)
      if (seq === generation.current) setDetail(result)
    } catch (err) {
      if (seq !== generation.current) return
      setDetail(null)
      setError(playlistError(err, t('无法读取播放列表')))
    }
  }, [])

  const refresh = useCallback(async () => {
    await loadList()
    if (detail) await open(detail.id)
  }, [detail, loadList, open])

  useEffect(() => {
    let active = true
    void (async () => {
      const list = await loadList()
      if (!active) return
      const target = requested || list[0]?.id || ''
      if (target) await open(target)
      else setDetail(null)
    })()
    return () => {
      active = false
      generation.current++
    }
  }, [requested, music.version, loadList, open])

  const uploadCover = async (file: File) => {
    if (!detail) return
    setBusy(true)
    setError('')
    try {
      const blob = await squareJpeg(file, COVER_SIZE)
      const res = await uploadPlaylistCover(detail.id, blob)
      setBust((v) => v + 1)
      setDetail((d) => (d ? { ...d, hasCover: res.hasCover, coverVersion: res.coverVersion } : d))
      setItems((list) =>
        list.map((p) =>
          p.id === detail.id ? { ...p, hasCover: res.hasCover, coverVersion: res.coverVersion } : p,
        ),
      )
      message.success(t('封面已更新'))
    } catch (err) {
      setError(playlistError(err, t('上传封面失败')))
    } finally {
      setBusy(false)
    }
  }

  const removeCover = async () => {
    if (!detail) return
    setBusy(true)
    setError('')
    try {
      const res = await removePlaylistCover(detail.id)
      setBust((v) => v + 1)
      setDetail((d) => (d ? { ...d, hasCover: res.hasCover, coverVersion: res.coverVersion } : d))
      setItems((list) =>
        list.map((p) =>
          p.id === detail.id ? { ...p, hasCover: res.hasCover, coverVersion: res.coverVersion } : p,
        ),
      )
      message.success(t('封面已移除'))
    } catch (err) {
      setError(playlistError(err, t('移除封面失败')))
    } finally {
      setBusy(false)
    }
  }

  const removePlaylist = async () => {
    if (!detail) return
    setBusy(true)
    setError('')
    try {
      await deletePlaylist(detail.id, detail.revision)
      const list = await loadList()
      setDetail(null)
      selectPlaylist(list[0]?.id || '')
      if (list.length > 0) await open(list[0].id)
      message.success(t('歌单已删除'))
    } catch (err) {
      setError(playlistError(err, t('删除歌单失败')))
    } finally {
      setBusy(false)
    }
  }

  const saveName = async () => {
    if (nameDraft === null || renaming || !detail) return
    const name = nameDraft.trim()
    if (!name || name === detail.name) {
      setNameDraft(null)
      return
    }
    const playlistID = detail.id
    setRenaming(true)
    setBusy(true)
    setError('')
    try {
      const updated = await updatePlaylist(playlistID, detail.revision, { name })
      setDetail((d) => (d?.id === playlistID ? updated : d))
      setNameDraft(null)
      try {
        setItems(await listPlaylists())
      } catch (listErr) {
        setError(playlistError(listErr, t('无法刷新歌单列表')))
      }
      message.success(t('歌单已更新'))
    } catch (err) {
      setError(playlistError(err, t('更新歌单失败')))
    } finally {
      setRenaming(false)
      setBusy(false)
    }
  }

  const entries = detail?.entries.map((entry, position) => ({ ...entry, position })) ?? []
  // Preserve original positions for removal, including repeated songs.
  const remove = async (keys: number[]) => {
    if (!detail) return
    const playlistID = detail.id
    setBusy(true)
    setError('')
    try {
      const updated = await removePlaylistEntries(
        playlistID,
        detail.revision,
        detail.entries,
        keys,
      )
      setDetail((d) => (d?.id === playlistID ? updated : d))
      try {
        setItems(await listPlaylists())
      } catch (listErr) {
        setError(playlistError(listErr, t('无法刷新歌单列表')))
      }
      message.success(t('歌单已更新'))
    } catch (err) {
      setError(playlistError(err, t('从歌单移除歌曲失败')))
    } finally {
      setBusy(false)
    }
  }
  const ready = entries.filter((e) => e.ready && !e.missing)
  const selection = ready
    .filter((e) => !picked.length || picked.includes(e.position))
    .map(playlistSong)
  const playEntry = (entry: PlaylistEntryView & { position: number }) => {
    if (!entry.ready) return
    void play(
      playlistSong(entry),
      ready.map(playlistSong),
      ready.indexOf(entry),
    ).catch(() => setError(t('无法播放,请确认音源可用')))
  }

  const missing = detail ? detail.entries.filter((e) => e.missing || !e.ready).length : 0

  return (
    <>
      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} /> : null}

      <Flex className="playlists-split" gap={16} align="stretch">
        <Card
          title={t('歌单')}
          extra={
            <Space>
              <Button
                size="small"
                type="primary"
                onClick={() => music.add([], true)}
              >
                {t('＋ 新建')}
              </Button>
              <Button
                size="small"
                icon={<ReloadOutlined />}
                onClick={() => void refresh()}
                disabled={busy || loading}
              >
                {t('刷新')}
              </Button>
            </Space>
          }
          style={{
            width: 300,
            flex: 'none',
            height: '100%',
            display: 'flex',
            flexDirection: 'column',
            overflow: 'hidden',
          }}
          styles={{ body: { flex: 1, minHeight: 0, overflowY: 'auto', padding: 8 } }}
        >
          <SmartPlaylists />
          {items.length === 0 && !loading ? (
            <Typography.Text type="secondary">
              {t('新建歌单后，可从搜索、曲库或播放队列添加歌曲。')}
            </Typography.Text>
          ) : loading ? (
            <Flex justify="center" style={{ padding: 24 }}>
              <Spin />
            </Flex>
          ) : (
            <Flex vertical gap={2}>
              {items.map((p) => {
                const active = detail?.id === p.id
                return (
                  <Flex
                    key={p.id}
                    className="music-item"
                    align="center"
                    gap={10}
                    onClick={() => {
                      if (!busy) selectPlaylist(p.id)
                    }}
                    style={{
                      cursor: 'pointer',
                      padding: '8px 10px',
                      background: active ? 'var(--accent-soft)' : undefined,
                    }}
                  >
                    <PlaylistCover name={p.name} src={p.hasCover ? coverURL(p) : ''} small />
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <Typography.Text strong ellipsis style={{ display: 'block' }}>
                        {p.name}
                      </Typography.Text>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                        {t('{0} 首 · {1}', p.songCount, formatDuration(p.duration))}
                      </Typography.Text>
                    </div>
                  </Flex>
                )
              })}
            </Flex>
          )}
        </Card>

        <div style={{ flex: 1, minWidth: 0, height: '100%', minHeight: 0, overflow: 'hidden' }}>
          {detail ? (
            <Card
              style={{
                height: '100%',
                maxHeight: '100%',
                display: 'flex',
                flexDirection: 'column',
                overflow: 'hidden',
              }}
              styles={{
                body: {
                  flex: 1,
                  minHeight: 0,
                  padding: 0,
                  display: 'flex',
                  flexDirection: 'column',
                  overflow: 'hidden',
                },
              }}
            >
              {/* The header stays pinned while the track table scrolls. */}
              <div className="playlist-head">
                <Flex gap={20} wrap align="flex-start">
                  <div className="playlist-cover-wrap">
                    <PlaylistCover
                      name={detail.name}
                      src={detail.hasCover ? coverURL(detail) : ''}
                      large
                    />
                    <div className="playlist-cover-mask">
                      <Upload
                        accept="image/jpeg,image/png,image/webp"
                        showUploadList={false}
                        disabled={busy}
                        beforeUpload={(file) => {
                          void uploadCover(file)
                          return false
                        }}
                      >
                        <Button
                          size="small"
                          icon={<UploadOutlined />}
                          loading={busy}
                          title={detail.hasCover ? t('更换封面') : t('上传封面')}
                        >
                          {detail.hasCover ? t('更换') : t('上传封面')}
                        </Button>
                      </Upload>
                      {detail.hasCover ? (
                        <Button
                          size="small"
                          danger
                          icon={<DeleteOutlined />}
                          onClick={() => void removeCover()}
                          disabled={busy}
                          title={t('移除封面')}
                        >
                          {t('移除')}
                        </Button>
                      ) : null}
                    </div>
                  </div>

                  <div style={{ flex: 1, minWidth: 260 }}>
                    <Flex align="flex-start" justify="space-between" gap={12}>
                      <Flex align="center" gap={6} style={{ minWidth: 0, flex: 1 }}>
                        {nameDraft !== null ? (
                          <Input
                            autoFocus
                            size="large"
                            maxLength={100}
                            disabled={renaming}
                            value={nameDraft}
                            onFocus={(e) => e.currentTarget.select()}
                            onChange={(e) => setNameDraft(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.key === 'Escape') {
                                cancelEditRef.current = true
                                setNameDraft(null)
                              } else if (e.key === 'Enter') {
                                e.preventDefault()
                                cancelEditRef.current = false
                                void saveName()
                              }
                            }}
                            onBlur={() => {
                              if (cancelEditRef.current) {
                                cancelEditRef.current = false
                                return
                              }
                              void saveName()
                            }}
                            style={{ maxWidth: 280 }}
                          />
                        ) : (
                          <>
                            <Typography.Title level={4} style={{ margin: 0, minWidth: 0 }}>
                              {detail.name}
                            </Typography.Title>
                            <Button
                              type="text"
                              size="small"
                              icon={<EditOutlined />}
                              title={t('重命名')}
                              aria-label={t('重命名')}
                              disabled={busy}
                              onClick={() => {
                                cancelEditRef.current = false
                                setNameDraft(detail.name)
                              }}
                            />
                          </>
                        )}
                      </Flex>
                      <Popconfirm
                        title={t('删除这个歌单?')}
                        description={t('歌单和封面将被移除，曲库中的歌曲不受影响。')}
                        okText={t('删除')}
                        cancelText={t('取消')}
                        okButtonProps={{ danger: true }}
                        onConfirm={() => void removePlaylist()}
                      >
                        <Button
                          danger
                          icon={<DeleteOutlined />}
                          disabled={busy}
                          loading={busy}
                        >
                          {t('删除歌单')}
                        </Button>
                      </Popconfirm>
                    </Flex>
                    <Descriptions
                      column={1}
                      size="small"
                      style={{ marginTop: 8 }}
                      items={[
                        {
                          key: 'meta',
                          label: t('统计'),
                          children: t('{0} 首 · 总时长 {1}', detail.songCount, formatDuration(detail.duration)),
                        },
                        { key: 'created', label: t('创建于'), children: formatDate(detail.createdAt) },
                        {
                          key: 'changed',
                          label: t('最近修改'),
                          children: formatDate(detail.changedAt),
                        },
                      ]}
                    />
                    {missing > 0 ? (
                      <Alert
                        type="warning"
                        showIcon
                        style={{ marginTop: 10 }}
                        message={t('{0} 首不在曲库里:删除或还没下载的歌曲不会出现在客户端歌单中。', missing)}
                      />
                    ) : null}
                    {!!picked.length && (
                      <Flex wrap gap={8} style={{ marginBottom: 10 }}>
                        <Popconfirm
                          title={t('从歌单移除 {0} 首？', picked.length)}
                          onConfirm={() => remove(picked)}
                        >
                          <Button disabled={busy} danger>
                            {t('移除所选')}
                          </Button>
                        </Popconfirm>
                      </Flex>
                    )}
                    <BatchPlay
                      songs={selection}
                      label={picked.length ? t('播放所选 · {0}', picked.length) : t('播放歌单')}
                    />
                  </div>
                </Flex>
              </div>

              <div className="playlist-list">
                <Table<PlaylistEntryView & { position: number }>
                  key={detail.id}
                  rowKey="position"
                  dataSource={entries}
                  rowSelection={{
                    columnWidth: 48,
                    selectedRowKeys: picked,
                    onChange: (keys) => setPicked(keys.map(Number)),
                    getCheckboxProps: (e) => ({ disabled: !e.ready || e.missing }),
                  }}
                  pagination={false}
                  size="small"
                  virtual={entries.length > 200}
                  scroll={entries.length > 200 ? { x: 900, y: 520 } : { x: 'max-content' }}
                  locale={{ emptyText: t('这个歌单还是空的。') }}
                  rowClassName={(entry) => (current?.id === entry.id ? 'now-playing-row' : '')}
                  columns={[
                    {
                      title: t('播放'),
                      key: 'play',
                      width: 82,
                      render: (_, entry) => (
                        <>
                          <Button
                            type="text"
                            shape="circle"
                            size="small"
                            disabled={!entry.ready}
                            title={entry.ready ? t('播放') : t('曲库里没有可播放的文件')}
                            icon={
                              current?.id === entry.id && playing ? (
                                <PauseCircleOutlined style={{ color: '#52d6c7' }} />
                              ) : (
                                <PlayCircleOutlined style={{ color: '#52d6c7' }} />
                              )
                            }
                            onClick={() => playEntry(entry)}
                          />
                          {entry.ready && (
                            <QueueActions song={playlistSong(entry)} />
                          )}
                        </>
                      ),
                    },
                    {
                      title: t('标题'),
                      dataIndex: 'title',
                      key: 'title',
                      width: 210,
                      render: (_, row) => (
                        <>
                          <div className="ellipsis" style={{ maxWidth: 200 }}>
                            {row.title}
                          </div>
                          <small className="library-mobile-meta">
                            <Credits song={playlistSong(row)} />
                          </small>
                        </>
                      ),
                      ellipsis: true,
                    },
                    {
                      title: t('歌手'),
                      dataIndex: 'artist',
                      key: 'artist',
                      responsive: ['md'],
                      width: 120,
                      ellipsis: true,
                      render: (_, row) => <ArtistLinks song={row} />,
                    },
                    {
                      title: t('专辑'),
                      dataIndex: 'album',
                      key: 'album',
                      responsive: ['md'],
                      width: 120,
                      ellipsis: true,
                      render: (value: string, row) => (
                        <Entity type="album" name={value} id={row.albumId} />
                      ),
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
                      title: t('播放次数'),
                      dataIndex: 'playCount',
                      key: 'playCount',
                      responsive: ['md'],
                      width: 80,
                      align: 'right',
                      render: (value: number) => (
                        <Typography.Text type={value ? undefined : 'secondary'}>
                          {value || 0}
                        </Typography.Text>
                      ),
                    },
                    {
                      title: t('状态'),
                      key: 'status',
                      width: 90,
                      render: (_, entry) =>
                        entry.missing ? (
                          <Tag>{t('缺失')}</Tag>
                        ) : entry.ready ? null : (
                          <Tag color="gold">{t('待下载')}</Tag>
                        ),
                    },
                    {
                      title: t('操作'),
                      key: 'remove',
                      width: 64,
                      align: 'center',
                      render: (_, row) => (
                        <Popconfirm
                          title={t('从歌单移除这首歌？')}
                          onConfirm={() => remove([row.position])}
                        >
                          <Button
                            type="text"
                            danger
                            size="small"
                            icon={<DeleteOutlined />}
                            disabled={busy}
                            title={t('从歌单移除')}
                          />
                        </Popconfirm>
                      ),
                    },
                  ]}
                />
              </div>
            </Card>
          ) : (
            <Card
              style={{
                height: '100%',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              <Empty description={t('选择左侧歌单')} />
            </Card>
          )}
        </div>
      </Flex>
    </>
  )
}

function PlaylistCover({
  name,
  src,
  large = false,
  small = false,
}: {
  name: string
  src: string
  large?: boolean
  small?: boolean
}) {
  const [failed, setFailed] = useState(false)
  // A replaced cover arrives under a new URL, so clear the previous failure.
  useEffect(() => setFailed(false), [src])
  const letter = (name || '?').trim().slice(0, 1).toUpperCase()
  const className = large ? 'cover cover-lg' : small ? 'cover cover-sm' : 'cover'
  if (!src || failed) {
    return <div className={`${className} cover-placeholder`}>{letter}</div>
  }
  return (
    <ResponsiveImg
      className={className}
      src={src}
      alt=""
      loading="lazy"
      onError={() => setFailed(true)}
    />
  )
}

function formatDate(value: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function formatDuration(seconds: number): string {
  if (!seconds || seconds <= 0) return '—'
  const total = Math.round(seconds)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
  return `${m}:${String(s).padStart(2, '0')}`
}
