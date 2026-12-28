import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { zhCN } from '../../i18n/zh-CN'

const U = { presets: '/admin/v1/presets', capabilities: '/admin/v1/capabilities', accounts: '/admin/v1/accounts' }
const CAPS = { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] }
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const ACCOUNTS = { snapshot_at: 'now', discovery_storage: 'memory', accounts: [] }

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

async function rig() {
  vi.resetModules()
  const reqs: string[] = []
  let banned = false
  vi.stubGlobal('fetch', async (url: string) => {
    reqs.push(url)
    if (url === U.presets) return json(200, { presets: [] })
    if (url === U.capabilities) return json(200, CAPS)
    return banned ? json(403, { error: { code: 'banned', message: 'm' } }) : json(200, ACCOUNTS)
  })
  const session = await import('../../data/session')
  const backend = await import('../../data/backend')
  const http = await import('../../data/http')
  const data = await import('../../data')
  const { SessionBanner } = await import('./SessionBanner')
  backend.injectBackend(http.backend)
  session.setSessionEffects({ reset: () => undefined, navigate: () => undefined })
  await session.ensureSession('/')
  const client = new QueryClient({ defaultOptions: { queries: { retry: data.shouldRetryQuery } } })
  const Page = () => {
    const accounts = data.useAccounts({ every: 3000 })
    return (
      <>
        <SessionBanner />
        <p>{accounts.data ? 'loaded' : 'loading'}</p>
      </>
    )
  }
  render(
    <QueryClientProvider client={client}>
      <Page />
    </QueryClientProvider>,
  )
  return { reqs, ban: () => (banned = true), lift: () => (banned = false), data }
}

test('a ban found by a poll on a page that already shows data says so on the banner, and its retry reads again', async () => {
  const r = await rig()
  await act(() => vi.advanceTimersByTimeAsync(100))
  expect(screen.getByText('loaded')).toBeTruthy()
  expect(screen.queryByText(zhCN.session.fault.banned)).toBeNull()
  r.ban()
  await act(() => vi.advanceTimersByTimeAsync(3100))
  expect(screen.getByText('loaded')).toBeTruthy()
  expect(screen.getByText(zhCN.session.fault.banned)).toBeTruthy()
  const sent = r.reqs.length
  await act(() => vi.advanceTimersByTimeAsync(60_000))
  expect(r.reqs).toHaveLength(sent)
  r.lift()
  fireEvent.click(screen.getByRole('button', { name: zhCN.session.retry }))
  await act(() => vi.advanceTimersByTimeAsync(100))
  expect(screen.queryByText(zhCN.session.fault.banned)).toBeNull()
  expect(r.reqs.length).toBeGreaterThan(sent)
})
