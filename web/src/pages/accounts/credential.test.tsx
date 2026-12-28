import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterAll, afterEach, beforeAll, expect, test, vi } from 'vitest'
import { closeCodexLogin, CodexLoginHost, openCodexLogin } from '../../components/data/AccountAction'
import { TooltipProvider } from '../../components/ui/tooltip'
import { ensureSession } from '../../data'
import { injectBackend } from '../../data/backend'
import { backend as http } from '../../data/http'
import { createWorld } from '../../mock/contract/world'
import AccountEditPage from './edit'
import AccountNewPage from './new'

// A failed lookup must not print the document: it holds the values under test.
beforeAll(() => configure({ getElementError: (message) => new Error(message ?? 'element not found') }))
afterAll(() => configure({ getElementError: undefined }))

const KEY = 'TEST-ONLY-key-5c1d'
const NEW_KEY = 'TEST-ONLY-key-9e07'
const PROXY = 'http://TEST-ONLY-proxy-3b2a.invalid:7890'
const SECRETS = [KEY, NEW_KEY, PROXY, 'TEST-ONLY-proxy-3b2a']

interface Req {
  url: string
  method: string
  headers: string
  body: string
}

const EMPTY = { models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null }
const reply = (body: unknown, status = 200): Response => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
const refuse = (code: string, status: number): Response => reply({ error: { code, message: 'm' } }, status)

/** The management API over a fetch double that answers from the development gateway; `once` queues an answer for one url. */
function gateway() {
  const world = createWorld()
  const seen: Req[] = []
  const queued = new Map<string, Response[]>()
  const once = (url: string, ...answers: Response[]) => queued.set(url, answers)
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit): Promise<Response> => {
    seen.push({ url, method: init?.method ?? 'GET', headers: JSON.stringify(init?.headers ?? {}), body: typeof init?.body === 'string' ? init.body : '' })
    const next = queued.get(url)?.shift()
    if (next) return next
    const body: Record<string, string> = typeof init?.body === 'string' ? JSON.parse(init.body) : {}
    if (url === '/admin/v1/capabilities') return reply(await world.capabilities())
    if (url === '/admin/v1/presets') return reply(await world.presets())
    if (url === '/admin/v1/accounts') return reply(await world.accounts())
    if (url.startsWith('/admin/v1/accounts/') && !url.endsWith('/create') && init?.method !== 'POST') {
      const d = await world.account(decodeURIComponent(url.split('/').pop() ?? ''))
      return reply({ ...d, discovery: d.discovery ?? EMPTY })
    }
    if (url === '/admin/v1/accounts/create') return reply(await world.createAccount({ account: body.account ?? '', ...(body.preset ? { preset: body.preset } : {}), definition: {} }))
    if (url === '/admin/v1/accounts/update') return reply(await world.updateAccount({ account: body.account ?? '', patch: {} }))
    if (url === '/admin/v1/accounts/refresh-models') return reply({ account: body.account, result: 'succeeded', discovery: { ...EMPTY, models: ['m'] } })
    if (url === '/admin/v1/codex/login/start') return reply({ session: 's1', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2026-12-17T08:15:00.000000000Z' })
    if (url === '/admin/v1/codex/login/status') return reply({ session: 's1', account: 'x1', status: 'pending' })
    if (url === '/admin/v1/codex/login/cancel') return reply({ session: 's1', account: 'x1', status: 'cancelled' })
    return refuse('not_found', 404)
  })
  return { seen, once, req: (url: string) => seen.filter((r) => r.url === url) }
}

