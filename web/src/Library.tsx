import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Card,
  Flex,
  Input,
  Select,
  Spin,
  Segmented,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  AudioOutlined,
  SearchOutlined,
  CopyOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import { ApiError, api } from './api'
import { copyText } from './clipboard'
import { useHover } from './useHover'
import {
  BatchPlay,
  libraryQueue,
  localSong,
  QueueActions,
  usePlayer,
  type PlayerSong,
} from './player'
import { setQueryParams, useLocation, useQueryNumber, useQueryParam } from './router'
import { SaveFilter } from './SmartPlaylists'
import SongQualityTag from './SongQualityTag'
import { coverUrl, type ArtistRef } from './v1'
import { ResponsiveImg } from './ResponsiveImg'
import { ArtistLinks as ArtistCreditLinks } from './ArtistLinks'
import { t, useT } from './i18n'

type LibArtist = {
  bio?: string
  aliases?: string
  id: string
  name: string
  cover: string
  albumCount: number
  songCount: number
}

type LibAlbum = {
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

type LibSong = {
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

type Browse = {
  album?: LibAlbum
  artist?: LibArtist
  artists: LibArtist[]
  albums: LibAlbum[]
  songs: LibSong[]
  total: number
  page: number
  perPage: number
  counts: { artists: number; albums: number; songs: number }
}

type Tab = 'albums' | 'artists' | 'songs'

type ColumnSortField = 'title' | 'artist' | 'album' | 'year' | 'duration' | 'suffix' | 'createdAt'
type ColumnSort = { field: ColumnSortField; order: 'asc' | 'desc' }

const PAGE_SIZE = 60

const emptyBrowse: Browse = {
  artists: [],
  albums: [],
  songs: [],
  total: 0,
  page: 1,
  perPage: PAGE_SIZE,
  counts: { artists: 0, albums: 0, songs: 0 },
}

export default function Library() {
  const t = useT()
  const canHover = useHover()
  const { message } = App.useApp()
  const [browse, setBrowse] = useState<Browse>(emptyBrowse)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const { current, playing, play, playList, openSpectrogram } = usePlayer()
  const [picked, setPicked] = useState<PlayerSong[]>([])
  const [sourceOptions, setSourceOptions] = useState<{ name: string; label: string }[]>([])
  const [filtersOpen, toggleFilters] = useState(
    () => new URLSearchParams(window.location.search).get('filters') === '1',
  )
  const [showDetails, setShowDetails] = useState(false)
  const [pending, setPending] = useState(true)
  const [browseError, setBrowseError] = useState('')
  const location = useLocation()
  const [tabParam] = useQueryParam('tab', 'songs')
  const [albumID] = useQueryParam('album', '')
  const [artistParam] = useQueryParam('artist', '')
  const artistID = albumID ? '' : artistParam
  const detail = Boolean(artistID || albumID)
  const tab: Tab = albumID
    ? 'songs'
    : artistID
      ? tabParam === 'albums'
        ? 'albums'
        : 'songs'
      : tabParam === 'albums' || tabParam === 'artists'
        ? tabParam
        : 'songs'
  const scope = detail ? 'detail' : tab
  const [debouncedQuery] = useQueryParam(scope + 'Q', '')
  const [page, setPage] = useQueryNumber(scope + 'Page', 1)
  const [sort] = useQueryParam(scope + 'Sort', '')
  const [source] = useQueryParam(scope + 'Source', ''),
    [format] = useQueryParam(scope + 'Format', ''),
    [quality] = useQueryParam(scope + 'Quality', '')
  const filterBy = (name: string, value: string) =>
    setQueryParams({ [scope + name]: value, [scope + 'Page']: null })
  const [field, order] = sort.split(':')
  const columnSort: ColumnSort | null =
    tab === 'songs' && field
      ? { field: field as ColumnSortField, order: order === 'desc' ? 'desc' : 'asc' }
      : null
  const setSort = (value: string) =>
    setQueryParams({ [scope + 'Sort']: value, [scope + 'Page']: null })
  const coverVersion = 0
  const browseSeq = useRef(0)
  useEffect(() => setPicked([]), [tab, debouncedQuery, artistID, albumID, source, format, quality])
  useEffect(() => {
    void api<{ sources?: { name: string; label: string; enabled: boolean; linkOnly?: boolean }[] }>(
      '/api/v1/search/sources',
    )
      .then((res) =>
        setSourceOptions(
          (res.sources ?? [])
            .filter((src) => src.enabled && !src.linkOnly)
            .map((src) => ({ name: src.name, label: src.label || src.name })),
        ),
      )
      .catch(() => {})
  }, [])
  const queueParams = () => ({
    source,
    format,
    quality,
    q: debouncedQuery,
    artist: artistID,
    album: albumID,
    sort:
      columnSort?.field === 'suffix'
        ? 'format'
        : columnSort?.field === 'createdAt'
          ? 'added'
          : columnSort?.field || '',
    order: columnSort?.order || 'asc',
  })
  const playCollection = async (params: Record<string, string>, id?: string) => {
    try {
      const list = await libraryQueue(params)
      playList(
        list,
        false,
        Math.max(
          0,
          list.findIndex((song) => song.id === id),
        ),
      )
    } catch {
      setError(t('无法加载曲目'))
    }
  }

  const loadBrowse = useCallback(async () => {
    const seq = ++browseSeq.current
    const params = new URLSearchParams({
      kind: tab,
      page: String(page),
      perPage: String(PAGE_SIZE),
    })
    if (debouncedQuery) params.set('q', debouncedQuery)
    if (artistID) params.set('artist', artistID)
    if (albumID) params.set('album', albumID)
    if (tab !== 'songs' && (sort === 'name' || sort === 'release')) params.set('sort', sort)
    if (tab === 'songs') {
      if (source) params.set('source', source)
      if (format) params.set('format', format)
      if (quality) params.set('quality', quality)
    }
    if (columnSort) {
      const sortKey =
        columnSort.field === 'suffix'
          ? 'format'
          : columnSort.field === 'createdAt'
            ? 'added'
            : columnSort.field
      params.set('sort', sortKey)
      params.set('order', columnSort.order)
    }
    try {
      const next = await api<Browse>(`/api/v1/library/browse?${params.toString()}`)
      if (seq !== browseSeq.current) return
      const rows = next.albums.length + next.artists.length + next.songs.length
      if (rows === 0 && page > 1) {
        setPage(next.total > 0 ? Math.ceil(next.total / next.perPage) : 1)
        return
      }
      setBrowse(next)
      setBrowseError('')
    } catch (err) {
      if (seq === browseSeq.current) {
        setBrowse(emptyBrowse)
        setBrowseError(err instanceof ApiError ? err.message : t('无法读取曲库内容'))
      }
    } finally {
      if (seq === browseSeq.current) setPending(false)
    }
  }, [tab, page, debouncedQuery, artistID, albumID, sort, source, format, quality])

  useEffect(() => {
    setPending(true)
    setError('')
    void loadBrowse()
    return () => {
      browseSeq.current++
    }
  }, [loadBrowse])

  const refresh = async () => {
    setBusy(true)
    setError('')
    await loadBrowse()
    setBusy(false)
  }

  // Clicking a song title copies its id, which a client search box resolves.
  const copyID = async (id: string) => {
    await copyText(id)
    message.success(t('已复制 {0}', id))
  }

  const playSong = (song: LibSong) => {
    if (current?.id === song.id) void play(localSong(song))
    else void playCollection(queueParams(), song.id)
  }

  const albums = browse.albums
  const artists = browse.artists
  const songs = browse.songs
  const currentArtist = artistID && browse.artist?.id === artistID ? browse.artist : null
  const currentAlbum = albumID && browse.album?.id === albumID ? browse.album : null

  const go = (tab: Tab, artist = '', album = '') => {
    setQueryParams({
      tab,
      artist,
      album,
      detailQ: null,
      detailPage: null,
      detailSort: null,
      detailSource: null,
      detailFormat: null,
      detailQuality: null,
    })
    document.querySelector('.library-nav')?.scrollIntoView({ block: 'start' })
  }
  const openArtist = (id: string) => go('songs', id)
  const openAlbum = (id: string) => go('songs', '', id)
  const entityLink = (name: string, id: string, open: (id: string) => void) =>
    id ? (
      <button
        className="library-link"
        title={name}
        onClick={(e) => {
          e.stopPropagation()
          open(id)
        }}
      >
        {name || t('未知')}
      </button>
    ) : (
      name || '—'
    )
  const artistLink = (artist: ArtistRef) => entityLink(artist.name, artist.id, openArtist)
  const sorterFor = (field: ColumnSortField) => ({
    sorter: true,
    sortOrder:
      columnSort?.field === field
        ? columnSort.order === 'asc'
          ? ('ascend' as const)
          : ('descend' as const)
        : null,
  })
  return (
    <>
      <Card className="library-nav">
        <Flex justify="space-between" align="center" wrap gap={10}>
          <Space wrap>
            {(['songs', 'artists', 'albums'] as const).map((kind) => (
              <Button
                key={kind}
                type={!detail && tab === kind ? 'primary' : 'text'}
                onClick={() => go(kind)}
              >
                {{ songs: t('歌曲'), artists: t('歌手'), albums: t('专辑') }[kind]} {browse.counts[kind]}
              </Button>
            ))}
          </Space>
          <Space>
            <Button
              type="text"
              aria-label={t('刷新')}
              icon={<ReloadOutlined />}
              loading={busy}
              onClick={() => void refresh()}
            />
          </Space>
        </Flex>
        {(error || browseError) && <Alert type="error" showIcon message={error || browseError} />}
        {currentArtist && (
          <Flex className="library-detail" align="center" gap={20} wrap>
            <Cover
              id={currentArtist.cover}
              label={currentArtist.name}
              className="cover-lg portrait"
              version={coverVersion}
            />
            <Flex vertical gap={10}>
              <Typography.Text type="secondary">
                {t('歌手 · {0} 首歌曲 · {1} 张专辑', currentArtist.songCount, currentArtist.albumCount)}
              </Typography.Text>
              <Typography.Title level={3} style={{ margin: 0 }}>
                {currentArtist.name}
              </Typography.Title>
              {currentArtist.aliases && (
                <Typography.Text type="secondary">{t('别名：{0}', currentArtist.aliases)}</Typography.Text>
              )}
              {currentArtist.bio && (
                <Typography.Paragraph
                  ellipsis={{ rows: 3, expandable: true }}
                  style={{ maxWidth: 640 }}
                >
                  {currentArtist.bio}
                </Typography.Paragraph>
              )}
            </Flex>
          </Flex>
        )}
        {tab === 'songs' && currentAlbum ? (
          <Flex gap={16} align="center" className="library-detail" wrap>
            <Cover
              id={currentAlbum.cover}
              label={currentAlbum.name}
              className="cover-lg"
              version={coverVersion}
            />
            <div style={{ flex: 1, minWidth: 0 }}>
              <Typography.Title level={3} style={{ margin: 0 }}>
                {currentAlbum.name}
              </Typography.Title>
              <Typography.Text type="secondary" style={{ marginRight: 12 }}>
                <ArtistCreditLinks credit={currentAlbum} render={artistLink} />
                {currentAlbum.year ? ` · ${currentAlbum.year}` : ''} · {t('{0} 首', currentAlbum.songCount)} ·{' '}
                {formatDuration(currentAlbum.duration)}
              </Typography.Text>
            </div>
          </Flex>
        ) : null}

        <Flex align="center" gap={12} wrap style={{ margin: '18px 0' }}>
          {artistID && (
            <Segmented
              value={tab}
              options={[
                { label: t('歌曲'), value: 'songs' },
                { label: t('专辑'), value: 'albums' },
              ]}
              onChange={(value) => go(value as Tab, artistID)}
            />
          )}
          <LibrarySearch
            key={scope + artistID + albumID + tab}
            scope={scope}
            value={debouncedQuery}
            location={location}
            placeholder={
              detail
                ? t(
                    '在此处搜索{0}',
                    { songs: t('歌曲名或歌曲 ID'), artists: t('歌手名'), albums: t('专辑名') }[tab],
                  )
                : t(
                    '搜索{0}',
                    { songs: t('歌曲名或歌曲 ID'), artists: t('歌手名'), albums: t('专辑名') }[tab],
                  )
            }
          />
          {tab !== 'songs' && (
            <Select
              aria-label={t('排序')}
              value={sort || 'added'}
              onChange={setSort}
              options={[
                { value: 'added', label: t('最近入库') },
                { value: 'name', label: t('按名称排序') },
                ...(tab === 'albums' ? [{ value: 'release', label: t('发行年份 ↓') }] : []),
              ]}
            />
          )}
          {tab === 'songs' && (
            <Button
              type={source || quality || format ? 'primary' : 'default'}
              onClick={() => toggleFilters(!filtersOpen)}
            >
              {filtersOpen ? t('收起筛选') : t('筛选')}
              {[source, quality, format].filter(Boolean).length
                ? ` · ${[source, quality, format].filter(Boolean).length}`
                : ''}
            </Button>
          )}
          {tab === 'songs' && filtersOpen && (
            <>
              {artistID && (
                <Select
                  aria-label={t('歌手歌曲排序')}
                  value={['popular', 'recent'].includes(sort) ? sort : ''}
                  onChange={setSort}
                  options={[
                    { value: '', label: t('专辑顺序') },
                    { value: 'popular', label: t('我最常听') },
                    { value: 'recent', label: t('我最近听') },
                  ]}
                />
              )}
              <Select
                aria-label={t('音源')}
                value={source}
                onChange={(v) => filterBy('Source', v)}
                options={[
                  { value: '', label: t('全部来源') },
                  { value: 'local', label: t('本地') },
                  ...sourceOptions.map((src) => ({ value: src.name, label: src.label })),
                  ...(source && source !== 'local' && !sourceOptions.some((src) => src.name === source)
                    ? [{ value: source, label: source }]
                    : []),
                ]}
              />
              <Select
                aria-label={t('音频格式')}
                value={format}
                onChange={(v) => filterBy('Format', v)}
                options={[
                  '',
                  'flac',
                  'mp3',
                  'm4a',
                  'opus',
                  'ogg',
                  'wav',
                  'aac',
                  'webm',
                  'ape',
                  'aiff',
                  'wma',
                ].map((value) => ({ value, label: value.toUpperCase() || t('全部格式') }))}
              />
              <Select
                aria-label={t('音质与重复检测')}
                value={quality}
                onChange={(v) => {
                  filterBy('Quality', v)
                  if (v === 'duplicates') setShowDetails(true)
                }}
                options={Object.entries({
                  '': t('全部音质'),
                  lossless: t('无损格式'),
                  high: '≥ 320 kbps',
                  hires: '≥ 24 bit / 48 kHz',
                  duplicates: t('疑似重复'),
                }).map(([value, label]) => ({ value, label }))}
              />
              <SaveFilter scope={scope} />
              {(source || format || quality) && (
                <Button
                  type="text"
                  onClick={() =>
                    setQueryParams({
                      [scope + 'Source']: null,
                      [scope + 'Format']: null,
                      [scope + 'Quality']: null,
                      [scope + 'Page']: null,
                    })
                  }
                >
                  {t('重置筛选')}
                </Button>
              )}
            </>
          )}
          {tab === 'songs' && quality === 'duplicates' && (
            <Typography.Text type="secondary">
              {t('同歌手、同标题、时长相差 3 秒以内。请试听并比较格式、码率后手动选择保留版本。')}
            </Typography.Text>
          )}
          {!pending && (
            <Typography.Text type="secondary">
              {t('共 {0} {1}', browse.total, { songs: t('首'), artists: t('位'), albums: t('张') }[tab])}
            </Typography.Text>
          )}
          {tab === 'songs' && (
            <Button onClick={() => setShowDetails(!showDetails)}>
              {showDetails ? t('精简视图') : t('详细视图')}
            </Button>
          )}
          {tab === 'songs' && !pending && (
            <Flex gap={8} align="center" wrap>
              {picked.length ? (
                <>
                  <BatchPlay songs={picked} label={t('播放所选 · {0}', picked.length)} />
                  <Button type="text" onClick={() => setPicked([])}>
                    {t('取消选择')}
                  </Button>
                </>
              ) : (
                <BatchPlay
                  load={() => libraryQueue(queueParams())}
                  disabled={!browse.total}
                  label={
                    debouncedQuery
                      ? t('播放结果')
                      : currentAlbum
                        ? t('播放专辑')
                        : currentArtist
                          ? t('播放歌手')
                          : t('播放全部')
                  }
                />
              )}
            </Flex>
          )}
        </Flex>
        <Spin spinning={pending}>
          {!browseError && (
            <div style={{ minHeight: 96, visibility: pending ? 'hidden' : 'visible' }}>
              {tab === 'albums' ? (
                browse.counts.albums === 0 ? (
                  <Typography.Text type="secondary">
                    {t('曲库还是空的。去「搜索」页选一首歌曲,或把文件放进曲库目录后重新扫描。')}
                  </Typography.Text>
                ) : albums.length === 0 ? (
                  <Typography.Text type="secondary">{t('没有匹配的专辑。')}</Typography.Text>
                ) : (
                  <>
                    <div className="album-grid">
                      {albums.map((album) => (
                        <Card
                          key={album.id}
                          hoverable
                          size="small"
                          className="album-card"
                          onClick={() => openAlbum(album.id)}
                          cover={
                            <Cover id={album.cover} label={album.name} version={coverVersion} />
                          }
                        >
                          <Button
                            className="cover-play"
                            aria-label={t('播放专辑 {0}', album.name)}
                            shape="circle"
                            type="primary"
                            icon={<PlayCircleOutlined />}
                            onClick={(e) => {
                              e.stopPropagation()
                              void playCollection({ album: album.id })
                            }}
                          />
                          <Typography.Text strong ellipsis style={{ display: 'block' }}>
                            {entityLink(album.name, album.id, openAlbum)}
                          </Typography.Text>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                            <ArtistCreditLinks credit={album} render={artistLink} />
                            {album.year ? ` · ${album.year}` : ''} · {t('{0} 首', album.songCount)}
                          </Typography.Text>
                        </Card>
                      ))}
                    </div>
                    <Pager
                      page={page}
                      perPage={browse.perPage}
                      total={browse.total}
                      onChange={setPage}
                    />
                  </>
                )
              ) : null}

              {tab === 'artists' ? (
                <>
                  {browse.counts.artists === 0 ? (
                    <Typography.Text type="secondary">{t('还没有歌手。')}</Typography.Text>
                  ) : artists.length === 0 ? (
                    <Typography.Text type="secondary">{t('没有匹配的歌手。')}</Typography.Text>
                  ) : (
                    <>
                      <div className="album-grid">
                        {artists.map((artist) => (
                          <Card
                            key={artist.id}
                            hoverable
                            size="small"
                            className="album-card artist-card"
                            onClick={() => openArtist(artist.id)}
                            cover={
                              <Cover id={artist.cover} label={artist.name} version={coverVersion} />
                            }
                          >
                            <Button
                              className="cover-play"
                              aria-label={t('播放歌手 {0}', artist.name)}
                              shape="circle"
                              type="primary"
                              icon={<PlayCircleOutlined />}
                              onClick={(e) => {
                                e.stopPropagation()
                                void playCollection({ artist: artist.id })
                              }}
                            />
                            <Typography.Text strong ellipsis style={{ display: 'block' }}>
                              {entityLink(artist.name, artist.id, openArtist)}
                            </Typography.Text>
                            <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                              {t('{0} 张专辑 · {1} 首', artist.albumCount, artist.songCount)}
                            </Typography.Text>
                          </Card>
                        ))}
                      </div>
                      <Pager
                        page={page}
                        perPage={browse.perPage}
                        total={browse.total}
                        onChange={setPage}
                      />
                    </>
                  )}
                </>
              ) : null}

              {tab === 'songs' ? (
                songs.length === 0 ? (
                  <Typography.Text type="secondary">
                    {!browse.counts.songs
                      ? t('曲库还是空的。去「搜索」页选择歌曲，或由管理员扫描本地音乐。')
                      : debouncedQuery
                        ? t('没有匹配的歌曲。')
                        : t('暂无歌曲。')}
                  </Typography.Text>
                ) : (
                  <Table<LibSong>
                    rowKey="id"
                    dataSource={songs}
                    rowSelection={{
                      preserveSelectedRowKeys: true,
                      selectedRowKeys: picked.map((s) => s.id),
                      onChange: (_, rows) => setPicked(rows.map(localSong)),
                    }}
                    size="small"
                    scroll={{ x: 'max-content' }}
                    rowClassName={(song) => (current?.id === song.id ? 'now-playing-row' : '')}
                    pagination={{
                      current: page,
                      pageSize: browse.perPage,
                      total: browse.total,
                      showSizeChanger: false,
                      onChange: setPage,
                    }}
                    onChange={(_, __, sorter, extra) => {
                      if (extra.action !== 'sort') return
                      const active = Array.isArray(sorter) ? sorter[0] : sorter
                      setSort(
                        active?.order && active.field
                          ? `${active.field}:${active.order === 'ascend' ? 'asc' : 'desc'}`
                          : '',
                      )
                    }}
                    columns={[
                      {
                        title: t('播放'),
                        key: 'play',
                        width: 84,
                        render: (_, song) => (
                          <>
                            <Button
                              type="text"
                              shape="circle"
                              size="small"
                              title={t('播放')}
                              aria-label={t('播放 {0}', song.title)}
                              icon={
                                current?.id === song.id && playing ? (
                                  <PauseCircleOutlined style={{ color: '#52d6c7' }} />
                                ) : (
                                  <PlayCircleOutlined style={{ color: '#52d6c7' }} />
                                )
                              }
                              onClick={() => playSong(song)}
                            />
                            <QueueActions song={localSong(song)} />
                          </>
                        ),
                      },
                      {
                        title: t('封面'),
                        responsive: ['md'],
                        key: 'cover',
                        width: 56,
                        render: (_, song) => (
                          <Cover
                            id={song.cover}
                            label={song.album || song.title}
                            className="cover-sm"
                            version={coverVersion}
                          />
                        ),
                      },
                      {
                        title: t('频谱'),
                        key: 'spectrum',
                        width: 86,
                        align: 'center',
                        render: (_, song) => (
                          <Button
                            size="small"
                            icon={<AudioOutlined />}
                            onClick={(event) => {
                              event.stopPropagation()
                              openSpectrogram({
                                id: song.id,
                                title: song.title,
                                fileMTime: song.fileMTime,
                              })
                            }}
                          >
                            {t('频谱')}
                          </Button>
                        ),
                      },
                      {
                        title: t('标题'),
                        dataIndex: 'title',
                        key: 'title',
                        width: 240,
                        ...sorterFor('title'),
                        render: (_, song) => (
                          <>
                            <Space size={8}>
                              <Tooltip trigger={canHover ? 'hover' : []} title={t('点击复制 ID：{0}', song.id)}>
                                <Button
                                  type="link"
                                  size="small"
                                  icon={<CopyOutlined />}
                                  onClick={() => void copyID(song.id)}
                                  style={{ padding: 0, maxWidth: 200 }}
                                >
                                  <span
                                    className="ellipsis"
                                    style={{ display: 'inline-block', maxWidth: 180 }}
                                  >
                                    {song.title}
                                  </span>
                                </Button>
                              </Tooltip>
                              {song.staged ? (
                                <Tag color="gold" title={t('每 5 分钟检查已完成的下载')}>
                                  {t('待自动整理')}
                                </Tag>
                              ) : null}
                              <SongQualityTag
                                quality={{
                                  status: song.qualityStatus,
                                  verdict: song.qualityVerdict,
                                }}
                              />
                            </Space>
                            <div className="library-mobile-meta">
                              <ArtistCreditLinks credit={song} render={artistLink} /> ·{' '}
                              {entityLink(song.album, song.albumId, openAlbum)}
                            </div>
                          </>
                        ),
                      },
                      {
                        title: t('歌手'),
                        responsive: ['md'],
                        dataIndex: 'artist',
                        key: 'artist',
                        width: 150,
                        ellipsis: true,
                        ...sorterFor('artist'),
                        render: (_, song) => <ArtistCreditLinks credit={song} render={artistLink} />,
                      },
                      {
                        title: t('专辑'),
                        responsive: ['md'],
                        dataIndex: 'album',
                        key: 'album',
                        width: 160,
                        ellipsis: true,
                        ...sorterFor('album'),
                        render: (_, song) => entityLink(song.album, song.albumId, openAlbum),
                      },
                      {
                        title: t('年份'),
                        hidden: !showDetails,
                        dataIndex: 'year',
                        key: 'year',
                        width: 70,
                        align: 'right',
                        render: (value: number) => value || '—',
                        ...sorterFor('year'),
                      },
                      {
                        title: t('入库'),
                        hidden: !showDetails,
                        dataIndex: 'createdAt',
                        key: 'createdAt',
                        width: 120,
                        sortDirections: ['descend', 'ascend'],
                        ...sorterFor('createdAt'),
                        render: (value: string) => formatAddedDate(value),
                      },
                      {
                        title: t('来源'),
                        hidden: !showDetails,
                        key: 'source',
                        width: 80,
                        render: (_, song) =>
                          song.originUrl ? (
                            <Typography.Link href={song.originUrl} target="_blank" rel="noreferrer">
                              <Tag color={sourceColor(song.source)}>{sourceLabel(song.source)}</Tag>
                            </Typography.Link>
                          ) : (
                            <Tag color={sourceColor(song.source)}>{sourceLabel(song.source)}</Tag>
                          ),
                      },
                      {
                        title: t('时长'),
                        dataIndex: 'duration',
                        key: 'duration',
                        width: 80,
                        align: 'right',
                        render: (value: number) => formatDuration(value),
                        ...sorterFor('duration'),
                      },
                      {
                        title: t('格式'),
                        hidden: !showDetails,
                        dataIndex: 'suffix',
                        key: 'format',
                        width: 160,
                        align: 'right',
                        render: (_, song) => (
                          <Typography.Text type="secondary">
                            {song.suffix ? song.suffix.toUpperCase() : '—'} ·{' '}
                            {formatBytes(song.size)}
                          </Typography.Text>
                        ),
                        ...sorterFor('suffix'),
                      },
                      {
                        title: t('码率'),
                        hidden: !showDetails,
                        dataIndex: 'bitRate',
                        key: 'bitRate',
                        width: 90,
                        align: 'right',
                        render: (value: number) =>
                          value > 0 ? (
                            <Typography.Text type="secondary">{value} kbps</Typography.Text>
                          ) : (
                            '—'
                          ),
                      },
                    ]}
                  />
                )
              ) : null}
            </div>
          )}
        </Spin>
      </Card>
    </>
  )
}

function LibrarySearch({
  scope,
  value,
  location,
  placeholder,
}: {
  scope: string
  value: string
  location: string
  placeholder: string
}) {
  const [draft, setDraft] = useState(value)
  useEffect(() => setDraft(value), [value])
  useEffect(() => {
    if (draft.trim() === value) return
    const timer = window.setTimeout(() => {
      setQueryParams({ [scope + 'Q']: draft.trim(), [scope + 'Page']: null }, { replace: true })
    }, 250)
    return () => window.clearTimeout(timer)
  }, [draft, value, scope, location])
  return (
    <Input
      allowClear
      prefix={<SearchOutlined />}
      placeholder={placeholder}
      aria-label={placeholder}
      value={draft}
      onChange={(event) => setDraft(event.target.value)}
      style={{ flex: '1 1 210px', maxWidth: 400 }}
    />
  )
}

function Cover({
  id,
  label,
  className,
  version,
}: {
  id: string
  label: string
  className?: string
  version: number
}) {
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [id, version])
  const letter = (label || '?').trim().slice(0, 1).toUpperCase()
  const classes = ['cover', className ?? ''].filter(Boolean).join(' ')
  if (!id || failed) {
    return <div className={`${classes} cover-placeholder`}>{letter}</div>
  }
  return (
    <ResponsiveImg
      className={classes}
      src={coverUrl(id, version)}
      alt=""
      loading="lazy"
      onError={() => setFailed(true)}
    />
  )
}

function Pager({
  page,
  perPage,
  total,
  onChange,
}: {
  page: number
  perPage: number
  total: number
  onChange: (page: number) => void
}) {
  const t = useT()
  const pages = Math.max(1, Math.ceil(total / Math.max(perPage, 1)))
  if (pages <= 1) return null
  return (
    <Flex justify="center" style={{ marginTop: 18 }}>
      <Space>
        <Button size="small" disabled={page <= 1} onClick={() => onChange(1)}>
          {t('第一页')}
        </Button>
        <Button size="small" disabled={page <= 1} onClick={() => onChange(page - 1)}>
          {t('上一页')}
        </Button>
        <Typography.Text type="secondary">
          {t('{0} / {1} 页 · 共 {2} 条', page, pages, total)}
        </Typography.Text>
        <Button size="small" disabled={page >= pages} onClick={() => onChange(page + 1)}>
          {t('下一页')}
        </Button>
        <Button size="small" disabled={page >= pages} onClick={() => onChange(pages)}>
          {t('末页')}
        </Button>
      </Space>
    </Flex>
  )
}

function sourceLabel(source: string): string {
  if (!source || source === 'local') return t('本地')
  return source
}

function sourceColor(source: string): string | undefined {
  if (!source || source === 'local') return 'green'
  return 'blue'
}

function formatAddedDate(value: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' })
}

function formatDuration(seconds: number): string {
  if (!seconds || seconds <= 0) return '—'
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

function formatBytes(value: number): string {
  if (!value || value <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = value
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  const digits = i === 0 || v >= 100 ? 0 : 1
  return `${v.toFixed(digits)} ${units[i]}`
}
