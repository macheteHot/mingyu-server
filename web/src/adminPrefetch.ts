const PREFETCH_TTL_MS = 60_000
const MAX_PREFETCH_PAGES = 12

type Entry<T> = { data: T; at: number }

export type PrefetchCache<T> = {
  has: (key: string) => boolean
  take: (key: string) => T | null
  set: (key: string, data: T) => void
  clear: () => void
}

export function createPrefetchCache<T>(): PrefetchCache<T> {
  const entries = new Map<string, Entry<T>>()
  return {
    has(key) {
      const entry = entries.get(key)
      if (!entry) return false
      if (Date.now() - entry.at > PREFETCH_TTL_MS) {
        entries.delete(key)
        return false
      }
      return true
    },
    take(key) {
      const entry = entries.get(key)
      if (!entry) return null
      entries.delete(key)
      if (Date.now() - entry.at > PREFETCH_TTL_MS) return null
      return entry.data
    },
    set(key, data) {
      if (entries.size >= MAX_PREFETCH_PAGES) {
        const oldest = entries.keys().next().value
        if (oldest !== undefined) entries.delete(oldest)
      }
      entries.set(key, { data, at: Date.now() })
    },
    clear() {
      entries.clear()
    },
  }
}
