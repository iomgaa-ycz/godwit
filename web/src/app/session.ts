// Ties the session (src/data/session.ts) to the router, the query cache and
// the open dialogs: where a session end goes, how a check on the way in or a
// return to the tab is made, and which `next` a sign-in may go back to.

import type { QueryClient } from '@tanstack/react-query'
import type { AnyRouter } from '@tanstack/react-router'
import { closeCodexLogin } from '../components/data/AccountAction'
import { closeRescueDrawer } from '../components/blocks/rescueHost'
import { commitSignIn, dismissExpired, ensureSession, keepCapabilities, sessionSnapshot, setSessionEffects } from '../data'

let installed: AnyRouter | null = null
/** Who installed last: only that installer's cleanup may switch the effects off. */
let owner: object | null = null

export const isSignInPath = (pathname: string): boolean => pathname.replace(/\/+$/, '').toLowerCase() === '/sign-in'

const here = (router: AnyRouter): string => router.state.location.href

/** Where a missing session sends the user: the sign-in page, remembering where they were going. */
export const signInTarget = (next: string | null) => ({ to: '/sign-in', search: next ? { next } : {}, replace: true }) as never

/** The one sign-in navigation of a session end: only the first caller for a transition commits. */
function goSignIn(router: AnyRouter, from: string | null): void {
  const commit = commitSignIn()
  if (!commit.first) return
  void router.navigate(signInTarget(commit.next ?? from))
}

/** Check the session now (the retry button, a return to the tab); a missing session goes to the sign-in page. */
export async function retrySession(): Promise<void> {
  const router = installed
  if (!router || isSignInPath(router.state.location.pathname)) return
  const answer = await ensureSession(here(router))
  if (answer.kind === 'signin') goSignIn(router, null)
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
    },
    navigate: (current) => goSignIn(router, current ? here(router) : null),
    capabilities: (answer) => keepCapabilities(queryClient, answer),
  })
  const onVisible = () => {
    if (document.visibilityState === 'visible') void retrySession()
  }
  document.addEventListener('visibilitychange', onVisible)
  const stopClearing = router.subscribe('onResolved', () => {
    const onSignIn = isSignInPath(router.state.location.pathname)
    const { phase } = sessionSnapshot()
    if (onSignIn && phase === 'out') queryClient.clear()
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
const HOME: Landing = { to: '/', search: {}, hash: '' }

/**
 * Where a sign-in may return to. `raw` is a router-internal path (no
 * basepath). Anything that is not a plain path inside the console, or that
 * the router would turn into the sign-in page or a doubled `/admin`, lands on
 * the home page. The path is parsed once and never decoded here.
 */
export function safeNext(raw: string | undefined, router: AnyRouter): Landing {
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
  if (isAdmin(flat) || isSignInPath(flat)) return HOME
  const built = router.buildLocation({ to: inner } as Parameters<AnyRouter['buildLocation']>[0])
  const final = new URL(built.publicHref, window.location.origin)
  const finalInner = final.pathname.startsWith(`${ADMIN}/`) || final.pathname === ADMIN ? final.pathname.slice(ADMIN.length) || '/' : null
  if (final.origin !== window.location.origin || finalInner === null || isAdmin(finalInner) || isSignInPath(finalInner)) return HOME
  return { to: inner, search: router.options.parseSearch(url.search), hash: url.hash.replace(/^#/, '') }
}
