// The way back from a call to the list it was opened from: the calls page
// remembers its last search for this tab, so "调用 /" in the detail's
// breadcrumb returns to the same filters. Best effort: without session
// storage it is plain /calls.

import { plainLink, type AppLink, type Search } from '../../lib/links'

const KEY = 'godwit.calls.list'

export function rememberList(search: Search) {
  try {
    sessionStorage.setItem(KEY, JSON.stringify(search))
  } catch {
    /* storage unavailable: the crumb falls back to /calls */
  }
}

export function lastListLink(): AppLink {
  try {
    const raw = sessionStorage.getItem(KEY)
    const s = raw ? (JSON.parse(raw) as Search) : null
    if (s && typeof s === 'object') return plainLink('/calls', s)
  } catch {
    /* fall through */
  }
  return plainLink('/calls')
}
