import { useEffect, useState } from 'react'

export const CARD_SIZE_KEY = 'mingyu.admin.cardSize'
export const CARD_SIZE_MIN = 140
export const CARD_SIZE_MAX = 300
export const CARD_SIZE_DEFAULT = 160
export const PAGE_SIZE_KEY = 'mingyu.admin.pageSize'
export const PAGE_SIZE_DEFAULT = 24
export const PAGE_SIZE_MIN = 12
export const PAGE_SIZE_MAX = 120
export const PAGE_SIZE_STEP = 1

function clampCardSize(value: number) {
  if (!Number.isFinite(value)) return CARD_SIZE_DEFAULT
  return Math.min(CARD_SIZE_MAX, Math.max(CARD_SIZE_MIN, Math.round(value)))
}

export function useCardSize() {
  const [cardSize, setCardSize] = useState(() => {
    try {
      const saved = Number(window.localStorage.getItem(CARD_SIZE_KEY))
      return saved ? clampCardSize(saved) : CARD_SIZE_DEFAULT
    } catch {
      return CARD_SIZE_DEFAULT
    }
  })

  useEffect(() => {
    try {
      window.localStorage.setItem(CARD_SIZE_KEY, String(cardSize))
    } catch {
      // Ignore storage failures (private mode / quota).
    }
  }, [cardSize])

  return [cardSize, (value: number) => setCardSize(clampCardSize(value))] as const
}

function clampPageSize(value: number) {
  if (!Number.isFinite(value)) return PAGE_SIZE_DEFAULT
  const snapped = Math.round(value / PAGE_SIZE_STEP) * PAGE_SIZE_STEP
  return Math.min(PAGE_SIZE_MAX, Math.max(PAGE_SIZE_MIN, snapped))
}

export function useAdminPageSize() {
  const [pageSize, setPageSize] = useState(() => {
    try {
      const saved = Number(window.localStorage.getItem(PAGE_SIZE_KEY))
      return saved ? clampPageSize(saved) : PAGE_SIZE_DEFAULT
    } catch {
      return PAGE_SIZE_DEFAULT
    }
  })

  useEffect(() => {
    try {
      window.localStorage.setItem(PAGE_SIZE_KEY, String(pageSize))
    } catch {
      // Ignore storage failures (private mode / quota).
    }
  }, [pageSize])

  return [pageSize, (value: number) => setPageSize(clampPageSize(value))] as const
}
