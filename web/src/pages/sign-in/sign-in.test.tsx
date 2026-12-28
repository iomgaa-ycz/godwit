import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

type Answer = Response | Error
const json = (status: number, body: unknown): Answer => new Response(JSON.stringify(body), { status })
const fail = (status: number, code: string): Answer => json(status, { error: { code, message: 'm' } })
const SIGNED_IN = json(200, { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false })
const offline = new TypeError('offline')
const unmounts: (() => void)[] = []

async function boot(path: string, answers: Record<string, Answer[]>) {
  vi.resetModules()
  const seen: { url: string; body: unknown }[] = []
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    seen.push({ url, body: init?.body })
    const next = answers[url]?.shift() ?? json(200, url === '/admin/v1/capabilities' ? { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] } : { presets: [] })
    if (next instanceof Error) throw next
    return next.clone()
  })
  const { router } = await import('../../app/router')
  const guard = await import('../../app/session')
  const data = await import('../../data')
  const backend = await import('../../data/backend')
  const http = await import('../../data/http')
  const { TooltipProvider } = await import('../../components/ui/tooltip')
  backend.injectBackend(http.backend)
  const client = new QueryClient()
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  const spies = [vi.spyOn(router.history, 'push'), vi.spyOn(router.history, 'replace')]
  unmounts.push(guard.installSessionGuard(router, client))
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const key = await screen.findByLabelText('密码')
  const user = screen.getByLabelText('用户名') as HTMLInputElement
  const submit = (value: string) => {
    fireEvent.change(user, { target: { value: ' root ' } })
    fireEvent.change(key, { target: { value } })
    return act(async () => {
      fireEvent.submit(key.closest('form')!)
      await waitFor(() => expect(screen.queryByRole('button', { name: '登录' })?.hasAttribute('disabled') ?? false).toBe(false))
    })
  }
  return { router, guard, data, seen, key: key as HTMLInputElement, user, submit, moves: () => spies.reduce((n, s) => n + s.mock.calls.length, 0), client }
}
afterEach(() => {
  cleanup()
  unmounts.splice(0).forEach((u) => u())
  vi.unstubAllGlobals()
})

test('the form is labelled, starts empty, masks the password, submits it as typed, and keeps it after an error', async () => {
  const t = await boot('/sign-in', { '/admin/v1/sign-in': [fail(401, 'unauthorized'), SIGNED_IN] })
  expect(t.key.type).toBe('password')
  expect(t.key.autocomplete).toBe('current-password')
  const button = screen.getByRole('button', { name: '登录' }) as HTMLButtonElement
  expect(button.type).toBe('submit')
  expect(button.disabled).toBe(true)
  expect([t.user.value, t.key.value]).toEqual(['', ''])
  expect([t.user.type, t.user.autocomplete]).toEqual(['text', 'username'])
  fireEvent.change(t.key, { target: { value: '  spaced key ' } })
  expect(button.disabled).toBe(true)
  fireEvent.change(t.user, { target: { value: 'root' } })
  expect(button.disabled).toBe(false)
  await t.submit('  spaced key ')
  expect(JSON.parse(String(t.seen[0].body))).toEqual({ username: 'root', password: '  spaced key ' })
  expect((await screen.findByRole('alert')).textContent).toContain('用户名或密码不对')
  expect(t.key.value).toBe('  spaced key ')
  expect(t.key.disabled).toBe(false)
  await t.submit('  spaced key ')
  await waitFor(() => expect(t.router.history.location.href).toBe('/admin/'))
  expect([window.location.href, document.cookie, window.sessionStorage.length, window.localStorage.length].join()).not.toContain('spaced')
  expect(JSON.stringify(t.client.getQueryCache().getAll().map((q) => q.queryKey))).not.toContain('spaced')
})

