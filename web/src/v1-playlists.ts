// Compatibility adapter between the /api/v1 playlist endpoints and the legacy
// playlist shapes the Web UI uses. Keeping the mapping here lets Playlists.tsx
// stay on the old Playlist/PlaylistEntry view model while all requests use v1.
import { api, ApiError } from './api'
import { fetchAllPages, playlistCoverUrl } from './v1'
import type {
  V1PlaylistDetail,
  V1PlaylistEntry,
  V1PlaylistSummary,
  V1Song,
} from './v1'
import type { Playlist, PlaylistEntry } from './types'
import { t } from './i18n'

const playlistsPath = '/api/v1/playlists'

export type PlaylistSummaryView = Playlist & {
  readonly: boolean
  owner: string
  ownerId: string
  system: boolean
}

export type PlaylistEntryView = PlaylistEntry & {
  // Stable v1 entry id used for removal. `id` remains the song id so playback,
  // queue actions and now-playing highlighting keep working unchanged.
  entryId: string
  addedAt: string
}

export type PlaylistDetailView = PlaylistSummaryView & {
  entryTotal: number
  entries: PlaylistEntryView[]
}

export type PlaylistCoverResult = {
  hasCover: boolean
  coverVersion: number
}

function playlistPath(id: string): string {
  return `${playlistsPath}/${encodeURIComponent(id)}`
}

function playlistEtag(id: string, revision: number): string {
  return `"pl-${id}-${revision}"`
}

function mapSummary(p: V1PlaylistSummary): PlaylistSummaryView {
  return {
    id: p.id,
    revision: p.revision,
    name: p.name,
    comment: '',
    songCount: p.songCount,
    duration: p.duration,
    createdAt: p.changed,
    changedAt: p.changed,
    hasCover: p.songCount > 0,
    coverVersion: p.revision,
    readonly: p.readonly,
    owner: p.owner,
    ownerId: p.ownerId,
    system: p.system,
  }
}

function mapEntry(e: V1PlaylistEntry): PlaylistEntryView {
  const song: V1Song | null = e.song
  return {
    entryId: e.id,
    addedAt: e.addedAt,
    id: song?.id ?? e.songId,
    title: song?.title ?? e.songId,
    artist: song?.artist ?? '',
    album: song?.album ?? '',
    albumId: song?.albumId ?? '',
    artistId: song?.artistId || undefined,
    artists: song?.artists?.length ? song.artists : undefined,
    duration: song?.duration ?? 0,
    suffix: song?.suffix ?? '',
    cover: song?.coverArt ?? '',
    source: song?.source || undefined,
    missing: !song,
    ready: Boolean(song?.streamable),
    playCount: song?.playCount ?? 0,
  }
}

function mapDetail(detail: V1PlaylistDetail): PlaylistDetailView {
  return {
    ...mapSummary(detail),
    entryTotal: detail.entryTotal,
    entries: (detail.entries ?? []).map(mapEntry),
  }
}

export async function listPlaylists(signal?: AbortSignal): Promise<PlaylistSummaryView[]> {
  const rows = await fetchAllPages<V1PlaylistSummary>(
    playlistsPath,
    {},
    200,
    20000,
    signal,
  )
  return rows.map(mapSummary)
}

export async function getPlaylist(
  id: string,
  signal?: AbortSignal,
): Promise<PlaylistDetailView> {
  const query = new URLSearchParams({ offset: '0', limit: '1000' })
  const first = await api<V1PlaylistDetail>(`${playlistPath(id)}?${query.toString()}`, {
    signal,
  })
  const entries = [...(first.entries ?? [])]
  // Playlists larger than one page are fetched in full so the UI can keep
  // positions aligned with detail.entries for removal.
  while (entries.length < first.entryTotal) {
    const next = new URLSearchParams({
      offset: String(entries.length),
      limit: '1000',
    })
    const page = await api<V1PlaylistDetail>(`${playlistPath(id)}?${next.toString()}`, {
      signal,
    })
    const rows = page.entries ?? []
    if (!rows.length) break
    entries.push(...rows)
  }
  return mapDetail({ ...first, entries })
}

export type PlaylistUpdate = {
  name?: string
}

export async function updatePlaylist(
  id: string,
  revision: number,
  change: PlaylistUpdate,
): Promise<PlaylistDetailView> {
  const raw = await api<V1PlaylistDetail>(playlistPath(id), {
    method: 'PATCH',
    headers: { 'If-Match': playlistEtag(id, revision) },
    body: JSON.stringify(change),
  })
  return mapDetail(raw)
}

export async function deletePlaylist(id: string, revision?: number): Promise<void> {
  const headers: Record<string, string> = {}
  if (revision !== undefined) headers['If-Match'] = playlistEtag(id, revision)
  await api<void>(playlistPath(id), { method: 'DELETE', headers })
}

// Remove entries by their original positions in detail.entries. Each removal
// is sequential so every request uses the revision returned by the previous
// one, keeping repeated songs and stable entry ids unambiguous.
export async function removePlaylistEntries(
  id: string,
  revision: number,
  entries: PlaylistEntryView[],
  positions: number[],
): Promise<PlaylistDetailView> {
  const entryIds: string[] = []
  for (const position of Array.from(new Set(positions))) {
    const entryId = entries[position]?.entryId
    if (entryId && !entryIds.includes(entryId)) entryIds.push(entryId)
  }
  if (!entryIds.length) return getPlaylist(id)
  let currentRevision = revision
  let updated: PlaylistDetailView | null = null
  for (const entryId of entryIds) {
    const raw = await api<V1PlaylistDetail>(
      `${playlistPath(id)}/entries/${encodeURIComponent(entryId)}`,
      {
        method: 'DELETE',
        headers: { 'If-Match': playlistEtag(id, currentRevision) },
      },
    )
    updated = mapDetail(raw)
    currentRevision = raw.revision
  }
  return updated ?? getPlaylist(id)
}

export async function uploadPlaylistCover(
  id: string,
  blob: Blob,
): Promise<PlaylistCoverResult> {
  const form = new FormData()
  form.append('cover', blob, 'cover.jpg')
  return api<PlaylistCoverResult>(`${playlistPath(id)}/cover`, {
    method: 'POST',
    body: form,
  })
}

export async function removePlaylistCover(id: string): Promise<PlaylistCoverResult> {
  return api<PlaylistCoverResult>(`${playlistPath(id)}/cover`, { method: 'DELETE' })
}

export function playlistCoverSrc(
  playlist: { id: string; coverVersion: number },
  bust = 0,
): string {
  const base = playlistCoverUrl(playlist.id, playlist.coverVersion)
  if (!bust) return base
  return `${base}${base.includes('?') ? '&' : '?'}b=${encodeURIComponent(String(bust))}`
}

export function playlistError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.status === 412) return t('歌单已变更，请刷新后重试')
    if (err.status === 403) return t('该歌单为只读或不属于当前用户')
    return err.message || fallback
  }
  if (err instanceof Error && err.message) return err.message
  return fallback
}
