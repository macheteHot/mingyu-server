export type AuthMode = 'builtin' | 'dev' | 'demo'

export type ArtistRef = {
  id: string
  name: string
  role?: string
}

export type Me = {
  username: string
  isAdmin: boolean
  devMode: boolean
  demoMode: boolean
  builtin: boolean
  needsRebind: boolean
  hasAvatar: boolean
  avatarVersion: number
}

export type Boot = {
  devMode: boolean
  demoMode: boolean
  authMode: AuthMode
  builtin: boolean
  registrationEnabled: boolean
  inviteRequired: boolean
  passkeyEnabled: boolean
  totpEnabled: boolean
  recoveryEnabled: boolean
}

export type Token = {
  id: string
  name: string
  prefix: string
  source?: string
  createdAt: string
  lastUsedAt: string | null
}

export type CreatedToken = {
  id: string
  name: string
  token: string
}

export type Playlist = {
  revision: number
  id: string
  name: string
  comment: string
  songCount: number
  duration: number
  createdAt: string
  changedAt: string
  hasCover: boolean
  coverVersion: number
}

export type PlaylistEntry = {
  artistId?: string
  artists?: ArtistRef[]
  source?: string
  id: string
  title: string
  artist: string
  album: string
  albumId: string
  duration: number
  suffix: string
  cover: string
  missing: boolean
  ready: boolean
  playCount: number
}

export type PlaylistDetail = Playlist & {
  entries: PlaylistEntry[]
}
