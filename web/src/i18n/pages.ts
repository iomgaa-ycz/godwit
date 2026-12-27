import i18n from './index'

/**
 * Register a page's own strings under its own namespace, so page code never
 * edits the shared zh-CN.ts / en.ts. Call once at module level in
 * src/pages/<key>/i18n.ts and use `useTranslation(NS)` in the page; keys not
 * found in the page namespace fall back to the shared `translation` strings
 * (state.*, vendor.*, dur.*, term.* …).
 *
 * const zh = { title: '账号', add: '添加账号' }
 * const en: typeof zh = { title: 'Accounts', add: 'Add account' }
 * export const NS = definePageMessages('accounts', zh, en)
 */
export function definePageMessages<T extends Record<string, unknown>>(ns: string, zh: T, en: T): string {
  const add = () => {
    i18n.addResourceBundle('zh-CN', ns, zh, true, true)
    i18n.addResourceBundle('en', ns, en, true, true)
  }
  if (i18n.store) add()
  else i18n.on('initialized', add)
  return ns
}
