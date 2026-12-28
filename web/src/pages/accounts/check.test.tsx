import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { TooltipProvider } from '../../components/ui/tooltip'
import { ensureSession } from '../../data'
import type { AdminApi } from '../../data/api'
import { injectBackend } from '../../data/backend'
import type { AccountRow } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'

const world = createWorld()
const UNKNOWN = /网关没有确认是否已生效/
const fail = (code: string, status: number) => ({ code, status })
const seen: Record<string, number> = {}
const count = (name: string): number => seen[name] ?? 0
const total = (): number => Object.values(seen).reduce((a, b) => a + b, 0)
const spy = <T extends object>(api: T): T => Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] = count(k) + 1), f(...a)) : f])) as T
let shown = false
let probe = () => fake.probeSession()

/** The account list with one cooling account whose cooldown write ends unknown. */
async function mountList(over: Partial<AdminApi> = {}, path = '/accounts') {
  const base = (await world.accounts()).accounts[0]
  const cooling: AccountRow = { ...base, id: 'acct-a', state: 'cooling', state_reason: 'rate_limit', recovers_at: '2026-12-17T10:00:00Z', needs_person: false, credential_locked: false, can_restore_quota: false }
  injectBackend({
    ...fake,
    ...spy({ ...world, accounts: async () => ({ ...(await world.accounts()), accounts: [cooling] }), clearCooldown: async () => Promise.reject(fail('network_error', 0)), account: async (id: string) => ({ ...(await world.account('glm-main')), ...cooling, id, file: { adapter: 'openai-compat' }, file_status: 'current' as const }), ...over }),
    probeSession: () => probe(),
    confirmSession: fake.confirmSession,
  })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
  shown = true
  fireEvent.click(await screen.findByRole('button', { name: '解除冷却' }))
  await screen.findByText(UNKNOWN)
}

afterEach(async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  cleanup()
  injectBackend(null)
  probe = () => fake.probeSession()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  for (const k of Object.keys(seen)) delete seen[k]
})

test('on the account list, where no account page is watched, a check whose reads succeeded ends the unknown result', async () => {
  await mountList()
  const [lists, statuses] = [count('accounts'), count('status')]
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(screen.queryByText(UNKNOWN)).toBeNull())
  expect(count('accounts')).toBeGreaterThan(lists)
  expect(count('status')).toBeGreaterThan(statuses)
  expect(count('clearCooldown')).toBe(1)
})

test('a check whose list or status read failed keeps the unknown result', async () => {
  let status = 0
  await mountList({ status: async (o?: never) => (++status > 1 ? Promise.reject(fail('internal_error', 500)) : world.status(o)) })
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await screen.findByText(/核对没有读到结果/)
  expect(screen.getByText(UNKNOWN)).toBeTruthy()
})

test('a check while the session is faulted sends nothing and does not clear the unknown result', async () => {
  await mountList()
  probe = async () => Promise.reject(fail('network_error', 0))
  vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 40_000)
  await act(() => ensureSession('/accounts').then(() => undefined))
  const before = total()
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await screen.findByText(/核对没有读到结果/)
  expect(total()).toBe(before)
  expect(screen.getByText(UNKNOWN)).toBeTruthy()
})

test('on the account page a failed status read still keeps the unknown result', async () => {
  let status = 0
  await mountList({ status: async (o?: never) => (++status > 1 ? Promise.reject(fail('internal_error', 500)) : world.status(o)) }, '/accounts/acct-a')
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await screen.findByText(/核对没有读到结果/)
  expect(screen.getByText(UNKNOWN)).toBeTruthy()
})

test('on the account page a faulted session sends nothing and keeps the unknown result', async () => {
  await mountList({}, '/accounts/acct-a')
  probe = async () => Promise.reject(fail('network_error', 0))
  vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 40_000)
  await act(() => ensureSession('/accounts/acct-a').then(() => undefined))
  const before = total()
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await screen.findByText(/核对没有读到结果/)
  expect(total()).toBe(before)
  expect(screen.getByText(UNKNOWN)).toBeTruthy()
})

test.each(['/accounts', '/accounts/acct-a'])('a check at %s ends the unknown result while the ledger is off: the events of the bands take no part', async (path) => {
  await mountList({ events: async () => Promise.reject(fail('ledger_unavailable', 503)) }, path)
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(screen.queryByText(UNKNOWN)).toBeNull())
  expect(screen.queryByText(/核对没有读到结果/)).toBeNull()
})
