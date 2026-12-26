import { useSyncExternalStore } from 'react'
import { t } from './i18n'

interface InstallEvent extends Event {
  prompt(): Promise<void>
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>
}

const standalone = window.matchMedia('(display-mode: standalone)')
let invitation: InstallEvent | null = null
let installed =
  standalone.matches || Boolean((navigator as Navigator & { standalone?: boolean }).standalone)
const listeners = new Set<() => void>()
const notify = () => listeners.forEach((fn) => fn())

// The browser can offer installation before the lazy-loaded help page opens.
window.addEventListener('beforeinstallprompt', (event) => {
  event.preventDefault()
  invitation = event as InstallEvent
  installed = false
  notify()
})
window.addEventListener('appinstalled', () => {
  installed = true
  invitation = null
  notify()
})

if (import.meta.env.PROD && window.isSecureContext && 'serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js', { updateViaCache: 'none' }).catch((err) => {
    console.warn(t('无法注册离线页面'), err)
  })
}

function subscribe(fn: () => void) {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

export function useInstallState() {
  return useSyncExternalStore(subscribe, () =>
    installed ? 'installed' : invitation ? 'ready' : 'manual',
  )
}

export async function installApp() {
  const event = invitation
  if (!event) return
  invitation = null
  notify()
  await event.prompt()
  await event.userChoice
}
