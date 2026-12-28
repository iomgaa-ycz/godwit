import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { TooltipProvider } from '../../components/ui/tooltip'
import { injectBackend } from '../../data/backend'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'

afterEach(() => {
  cleanup()
  injectBackend(null)
  vi.unstubAllGlobals()
})

async function mount() {
  const world = createWorld()
  const quota = { windows: [], observed_at: null, balances: [{ currency: 'CNY', total: '9.50', granted: '0', topped_up: '9.50' }, { currency: 'USD', total: '-3.20', granted: '0', topped_up: '0' }] }
  const accounts = async () => {
    const answer = await world.accounts()
    return { ...answer, accounts: answer.accounts.map((a) => (a.id === 'ds-mixed' ? { ...a, quota } : a)) }
  }
  injectBackend({ ...fake, ...world, accounts, probeSession: fake.probeSession, confirmSession: fake.confirmSession })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: ['/admin/accounts'] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
}

test('a cooling account that needs a person keeps the manual entry and still offers clearing the cooldown; every balance shows as the gateway wrote it, a negative one included', async () => {
  await mount()
  const card = await screen.findByRole('region', { name: '要你处理' })
  const row = within(card).getByText('ds-mixed').closest('li')!
  expect(row.textContent).toContain('CNY 9.50')
  expect(row.textContent).toContain('USD -3.20')
  expect(within(row).getByRole('link', { name: '编辑' })).toBeTruthy()
  expect(within(row).getByRole('button', { name: '解除冷却' })).toBeTruthy()
})