function makeRouter(path: string) {
  const root = createRootRoute({ component: Outlet })
  const page = (p: string, component: () => React.ReactNode) => createRoute({ getParentRoute: () => root, path: p, validateSearch: (s: Record<string, unknown>) => ({ preset: typeof s.preset === 'string' ? s.preset : undefined }), component })
  return createRouter({
    routeTree: root.addChildren([page('accounts', () => <p>LIST PAGE</p>), page('accounts/new', AccountNewPage), page('accounts/$id', () => <p>DETAIL PAGE</p>), page('accounts/$id/edit', AccountEditPage)]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
}

async function open(path: string) {
  injectBackend(http)
  expect((await ensureSession('/')).kind).toBe('pass')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = makeRouter(path)
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
        <CodexLoginHost />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await screen.findByLabelText('可用模型')
  return { client, router }
}

// ---- the assertions: they answer yes or no and never show the document

const input = (label: string): HTMLInputElement => screen.getByLabelText(label)
const occurrences = (haystack: string, needle: string): number => haystack.split(needle).length - 1
/** The input's attribute and its live value both carry the text (an empty one has neither). */
const holds = (el: HTMLInputElement, text: string): boolean => el.value === text && el.getAttribute('value') === text
const empty = (el: HTMLInputElement): boolean => el.value === '' && (el.getAttribute('value') ?? '') === ''

/** No secret anywhere in the document but in the one input that carries it: not in the serialized markup (minus that input's own value attribute), nor in any other input's live value. */
function nowhereElse(holders: HTMLInputElement[]): boolean {
  const clone = document.body.cloneNode(true) as HTMLElement
  for (const h of holders) clone.querySelector(`[id="${h.id}"]`)?.removeAttribute('value')
  if (SECRETS.some((s) => clone.innerHTML.includes(s))) return false
  const others = [...document.querySelectorAll<HTMLInputElement>('input, textarea, select')].filter((e) => !holders.includes(e))
  return others.every((e) => SECRETS.every((s) => !e.value.includes(s)))
}

const nowhereInStorage = (): boolean => SECRETS.every((s) => !JSON.stringify([...Object.entries(window.localStorage), ...Object.entries(window.sessionStorage)]).includes(s)) && typeof indexedDB === 'undefined'

const cacheClean = (client: QueryClient): boolean => {
  const all = JSON.stringify(client.getQueryCache().getAll().map((q) => ({ key: q.queryKey, data: q.state.data, error: q.state.error })))
  return SECRETS.every((s) => !all.includes(s))
}

const openAdvanced = async () => {
  fireEvent.click(await screen.findByText('高级设置'))
  await screen.findByLabelText('代理地址')
}

afterEach(() => {
  cleanup()
  closeCodexLogin()
  injectBackend(null)
  vi.unstubAllGlobals()
})

test('a create that can be retried keeps the key and the proxy in their own boxes, and nowhere else', async () => {
  const gw = gateway()
  gw.once('/admin/v1/accounts/create', refuse('reload_unavailable', 503))
  const { client } = await open('/accounts/new?preset=glm-coding')
  fireEvent.change(input('API key'), { target: { value: KEY } })
  await openAdvanced()
  fireEvent.change(input('代理地址'), { target: { value: PROXY } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await screen.findByText('网关没有确认是否已生效')
  const [create] = gw.req('/admin/v1/accounts/create')
  expect(JSON.parse(create?.body ?? '{}').definition).toMatchObject({ credential: KEY, proxy: PROXY })
  expect(occurrences(create?.body ?? '', KEY)).toBe(1)
  expect(occurrences(create?.body ?? '', 'TEST-ONLY-proxy-3b2a')).toBe(1)
  expect(SECRETS.some((s) => create?.url.includes(s) || create?.headers.includes(s))).toBe(false)
  expect(JSON.stringify(gw.seen.filter((r) => r !== create))).not.toMatch(/TEST-ONLY/)
  expect(holds(input('API key'), KEY)).toBe(true)
  expect(holds(input('代理地址'), PROXY)).toBe(true)
  expect(nowhereElse([input('API key'), input('代理地址')])).toBe(true)
  expect(nowhereInStorage()).toBe(true)
  expect(cacheClean(client)).toBe(true)
})

test('a saved account empties the boxes it still shows, and the failed test after it leaves nothing behind', async () => {
  const gw = gateway()
  gw.once('/admin/v1/accounts/refresh-models', reply({ account: 'acct-01', result: 'failed', discovery: { ...EMPTY, last_error: 'timeout' } }))
  const { client } = await open('/accounts/new?preset=glm-coding')
  fireEvent.change(input('API key'), { target: { value: KEY } })
  await openAdvanced()
  fireEvent.change(input('代理地址'), { target: { value: PROXY } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await screen.findByText('连接测试没通：上游超时')
  expect(empty(input('API key'))).toBe(true)
  expect(empty(input('代理地址'))).toBe(true)
  expect(nowhereElse([])).toBe(true)
  expect(nowhereInStorage()).toBe(true)
  expect(cacheClean(client)).toBe(true)
  expect(gw.req('/admin/v1/accounts/refresh-models')).toHaveLength(1)
  expect(JSON.stringify(gw.req('/admin/v1/accounts/refresh-models'))).not.toMatch(/TEST-ONLY/)
})

test('an edit sends a new key and an edited proxy once each in the patch, and empties the boxes when it is saved', async () => {
  const gw = gateway()
  const { client } = await open('/accounts/glm-main/edit')
  fireEvent.change(input('API key'), { target: { value: NEW_KEY } })
  await openAdvanced()
  fireEvent.change(input('代理地址'), { target: { value: PROXY } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await screen.findByText('已保存')
  const [update] = gw.req('/admin/v1/accounts/update')
  expect(JSON.parse(update?.body ?? '{}')).toEqual({ account: 'glm-main', patch: { credential: NEW_KEY, proxy: PROXY } })
  expect(occurrences(update?.body ?? '', NEW_KEY)).toBe(1)
  expect(SECRETS.some((s) => update?.url.includes(s) || update?.headers.includes(s))).toBe(false)
  expect(JSON.stringify(gw.seen.filter((r) => r !== update))).not.toMatch(/TEST-ONLY/)
  expect(empty(input('API key'))).toBe(true)
  expect(empty(input('代理地址'))).toBe(true)
  expect(nowhereElse([])).toBe(true)
  expect(cacheClean(client)).toBe(true)
})

test('leaving the page takes the boxes and their text away, and coming back finds them empty', async () => {
  gateway()
  const { client, router } = await open('/accounts/new?preset=glm-coding')
  const key = input('API key')
  fireEvent.change(key, { target: { value: KEY } })
  await openAdvanced()
  const proxy = input('代理地址')
  fireEvent.change(proxy, { target: { value: PROXY } })
  expect(holds(key, KEY)).toBe(true)
  await act(() => router.navigate({ to: '/accounts' }))
  await screen.findByText('LIST PAGE')
  expect(key.isConnected).toBe(false)
  expect(proxy.isConnected).toBe(false)
  expect(screen.queryByLabelText('API key')).toBeNull()
  expect(nowhereElse([])).toBe(true)
  expect(nowhereInStorage()).toBe(true)
  expect(cacheClean(client)).toBe(true)
  await act(() => router.navigate({ to: '/accounts/new', search: { preset: 'glm-coding' } }))
  await screen.findByLabelText('可用模型')
  expect(empty(input('API key'))).toBe(true)
})

test('a refused save keeps nothing but the box, and a refusal that names a field shows the words and not the phrase', async () => {
  const gw = gateway()
  gw.once('/admin/v1/accounts/create', reply({ error: { code: 'invalid_account', message: 'credential: invalid seed' } }, 400))
  await open('/accounts/new?preset=glm-coding')
  fireEvent.change(input('API key'), { target: { value: KEY } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await screen.findByText('凭据不合法')
  expect(holds(input('API key'), KEY)).toBe(true)
  expect(nowhereElse([input('API key')])).toBe(true)
  expect(document.body.textContent).not.toContain('invalid seed')
})

// ---- the sign-in dialog of a Codex account: the proxy lives in the dialog alone

const start = async () => {
  openCodexLogin({ body: { account: 'x1', models: ['gpt-5.5-codex'] }, patch: null })
  const dialog = await screen.findByRole('dialog')
  return { dialog, proxy: within(dialog).getByLabelText<HTMLInputElement>('出站代理') }
}

test('the dialog sends the proxy once in the start body, keeps it when the start can be retried, and drops it once the code is shown', async () => {
  const gw = gateway()
  gw.once('/admin/v1/codex/login/start', refuse('internal_error', 500))
  injectBackend(http)
  expect((await ensureSession('/')).kind).toBe('pass')
  const client = new QueryClient()
  render(<QueryClientProvider client={client}><TooltipProvider><CodexLoginHost /></TooltipProvider></QueryClientProvider>)
  const { dialog, proxy } = await start()
  fireEvent.change(proxy, { target: { value: PROXY } })
  fireEvent.click(within(dialog).getByRole('button', { name: '开始登录' }))
  await within(dialog).findByText('网关当前不能发起登录，请检查网关的出站代理配置')
  expect(holds(proxy, PROXY)).toBe(true)
  expect(nowhereElse([proxy])).toBe(true)
  fireEvent.click(within(dialog).getByRole('button', { name: '开始登录' }))
  await within(dialog).findByText('ABCD-1234')
  const starts = gw.req('/admin/v1/codex/login/start')
  expect(starts.map((r) => JSON.parse(r.body))).toEqual([
    { account: 'x1', models: ['gpt-5.5-codex'], proxy: PROXY },
    { account: 'x1', models: ['gpt-5.5-codex'], proxy: PROXY },
  ])
  expect(starts.every((r) => occurrences(r.body, 'TEST-ONLY-proxy-3b2a') === 1 && !r.url.includes('TEST-ONLY') && !r.headers.includes('TEST-ONLY'))).toBe(true)
  expect(proxy.isConnected).toBe(false)
  expect(nowhereElse([])).toBe(true)
  fireEvent.click(within(dialog).getByRole('button', { name: '取消' }))
  await within(dialog).findByText('登录已取消。')
  expect(JSON.stringify(gw.seen.filter((r) => r.url !== '/admin/v1/codex/login/start'))).not.toMatch(/TEST-ONLY/)
  expect(cacheClean(client)).toBe(true)
  expect(nowhereInStorage()).toBe(true)
})

test('closing the dialog takes the proxy with it: a new dialog starts empty', async () => {
  gateway()
  injectBackend(http)
  expect((await ensureSession('/')).kind).toBe('pass')
  render(<QueryClientProvider client={new QueryClient()}><TooltipProvider><CodexLoginHost /></TooltipProvider></QueryClientProvider>)
  const first = await start()
  fireEvent.change(first.proxy, { target: { value: PROXY } })
  fireEvent.click(within(first.dialog).getByRole('button', { name: '取消' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(first.proxy.isConnected).toBe(false)
  expect(nowhereElse([])).toBe(true)
  const second = await start()
  expect(empty(second.proxy)).toBe(true)
})
