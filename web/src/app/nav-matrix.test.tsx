import '../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { closeCodexLogin, openCodexLogin } from '../components/data/AccountAction'
import { TooltipProvider } from '../components/ui/tooltip'
import type { AdminApi } from '../data/api'
import { injectBackend } from '../data/backend'
import { backend as fake } from '../data/fake'
import { createWorld } from '../mock/contract/world'
import { router } from './router'

const first = createWorld()
const detail = await first.account('glm-main')
const presets = (await first.presets()).presets
const PROVIDED = [/^\/$/, /^\/accounts$/, /^\/accounts\/[^/]+$/, /^\/accounts\/[^/]+\/(edit|detail)$/, /^\/settings$/, /^\/calls(\/[^/]+)?$/, /^\/projects$/, /^\/projects\/[^/]+$/]
const seen: Record<string, unknown[]> = {}
const asked = (name: string): unknown[] => seen[name] ?? []
const spy = <T extends object>(api: T): T => Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] ??= []).push(a[0]), f(...a)) : f])) as T
let shown = false
async function mount(path: string, over: Partial<AdminApi> = {}) {
  injectBackend({ ...fake, ...spy({ ...createWorld(), account: async (id: string) => ({ ...detail, id }), ...over }), probeSession: fake.probeSession, confirmSession: fake.confirmSession })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
  shown = true
}
const leave = async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  cleanup()
  for (const k of Object.keys(seen)) delete seen[k]
}
beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  await leave()
  injectBackend(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const main = () => document.querySelector('main') as HTMLElement
const settled = () => waitFor(() => expect(main().textContent).not.toContain('正在读取'))
type Kind = 'page' | 'list' | 'add' | 'detail' | 'edit' | 'settings'

const MATRIX: [string, string, Record<string, string>, Kind][] = [
  ['/', '/', {}, 'page'], ['/projects', '/projects', {}, 'page'], ['/projects/alpha', '/projects/$name', { name: 'alpha' }, 'page'], ['/projects/none', '/calls', {}, 'page'], ['/calls', '/calls', {}, 'page'],
  ['/calls/123', '/calls/$id', { id: '123' }, 'page'], ['/calls/refused', '/calls/refused', {}, 'page'], ['/accounts', '/accounts', {}, 'list'],
  ['/accounts/new', '/accounts/new', {}, 'add'], ['/accounts/New', '/accounts/new', {}, 'add'], ['/accounts/NEW', '/accounts/new', {}, 'add'], ['/accounts/%6Eew', '/accounts/new', {}, 'add'],
  ['/accounts/by', '/accounts/$id', { id: 'by' }, 'detail'], ['/accounts/edit', '/accounts/$id', { id: 'edit' }, 'detail'], ['/accounts/qwen.backup', '/accounts/$id', { id: 'qwen.backup' }, 'detail'],
  ['/accounts/new/detail', '/accounts/$id/detail', { id: 'new' }, 'detail'], ['/accounts/New/detail', '/accounts/$id/detail', { id: 'New' }, 'detail'], ['/accounts/NEW/detail', '/accounts/$id/detail', { id: 'NEW' }, 'detail'],
  ['/accounts/by/edit', '/accounts/$id/edit', { id: 'by' }, 'edit'], ['/accounts/by?tab=attempts', '/calls', {}, 'page'], ['/settings', '/settings', {}, 'settings'], ['/kit', '/kit', {}, 'page'],
]

test.each(MATRIX)('route %s opens %s with %j', async (path, routeId, params, kind) => {
  await mount(path)
  await waitFor(() => expect(router.state.matches.at(-1)?.routeId).toBe(routeId))
  expect(router.state.matches.at(-1)?.params).toEqual(params)
  if (kind === 'page') await settled()
  expect(main().textContent).not.toContain('尚未提供')
  if (kind === 'list') await screen.findByRole('table', { name: '账号，按模型分组' })
  if (kind === 'add') await screen.findByRole('heading', { name: '添加账号' })
  if (kind === 'detail') await screen.findByText('预设与适配器', { selector: 'dt' })
  if (kind === 'settings') await screen.findByRole('heading', { name: '设置' })
  if (kind === 'detail' || kind === 'edit') await waitFor(() => expect(asked('account')).toContain(params.id))
})

const links = () => {
  const all = [...document.querySelectorAll('a[href]')].map((a) => [a.getAttribute('href') as string, a.getAttribute('target'), a.getAttribute('rel')] as const)
  return { console: all.filter(([h]) => h.startsWith('/admin')).map(([h]) => h.slice('/admin'.length).split('?')[0] || '/'), external: all.filter(([h]) => !h.startsWith('/admin')) }
}

test('on every provided page, each console link goes to a provided page and each external link is a safe one', async () => {
  const pages = ['/accounts', '/accounts?bucket=attention', '/accounts/new', '/accounts/new?preset=glm-coding', '/accounts/new?preset=codex', '/accounts/glm-main', '/accounts/glm-main?tab=failures', '/accounts/glm-main?tab=config']
  pages.push('/', '/projects', '/calls', '/calls/refused', '/projects/alpha', '/accounts/new/detail?tab=config', '/accounts/glm-main/edit', '/settings', '/settings?section=keys', '/settings?section=plugins', '/settings?section=gateway')
  const all = new Set<string>()
  for (const path of pages) {
    await mount(path)
    await screen.findByRole('navigation', { name: '主导航' })
    await settled()
    const { console: own, external } = links()
    own.forEach((p) => all.add(p))
    expect(own.filter((p) => !PROVIDED.some((re) => re.test(p))), path).toEqual([])
    expect(external.filter(([h, target, rel]) => !/^https?:/i.test(h) || target !== '_blank' || rel !== 'noopener noreferrer'), path).toEqual([])
    await leave()
  }
  expect([...all]).toEqual(expect.arrayContaining(['/accounts', '/settings', '/accounts/new', '/accounts/glm-main/edit']))
})

test.each([['https://pay.example/top', true], ['http://pay.example/top', true], ['javascript:alert(1)', false], ['ftp://pay.example/top', false], ['data:text/html,x', false], ['mailto:a@b.c', false], ['', false]] as const)('the top-up address %j becomes an external link: %s', async (url, link) => {
  await mount('/accounts', { presets: async () => ({ presets: presets.map((p) => ({ ...p, top_up_url: p.id === 'deepseek' ? url : p.top_up_url })) }) })
  await screen.findByRole('table', { name: '账号，按模型分组' })
  await waitFor(() => expect(asked('presets')).toHaveLength(1))
  await settled()
  const hrefs = links().external.map(([h]) => h)
  expect(hrefs.includes(url === '' ? '' : new URL(url).href)).toBe(link)
  expect(hrefs.filter((h) => !/^https?:/i.test(h))).toEqual([])
  if (link) expect(screen.getAllByRole('link', { name: '去充值' })[0].getAttribute('rel')).toBe('noopener noreferrer')
})

test.each([['https://auth.example/device', true], ['javascript:alert(1)', false], ['ftp://auth.example/device', false]] as const)('the Codex verification address %s opens as a link only when it is http or https', async (url, link) => {
  await mount('/accounts', { presets: async () => ({ presets: presets.map((p) => ({ ...p, top_up_url: null })) }), startCodexLogin: async () => ({ session: 's-1', verification_url: url, user_code: 'ABCD-1234', expires_at: '2026-12-17T09:00:00Z' }) })
  await screen.findByRole('table', { name: '账号，按模型分组' })
  act(() => openCodexLogin({ body: { account: 'cx-9' }, patch: null }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText('ABCD-1234')
  const external = links().external
  expect(external.map(([h]) => h)).toEqual(link ? [url] : [])
  for (const [, target, rel] of external) expect([target, rel]).toEqual(['_blank', 'noopener noreferrer'])
  expect(screen.getAllByText(url).length).toBeGreaterThan(0)
  act(() => closeCodexLogin())
})
