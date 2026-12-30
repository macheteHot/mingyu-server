import { Fragment, type ReactNode } from 'react'
import type { ArtistRef } from './types'

export type ArtistCredit = {
  artists?: ArtistRef[] | null
  artist?: string | null
  displayArtist?: string | null
  artistId?: string | null
}

// artistRefs keeps the legacy single-artist path when the backend has not
// provided a multi-artist list, and returns the ordered refs otherwise.
export function artistRefs(credit: ArtistCredit): ArtistRef[] {
  const refs = (credit.artists ?? []).filter(
    (artist): artist is ArtistRef => Boolean(artist && (artist.id || artist.name)),
  )
  if (refs.length > 1) return refs
  const name = credit.artist || credit.displayArtist || refs[0]?.name || ''
  if (!name) return []
  return [{ id: credit.artistId || refs[0]?.id || '', name }]
}

// artistText is the plain-text form for titles, aria labels and narrow cells.
export function artistText(credit: ArtistCredit, fallback = '—'): string {
  const refs = artistRefs(credit)
  const names = refs.map((artist) => artist.name || '').filter(Boolean)
  return names.length ? names.join(' / ') : fallback
}

export function ArtistLinks({
  credit,
  render,
  fallback = '—',
  separator = ' / ',
}: {
  credit: ArtistCredit
  render?: (artist: ArtistRef) => ReactNode
  fallback?: ReactNode
  separator?: ReactNode
}) {
  const refs = artistRefs(credit)
  if (!refs.length) return <>{fallback}</>
  if (refs.length === 1) {
    const artist = refs[0]
    return <>{render ? render(artist) : artist.name || fallback}</>
  }
  return (
    <>
      {refs.map((artist, index) => (
        <Fragment key={`${artist.id || artist.name}-${index}`}>
          {index > 0 ? separator : null}
          {render ? render(artist) : artist.name || '—'}
        </Fragment>
      ))}
    </>
  )
}
