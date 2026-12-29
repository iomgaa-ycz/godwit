import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import { readLocal, writeLocal } from '../lib/store'
import { en } from './en'
import { zhCN } from './zh-CN'

export type Lang = 'zh-CN' | 'en'
export const LANGS: Lang[] = ['zh-CN', 'en']
const KEY = 'godwit.lang'
const PARAM = 'lang'

function langFromUrl(): Lang | null {
  let raw: string | null
  try {
    raw = new URLSearchParams(window.location.search).get(PARAM)
  } catch {
    return null
  }
  const v = raw?.trim().toLowerCase()
  if (v === 'en') return 'en'
  if (v === 'zh' || v === 'zh-cn') return 'zh-CN'
  return null
}

function dropLangParam() {
  const { pathname, search, hash } = window.location
  if (!search) return
  const parts = search.slice(1).split('&').filter(Boolean)
  const kept = parts.filter((part) => {
    try {
      return decodeURIComponent(part.split('=')[0].replace(/\+/g, ' ')) !== PARAM
    } catch {
      return true
    }
  })
  if (kept.length === parts.length) return
  try {
    window.history.replaceState(window.history.state, '', pathname + (kept.length ? '?' + kept.join('&') : '') + hash)
  } catch {
  }
}

function initialLang(): Lang {
  const fromUrl = langFromUrl()
  dropLangParam()
  if (fromUrl) {
    writeLocal(KEY, fromUrl)
    return fromUrl
  }
  const stored = readLocal(KEY)
  return stored === 'en' || stored === 'zh-CN' ? stored : 'zh-CN'
}

void i18n.use(initReactI18next).init({
  resources: { 'zh-CN': { translation: zhCN }, en: { translation: en } },
  lng: initialLang(),
  fallbackLng: 'zh-CN',
  defaultNS: 'translation',
  fallbackNS: 'translation',
  interpolation: { escapeValue: false },
  returnNull: false,
})

document.documentElement.lang = i18n.language

export function setLang(lang: Lang) {
  writeLocal(KEY, lang)
  void i18n.changeLanguage(lang)
  document.documentElement.lang = lang
}

export default i18n
