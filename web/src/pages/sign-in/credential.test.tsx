import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, configure, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react'
import { afterAll, afterEach, beforeAll, expect, test, vi } from 'vitest'

// A failed lookup must not print the document: it holds the key under test.
beforeAll(() => configure({ getElementError: (message) => new Error(message ?? 'element not found') }))
afterAll(() => configure({ getElementError: undefined }))

const KEY = 'TEST-ONLY-admin-key-7d31'
const json = (status: number, body: unknown): Response => new Response(JSON.stringify(body), { status })
const SIGNED_IN = () => json(200, { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false })
const REFUSED = () => json(401, { error: { code: 'unauthorized', message: 'm' } })
const CAPS_OK = () =>
  json(200, {
    initialized: true,
    authenticated: true,
    must_change_password: false,
    actor: null,
    features: { ledger: true, events: true, team: false, pricing: false, budgets: false },
    permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'],
  })

interface Seen {
  url: string
  method: string
  headers: Record<string, string>
  body: string
}
const unmounts: (() => void)[] = []

async function boot(answers: Record<string, (() => Response)[]>) {
  vi.resetModules()
  const seen: Seen[] = []
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const headers = Object.fromEntries(Object.entries((init.headers ?? {}) as Record<string, string>).map(([k, v]) => [k.toLowerCase(), v]))
    seen.push({ url, method: init.method ?? 'GET', headers, body: typeof init.body === 'string' ? init.body : '' })
    return (answers[url]?.shift() ?? (url === '/admin/v1/capabilities' ? CAPS_OK : () => json(200, { presets: [] })))()
  })
  const { router } = await import('../../app/router')
  const guard = await import('../../app/session')
  const data = await import('../../data')
  const backend = await import('../../data/backend')
  const http = await import('../../data/http')
  const { TooltipProvider } = await import('../../components/ui/tooltip')
  backend.injectBackend(http.backend)
  const client = new QueryClient()
  router.update({ history: createMemoryHistory({ initialEntries: ['/admin/sign-in'] }) })
  unmounts.push(guard.installSessionGuard(router, client))
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const field = async (): Promise<HTMLInputElement> => (await screen.findByLabelText('密码')) as HTMLInputElement
  const input = await field()
  const submit = (el: HTMLInputElement) => {
    fireEvent.change(screen.getByLabelText('用户名'), { target: { value: 'root' } })
    fireEvent.change(el, { target: { value: KEY } })
    return act(async () => {
      fireEvent.submit(el.closest('form')!)
      await waitFor(() => expect(screen.queryByRole('button', { name: '登录' })?.hasAttribute('disabled') ?? false).toBe(false))
    })
  }
  return { router, data, seen, client, input, field, submit, Wrapper: ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider> }
}

afterEach(() => {
  cleanup()
  unmounts.splice(0).forEach((u) => u())
  vi.unstubAllGlobals()
})

const occurrences = (haystack: string, needle: string): number => haystack.split(needle).length - 1

/** The key is nowhere in the document but in the one input that carries it, and in no other input's live value. */
function nowhereElse(holder: HTMLInputElement | null): boolean {
  const clone = document.body.cloneNode(true) as HTMLElement
  if (holder) clone.querySelector(`[id="${holder.id}"]`)?.removeAttribute('value')
  if (clone.innerHTML.includes(KEY)) return false
  return [...document.querySelectorAll<HTMLInputElement>('input, textarea, select')].filter((e) => e !== holder).every((e) => !e.value.includes(KEY))
}

const cacheClean = (client: QueryClient): boolean => !JSON.stringify(client.getQueryCache().getAll().map((q) => ({ key: q.queryKey, data: q.state.data, error: q.state.error }))).includes(KEY)
const storageClean = (): boolean => !JSON.stringify([...Object.entries(window.localStorage), ...Object.entries(window.sessionStorage)]).includes(KEY) && !document.cookie.includes(KEY)

test('the password is in the sign-in request body exactly once, beside the username alone; no URL, header or other request holds it', async () => {
  const t = await boot({ '/admin/v1/sign-in': [SIGNED_IN] })
  await t.submit(t.input)
  await waitFor(() => expect(t.router.history.location.href).toBe('/admin/'))
  const own = t.seen.filter((r) => r.url === '/admin/v1/sign-in')
  expect(own).toHaveLength(1)
  expect(own[0].method).toBe('POST')
  expect(JSON.parse(own[0].body)).toEqual({ username: 'root', password: KEY })
  expect(occurrences(own[0].body, KEY)).toBe(1)
  expect(own[0].headers).toEqual({ accept: 'application/json', 'content-type': 'application/json' })
  expect(t.seen.length).toBeGreaterThan(1)
  for (const r of t.seen) {
    expect(r.url.includes(KEY), r.url).toBe(false)
    expect(JSON.stringify(r.headers).includes(KEY), r.url).toBe(false)
    if (r !== own[0]) expect(r.body.includes(KEY), r.url).toBe(false)
  }
})

test('a sign-in that can be retried keeps the key in the input, and the key is not in the action state that received the 401, the query cache, the document elsewhere or any storage', async () => {
  const t = await boot({ '/admin/v1/sign-in': [REFUSED, REFUSED, REFUSED] })
  await t.submit(t.input)
  expect((await screen.findByRole('alert')).textContent).toContain('用户名或密码不对')
  expect(t.input.value).toBe(KEY)
  expect(t.input.isConnected).toBe(true)
  expect(nowhereElse(t.input)).toBe(true)
  expect(cacheClean(t.client)).toBe(true)
  expect(storageClean()).toBe(true)
  const signIns = () => t.seen.filter((r) => r.url === '/admin/v1/sign-in')
  expect(signIns()).toHaveLength(1)
  // The observed hook itself gets the refusal: its own answer is the 401, not a later success.
  const action = renderHook(() => t.data.useAction(t.data.signIn), { wrapper: t.Wrapper })
  let result: unknown = 'unset'
  await act(async () => {
    result = await action.result.current[0]({ username: 'root', password: KEY })
  })
  expect(signIns()).toHaveLength(2)
  expect(result).toBeNull()
  expect(action.result.current[1].error).toBe('unauthorized')
  expect(action.result.current[1].result).toBeNull()
  expect(JSON.stringify(action.result.current[1])).not.toContain(KEY)
  const refused = vi.fn()
  await t.data.signIn({ username: 'root', password: KEY }).catch(refused)
  expect(signIns()).toHaveLength(3)
  expect(refused).toHaveBeenCalledTimes(1)
  expect(JSON.stringify(refused.mock.calls)).not.toContain(KEY)
  expect(cacheClean(t.client)).toBe(true)
})

test('after a sign-in that took, the page is gone with its input, nothing holds the key, and a new visit to the page starts with an empty input', async () => {
  const t = await boot({ '/admin/v1/sign-in': [SIGNED_IN], '/admin/v1/sign-out': [() => json(200, { result: 'signed_out' })] })
  await t.submit(t.input)
  await waitFor(() => expect(t.router.history.location.href).toBe('/admin/'))
  await waitFor(() => expect(t.input.isConnected).toBe(false))
  expect(screen.queryByLabelText('密码')).toBeNull()
  expect(nowhereElse(null)).toBe(true)
  expect(cacheClean(t.client)).toBe(true)
  expect(storageClean()).toBe(true)
  await act(() => t.data.signOut())
  const again = await t.field()
  expect(again).not.toBe(t.input)
  expect(again.value).toBe('')
  expect(again.getAttribute('value') ?? '').toBe('')
  expect(nowhereElse(null)).toBe(true)
})
