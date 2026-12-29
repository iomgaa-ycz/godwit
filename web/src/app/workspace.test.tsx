import '../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { Capabilities, CapabilityPermission } from '../data/contract'
import { CAPABILITIES_RECHECK_MS, ensureSession } from '../data/session'
import { asked, entries, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, search, TEAM_ADMIN_CAPABILITIES, where } from '../mock/harness'
import { router } from './router'
import { isMemberPath, safeNext } from './session'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  vi.restoreAllMocks()
  await leaveApp()
})

const without = (caps: Capabilities, ...gone: CapabilityPermission[]): Capabilities => ({ ...caps, permissions: caps.permissions.filter((p) => !gone.includes(p)) })
const teamOff: Capabilities = { ...TEAM_ADMIN_CAPABILITIES, features: { ...TEAM_ADMIN_CAPABILITIES.features, team: false } }
/** What was asked for beyond the session and the routes of the signed-in user. */
const beyond = (): string[] => Object.keys(asked).filter((k) => k !== 'capabilities' && !k.startsWith('my')).sort()
const team = (): string[] => Object.keys(asked).filter((k) => k.startsWith('team')).sort()
const nav = () => [...document.querySelectorAll('.rail__nav a')].map((a) => [a.querySelector('.rail__text')?.textContent, a.getAttribute('href')])
const quiet = () => act(async () => void (await new Promise((r) => setTimeout(r, 50))))

describe('where a member may be', () => {
  test.each(['/', '/calls', '/calls/7', '/calls/refused', '/accounts', '/accounts/new', '/accounts/glm-main', '/accounts/glm-main/edit', '/projects', '/projects/beta', '/projects/none', '/settings', '/settings?section=keys', '/team', '/keys?key=key_lin_main'])(
    '%s is not theirs: they are in their own workspace before it asks for anything',
    async (path) => {
      await mountApp(path, {}, MEMBER_CAPABILITIES)
      await waitFor(() => expect(where()).toBe('/admin/my'))
      await screen.findByRole('heading', { level: 1, name: '工作台' })
      await quiet()
      expect(entries()).toBe(1)
      expect(beyond()).toEqual([])
    },
  )

  test('a page of the console is not theirs until it is said to be', () => {
    for (const path of ['/my', '/my/', '/MY', '/my/keys', '/my/calls/7', '/kit', '/sign-in']) expect(isMemberPath(path), path).toBe(true)
    for (const path of ['/', '/myself', '/my-things', '/team', '/keys', '/something/new']) expect(isMemberPath(path), path).toBe(false)
  })

  test.each<[string, string]>([
    ['/my', '工作台'],
    ['/my/', '工作台'],
    ['/my/keys?key=key_lin_ci', '我的 Keys'],
    ['/my/projects', '我的项目'],
    ['/my/projects/beta', '我的项目'],
    ['/my/projects/by-name?name=~lin', '我的项目'],
    ['/my/calls', '调用记录'],
    ['/my/calls/7', '调用记录'],
  ])('%s opens for a member, titled and lit in the navigation, and asks for nothing of the gateway', async (path, label) => {
    await mountApp(path, {}, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 1 })
    await quiet()
    expect(where()).toContain('/admin/my')
    expect(document.querySelector('.rail__nav [aria-current="page"] .rail__text')?.textContent).toBe(label)
    expect(document.title).toContain(label)
    expect(beyond()).toEqual([])
  })

  test('calls that named no project are a filter of their calls, by either address', async () => {
    for (const path of ['/my/projects/none?period=7d', '/my/projects/by-name?name=none&period=7d']) {
      await mountApp(path, {}, MEMBER_CAPABILITIES)
      await waitFor(() => expect(router.state.location.pathname).toBe('/my/calls'))
      expect(search()).toMatchObject({ project: 'none', period: '7d' })
      await leaveApp()
    }
  })

  test('the address of their calls keeps the filters they may use and drops what only an administrator may ask', async () => {
    await mountApp('/my/calls?project=beta&key_id=key_lin_main&account=glm-main&adapter=codex&event=ev-1&while_full=true', {}, MEMBER_CAPABILITIES)
    expect(search()).toEqual({ project: 'beta', key_id: 'key_lin_main' })
  })

  test('an administrator may open the pages of a member', async () => {
    for (const path of ['/my', '/my/keys', '/my/projects', '/my/calls']) {
      await mountApp(path, {}, TEAM_ADMIN_CAPABILITIES)
      await screen.findByRole('heading', { level: 1 })
      expect(where()).toBe(`/admin${path}`)
      await leaveApp()
    }
  })

  test('a role taken away while a page of the administrator is open takes the page away and stops its reads', async () => {
    let caps = TEAM_ADMIN_CAPABILITIES
    await mountApp('/accounts', { capabilities: async () => caps }, caps)
    await screen.findByRole('table', { name: '账号，按模型分组' })
    caps = MEMBER_CAPABILITIES
    const later = Date.now() + CAPABILITIES_RECHECK_MS + 5_000
    vi.spyOn(Date, 'now').mockReturnValue(later)
    await act(async () => void (await ensureSession('/accounts')))
    await waitFor(() => expect(where()).toBe('/admin/my'))
    await waitFor(() => expect(nav().map(([, href]) => href)).toEqual(['/admin/my', '/admin/my/keys', '/admin/my/projects', '/admin/my/calls']))
    const before = beyond().map((k) => queries(k).length)
    await quiet()
    expect(beyond().map((k) => queries(k).length)).toEqual(before)
  })
})

