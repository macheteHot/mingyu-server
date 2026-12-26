import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import { App as AntApp, ConfigProvider } from 'antd'
import enUS from 'antd/locale/en_US'
import zhCN from 'antd/locale/zh_CN'
import { themeConfig } from '../theme'
import { messages } from './en'

export type Lang = 'zh' | 'en'

const STORAGE_KEY = 'mingyu-lang'

function detectLang(): Lang {
  if (typeof window === 'undefined') return 'en'
  try {
    const saved = window.localStorage.getItem(STORAGE_KEY)
    if (saved === 'zh' || saved === 'en') return saved
  } catch {
    // ignore storage failures
  }
  // Match the operating system/browser language from navigator.languages and
  // fall back to English for anything other than Chinese.
  if (typeof navigator === 'undefined') return 'en'
  const preferred = navigator.languages?.[0] || navigator.language || ''
  return preferred.toLowerCase().startsWith('zh') ? 'zh' : 'en'
}

let currentLang: Lang = detectLang()

export function getLang(): Lang {
  return currentLang
}

function interpolate(template: string, params?: Array<string | number>): string {
  if (!params || params.length === 0) return template
  return template.replace(/\{(\d+)\}/g, (match, index) => {
    const value = params[Number(index)]
    return value === undefined ? match : String(value)
  })
}

export function translate(lang: Lang, text: string, params?: Array<string | number>): string {
  if (lang === 'zh') return interpolate(text, params)
  return interpolate(messages[text] ?? text, params)
}

// t translates a Chinese source string into the active UI language. Components
// should call useT() so they subscribe to language changes.
export function t(text: string, ...params: Array<string | number>): string {
  return translate(currentLang, text, params)
}

type I18nContextValue = {
  lang: Lang
  changeLang: (lang: Lang) => void
}

const I18nContext = createContext<I18nContextValue>({ lang: 'zh', changeLang: () => {} })

export function useT() {
  useContext(I18nContext)
  return t
}

export function useLang() {
  return useContext(I18nContext)
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLang] = useState<Lang>(() => {
    currentLang = detectLang()
    return currentLang
  })
  const changeLang = useCallback((next: Lang) => {
    currentLang = next
    setLang(next)
    try {
      window.localStorage.setItem(STORAGE_KEY, next)
    } catch {
      // ignore storage failures
    }
  }, [])
  useEffect(() => {
    currentLang = lang
    document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN'
  }, [lang])
  const value = useMemo(() => ({ lang, changeLang }), [lang, changeLang])
  return (
    <I18nContext.Provider value={value}>
      <ConfigProvider locale={lang === 'en' ? enUS : zhCN} theme={themeConfig}>
        <AntApp>{children}</AntApp>
      </ConfigProvider>
    </I18nContext.Provider>
  )
}
