import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { injectBackend } from '../../data/backend'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'
import { closeCodexLogin, leaveCodexLogin, loginStore, markLoginStarted, openCodexLogin } from '../data/loginHost'
import { TooltipProvider } from '../ui/tooltip'

const PROXY = 'http://TEST-ONLY-proxy-7d41.invalid:7890'
const world = createWorld()
let shown = false

async function mountAdd(over: Partial<typeof world> = {}) {
  injectBackend({ ...fake, ...world, ...over, probeSession: fake.probeSession, confirmSession: fake.confirmSession })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: ['/admin/accounts/new?preset=codex'] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
  shown = true
  await screen.findByLabelText('可用模型')
}
const go = (to: string, search?: Record<string, string>) => act(() => router.navigate({ to: to as '/', search: search as never }))
const openDialog = async () => {
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  const dialog = await screen.findByRole('dialog')
  const proxy = within(dialog).getByLabelText<HTMLInputElement>('出站代理')
  fireEvent.change(proxy, { target: { value: PROXY } })
  return proxy
}

afterEach(async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  closeCodexLogin()
  cleanup()
  injectBackend(null)
  vi.unstubAllGlobals()
})

test('leaving the add page takes a login dialog that has not begun, with the proxy typed in it', async () => {
  await mountAdd()
  const proxy = await openDialog()
  await go('/accounts')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(proxy.isConnected).toBe(false)
  await go('/accounts/new', { preset: 'codex' })
  await screen.findByLabelText('可用模型')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.body.innerHTML).not.toContain('TEST-ONLY')
})

test('a login that has begun stays tracked after the page is left', async () => {
  await mountAdd()
  await openDialog()
  act(() => markLoginStarted(loginStore.get()!))
  await go('/accounts')
  await waitFor(() => expect(router.state.location.pathname).toBe('/accounts'))
  expect(screen.getByRole('dialog')).toBeTruthy()
})

test('going back to the preset list takes a login dialog that has not begun, whatever the path spelling', async () => {
  await mountAdd()
  const proxy = await openDialog()
  await go('/accounts/new')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(proxy.isConnected).toBe(false)
  expect(document.body.innerHTML).not.toContain('TEST-ONLY')
})

test('a start still on its way when the form is left takes the dialog and the proxy with it when the gateway refuses', async () => {
  let refuse!: (e: unknown) => void
  await mountAdd({ startCodexLogin: () => new Promise((_, reject) => (refuse = reject)) })
  const proxy = await openDialog()
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(refuse).toBeTypeOf('function'))
  await go('/accounts')
  expect(screen.getByRole('dialog')).toBeTruthy()
  await waitFor(() => expect(proxy.isConnected).toBe(false))
  expect(document.body.innerHTML).not.toContain('TEST-ONLY')
  expect(Array.from(document.querySelectorAll('input')).every((i) => !i.value.includes('TEST-ONLY'))).toBe(true)
  await act(async () => refuse({ code: 'login_upstream_failed', status: 502 }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(proxy.isConnected).toBe(false)
  expect(document.body.innerHTML).not.toContain('TEST-ONLY')
})

test('a start that fails late for a dialog that is gone changes nothing for the login that replaced it', () => {
  const init = (account: string) => ({ body: { account, models: [] }, patch: null })
  const [a, b] = [init('try-a'), init('try-b')]
  openCodexLogin(a)
  markLoginStarted(a)
  closeCodexLogin()
  openCodexLogin(b)
  markLoginStarted(b)
  markLoginStarted(a, false)
  leaveCodexLogin()
  expect(loginStore.get()).toBe(b)
})
