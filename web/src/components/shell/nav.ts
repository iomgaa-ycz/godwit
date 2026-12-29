import { pagesProvided } from '../../data'

export const NAV = [
  { to: '/', key: 'overview' },
  { to: '/calls', key: 'calls' },
  { to: '/accounts', key: 'accounts' },
  { to: '/projects', key: 'projects' },
  { to: '/team', key: 'team' },
  { to: '/keys', key: 'keys' },
  { to: '/settings', key: 'settings' },
  { to: '/my/keys', key: 'myKeys' },
  { to: '/my/projects', key: 'myProjects' },
  { to: '/my/calls', key: 'myCalls' },
  { to: '/my', key: 'my' },
] as const

export type NavKey = (typeof NAV)[number]['key']

/** The entry a path belongs to: its own page or one below it. The home pages stand for themselves alone. */
export function navKeyOf(path: string): NavKey | null {
  const at = path.replace(/\/+$/, '') || '/'
  return NAV.find(({ to }) => at === to || (to !== '/' && to !== '/my' && at.startsWith(`${to}/`)))?.key ?? null
}

export function navProvided(key: NavKey): boolean {
  if (key === 'overview') return pagesProvided.home
  if (key === 'projects') return pagesProvided.project
  return key === 'calls' ? pagesProvided.calls : true
}
