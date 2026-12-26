import { useEffect } from 'react'

function shouldIgnoreKey(event: KeyboardEvent) {
  const target = event.target as HTMLElement | null
  if (target?.closest) {
    if (
      target.closest(
        'input, textarea, select, [contenteditable="true"], .ant-modal, .ant-select-dropdown, .ant-picker-dropdown',
      )
    ) {
      return true
    }
  }
  return (
    event.defaultPrevented ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey
  )
}

export function useKeyboardPaging(
  page: number,
  totalPages: number,
  setPage: (page: number) => void,
  enabled = true,
) {
  useEffect(() => {
    if (!enabled) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (shouldIgnoreKey(event)) return
      const key = event.key.toLowerCase()
      const nextPage = key === 'j' || event.code === 'KeyJ'
      const prevPage = key === 'k' || event.code === 'KeyK'
      if (!nextPage && !prevPage) return
      const next = nextPage ? page - 1 : page + 1
      if (next < 1 || next > totalPages) return
      event.preventDefault()
      setPage(next)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [enabled, page, totalPages, setPage])
}
