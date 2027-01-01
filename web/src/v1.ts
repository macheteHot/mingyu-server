// Shared typed helpers for the self-developed /api/v1 client API.
import { api } from './api'
import { withImageSize } from './imageFormat'
import type { PlayerSong } from './queue'
import type { ArtistRef, Playlist } from './types'

export type { ArtistRef } from './types'

export type V1Page<T> = {
  items: T[]
  total: number
  offset: number
  limit: number
}

export type V1Song = {
  id: string
  title: string
  artistId: string
  artist: string
  artists?: ArtistRef[]
  displayArtist: string
  albumId: string
  album: string
  albumArtist: string
  track: number
  discNumber: number
  year: number
  genres?: { name: string }[]
  coverArt: string
  duration: number
  size: number
  suffix: string
  contentType: string
  codec: string
  bitRate: number
  sampleRate: number
  bitDepth: number | null
  channels: number
  source: string
  temporary?: boolean
  downloadState?: string
  metadataPending?: boolean
  instrumental?: boolean
  streamable: boolean
  starred: boolean
  starredAt: string | null
  playCount: number
  lastPlayedAt?: string | null
  created: string
  lyricRequest?: LyricRequestInfo
  quality?: {
    status: string
    verdict?: string
    confidence?: number
    cutoffHz?: number
    nyquistHz?: number
    sampleRate?: number
    bitDepth?: number
    effectiveBitDepth?: number
    bitRate?: number
    codec?: string
    reasons?: string[]
    metrics?: Record<string, unknown>
    analyzedAt?: string
    error?: string
  }
}

export type V1Album = {
  id: string
  name: string
  sortName: string
  artistId: string
  artist: string
  artists?: ArtistRef[]
  displayArtist: string
  year: number
  songCount: number
  duration: number
  created: string
  coverArt: string
  starred: boolean
  starredAt: string | null
}

export type V1Artist = {
  id: string
  name: string
  sortName: string
  initial: string
  coverArt: string
  albumCount: number
  songCount: number
  starred: boolean
  starredAt: string | null
}

export type V1ArtistList = V1Page<V1Artist> & {
  index?: { initial: string; count: number }[]
}

export type V1PlaylistSummary = {
  id: string
  name: string
  owner: string
  ownerId: string
  readonly: boolean
  system: boolean
  songCount: number
  duration: number
  changed: string
  revision: number
  coverArt: string
}


export type V1Genre = {
  name: string
  songCount: number
  albumCount: number
  coverArt?: string
}

export type V1RadioStation = {
  id: string
  kind: string
  title: string
  subtitle: string
  cover: string
  refreshable: boolean
  actions?: string[]
}

export type V1HomeResponse = {
  albums: {
    newest: V1Album[]
    random: V1Album[]
    recent: V1Album[]
    frequent: V1Album[]
  }
  playlists: V1PlaylistSummary[]
  radio: { stations: V1RadioStation[] }
  genres: V1Genre[]
  recommendedSongs: V1Song[]
}

export type V1PlaylistEntry = {
  id: string
  songId: string
  addedAt: string
  song: V1Song | null
}

export type V1PlaylistDetail = V1PlaylistSummary & {
  entryTotal: number
  entries: V1PlaylistEntry[]
}

export type V1UserProfile = {
  id: string
  username: string
  displayName: string
  email: string
  admin: boolean
  hasAvatar: boolean
  avatarVersion: number | null
  needsRebind?: boolean
  aiRecommendationEnabled?: boolean
  cacheSongs?: boolean
}

export type V1ServerInfo = {
  name: string
  version: string
  api: { version: string }
  capabilities: Record<string, boolean>
  auth: {
    methods: string[]
    devMode?: boolean
    demoMode?: boolean
    mode?: 'builtin' | 'dev' | 'demo'
    builtin?: boolean
    registrationEnabled?: boolean
    inviteRequired?: boolean
    passkeyEnabled?: boolean
    totpEnabled?: boolean
    recoveryEnabled?: boolean
    appHandoff?: boolean
    loginUrl: string
  }
}

export type V1Passkey = {
  id: string
  name: string
  createdAt: string
  lastUsedAt: string
  backupEligible?: boolean
}

export type V1Session = {
  id: string
  current: boolean
  createdAt: string
  lastSeenAt: string
  expiresAt: string | number
  userAgent: string
  ip: string
  revoked: boolean
}

export type V1SecuritySummary = {
  passkeys: V1Passkey[]
  totpEnabled: boolean
  recoveryRemaining: number
  needsRebind: boolean
  sessions: V1Session[]
}

export type V1HintItem = {
  noticeCode?: string
  title: string
  message?: string
}

export type V1SearchItem =
  | { kind: 'song'; item: V1Song }
  | { kind: 'album'; item: V1Album }
  | { kind: 'artist'; item: V1Artist }
  | { kind: 'hint'; item: V1HintItem }

export type V1SearchResponse = V1Page<V1SearchItem>

export type V1PlaybackDecision = {
  songId: string
  quality: string
  mode: 'direct' | 'transcode' | 'online'
  format: string | null
  bitRate: number | null
  sampleRate: number | null
  contentType: string | null
  size: number | null
  streamUrl: string
  downloadUrl: string
  expiresAt: string
}

