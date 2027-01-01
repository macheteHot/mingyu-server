import { useCallback, useEffect, useRef, useState, type CSSProperties } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Flex,
  Input,
  Modal,
  Pagination,
  Radio,
  Spin,
  Typography,
} from 'antd'
import {
  CheckOutlined,
  MergeCellsOutlined,
  ReloadOutlined,
  SearchOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { createPrefetchCache } from './adminPrefetch'
import { AdminCover } from './AdminCover'
import { AddedTime, useAdminLibrarySort } from './AdminLibrarySort'
import { CardSizeSetting } from './CardSizeSetting'
import { AlbumCoverLookup } from './AlbumCoverLookup'
import { AlbumEdit } from './AlbumEdit'
import { squareJpeg } from './image'
import { ArtistLinks } from './ArtistLinks'
import type { ArtistRef } from './v1'
import { useT } from './i18n'
import { useAdminPageSize, useCardSize } from './useCardSize'
import { useKeyboardPaging } from './useKeyboardPaging'

type AdminAlbum = {
  createdAt: string
  id: string
  name: string
  artistId: string
  artist: string
  artists?: ArtistRef[]
  year: number
  songCount: number
  duration: number
  cover: string
}

type AlbumList = {
  albums: AdminAlbum[]
  total: number
  page: number
  perPage: number
}

export default function AdminAlbums() {
  const t = useT()
  const [cardSize, setCardSize] = useCardSize()
  const [pageSize, setPageSize] = useAdminPageSize()
  const { message } = App.useApp()
  const [albums, setAlbums] = useState<AdminAlbum[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const { sort, order, control } = useAdminLibrarySort('albums', setPage)
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<AdminAlbum[]>([])
  const [mergeOpen, setMergeOpen] = useState(false)
  const [targetId, setTargetId] = useState('')
  const [merging, setMerging] = useState(false)
  const [uploadingId, setUploadingId] = useState('')
  const coverVersion = 0
  const seq = useRef(0)
  const prefetchGen = useRef(0)
  const prefetchInflight = useRef(new Map<string, Promise<AlbumList>>())
  const [prefetchCache] = useState(() => createPrefetchCache<AlbumList>())

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebounced(query.trim())
      setPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [query])

  useEffect(() => {
    setPage(1)
  }, [pageSize])

  const pageKey = useCallback((targetPage: number) =>
    `albums|${targetPage}|${pageSize}|${sort}|${order}|${debounced}`, [pageSize, sort, order, debounced])

  const prefetchPage = useCallback(
    (targetPage: number, totalCount: number) => {
      const maxPage = Math.max(1, Math.ceil(totalCount / pageSize))
      if (targetPage < 1 || targetPage > maxPage) return
      const key = pageKey(targetPage)
      if (prefetchCache.has(key) || prefetchInflight.current.has(key)) return
      const gen = prefetchGen.current
      const params = new URLSearchParams({
        kind: 'albums',
        page: String(targetPage),
        perPage: String(pageSize),
        sort, order,
      })
      if (debounced) params.set('q', debounced)
      const request = api<AlbumList>(`/api/admin/library/browse?${params.toString()}`).then(
        (next) => {
          if (prefetchGen.current === gen) prefetchCache.set(key, next)
          return next
        },
      )
      prefetchInflight.current.set(key, request)
      void request
        .catch(() => {})
        .finally(() => {
          if (prefetchInflight.current.get(key) === request) {
            prefetchInflight.current.delete(key)
          }
        })
    },
    [debounced, pageSize, prefetchCache, pageKey, sort, order],
  )

  const load = useCallback(async () => {
    const id = ++seq.current
    setLoading(true)
    setError('')
    const key = pageKey(page)
    const applyLoaded = (next: AlbumList) => {
      if ((next.albums ?? []).length === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setAlbums(next.albums ?? [])
      setTotal(next.total)
      void prefetchPage(page + 1, next.total)
    }
    try {
      let next: AlbumList | null = null
      const inflight = prefetchInflight.current.get(key)
      if (inflight) {
        try {
          next = await inflight
          prefetchCache.take(key)
        } catch {
          // Fall back to a normal request if the prefetch failed.
        }
      } else {
        next = prefetchCache.take(key)
      }
      if (!next) {
        const params = new URLSearchParams({
          kind: 'albums',
          page: String(page),
          perPage: String(pageSize),
          sort, order,
        })
        if (debounced) params.set('q', debounced)
        next = await api<AlbumList>(`/api/admin/library/browse?${params.toString()}`)
      }
      if (id !== seq.current) return
      applyLoaded(next)
    } catch (err) {
      if (id === seq.current) {
        setError(err instanceof ApiError ? err.message : t('无法读取曲库内容'))
      }
    } finally {
      if (id === seq.current) setLoading(false)
    }
  }, [page, debounced, pageSize, prefetchCache, prefetchPage, pageKey, sort, order])

  useEffect(() => {
    void load()
  }, [load])

  const refresh = () => {
    prefetchGen.current++
    prefetchCache.clear()
    prefetchInflight.current.clear()
    void load()
  }

  const totalPages = Math.max(1, Math.ceil(total / pageSize))
  useKeyboardPaging(page, totalPages, setPage, !loading)

  function toggleSelecting() {
    if (selecting) {
      setSelecting(false)
      setSelected([])
      setMergeOpen(false)
      return
    }
    setSelected([])
    setSelecting(true)
  }

  function toggleAlbum(album: AdminAlbum) {
    setSelected((prev) =>
      prev.some((item) => item.id === album.id)
        ? prev.filter((item) => item.id !== album.id)
        : [...prev, album],
    )
  }

  function openMerge() {
    if (selected.length < 2) {
      message.warning(t('请选择至少两张专辑'))
      return
    }
    if (selecting) {
      setTargetId(selected[0].id)
    }
    setMergeOpen(true)
  }

  async function uploadCover(album: AdminAlbum, file: File) {
    if (uploadingId) return
    setUploadingId(album.id)
    try {
      const blob = await squareJpeg(file, 600)
      const form = new FormData()
      form.append('cover', blob, 'cover.jpg')
      await api(`/api/admin/library/album/cover?id=${encodeURIComponent(album.id)}`, {
        method: 'POST',
        body: form,
      })
      message.success(t('专辑封面已更新'))
      refresh()
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('上传封面失败'))
    } finally {
      setUploadingId('')
    }
  }

  async function mergeSelected() {
    if (merging || selected.length < 2 || !targetId) return
    setMerging(true)
    try {
      const sourceIds = selected.filter((item) => item.id !== targetId).map((item) => item.id)
      const result = await api<{ moved?: number }>('/api/admin/library/album/merge', {
        method: 'POST',
        body: JSON.stringify({ targetId, sourceIds }),
      })
      message.success(t('已合并，移动 {0} 首曲目', result.moved ?? 0))
      setMergeOpen(false)
      setSelecting(false)
      setSelected([])
      refresh()
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('合并失败'))
    } finally {
      setMerging(false)
    }
  }

  return (
    <Card>
      <Flex justify="space-between" align="center" gap={12} wrap style={{ marginBottom: 16 }}>
        <Flex align="center" gap={8} wrap style={{ flex: 1 }}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t('搜索专辑名')}
            style={{ maxWidth: 320 }}
          />
          {control}
          <Button
            icon={<MergeCellsOutlined />}
            type={selecting ? 'primary' : 'default'}
            onClick={toggleSelecting}
            disabled={merging}
          >
            {t(selecting ? '取消合并' : '合并专辑')}
          </Button>
          {selecting ? (
            <>
              <Typography.Text type="secondary">
                {t('已选 {0} 张', selected.length)}
              </Typography.Text>
              <Button
                type="primary"
                disabled={selected.length < 2 || merging}
                loading={merging}
                onClick={openMerge}
              >
                {t('合并所选')}
                {selected.length ? ` (${selected.length})` : ''}
              </Button>
              {selected.length > 0 ? (
                <Button type="text" disabled={merging} onClick={() => setSelected([])}>
                  {t('清空')}
                </Button>
              ) : null}
            </>
          ) : null}
        </Flex>
        <Flex align="center" gap={8}>
          <CardSizeSetting
            value={cardSize}
            onChange={setCardSize}
            pageSize={pageSize}
            onPageSizeChange={setPageSize}
          />
          <Button icon={<ReloadOutlined />} loading={loading} onClick={refresh}>
            {t('刷新')}
          </Button>
        </Flex>
      </Flex>
      {selecting ? (
        <Alert
          type="info"
          showIcon
          message={t('连续点击专辑卡片进行多选，至少选择两张后点击「合并所选」；可翻页或搜索继续选择。')}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} /> : null}
      <Spin spinning={loading}>
        {albums.length === 0 ? (
          <Typography.Text type="secondary">
            {debounced ? t('没有匹配的专辑。') : t('还没有专辑。')}
          </Typography.Text>
        ) : (
          <div
            className="admin-card-grid"
            style={{ '--admin-card-min': `${cardSize}px` } as CSSProperties}
          >
            {albums.map((album) => {
              const isSelected = selecting && selected.some((item) => item.id === album.id)
              return (
                <Card
                  key={album.id}
                  size="small"
                  className={`album-card admin-manage-card${
                    selecting ? ' admin-manage-card-selectable' : ''
                  }${isSelected ? ' admin-manage-card-selected' : ''}`}
                  onClick={selecting ? () => toggleAlbum(album) : undefined}
                  cover={
                    <div className="admin-artist-cover-wrap admin-album-cover-wrap">
                      <AdminCover id={album.cover} label={album.name} version={coverVersion} />
                      {!selecting ? (
                        <div className="admin-artist-cover-overlay">
                          <AlbumCoverLookup
                            key={`lookup-${album.id}`}
                            album={album}
                            onApplied={refresh}
                            overlay
                          />
                          <label
                            className="artist-avatar-hover-btn"
                            aria-disabled={uploadingId === album.id}
                            style={{
                              opacity: uploadingId === album.id ? 0.6 : 1,
                              cursor: uploadingId === album.id ? 'default' : 'pointer',
                            }}
                          >
                            <UploadOutlined />
                            <span>{t('上传')}</span>
                            <input
                              type="file"
                              accept="image/jpeg,image/png,image/webp"
                              style={{ display: 'none' }}
                              disabled={uploadingId === album.id}
                              onChange={(event) => {
                                const file = event.target.files?.[0]
                                event.target.value = ''
                                if (file && uploadingId !== album.id) void uploadCover(album, file)
                              }}
                            />
                          </label>
                        </div>
                      ) : null}
                      {selecting ? (
                        <span className={`admin-album-check${isSelected ? ' checked' : ''}`}>
                          {isSelected ? <CheckOutlined /> : null}
                        </span>
                      ) : null}
                    </div>
                  }
                >
                  <Flex vertical gap={4} style={{ minWidth: 0 }}>
                    <Typography.Text strong ellipsis title={album.name} style={{ display: 'block' }}>
                      {album.name}
                    </Typography.Text>
                    <Flex align="center" gap={2} style={{ minWidth: 0 }}>
                      <span
                        onClick={(event) => event.stopPropagation()}
                        style={{ flex: 'none', display: 'inline-flex' }}
                      >
                        <AlbumEdit album={album} refresh={refresh} size="small" iconOnly />
                      </span>
                      <Typography.Text
                        type="secondary"
                        ellipsis
                        style={{ fontSize: 12, minWidth: 0, flex: 1 }}
                      >
                        <ArtistLinks credit={album} />
                        {album.year ? ` · ${album.year}` : ''} · {t('{0} 首', album.songCount)}
                      </Typography.Text>
                    </Flex>
                    <Typography.Text type="secondary" ellipsis style={{ fontSize: 12 }}>
                      <AddedTime value={album.createdAt} compact />
                    </Typography.Text>
                  </Flex>
                </Card>
              )
            })}
          </div>
        )}
      </Spin>
      {total > pageSize ? (
        <Flex justify="center" style={{ marginTop: 18 }}>
          <Pagination
            current={page}
            pageSize={pageSize}
            total={total}
            showSizeChanger={false}
            onChange={setPage}
          />
        </Flex>
      ) : null}
      <Modal
        open={mergeOpen}
        title={t('合并所选专辑 · {0} 张', selected.length)}
        closable={!merging}
        maskClosable={!merging}
        onCancel={() => {
          if (!merging) setMergeOpen(false)
        }}
        onOk={() => void mergeSelected()}
        okText={t('确认合并')}
        cancelText={t('取消')}
        confirmLoading={merging}
        cancelButtonProps={{ disabled: merging }}
        okButtonProps={{ disabled: selected.length < 2 || !targetId }}
        destroyOnHidden
      >
        <Flex vertical gap={12}>
          <Alert
            type="warning"
            showIcon
            message={t('将以目标专辑为准合并全部曲目；目标专辑的封面保留，来源专辑清空后自动移除。')}
          />
          <Typography.Text>{t('选择要保留的目标专辑')}</Typography.Text>
          <div className="admin-merge-list">
            <Radio.Group
              value={targetId}
              onChange={(event) => setTargetId(event.target.value)}
              disabled={merging}
              style={{ width: '100%' }}
            >
              <Flex vertical gap={8}>
                {selected.map((album) => (
                  <Radio key={album.id} value={album.id}>
                    <span className="admin-merge-option">
                      <span className="admin-merge-option-name">{album.name}</span>
                      <span className="admin-merge-option-meta">
                        <ArtistLinks credit={album} />
                        {album.year ? ` · ${album.year}` : ''} · {t('{0} 首', album.songCount)}
                      </span>
                    </span>
                  </Radio>
                ))}
              </Flex>
            </Radio.Group>
          </div>
        </Flex>
      </Modal>
    </Card>
  )
}
