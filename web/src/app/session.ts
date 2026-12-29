// Ties the session (src/data/session.ts) to the router, the query cache and
// the open dialogs: where a session end goes, how a check on the way in or a
// return to the tab is made, which `next` a sign-in may go back to, and which
// of the pages without the shell (sign-in, first set-up, forced new password)
// the gateway's state asks for.

import type { QueryClient } from '@tanstack/react-query'
import type { AnyRouter } from '@tanstack/react-router'
import { closeCodexLogin } from '../components/data/AccountAction'
import { closeRescueDrawer } from '../components/blocks/rescueHost'
import { closeAccountPanel } from '../components/shell/accountHost'
import { commitSignIn, dismissExpired, ensureSession, isMemberActor, keepCapabilities, sessionSnapshot, setSessionEffects, type Gate, type Verdict } from '../data'

let installed: AnyRouter | null = null
/** Who installed last: only that installer's cleanup may switch the effects off. */
let owner: object | null = null

const GATES = { bootstrap: '/bootstrap', password: '/change-password' } as const satisfies Record<Gate, string>
const plain = (pathname: string): string => pathname.replace(/\/+$/, '').toLowerCase()

export const isSignInPath = (pathname: string): boolean => plain(pathname) === '/sign-in'
const gateOf = (pathname: string): Gate | null => (plain(pathname) === GATES.bootstrap ? 'bootstrap' : plain(pathname) === GATES.password ? 'password' : null)
/** The pages drawn without the shell. None of them is a place a sign-in goes back to. */
export const isShelllessPath = (pathname: string): boolean => isSignInPath(pathname) || gateOf(pathname) !== null

/** Where the user is, as a place to come back to; null on a page without the shell. */
const here = (router: AnyRouter): string | null => (isShelllessPath(router.state.location.pathname) ? null : router.state.location.href)

/** Where a missing session sends the user: the sign-in page, remembering where they were going. */
export const signInTarget = (next: string | null): Target => ({ to: '/sign-in', search: next ? { next } : {}, replace: true })

export interface Target {
  to: string
  search: Record<string, string>
  replace: true
}
/** The home of a member, and the one part of the console that is theirs. */
export const MEMBER_HOME = '/my'
/**
 * Whether a member may be at `pathname`: their own workspace, the pages
 * without the shell and the component gallery. Everything else is the
 * administrator's, a page added later included.
 */
export const isMemberPath = (pathname: string): boolean => {
  const at = plain(pathname)
  return at === MEMBER_HOME || at.startsWith(`${MEMBER_HOME}/`) || at === '/kit' || isShelllessPath(at)
}
const isMember = (): boolean => isMemberActor(sessionSnapshot().capabilities)
const homePath = (): string => (isMember() ? MEMBER_HOME : '/')

const replaceWith = (to: string): Target => ({ to, search: {}, replace: true })

/**
 * Where the answer sends someone who is at, or on the way to, `pathname`; null
 * to stay. The set-up page and the new-password page exist only while the
 * gateway asks for them; while it cannot be asked, the page stays as it is. A
 * member goes to their own workspace before a page of the administrator's is
 * drawn or asks for anything.
 */
function detour(answer: Verdict, pathname: string): Target | null {
  const at = gateOf(pathname)
  if (answer.kind === 'signin') return signInTarget(commitSignIn().next)
  if (answer.kind !== 'pass') return at === answer.kind ? null : replaceWith(GATES[answer.kind])
  if (at === null) return isMember() && !isMemberPath(pathname) ? replaceWith(MEMBER_HOME) : null
  if (sessionSnapshot().phase === 'faulted') return null
  return replaceWith(at === 'bootstrap' ? '/sign-in' : homePath())
}

/**
 * The check every page but the sign-in page waits for, as the target to go to
 * instead or null. The sign-in page asks nothing: signing in is what tells.
 */
export async function checkEntry(location: { pathname: string; href: string }): Promise<Target | null> {
  if (isSignInPath(location.pathname)) return null
  return detour(await ensureSession(isShelllessPath(location.pathname) ? null : location.href), location.pathname)
}

/** The one sign-in navigation of a session end: only the first caller for a transition commits. */
function goSignIn(router: AnyRouter, from: string | null): void {
  const commit = commitSignIn()
  if (!commit.first) return
  void router.navigate(signInTarget(commit.next ?? from))
}

/** Check the session now (the retry button, a return to the tab); a missing session goes to the sign-in page, a gate to its own. */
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
    // A page that was still mounted when the session left may have put its queries back.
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

/**
 * Where a sign-in may return to. `raw` is a router-internal path (no
 * basepath). Anything that is not a plain path inside the console, or that
 * the router would turn into a page without the shell or a doubled `/admin`,
 * lands on the home page, as does a member on the way to a page of the
 * administrator's. The path is parsed once and never decoded here.
 */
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
