// A page under test: the real router and shell over the development world,
// with every route call kept so a test can say what a page asked for.

import { focusManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, render, waitFor } from '@testing-library/react'
import { expect, vi } from 'vitest'
import { router } from '../app/router'
import { TooltipProvider } from '../components/ui/tooltip'
import type { AdminApi } from '../data/api'
import { injectBackend } from '../data/backend'
import { backend as fake } from '../data/fake'
import { asFailure } from '../data/errors'
import { SINGLE_ADMIN_CAPABILITIES, type Capabilities } from '../data/contract'
import { signOut } from '../data/session'
import { teamAnswer } from './contract/wire'
import { createWorld } from './contract/world'

export { MEMBER_CAPABILITIES, TEAM_ADMIN_CAPABILITIES } from './contract/samples'

/** The first argument of every call a page made, by route method. */
export const asked: Record<string, unknown[]> = {}

const spy = <T extends object>(api: T): T =>
  Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((asked[k] ??= []).push(a[0]), f(...a)) : f])) as T

let shown = false

const clock = Date.now
let later = 0
/** Coming back to the window a minute on: what the page has read is stale by then, and is read again. */
export async function comeBack(): Promise<void> {
  later += 60_000
  vi.spyOn(Date, 'now').mockImplementation(() => clock() + later)
  await act(async () => {
    focusManager.setFocused(false)
    focusManager.setFocused(true)
  })
}

export async function mountApp(path: string, over: Partial<AdminApi> = {}, caps: Capabilities = SINGLE_ADMIN_CAPABILITIES): Promise<void> {
  const capabilities = over.capabilities ?? (async () => caps)
  injectBackend({
    ...fake,
    ...spy({ ...createWorld({ me: caps.actor?.id }), ...over, capabilities }),
    probeSession: () => capabilities(),
    confirmSession: () => capabilities(),
  })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await act(() => router.load())
  shown = true
}

export async function leaveApp(): Promise<void> {
  if (shown) {
    injectBackend({ ...fake, signOut: async () => {} })
    await act(() => signOut())
    await act(() => router.navigate({ to: '/sign-in' }))
  }
  shown = false
  if (later > 0) {
    later = 0
    Date.now = clock
    focusManager.setFocused(undefined)
  }
  cleanup()
  for (const k of Object.keys(asked)) delete asked[k]
  injectBackend(null)
  vi.unstubAllGlobals()
}

export const main = (): HTMLElement => document.querySelector('main') as HTMLElement
export const settled = (): Promise<void> =>
  waitFor(() => {
    expect(main().textContent).not.toContain('正在读取')
    expect(main().querySelector('[aria-busy="true"]')).toBeNull()
  })
export const entries = (): number => (router.history as unknown as { length: number }).length
export const where = (): string => router.history.location.href
export const search = (): Record<string, unknown> => router.state.location.search as Record<string, unknown>

/** The route methods asked since the page opened, newest last. */
export const queries = (method: string): Record<string, unknown>[] => (asked[method] ?? []) as Record<string, unknown>[]

/** The URLs a page asked the network for, newest last. */
export const fetched: string[] = []

/** A `fetch` that answers the read routes from the development world, so a page can run over the real HTTP routes. */
export function worldFetch(): typeof fetch {
  const api = createWorld()
  const world = api as unknown as Record<string, (arg?: unknown) => Promise<unknown>>
  const json = (body: unknown): Response => new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
  return (async (input: RequestInfo | URL) => {
    const url = new URL(String(input), 'http://localhost')
    fetched.push(url.pathname + url.search)
    const query = Object.fromEntries(url.searchParams)
    const [, , , a, b, c] = url.pathname.split('/')
    const decode = (v: string | undefined): string => decodeURIComponent(v ?? '')
    const answer = async (): Promise<unknown> => {
      const team = teamAnswer(api, 'GET', url.href, undefined)
      if (team) return team
      if (a === 'accounts' && b !== undefined && c === undefined) return world.account(decode(b))
      if (a === 'calls' && b === 'stats') return world.callsStats(query)
      if (a === 'calls' && b !== undefined) return world.call(decode(b))
      if (a === 'events' && b !== undefined) return world.event(decode(b))
      return world[a === 'calls' || a === 'events' ? a : (a ?? 'status')](a === 'calls' || a === 'events' ? query : undefined)
    }
    try {
      return json(await answer())
    } catch (e) {
      const f = asFailure(e)
      if (!f) throw e
      return new Response(JSON.stringify({ error: { code: f.code, message: 'm' } }), { status: f.status, headers: { 'content-type': 'application/json' } })
    }
  }) as typeof fetch
}

/** Opens a page over the real HTTP routes with the network answered by the development world. */
export async function mountOverHttp(path: string): Promise<void> {
  const { routes } = await import('../data/http')
  fetched.length = 0
  vi.stubGlobal('fetch', worldFetch())
  injectBackend({ ...fake, ...routes, probeSession: async () => SINGLE_ADMIN_CAPABILITIES, confirmSession: async () => SINGLE_ADMIN_CAPABILITIES })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await act(() => router.load())
  shown = true
}
