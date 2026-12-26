import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'
import { I18nProvider } from './i18n'
import { palette } from './theme'
import 'antd/dist/reset.css'
import './styles.css'
import './pwa'

// Keep the plain CSS used by custom bits (covers, lyric lines, player bar) in
// sync with the single palette that also drives antd's design tokens.
const cssVars: Record<string, string> = {
  '--bg': palette.bg,
  '--panel': palette.panel,
  '--panel-2': palette.panel2,
  '--border': palette.border,
  '--text': palette.text,
  '--dim': palette.dim,
  '--accent': palette.accent,
  '--accent-soft': palette.accentSoft,
  '--success': palette.success,
  '--danger': palette.danger,
  '--warning': palette.warning,
  '--info': palette.info,
}
for (const [name, value] of Object.entries(cssVars)) {
  document.documentElement.style.setProperty(name, value)
}

const root = document.getElementById('root')
if (!root) {
  throw new Error('#root not found')
}

createRoot(root).render(
  <StrictMode>
    <I18nProvider>
      <App />
    </I18nProvider>
  </StrictMode>,
)
