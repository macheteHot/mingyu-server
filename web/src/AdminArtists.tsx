import { useCallback, useEffect, useRef, useState, type CSSProperties } from 'react'
import {
  Alert,
  Button,
  Card,
  Flex,
  Input,
  Pagination,
  Spin,
  Typography,
} from 'antd'
import { ReloadOutlined, SearchOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { createPrefetchCache } from './adminPrefetch'
import { AdminCover } from './AdminCover'
import { AddedTime, useAdminLibrarySort } from './AdminLibrarySort'
import { CardSizeSetting } from './CardSizeSetting'
import { ArtistAvatarLookup } from './ArtistAvatarLookup'
import { ArtistProfile, BulkEdit } from './Maintenance'
import { useT } from './i18n'
import { useAdminPageSize, useCardSize } from './useCardSize'
import { useKeyboardPaging } from './useKeyboardPaging'

type AdminArtist = {
  createdAt: string
  id: string
  name: string
  cover: string
  albumCount: number
  songCount: number
  bio?: string
  aliases?: string
}

type ArtistList = {
  artists: AdminArtist[]
  total: number
  page: number
  perPage: number
}

export default function AdminArtists() {
  const t = useT()
  const [cardSize, setCardSize] = useCardSize()
  const [pageSize, setPageSize] = useAdminPageSize()
  const [artists, setArtists] = useState<AdminArtist[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const { sort, order, control } = useAdminLibrarySort('artists', setPage)
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const coverVersion = 0
  const seq = useRef(0)
  const prefetchGen = useRef(0)
  const prefetchInflight = useRef(new Map<string, Promise<ArtistList>>())
  const [prefetchCache] = useState(() => createPrefetchCache<ArtistList>())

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
    `artists|${targetPage}|${pageSize}|${sort}|${order}|${debounced}`, [pageSize, sort, order, debounced])

  const prefetchPage = useCallback(
    (targetPage: number, totalCount: number) => {
      const maxPage = Math.max(1, Math.ceil(totalCount / pageSize))
      if (targetPage < 1 || targetPage > maxPage) return
      const key = pageKey(targetPage)
      if (prefetchCache.has(key) || prefetchInflight.current.has(key)) return
      const gen = prefetchGen.current
      const params = new URLSearchParams({
        kind: 'artists',
        page: String(targetPage),
        perPage: String(pageSize),
        sort, order,
      })
      if (debounced) params.set('q', debounced)
      const request = api<ArtistList>(`/api/admin/library/browse?${params.toString()}`).then(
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
    const applyLoaded = (next: ArtistList) => {
      if ((next.artists ?? []).length === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setArtists(next.artists ?? [])
      setTotal(next.total)
      void prefetchPage(page + 1, next.total)
    }
    try {
      let next: ArtistList | null = null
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
          kind: 'artists',
          page: String(page),
          perPage: String(pageSize),
          sort, order,
        })
        if (debounced) params.set('q', debounced)
        next = await api<ArtistList>(`/api/admin/library/browse?${params.toString()}`)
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

  return (
    <Card>
      <Flex justify="space-between" align="center" gap={12} wrap style={{ marginBottom: 16 }}>
        <Flex align="center" gap={8} wrap style={{ flex: 1 }}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t('搜索歌手名')}
            style={{ maxWidth: 320 }}
          />
          {control}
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
      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 12 }} /> : null}
      <Spin spinning={loading}>
        {artists.length === 0 ? (
          <Typography.Text type="secondary">
            {debounced ? t('没有匹配的歌手。') : t('还没有歌手。')}
          </Typography.Text>
        ) : (
          <div
            className="admin-card-grid"
            style={{ '--admin-card-min': `${cardSize}px` } as CSSProperties}
          >
            {artists.map((artist) => (
              <Card
                key={artist.id}
                size="small"
                className="album-card admin-manage-card"
                cover={
                  <div className="admin-artist-cover-wrap">
                    <AdminCover id={artist.cover} label={artist.name} version={coverVersion} />
                    <div className="admin-artist-cover-overlay">
                      <ArtistAvatarLookup
                        key={`avatar-${artist.id}`}
                        artist={artist}
                        onApplied={refresh}
                        overlay
                      />
                      <BulkEdit kind="artist" id={artist.id} refresh={refresh} stay size="small" />
                    </div>
                  </div>
                }
              >
                <Flex vertical gap={4}>
                  <Flex align="center" gap={2} style={{ minWidth: 0 }}>
                    <ArtistProfile
                      key={`profile-${artist.id}-${artist.name}-${artist.bio ?? ''}-${artist.aliases ?? ''}`}
                      artist={artist}
                      refresh={refresh}
                      size="small"
                      iconOnly
                    />
                    <Typography.Text strong ellipsis title={artist.name}>
                      {artist.name}
                    </Typography.Text>
                  </Flex>
                  <Typography.Text type="secondary" ellipsis style={{ fontSize: 12 }}>
                    {t('{0} 张专辑 · {1} 首', artist.albumCount, artist.songCount)}
                  </Typography.Text>
                  <Typography.Text type="secondary" ellipsis style={{ fontSize: 12 }}>
                    <AddedTime value={artist.createdAt} compact />
                  </Typography.Text>
                  {artist.aliases ? (
                    <Typography.Text type="secondary" ellipsis style={{ fontSize: 12 }}>
                      {t('别名：{0}', artist.aliases)}
                    </Typography.Text>
                  ) : null}
                  {artist.bio ? (
                    <Typography.Text type="secondary" ellipsis style={{ fontSize: 12 }}>
                      {artist.bio}
                    </Typography.Text>
                  ) : null}
                </Flex>
              </Card>
            ))}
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
    </Card>
  )
}
