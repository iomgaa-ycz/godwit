import '../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

// A visible tab whose shell reads keep succeeding keeps the session fresh: a
// navigation after the recheck interval sends no probe, because the last
// ordinary success stands in for it (the sliding renewal of the session).

interface Call {
  url: string
  done: boolean
  settle: (r: Response) => void
}
const PROBE = '/admin/v1/capabilities'
const CAPS_BODY = { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] }
const STATUS = '/admin/v1/status'
const STATUS_BODY = {
  version: 'v',
  process_start: '2030-01-01T00:00:00Z',
  snapshot_at: '2030-01-01T00:00:00Z',
  in_flight: 0,
  queued: 0,
  accounts: { total: 0, callable: 0, needs_person: [] },
  models_without_callable: [],
  running_projects: [],
  last_reload: null,
}
const tick = () => new Promise((r) => setTimeout(r, 0))
const unmounts: (() => void)[] = []

async function app(path: string) {
  vi.resetModules()
  const calls: Call[] = []
  vi.stubGlobal('fetch', (url: string) => new Promise((resolve) => calls.push({ url, done: false, settle: resolve })))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const { router } = await import('./router')
  const guard = await import('./session')
  const data = await import('../data')
  const backend = await import('../data/backend')
  const http = await import('../data/http')
  const { TooltipProvider } = await import('../components/ui/tooltip')
  backend.injectBackend(http.backend)
  const client = new QueryClient({ defaultOptions: { queries: { retry: data.shouldRetryQuery, refetchOnWindowFocus: data.shouldRefetchOnFocus } } })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  unmounts.push(guard.installSessionGuard(router, client))
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const answer = async (url: string, body: unknown) => {
    let call: Call | undefined
    for (let i = 0; i < 100 && !call; i++) {
      call = calls.find((c) => c.url === url && !c.done)
      if (!call) await tick()
    }
    if (!call) throw new Error(`no request to ${url}`)
    call.done = true
    await act(async () => {
      call.settle(new Response(JSON.stringify(body), { status: 200 }))
      await tick()
      await tick()
    })
  }
  return { router, calls, answer }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(2_000_000)
})
afterEach(() => {
  cleanup()
  unmounts.splice(0).forEach((u) => u())
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

test('a shell read that succeeds late in the interval keeps the session fresh, so a navigation after the interval sends no probe', async () => {
  const t = await app('/')
  await t.answer(PROBE, CAPS_BODY)
  await screen.findByRole('button', { name: '退出登录' })
  vi.setSystemTime(Date.now() + 20_000)
  await t.answer(STATUS, STATUS_BODY)
  vi.setSystemTime(Date.now() + 20_000)
  await act(async () => void (await t.router.navigate({ to: '/calls' })))
  expect(t.router.history.location.href).toBe('/admin/calls')
  expect(t.calls.filter((c) => c.url === PROBE)).toHaveLength(1)
})
