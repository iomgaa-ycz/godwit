import { plainLink, type AppLink, type Search } from '../../lib/links'

const KEY = 'godwit.calls.list'

export function rememberList(search: Search) {
  try {
    sessionStorage.setItem(KEY, JSON.stringify(search))
  } catch {
  }
}

export function lastListLink(): AppLink {
  try {
    const raw = sessionStorage.getItem(KEY)
    const s = raw ? (JSON.parse(raw) as Search) : null
    if (s && typeof s === 'object') return plainLink('/calls', s)
  } catch {
  }
  return plainLink('/calls')
}
