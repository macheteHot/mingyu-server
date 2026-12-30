import type { ArtistRef } from './types'

export type PlayerSong = {
  artistId?: string
  artists?: ArtistRef[]
  albumId?: string
  albumArtist?: string
  played?: string
  count?: number
  originUrl?: string
  id: string
  title: string
  artist: string
  album: string
  duration: number
  fileMTime?: number
  source: string
  local: boolean
  temporary?: boolean
  downloadState?: string
  metadataPending?: boolean
  instrumental?: boolean
  cover?: string
}
export type Repeat = 'off' | 'all' | 'one'
export type Queue = {
  songs: PlayerSong[]
  order: number[]
  index: number
  shuffle: boolean
  repeat: Repeat
}

export function localSong({
  artistId,
  artists,
  albumId,
  originUrl,
  id,
  title,
  artist,
  album,
  duration,
  fileMTime,
  cover,
  instrumental,
}: Omit<PlayerSong, 'local' | 'source'>): PlayerSong {
  return {
    id,
    title,
    artist,
    album,
    duration,
    fileMTime,
    cover,
    artistId,
    artists,
    albumId,
    originUrl,
    local: true,
    source: 'local',
    instrumental,
  }
}

// Indices identify occurrences, so a song appearing twice stays independently editable.
export function shuffled(order: number[], pin?: number) {
  const result = order.filter((i) => i !== pin)
  for (let i = result.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    ;[result[i], result[j]] = [result[j], result[i]]
  }
  if (pin !== undefined) result.unshift(pin)
  return result
}

export function makeQueue(
  songs: PlayerSong[],
  shuffle = false,
  start = 0,
  repeat: Repeat = 'off',
): Queue {
  const order = songs.map((_, i) => i)
  return {
    songs,
    order: shuffle ? shuffled(order) : order,
    index: shuffle ? 0 : start,
    shuffle,
    repeat,
  }
}
export function toggleShuffle(q: Queue): Queue {
  const current = q.order[q.index]
  const order = q.shuffle ? q.songs.map((_, i) => i) : shuffled(q.order, current)
  return { ...q, order, shuffle: !q.shuffle, index: Math.max(0, order.indexOf(current)) }
}
export function appendSongs(q: Queue, add: PlayerSong[], next: boolean): Queue {
  const order = q.order.slice(),
    pos = next ? q.index + 1 : order.length
  const ids = add.map((_, i) => i + q.songs.length)
  return {
    ...q,
    songs: q.songs.concat(add),
    order: order.slice(0, pos).concat(ids, order.slice(pos)),
  }
}
export function removeSong(q: Queue, pos: number): Queue {
  const id = q.order[pos]
  const songs = q.songs.filter((_, i) => i !== id)
  const order = q.order.filter((i) => i !== id).map((i) => (i > id ? i - 1 : i))
  return {
    ...q,
    songs,
    order,
    index: Math.max(0, Math.min(order.length - 1, q.index - Number(pos < q.index))),
  }
}
export function loadQueue(key: string): Queue {
  try {
    const q = JSON.parse(localStorage.getItem(key) || 'null') as Queue | null
    const cursor = JSON.parse(localStorage.getItem(key + '.cursor') || 'null')
    if (q && cursor) {
      q.index = cursor.index
      q.repeat = cursor.repeat
    }
    if (
      q &&
      Array.isArray(q.songs) &&
      Array.isArray(q.order) &&
      q.order.length === q.songs.length &&
      new Set(q.order).size === q.order.length &&
      ['off', 'all', 'one'].includes(q.repeat) &&
      q.songs[q.order[q.index]] &&
      q.order.every((i) => typeof q.songs[i]?.id === 'string')
    )
      return q
  } catch {
    /* storage may be unavailable */
  }
  return makeQueue([])
}
