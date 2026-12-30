import { useCallback, useSyncExternalStore } from 'react'
import type { Section } from './Layout'

export const sectionPaths: Record<Section, string> = {
  overview: '/overview',
  dashboard: '/dashboard',
  favorites: '/favorites',
  history: '/history',
  search: '/search',
  library: '/library',
  libraryAdmin: '/admin/library',
  artistsAdmin: '/admin/artists',
  albumsAdmin: '/admin/albums',
  songsAdmin: '/admin/songs',
  lowBitrateAdmin: '/admin/low-bitrate',
  songIssuesAdmin: '/admin/song-issues',
  playlists: '/playlists',
  fm: '/fm',
  profile: '/profile',
  users: '/users',
  ai: '/ai',
  clean: '/clean',
  lyrics: '/lyrics',
  sources: '/sources',
  plugins: '/plugins',
  help: '/help',
}

const pathSections = new Map<string, Section>(
  Object.entries(sectionPaths).map(([section, path]) => [path, section as Section]),
)
pathSections.set('/', 'overview')

const listeners = new Set<() => void>()

function emit() {
  for (const listener of listeners) listener()
}

if (typeof window !== 'undefined') {
  window.addEventListener('popstate', emit)
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function getSnapshot() {
  return window.location.pathname + window.location.search
}

export function useLocation() {
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot)
}

export function navigate(to: string, opts: { replace?: boolean } = {}) {
  const current = window.location.pathname + window.location.search
  if (to === current) return
  if (opts.replace) window.history.replaceState(null, '', to)
  else window.history.pushState(null, '', to)
  emit()
}

export function sectionFromPath(pathname: string): Section | null {
  return pathSections.get(pathname) ?? null
}

export function setQueryParams(
  patch: Record<string, string | number | null>,
  opts: { replace?: boolean } = {},
) {
  const url = new URL(window.location.href)
  for (const [key, value] of Object.entries(patch)) {
    if (value === null || value === '') url.searchParams.delete(key)
    else url.searchParams.set(key, String(value))
  }
  const search = url.searchParams.toString()
  navigate(url.pathname + (search ? `?${search}` : ''), opts)
}

export function useQueryParam(name: string, fallback: string) {
  const location = useLocation()
  const params = new URLSearchParams(location.split('?')[1] ?? '')
  const value = params.get(name) ?? fallback
  const setValue = useCallback(
    (next: string) => {
      setQueryParams({ [name]: next === fallback ? null : next })
    },
    [name, fallback],
  )
  return [value, setValue] as const
}

export function useQueryNumber(name: string, fallback: number) {
  const location = useLocation()
  const params = new URLSearchParams(location.split('?')[1] ?? '')
  const parsed = Number(params.get(name))
  const value = Number.isFinite(parsed) && parsed > 0 ? parsed : fallback
  const setValue = useCallback(
    (next: number) => {
      setQueryParams({ [name]: next === fallback ? null : next })
    },
    [name, fallback],
  )
  return [value, setValue] as const
}