test('the password is shown while the reader asks to see it; asking sends nothing and keeps what was typed', async () => {
  const t = await boot('/sign-in', {})
  fireEvent.change(t.key, { target: { value: 'k-1' } })
  const asked = t.seen.length
  fireEvent.click(screen.getByRole('button', { name: '显示密码' }))
  expect([t.key.type, t.key.value]).toEqual(['text', 'k-1'])
  fireEvent.click(screen.getByRole('button', { name: '隐藏密码' }))
  expect([t.key.type, t.key.value, t.seen.length]).toEqual(['password', 'k-1', asked])
})

test('the card names the console once; its page has the theme and language menus and nothing else of the shell', async () => {
  await boot('/sign-in', {})
  expect(screen.getAllByRole('heading').map((h) => [h.tagName, h.textContent])).toEqual([['H1', '登录 Godwit']])
  expect(document.querySelector('.signin__head')?.textContent).toBe('登录 Godwit管理控制台')
  expect([...document.querySelectorAll('.bare__tools button')].map((b) => b.getAttribute('aria-label'))).toEqual(['主题', '语言'])
  expect(document.querySelector('nav, .rail, .search-trigger')).toBeNull()
  fireEvent.keyDown(screen.getByRole('button', { name: '语言' }), { key: 'Enter' })
  expect((await screen.findAllByRole('menuitemradio')).map((i) => i.textContent)).toEqual(['简体中文', 'English'])
})

test.each([
  ['banned', 403, '失败次数过多，请稍后再试'],
  ['insecure_transport', 403, '请通过 HTTPS 访问'],
  ['cross_origin', 403, '访问地址与请求来源不符'],
  ['remote_disabled', 403, '网关没有开放远程访问'],
  ['bad_request', 400, '用户名或密码格式不对（密码需 8～128 个字符）'],
  ['internal_error', 500, '登录没有完成，请稍后再试'],
])('a refused sign-in (%s) says it in plain words and never shows the code', async (code, status, words) => {
  const t = await boot('/sign-in', { '/admin/v1/sign-in': [fail(status, code)] })
  await t.submit('k')
  expect((await screen.findByRole('alert')).textContent).toContain(words)
  expect(document.body.textContent).not.toContain(code)
})

test('a network failure and a proxy 401 both read as not completed', async () => {
  const t = await boot('/sign-in', { '/admin/v1/sign-in': [offline, new Response('<html>', { status: 401 })] })
  for (let i = 0; i < 2; i++) {
    await t.submit('k')
    expect((await screen.findByRole('alert')).textContent).toContain('登录没有完成，请稍后再试')
  }
})

test.each([
  ['401', fail(401, 'unauthorized'), '登录没有生效，请确认浏览器允许 cookie 并使用较新的浏览器'],
  ['503', new Response('down', { status: 503 }), '登录没有完成，请稍后再试'],
  ['network failure', offline, '登录没有完成，请稍后再试'],
  ['proxy 401', new Response('<html>', { status: 401 }), '登录没有完成，请稍后再试'],
  ['403 banned', fail(403, 'banned'), '失败次数过多，请稍后再试'],
  ['403 insecure_transport', fail(403, 'insecure_transport'), '请通过 HTTPS 访问'],
  ['403 cross_origin', fail(403, 'cross_origin'), '访问地址与请求来源不符'],
  ['403 remote_disabled', fail(403, 'remote_disabled'), '网关没有开放远程访问'],
])('when the check after sign-in answers %s the page stays, says why, and does not end a session', async (_name, check, words) => {
  const t = await boot('/sign-in?next=%2Fcalls', { '/admin/v1/sign-in': [SIGNED_IN, SIGNED_IN], '/admin/v1/capabilities': [check] })
  await t.submit('k')
  expect((await screen.findByRole('alert')).textContent).toContain(words)
  expect(t.router.history.location.href).toBe('/admin/sign-in?next=%2Fcalls')
  expect(t.moves()).toBe(0)
  expect(t.seen.filter((c) => c.url === '/admin/v1/capabilities')).toHaveLength(1)
  expect(screen.queryByText('会话已过期，请重新登录')).toBeNull()
  expect(t.data.sessionSnapshot()).toMatchObject({ phase: 'unknown', expired: false })
  await t.submit('k')
  await waitFor(() => expect(t.router.history.location.href).toBe('/admin/calls'))
})

