import { pagesProvided, type TopPage } from '../../data'

/** The four top-level pages. Detail pages light the item they belong to. */
export const NAV = [
  { to: '/', key: 'projects' },
  { to: '/calls', key: 'calls' },
  { to: '/accounts', key: 'accounts' },
  { to: '/settings', key: 'settings' },
] as const satisfies readonly { to: string; key: TopPage }[]

export type NavKey = (typeof NAV)[number]['key']

/** The projects page owns the project details and the refused calls, which are read from there. */
const UNDER_PROJECTS = /^\/(projects\/.*|calls\/refused\/?)?$/

/** Which nav item a path belongs to. */
export function navKeyOf(path: string): NavKey | null {
  if (UNDER_PROJECTS.test(path)) return 'projects'
  for (const n of NAV) if (n.to !== '/' && (path === n.to || path.startsWith(`${n.to}/`))) return n.key
  return null
}

/** Whether the console serves a top-level page; one it does not is named but cannot be opened. */
export function navProvided(key: NavKey): boolean {
  if (key === 'projects') return pagesProvided.project
  return key === 'calls' ? pagesProvided.calls : true
}
