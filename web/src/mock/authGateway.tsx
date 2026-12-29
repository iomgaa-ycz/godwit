// The gateway's side of signing in, as the contract words it, behind `fetch`:
// one administrator, one session, one password and that user's tokens. A test
// mounts the real router, guard and HTTP routes over it and drives the pages.

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { cleanup, render } from '@testing-library/react'
import { vi } from 'vitest'
import type { AdminToken, CapabilitiesFeatures, CapabilityPermission } from '../data/contract'
import { asFailure } from '../data/errors'
import { CAPABILITIES } from './contract/samples'
import { teamAnswer } from './contract/wire'
import { createWorld } from './contract/world'

export const CODE = 'TEST-ONLY-code'
export const PASSWORD = 'TEST-ONLY-pass-1'
export const PLAINTEXT = 'gwa_TEST-ONLY-plaintext'

export interface GatewayState {
  initialized: boolean
  signedIn: boolean
  mustChange: boolean
  password: string
  role: 'admin' | 'member'
  permissions: readonly CapabilityPermission[]
  features: CapabilitiesFeatures
  tokens: AdminToken[]
  wrongPasswords: number
}
export interface Sent {
  url: string
  method: string
  body: Record<string, unknown> | null
}
type Reply = { status: number; body: unknown; headers?: Record<string, string> }

const ok = (body: unknown): Reply => ({ status: 200, body })
export const refused = (status: number, code: string, headers?: Record<string, string>): Reply => ({ status, body: { error: { code, message: 'm' } }, ...(headers ? { headers } : {}) })

const unmounts: (() => void)[] = []

export async function openConsole(path: string, start: Partial<GatewayState> = {}) {
  vi.resetModules()
  const state: GatewayState = { initialized: true, signedIn: true, mustChange: false, password: PASSWORD, role: 'admin', permissions: CAPABILITIES.permissions, features: CAPABILITIES.features, tokens: [], wrongPasswords: 0, ...start }
  const sent: Sent[] = []
  /** Answers given instead of the gateway's own, once each, by "METHOD path". */
  const next = new Map<string, Reply | Error>()
  const api = createWorld()
  const world = api as unknown as Record<string, () => Promise<unknown>>
  const user = () => ({ id: 'usr_1', username: 'root', role: state.role })

  const answer = async (method: string, at: string, body: Record<string, unknown> | null, url: string): Promise<Reply> => {
    if (at === 'capabilities' && !state.initialized) return ok({ initialized: false })
    if (at === 'bootstrap') {
      if (state.initialized) return refused(409, 'already_initialized')
      if (body?.bootstrap_token !== CODE) return refused(401, 'unauthorized')
      Object.assign(state, { initialized: true, password: body.password })
      return ok({ result: 'initialized', actor: user() })
    }
    if (!state.initialized) return refused(503, 'admin_uninitialized')
    if (at === 'sign-in') {
      if (body?.username !== 'root' || body.password !== state.password) return refused(401, 'unauthorized')
      state.signedIn = true
      return ok({ result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: state.mustChange })
    }
    if (at === 'sign-out') {
      state.signedIn = false
      return ok({ result: 'signed_out' })
    }
    if (!state.signedIn) return refused(401, 'unauthorized')
    if (at === 'capabilities') {
      const base = { initialized: true, authenticated: true, must_change_password: state.mustChange, actor: user() }
      return ok(state.mustChange ? { ...base, features: {}, permissions: ['auth.change_own_password'] } : { ...base, features: state.features, permissions: state.permissions })
    }
    if (at === 'my/password') {
      if (body?.current_password !== state.password) {
        if (++state.wrongPasswords >= 5) state.signedIn = false
        return refused(401, 'invalid_current_password')
      }
      Object.assign(state, { password: body.new_password, mustChange: false, signedIn: false })
      return ok({ result: 'password_changed' })
    }
    if (state.mustChange) return refused(403, 'password_change_required')
    if (at === 'my/tokens' && method === 'GET') return ok({ tokens: state.tokens })
    if (at === 'my/tokens') {
      const item = { id: 'tok_new', prefix: 'gwa_TEST-ONL', name: body?.name as string, permissions: body?.permissions as CapabilityPermission[], created_at: '2026-12-17T08:00:00Z', expires_at: (body?.expires_at ?? null) as string | null, status: 'active' as const }
      state.tokens = [...state.tokens, item]
      return ok({ token: PLAINTEXT, item })
    }
    if (at === 'my/tokens/revoke') {
      if (!state.tokens.some((x) => x.id === body?.id)) return refused(404, 'not_found')
      state.tokens = state.tokens.map((x) => (x.id === body?.id ? { ...x, status: 'revoked' } : x))
      return ok({ id: body?.id, result: 'revoked' })
    }
    const team = teamAnswer(api, method, url, body)
    if (team) return team.then(ok, (e: unknown) => refused(asFailure(e)?.status ?? 500, asFailure(e)?.code ?? 'internal_error'))
    const read = world[at === 'calls/stats' ? 'callsStats' : at] as (q?: unknown) => Promise<unknown>
    return ok(await read({ period: 'last:24h' }))
  }

  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? 'GET'
    const body = typeof init.body === 'string' ? (JSON.parse(init.body) as Record<string, unknown>) : null
    sent.push({ url, method, body })
    const at = url.replace('/admin/v1/', '').split('?')[0] as string
    const given = next.get(`${method} ${at}`)
    next.delete(`${method} ${at}`)
    if (given instanceof Error) throw given
    const reply = given ?? (await answer(method, at, body, url))
    return new Response(JSON.stringify(reply.body), { status: reply.status, headers: reply.headers })
  })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const { router } = await import('../app/router')
  const guard = await import('../app/session')
  const data = await import('../data')
  const backend = await import('../data/backend')
  const http = await import('../data/http')
  const { TooltipProvider } = await import('../components/ui/tooltip')
  backend.injectBackend(http.backend)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  unmounts.push(guard.installSessionGuard(router, client))
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  return {
    state,
    sent,
    next,
    router,
    guard,
    data,
    client,
    where: () => router.history.location.href,
    asked: (at: string, method = 'POST') => sent.filter((s) => s.url === `/admin/v1/${at}` && s.method === method),
  }
}

export function closeConsole(): void {
  cleanup()
  unmounts.splice(0).forEach((u) => u())
  vi.unstubAllGlobals()
}
