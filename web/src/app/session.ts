import type { QueryClient } from '@tanstack/react-query'
import type { AnyRouter } from '@tanstack/react-router'
import { closeCodexLogin } from '../components/data/AccountAction'
import { closeRescueDrawer } from '../components/blocks/rescueHost'
import { closeAccountPanel } from '../components/shell/accountHost'
import { commitSignIn, dismissExpired, ensureSession, isMemberActor, keepCapabilities, sessionSnapshot, setSessionEffects, type Gate, type Verdict } from '../data'

let installed: AnyRouter | null = null
let owner: object | null = null

const GATES = { bootstrap: '/bootstrap', password: '/change-password' } as const satisfies Record<Gate, string>
const plain = (pathname: string): string => pathname.replace(/\/+$/, '').toLowerCase()

export const isSignInPath = (pathname: string): boolean => plain(pathname) === '/sign-in'
const gateOf = (pathname: string): Gate | null => (plain(pathname) === GATES.bootstrap ? 'bootstrap' : plain(pathname) === GATES.password ? 'password' : null)
export const isShelllessPath = (pathname: string): boolean => isSignInPath(pathname) || gateOf(pathname) !== null

const here = (router: AnyRouter): string | null => (isShelllessPath(router.state.location.pathname) ? null : router.state.location.href)

export const signInTarget = (next: string | null): Target => ({ to: '/sign-in', search: next ? { next } : {}, replace: true })

export interface Target {
  to: string
  search: Record<string, string>
  replace: true
}
export const MEMBER_HOME = '/my'
export const isMemberPath = (pathname: string): boolean => {
  const at = plain(pathname)
  return at === MEMBER_HOME || at.startsWith(`${MEMBER_HOME}/`) || at === '/kit' || isShelllessPath(at)
}
const isMember = (): boolean => isMemberActor(sessionSnapshot().capabilities)
const homePath = (): string => (isMember() ? MEMBER_HOME : '/')

const replaceWith = (to: string): Target => ({ to, search: {}, replace: true })

function detour(answer: Verdict, pathname: string): Target | null {
  const at = gateOf(pathname)
  if (answer.kind === 'signin') return signInTarget(commitSignIn().next)
  if (answer.kind !== 'pass') return at === answer.kind ? null : replaceWith(GATES[answer.kind])
  if (at === null) return isMember() && !isMemberPath(pathname) ? replaceWith(MEMBER_HOME) : null
  if (sessionSnapshot().phase === 'faulted') return null
  return replaceWith(at === 'bootstrap' ? '/sign-in' : homePath())
}

export async function checkEntry(location: { pathname: string; href: string }): Promise<Target | null> {
  if (isSignInPath(location.pathname)) return null
  return detour(await ensureSession(isShelllessPath(location.pathname) ? null : location.href), location.pathname)
}

function goSignIn(router: AnyRouter, from: string | null): void {
  const commit = commitSignIn()
  if (!commit.first) return
  void router.navigate(signInTarget(commit.next ?? from))
}

export async function retrySession(): Promise<void> {
  const router = installed
  if (!router || isSignInPath(router.state.location.pathname)) return
  const answer = await ensureSession(here(router))
  if (answer.kind === 'signin') return goSignIn(router, null)
  const to = detour(answer, router.state.location.pathname)
  if (to !== null) void router.navigate(to)
}

export function installSessionGuard(router: AnyRouter, queryClient: QueryClient): () => void {
  const me = {}
  owner = me
  installed = router
  setSessionEffects({
    reset: () => {
      queryClient.clear()
      closeCodexLogin()
      closeRescueDrawer()
      closeAccountPanel()
    },
    navigate: (current) => goSignIn(router, current ? here(router) : null),
    gate: (to) => {
      if (gateOf(router.state.location.pathname) !== to) void router.navigate(replaceWith(GATES[to]))
    },
    capabilities: (answer) => keepCapabilities(queryClient, answer),
  })
  const onVisible = () => {
    if (document.visibilityState === 'visible') void retrySession()
  }
  document.addEventListener('visibilitychange', onVisible)
  const stopClearing = router.subscribe('onResolved', () => {
    const onSignIn = isSignInPath(router.state.location.pathname)
    const { phase, capabilities } = sessionSnapshot()
    if (isShelllessPath(router.state.location.pathname) && (phase === 'out' || phase === 'uninitialized' || capabilities?.must_change_password)) queryClient.clear()
    if (!onSignIn && phase !== 'out') dismissExpired()
  })
  return () => {
    document.removeEventListener('visibilitychange', onVisible)
    stopClearing()
    if (owner !== me) return
    owner = null
    installed = null
    setSessionEffects({ reset: () => undefined, navigate: () => undefined })
  }
}

export interface Landing {
  to: string
  search: Record<string, unknown>
  hash: string
}
const homeLanding = (): Landing => ({ to: homePath(), search: {}, hash: '' })

export function safeNext(raw: string | undefined, router: AnyRouter): Landing {
  const HOME = homeLanding()
  const ADMIN = router.options.basepath ?? ''
  const isAdmin = (p: string): boolean => p.toLowerCase() === ADMIN || p.toLowerCase().startsWith(`${ADMIN}/`)
  if (!raw || !raw.startsWith('/') || raw.startsWith('//') || raw.includes('\\') || [...raw].some((c) => c.charCodeAt(0) < 32 || c.charCodeAt(0) === 127)) return HOME
  let url: URL
  try {
    url = new URL(ADMIN + raw, window.location.origin)
  } catch {
    return HOME
  }
  if (url.origin !== window.location.origin || !url.pathname.startsWith(`${ADMIN}/`)) return HOME
  const inner = url.pathname.slice(ADMIN.length)
  const flat = inner.replace(/%2f/gi, '/')
  if (isAdmin(flat) || isShelllessPath(flat)) return HOME
  const built = router.buildLocation({ to: inner } as Parameters<AnyRouter['buildLocation']>[0])
  const final = new URL(built.publicHref, window.location.origin)
  const finalInner = final.pathname.startsWith(`${ADMIN}/`) || final.pathname === ADMIN ? final.pathname.slice(ADMIN.length) || '/' : null
  if (final.origin !== window.location.origin || finalInner === null || isAdmin(finalInner) || isShelllessPath(finalInner)) return HOME
  if (isMember() && !isMemberPath(finalInner)) return HOME
  return { to: inner, search: router.options.parseSearch(url.search), hash: url.hash.replace(/^#/, '') }
}
