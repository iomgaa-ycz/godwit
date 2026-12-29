import i18n from './index'

export function definePageMessages<T extends Record<string, unknown>>(ns: string, zh: T, en: T): string {
  const add = () => {
    i18n.addResourceBundle('zh-CN', ns, zh, true, true)
    i18n.addResourceBundle('en', ns, en, true, true)
  }
  if (i18n.store) add()
  else i18n.on('initialized', add)
  return ns
}