const KEEP = '/calls?result=unsaved&page=2#x'
const TO_HOME = ['//evil.example', '/\\evil.example', 'https://evil.example', 'javascript:alert(1)', '/sign-in', '/sign-in/', '/bootstrap', '/change-password', '/Change-Password/', '/%62ootstrap', '/x/..//change-password', '/SIGN-IN', '/sign-in?next=/', '/x/../sign-in', '/../x', '/admin/calls', '/x/..//sign-in', '/%73ign-in', '/sign%2Din', '/%61dmin/calls', '/x/..//admin/calls', '/ADMIN/calls', '/admin%2Fcalls', '/admin%2F%2Fcalls', '/sign-in%2F', '/admin', '/Admin/', 'calls', '', '/a\nb']

test('next goes back to the original page with its query and hash, under exactly one /admin', async () => {
  const t = await boot('/sign-in', {})
  const push = vi.spyOn(t.router.history, 'push')
  await t.router.navigate({ ...t.guard.safeNext(KEEP, t.router) } as never)
  expect(push.mock.calls[0]?.[0]).toBe('/admin/calls?result=unsaved&page=2#x')
  expect(t.router.state.location.pathname).toBe('/calls')
  expect(t.router.state.location.search).toMatchObject({ page: 2 })
  expect(t.router.state.location.hash).toBe('x')
  expect(t.router.history.location.href.startsWith('/admin/calls?')).toBe(true)
})

test('a real sign-in arrives at the original address as written, then the page rewrites it once without a new history entry', async () => {
  const t = await boot(`/sign-in?next=${encodeURIComponent(KEEP)}`, { '/admin/v1/sign-in': [SIGNED_IN] })
  const push = vi.spyOn(t.router.history, 'push')
  const replace = vi.spyOn(t.router.history, 'replace')
  await t.submit('TEST-ONLY-key')
  await waitFor(() => expect(t.router.state.location.search).toMatchObject({ result: 'not_recovered', page: 2 }))
  const commits = [push, replace].flatMap((spy, i) => spy.mock.calls.map((c, n) => ({ kind: i === 0 ? 'push' : 'replace', href: String(c[0]), at: spy.mock.invocationCallOrder[n] })))
  const calls = commits.filter((c) => c.href.startsWith('/admin/calls')).sort((x, y) => x.at - y.at)
  expect(calls[0].href).toBe('/admin/calls?result=unsaved&page=2#x')
  expect(calls).toHaveLength(2)
  expect(calls.slice(1).every((c) => c.kind === 'replace')).toBe(true)
  expect(t.router.state.location.hash).toBe('x')
})

test.each(TO_HOME)('next %j lands on the home page', async (raw) => {
  const t = await boot('/sign-in', {})
  await t.router.navigate({ ...t.guard.safeNext(raw, t.router) } as never)
  expect(t.router.history.location.href).toBe('/admin/')
})

test.each(['/sign-in/', '/SIGN-IN', '/Sign-In/'])('the sign-in page at %s is drawn bare: no shell, no sign-out button, no request', async (path) => {
  const t = await boot(path, {})
  expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull()
  expect(document.querySelector('.shell')).toBeNull()
  expect(t.seen).toHaveLength(0)
})

test('an encoded double slash is parsed once: the origin and the /admin prefix hold', async () => {
  const t = await boot('/sign-in', {})
  await t.router.navigate({ ...t.guard.safeNext('/%2F%2Fevil.example', t.router) } as never)
  expect(t.router.history.location.href.startsWith('/admin/')).toBe(true)
  expect(new URL(t.router.history.location.href, window.location.origin).origin).toBe(window.location.origin)
})
