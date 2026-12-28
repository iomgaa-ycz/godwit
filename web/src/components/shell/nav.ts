import { pagesProvided, type TopPage } from '../../data'

export const NAV = [
  { to: '/', key: 'overview' },
  { to: '/calls', key: 'calls' },
  { to: '/accounts', key: 'accounts' },
  { to: '/projects', key: 'projects' },
  { to: '/settings', key: 'settings' },
] as const satisfies readonly { to: string; key: TopPage }[]

export type NavKey = (typeof NAV)[number]['key']

export function navKeyOf(path: string): NavKey | null {
  if (path === '/' || path === '') return 'overview'
  if (path === '/calls' || path.startsWith('/calls/')) return 'calls'
  if (path === '/accounts' || path.startsWith('/accounts/')) return 'accounts'
  if (path === '/projects' || path.startsWith('/projects/')) return 'projects'
  if (path === '/settings' || path.startsWith('/settings/')) return 'settings'
  return null
}

export function navProvided(key: NavKey): boolean {
  if (key === 'overview') return pagesProvided.home
  if (key === 'projects') return pagesProvided.project
  return key === 'calls' ? pagesProvided.calls : true
}