describe('where a sign-in goes back to', () => {
  test('a member lands in their own workspace unless they were on the way to a page of it', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    for (const raw of [undefined, '/', '/accounts', '/calls?project=beta', '/keys', '//evil.example', '/sign-in']) expect(safeNext(raw, router), String(raw)).toEqual({ to: '/my', search: {}, hash: '' })
    expect(safeNext('/my/keys?key=key_lin_ci', router)).toEqual({ to: '/my/keys', search: { key: 'key_lin_ci' }, hash: '' })
  })

  test('an administrator goes back to either', async () => {
    await mountApp('/', {}, TEAM_ADMIN_CAPABILITIES)
    expect(safeNext(undefined, router).to).toBe('/')
    expect(safeNext('/team?tab=groups', router)).toEqual({ to: '/team', search: { tab: 'groups' }, hash: '' })
    expect(safeNext('/my/calls', router).to).toBe('/my/calls')
  })
})

describe('a page behind a gate', () => {
  test.each<[string, Capabilities, string]>([
    ['/team', teamOff, '这个网关没有启用团队功能'],
    ['/keys', teamOff, '这个网关没有启用团队功能'],
    ['/team', without(TEAM_ADMIN_CAPABILITIES, 'team.manage', 'projects.manage', 'keys.manage_all'), '你没有查看这一页的权限'],
    ['/keys', without(TEAM_ADMIN_CAPABILITIES, 'keys.manage_all'), '你没有查看这一页的权限'],
    ['/my/keys', without(MEMBER_CAPABILITIES, 'keys.manage_own'), '你没有查看这一页的权限'],
    ['/my/projects', without(MEMBER_CAPABILITIES, 'projects.read_own'), '你没有查看这一页的权限'],
    ['/my/projects/beta', without(MEMBER_CAPABILITIES, 'projects.read_own'), '你没有查看这一页的权限'],
    ['/my/calls', without(MEMBER_CAPABILITIES, 'calls.read_own'), '你没有查看这一页的权限'],
    ['/my/calls/7', without(MEMBER_CAPABILITIES, 'calls.read_own'), '你没有查看这一页的权限'],
  ])('%s without what it asks for says so and reads nothing', async (path, caps, words) => {
    await mountApp(path, {}, caps)
    await waitFor(() => expect(main().textContent).toContain(words))
    await quiet()
    expect(main().querySelector('h1')).toBeNull()
    expect(team()).toEqual([])
    expect(Object.keys(asked).filter((k) => k.startsWith('my'))).toEqual([])
    expect(nav().map(([, href]) => href)).not.toContain(`/admin${path}`)
  })

  test('an administrator opens both, with the tab and the choice in the address', async () => {
    await mountApp('/team?tab=members&user=usr_lin&nonsense=1', {}, TEAM_ADMIN_CAPABILITIES)
    await screen.findByRole('heading', { level: 1, name: '团队与权限' })
    expect(search()).toEqual({ tab: 'members', user: 'usr_lin' })
    await leaveApp()
    await mountApp('/keys?owner=usr_lin&key=key_lin_ci&include_archived=true', {}, TEAM_ADMIN_CAPABILITIES)
    await screen.findByRole('heading', { level: 1, name: 'API Keys' })
    expect(search()).toEqual({ owner: 'usr_lin', key: 'key_lin_ci', include_archived: true })
  })
})