export type V1LyricSinger = {
  id: string
  name: string
  role: 'lead' | 'other' | 'chorus' | 'harmony' | string
}
export type V1LyricLine = {
  startMs: number
  endMs: number
  text: string
  singerId?: string
}
export type V1LyricCue = {
  startMs: number
  endMs: number
  text: string
  byteStart: number
  byteEnd: number
}
export type V1LyricCueLine = {
  index: number
  startMs: number
  endMs: number
  text: string
  cues: V1LyricCue[]
}
export type V1LyricLayer = {
  kind: 'main' | 'translation' | string
  lang: string
  synced: boolean
  offsetMs: number
  lines: V1LyricLine[]
  cueLines?: V1LyricCueLine[]
}
export type LyricOrigin = 'scraped' | 'generated' | 'manual'

export type LyricRequestState =
  | 'none'
  | 'waiting_approval'
  | 'queued'
  | 'waiting_model'
  | 'processing'
  | 'manual_review'
  | 'completed'
  | 'failed'
  | 'rejected_manual'
  | 'suspected_instrumental'
  | 'refresh_required'

export type LyricRequestInfo = {
  state: string
  canRequest: boolean
  requestedByMe: boolean
  message?: string
  taskId?: string
  issueId?: string
}

export type V1LyricsResponse = {
  songId: string
  lang?: string
  sourceLang?: string
  layers: V1LyricLayer[]
  singers?: V1LyricSinger[]
  origin?: LyricOrigin
  instrumental: boolean
  authoritative: boolean
  version?: string
  translationOrigin?: string
  translationState?: string
  translationRequest?: LyricRequestInfo
  request: LyricRequestInfo
}

export type V1LyricCandidate = {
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

export type V1LyricCandidatesResponse = {
  songId: string
  items: V1LyricCandidate[]
}

export type LyricRequestProgress = {
  stage?: string
  stageDetail?: string
  stageUpdatedAt?: string
  createdAt?: string
  startedAt?: string
  attempts?: number
}

export type V1LyricRequestProgressResponse = LyricRequestInfo & {
  progress?: LyricRequestProgress
  pollAfterMs?: number
}

export type V1LyricRequestResponse = {
  accepted: boolean
  outcome: string
  state: string
  canRequest: boolean
  version?: string
  message?: string
  taskId?: string
  issueId?: string
}

export type V1SongProcessing = {
  state: string
  metadataPending?: boolean
  shouldWait?: boolean
  retryAfterMs?: number
  error?: string
  cleanup?: { state?: string; reason?: string }
  lyrics?: { state?: string }
}

export function coverUrl(
  id?: string | null,
  version?: string | number,
  width?: number,
  height?: number,
) {
  if (!id) return ''
  const params = new URLSearchParams()
  if (version !== undefined && version !== '') params.set('v', String(version))
  const query = params.toString()
  return withImageSize(
    `/api/v1/covers/${encodeURIComponent(id)}${query ? `?${query}` : ''}`,
    width,
    height,
  )
}

export function coverBaseID(id?: string | null) {
  return (id ?? '').split('~')[0]
}

export function playlistCoverUrl(
  id: string,
  version?: string | number,
  width?: number,
  height?: number,
) {
  return coverUrl('pl-' + id, version, width, height)
}

export function toPlayerSong(s: V1Song): PlayerSong {
  return {
    id: s.id,
    title: s.title,
    artist: s.artist,
    artistId: s.artistId || undefined,
    artists: s.artists?.length ? s.artists : undefined,
    album: s.album,
    albumId: s.albumId || undefined,
    albumArtist: s.albumArtist || undefined,
    duration: s.duration,
    cover: s.coverArt || undefined,
    source: s.source || 'local',
    local: !s.source || s.source === 'local',
    temporary: s.temporary || undefined,
    downloadState: s.downloadState || undefined,
    metadataPending: s.metadataPending || undefined,
    instrumental: Boolean(s.instrumental),
    played: s.lastPlayedAt || undefined,
    count: s.playCount || undefined,
  }
}

export function toPlayerSongs(list: V1Song[] | undefined): PlayerSong[] {
  return (list ?? []).map(toPlayerSong)
}

export function toPlaylistSummary(p: V1PlaylistSummary): Playlist {
  return {
    id: p.id,
    name: p.name,
    comment: '',
    songCount: p.songCount,
    duration: p.duration,
    createdAt: p.changed,
    changedAt: p.changed,
    hasCover: p.songCount > 0,
    coverVersion: p.revision,
    revision: p.revision,
  }
}

// fetchAllPages follows the standard {items,total,offset,limit} envelope until
// all matching rows are loaded. cap limits pathological libraries.
export async function fetchAllPages<T>(
  path: string,
  params: Record<string, string | number | undefined | null> = {},
  pageSize = 200,
  cap = 20000,
  signal?: AbortSignal,
): Promise<T[]> {
  const out: T[] = []
  let offset = 0
  for (;;) {
    const q = new URLSearchParams()
    for (const [key, value] of Object.entries(params)) {
      if (value !== undefined && value !== null && value !== '') q.set(key, String(value))
    }
    q.set('offset', String(offset))
    q.set('limit', String(pageSize))
    const sep = path.includes('?') ? '&' : '?'
    const page = await api<V1Page<T>>(`${path}${sep}${q.toString()}`, { signal })
    const items = page.items ?? []
    out.push(...items)
    offset += items.length
    if (!items.length || offset >= page.total || out.length >= cap) break
  }
  return out
}
