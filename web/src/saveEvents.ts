type SavedListener = (ids: string[]) => void

const listeners = new Set<SavedListener>()

export function notifySongsSaved(ids: string[]) {
  const unique = Array.from(new Set(ids.filter(Boolean)))
  if (!unique.length) return
  for (const listener of listeners) listener(unique)
}

export function onSongsSaved(listener: SavedListener): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
