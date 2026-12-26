import { useSyncExternalStore } from 'react'

// Touch browsers can synthesize mouseenter before a tap reaches the button.
const hover = window.matchMedia('(hover: hover) and (pointer: fine)')

function subscribe(notify: () => void) {
  hover.addEventListener('change', notify)
  return () => hover.removeEventListener('change', notify)
}

export function useHover() {
  return useSyncExternalStore(subscribe, () => hover.matches)
}