describe('the shell around a member', () => {
  test('four entries, a wordmark that goes home, their own name and role, and no word of the settings', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    await waitFor(() => expect(nav()).toEqual([['工作台', '/admin/my'], ['我的 Keys', '/admin/my/keys'], ['我的项目', '/admin/my/projects'], ['调用记录', '/admin/my/calls']]))
    expect(document.querySelector('.wordmark')?.getAttribute('href')).toBe('/admin/my')
    const rail = document.querySelector('.rail') as HTMLElement
    expect(rail.textContent).toContain('lin')
    expect(rail.textContent).toContain('成员')
    for (const word of ['设置', '默认组', '管理员']) expect(rail.textContent).not.toContain(word)
    expect(document.querySelector('.rail a[href^="/admin/settings"]')).toBeNull()
  })

  test('an unknown address leads a member back to their own workspace', async () => {
    await mountApp('/my/nowhere', {}, MEMBER_CAPABILITIES)
    const back = await waitFor(() => within(main()).getByRole('link'))
    expect(back.getAttribute('href')).toBe('/admin/my')
  })

  test('a reader without gateway.read never asks for the status', async () => {
    await mountApp('/calls', {}, without(TEAM_ADMIN_CAPABILITIES, 'gateway.read'))
    await quiet()
    expect(queries('status')).toEqual([])
  })
})

const openMenu = async (placeholder: string): Promise<HTMLElement> => {
  fireEvent.keyDown(window, { key: 'k', metaKey: true })
  return screen.findByPlaceholderText(placeholder)
}
const options = () => screen.queryAllByRole('option').map((o) => o.querySelector('.cmd__label')?.textContent)

describe('the search', () => {
  const MINE = '搜索我的项目、Key 或调用 ID'
  test('of a member asks for their projects and keys only, and only once it is open', async () => {
    await mountApp('/my/nowhere', {}, MEMBER_CAPABILITIES)
    await quiet()
    expect(Object.keys(asked).filter((k) => k !== 'capabilities')).toEqual([])
    await openMenu(MINE)
    await waitFor(() => expect(options()).toEqual(expect.arrayContaining(['beta', 'lab/eval', '~lin', 'workstation', 'nightly', '我的 Keys'])))
    expect(options()).not.toContain('laptop')
    expect(options()).not.toContain('ops')
    expect(Object.keys(asked).filter((k) => k !== 'capabilities').sort()).toEqual(['myKeys', 'myProjects'])
    expect(queries('myKeys')).toEqual([{ include_archived: false }])
  })

  test('of a member opens a project, and a key, where they are theirs', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    const input = await openMenu(MINE)
    await waitFor(() => expect(options()).toContain('nightly'))
    fireEvent.change(input, { target: { value: 'nightly' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    await waitFor(() => expect(where()).toBe('/admin/my/keys?key=key_lin_ci'))
  })

  test('of a member looks a call ID up among their own calls, and says when it is not one of them', async () => {
    const call = vi.fn(async () => Promise.reject({ code: 'call_not_found', status: 404 }))
    await mountApp('/my', { myCall: call }, MEMBER_CAPABILITIES)
    const input = await openMenu(MINE)
    fireEvent.change(input, { target: { value: '999999' } })
    await waitFor(() => expect(call).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(document.querySelector('.cmd__empty')?.textContent).toBeTruthy())
    expect(beyond()).toEqual([])
  })

  test('of an administrator lists the stored keys by name with their owner and opens them on the keys page', async () => {
    await mountApp('/calls', {}, TEAM_ADMIN_CAPABILITIES)
    const input = await openMenu('搜索项目、账号、key 或调用 ID')
    await waitFor(() => expect(options()).toEqual(expect.arrayContaining(['workstation', 'ops', '团队与权限', 'API Keys', 'glm-main'])))
    fireEvent.change(input, { target: { value: 'workstation' } })
    expect(screen.getAllByRole('option')[0]?.querySelector('.cmd__aside')?.textContent).toBe('lin')
    fireEvent.keyDown(input, { key: 'Enter' })
    await waitFor(() => expect(where()).toBe('/admin/keys?key=key_lin_main'))
  })

  test.each<[string, Capabilities]>([['without a team', teamOff], ['without keys.manage_all', without(TEAM_ADMIN_CAPABILITIES, 'keys.manage_all')]])('of an administrator %s asks for no stored key', async (_what, caps) => {
    await mountApp('/calls', {}, caps)
    await openMenu('搜索项目、账号、key 或调用 ID')
    await waitFor(() => expect(options()).toContain('glm-main'))
    expect(queries('teamKeys')).toEqual([])
    expect(options()).not.toContain('workstation')
  })
})
