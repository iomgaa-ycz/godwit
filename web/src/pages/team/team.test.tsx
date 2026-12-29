import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import type { AdminApi } from '../../data/api'
import { SINGLE_ADMIN_CAPABILITIES, type Capabilities, type TeamGroup, type TeamProject, type TeamUser } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { asked, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, search, TEAM_ADMIN_CAPABILITIES } from '../../mock/harness'
import { canvasOf, groupChanges, groupDraft, groupPatch, userPatch } from './access'
import { projectBody, projectDraft, projectPatch, projectProblems } from './projectForm'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const LOCK = '仅限当前浏览器登录会话'
const only = (...permissions: string[]): Capabilities => ({ ...TEAM_ADMIN_CAPABILITIES, permissions: TEAM_ADMIN_CAPABILITIES.permissions.filter((p) => permissions.includes(p)) })
const without = (...permissions: string[]): Capabilities => ({ ...TEAM_ADMIN_CAPABILITIES, permissions: TEAM_ADMIN_CAPABILITIES.permissions.filter((p) => !permissions.includes(p)) })
const open = (path: string, over: Partial<AdminApi> = {}, caps = TEAM_ADMIN_CAPABILITIES) => mountApp(path, over, caps)
const button = (name: string | RegExp, within_: HTMLElement = document.body) => within(within_).getByRole('button', { name })
const click = (el: Element) => act(async () => void fireEvent.click(el))
const type = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const last = (method: string) => queries(method).at(-1)
const canvas = () => screen.findByRole('region', { name: '来源标签到模型的连线' })
const tick = (name: RegExp | string, box: HTMLElement) => within(box).getByRole('checkbox', { name })
const sheet = (name: string) => screen.findByRole('dialog', { name })
const fail = (code: string, status: number) => async () => {
  throw { code, status }
}
/** Radix opens a menu on the pointer's press. */
const openMenu = async (name: string) => {
  await act(async () => void fireEvent.pointerDown(await screen.findByRole('button', { name }), { button: 0, ctrlKey: false }))
  return screen.findByRole('menu')
}
const solid = () => document.querySelectorAll('.btn--primary')

const GROUP: TeamGroup = { name: 'lab', description: '', source_access: { all: false, source_tags: ['cn'], accounts: ['a'] }, model_access: { all: false, models: ['m1'] }, members: [{ user_id: 'u1', username: 'one' }], created_at: '', updated_at: '' }
const USER: TeamUser = { id: 'u1', username: 'one', role: 'member', status: 'active', must_change_password: false, groups: [], projects: [], extra_sources: { all: false, source_tags: [], accounts: ['a'] }, restrict_sources: null, extra_models: null, restrict_models: null, created_at: '', updated_at: '' }
const PROJECT: TeamProject = { name: 'p', origin: 'store', is_personal: false, policy: 'online', deadline: '6h0m0s', models: ['m1'], accounts: null, max_concurrency: 8, queue_limit: null, queue_wait_s: 0, members: [], created_at: null, updated_at: null }
const POOL = [
  { id: 'a', source_tags: ['cn', 'shared'], models: ['m1', 'm2'] },
  { id: 'b', source_tags: ['relay'], models: ['m3'] },
]

describe('what the ticks come to', () => {
  test('a group is sent only what changed, and an order is no change', () => {
    expect(groupPatch(GROUP, groupDraft(GROUP))).toEqual({})
    expect(groupPatch(GROUP, groupDraft(GROUP, { sources: { all: false, source_tags: ['relay', 'cn'], accounts: ['a'] } }))).toEqual({ source_access: { source_tags: ['cn', 'relay'], accounts: ['a'] } })
    expect(groupPatch(GROUP, groupDraft(GROUP, { members: ['u1', 'u1'] }))).toEqual({})
  })

  test('all takes no list with it, and going back finds the lists as they were', () => {
    const all = groupDraft(GROUP, { sources: { ...groupDraft(GROUP).sources, all: true }, models: { all: true, models: ['m1'] } })
    expect(groupPatch(GROUP, all)).toEqual({ source_access: { all: true }, model_access: { all: true } })
    expect(groupPatch(GROUP, groupDraft(GROUP, { sources: { ...all.sources, all: false } }))).toEqual({})
  })

  test('the summary counts what each list gains and loses', () => {
    const d = groupDraft(GROUP, { sources: { all: false, source_tags: ['relay', 'shared'], accounts: [] }, models: { all: true, models: [] }, members: [] })
    expect(groupChanges(GROUP, d)).toEqual([{ of: 'tags', delta: { add: 2, del: 1 } }, { of: 'accounts', delta: { add: 0, del: 1 } }, { of: 'allModels' }, { of: 'members', delta: { add: 0, del: 1 } }])
  })

  test('a user is sent only what changed; null removes, an empty list stays a limit, and an administrator gets no additions', () => {
    expect(userPatch(USER, { extra_sources: { accounts: ['a'] }, restrict_models: null })).toEqual({})
    expect(userPatch(USER, { extra_sources: null, restrict_models: { models: [] } })).toEqual({ extra_sources: null, restrict_models: { models: [] } })
    expect(userPatch({ ...USER, role: 'admin' }, { extra_sources: null, extra_models: { all: true }, restrict_sources: { source_tags: ['cn'], accounts: [] } })).toEqual({ restrict_sources: { source_tags: ['cn'], accounts: [] } })
  })

  test('the canvas lights a model that a ticked tag reaches and the group may call', () => {
    const view = canvasOf(POOL, { sources: { all: false, source_tags: ['cn', 'gone'], accounts: ['b'] }, models: { all: false, models: ['m1', 'm3'] } })
    expect(view.tags.map((n) => [n.tag, n.accounts, n.on])).toEqual([['cn', 1, true], ['gone', 0, true], ['relay', 1, false], ['shared', 1, false]])
    expect(view.models.map((m) => [m.model, m.off])).toEqual([['m1', null], ['m2', 'model'], ['m3', null]])
    expect(view.edges.filter((e) => e.on)).toEqual([{ from: 'cn', model: 'm1', on: true }, { from: '@accounts', model: 'm3', on: true }])
    const all = canvasOf(POOL, { sources: { all: true, source_tags: ['cn'], accounts: [] }, models: { all: true, models: [] } })
    expect(all.models.every((m) => m.off === null)).toBe(true)
    expect(new Set(all.edges.filter((e) => e.on).map((e) => e.from))).toEqual(new Set(['@all']))
  })

  test('a project is sent a setting only when it differs, and null when it is cleared', () => {
    const d = projectDraft(PROJECT)
    expect(d.deadlineText).toBe('6h')
    expect(projectPatch(PROJECT, d)).toEqual({})
    expect(projectPatch(PROJECT, { ...d, deadlineText: '360m' })).toEqual({})
    expect(projectPatch(PROJECT, { ...d, policy: '', deadline: 'none', models: null, caps: { max_concurrency: '', queue_limit: '20', queue_wait_s: '0' } })).toEqual({ policy: null, deadline: 'none', models: null, max_concurrency: null, queue_limit: 20 })
  })

  test('a new project names only what is set', () => {
    expect(projectBody({ ...projectDraft(null), name: ' demo ', caps: { max_concurrency: '0', queue_limit: '', queue_wait_s: '' } })).toEqual({ name: 'demo', max_concurrency: 0 })
  })

  test('a field that cannot stand says why', () => {
    const d = projectDraft(null)
    expect(projectProblems(d, []).name).toBe('nameMissing')
    expect(projectProblems({ ...d, name: '~lin' }, []).name).toBe('nameTilde')
    expect(projectProblems({ ...d, name: 'none' }, []).name).toBe('nameNone')
    expect(projectProblems({ ...d, name: 'p' }, ['p']).name).toBe('nameTaken')
    expect(projectProblems({ ...d, name: 'q', deadline: 'some', deadlineText: '6 hours', models: [], caps: { max_concurrency: '1001', queue_limit: '-1', queue_wait_s: '3600' } }, [])).toEqual({ deadline: 'deadlineBad', models: 'pickOne', max_concurrency: 'range', queue_limit: 'range' })
    expect(projectProblems({ ...d, deadline: 'some', deadlineText: '0s' }, null).deadline).toBe('deadlineBad')
  })
})

describe('who sees the page', () => {
  const READS = ['teamUsers', 'teamGroups', 'teamProjects', 'teamKeys']

  test.each([
    ['a gateway without the team', SINGLE_ADMIN_CAPABILITIES, '这个网关没有启用团队功能'],
    ['an administrator without the rights', without('team.manage', 'projects.manage', 'keys.manage_all'), '你没有查看这一页的权限'],
  ])('%s gets one line and asks for nothing', async (_, caps, words) => {
    await open('/team', {}, caps)
    expect(await within(main()).findByText(words)).toBeTruthy()
    for (const read of READS) expect(queries(read), read).toHaveLength(0)
    expect(screen.queryByRole('tablist')).toBeNull()
  })

  test('a member does not reach it', async () => {
    await open('/team', {}, MEMBER_CAPABILITIES)
    for (const read of READS) expect(queries(read), read).toHaveLength(0)
  })

  test('without the right to manage the team only the projects are left, and the users are not asked', async () => {
    await open('/team', {}, only('projects.read_all', 'projects.manage', 'gateway.read', 'accounts.read_all'))
    expect((await screen.findAllByRole('tab')).map((x) => x.textContent)).toEqual(['存储项目'])
    expect(await screen.findByRole('table', { name: '项目' })).toBeTruthy()
    expect(queries('teamUsers')).toHaveLength(0)
    expect(queries('teamGroups')).toHaveLength(0)
  })

  test('an address that opens a tab the user may not see says so', async () => {
    await open('/team?tab=members', {}, only('projects.read_all', 'projects.manage'))
    expect(await within(main()).findByText('你没有查看这一页的权限')).toBeTruthy()
    expect(queries('teamUsers')).toHaveLength(0)
  })
})

describe('the tabs', () => {
  test('follow the address both ways, and a change drops what the last tab had open', async () => {
    await open('/team?tab=members&user=usr_lin')
    await sheet('lin')
    const tab = (name: string) => screen.getByRole('tab', { name })
    expect(tab('成员管理').getAttribute('aria-selected')).toBe('true')
    await act(async () => void fireEvent.mouseDown(tab('存储项目'), { button: 0 }))
    await waitFor(() => expect(search()).toEqual({ tab: 'projects' }))
    await act(async () => void fireEvent.mouseDown(tab('分组与分源'), { button: 0 }))
    await waitFor(() => expect(search()).toEqual({}))
  })

  test.each([['/team?user=usr_wei', 'wei'], ['/team?project=beta', 'beta']])('%s opens the tab of what it names', async (path, name) => {
    await open(path)
    expect(await sheet(name)).toBeTruthy()
  })
})

describe('groups and sources', () => {
  test('the first group is shown with its members; another is chosen by its link', async () => {
    await open('/team')
    expect(await screen.findByRole('heading', { name: 'lab' })).toBeTruthy()
    const people = screen.getByRole('region', { name: '组内成员' })
    await waitFor(() => expect(within(people).getAllByRole('link').map((a) => a.textContent)).toEqual(['lin', 'wei']))
    expect(within(people).getByRole('link', { name: 'lin' }).getAttribute('href')).toContain('user=usr_lin')
    await click(screen.getByRole('link', { name: /relay-only/ }))
    expect(await screen.findByRole('heading', { name: 'relay-only' })).toBeTruthy()
    expect(search()).toEqual({ tab: 'groups', group: 'relay-only' })
    expect(within(await canvas()).getByText('精确账号')).toBeTruthy()
  })

  test('a group that does not exist is named', async () => {
    await open('/team?group=ghost')
    expect(await screen.findByText('没有名为 ghost 的权限组')).toBeTruthy()
  })

  test('the canvas is the one washed box and lists the tags of the real accounts', async () => {
    await open('/team')
    const box = await canvas()
    expect(within(box).getAllByRole('checkbox').map((c) => c.closest('.check')?.querySelector('.mono')?.textContent)).toEqual(['cn', 'codex', 'relay', 'shared'])
    expect((tick(/^cn/, box) as HTMLInputElement).checked).toBe(true)
    expect(box.querySelector('[data-node="from:cn"]')?.textContent).toContain('3 个账号')
    expect(box.querySelectorAll('.team-model--on').length).toBeGreaterThan(0)
    expect(box.querySelector('.team-model:not(.team-model--on)')?.textContent).toContain('不可达')
    expect(document.querySelectorAll('.team-canvas')).toHaveLength(1)
  })

  test('ticking a tag lights its models and lines; saving sends the sources alone', async () => {
    await open('/team')
    const box = await canvas()
    const save = button('保存权限变更') as HTMLButtonElement
    expect(save.disabled).toBe(true)
    const lines = () => box.querySelectorAll('[data-from="relay"] .team-line--on').length
    const all = box.querySelectorAll('[data-from="relay"] path').length
    expect([lines(), all > 0]).toEqual([0, true])
    await click(tick(/^relay/, box))
    expect(lines()).toBe(all)
    expect(box.querySelectorAll('[data-from="relay"] circle')).toHaveLength(all)
    expect(screen.getByRole('status', { name: '未保存的变更' }).textContent).toBe('标签 +1')
    expect(screen.getByText('未保存')).toBeTruthy()
    await click(save)
    await waitFor(() => expect(queries('updateGroup')).toEqual([{ name: 'lab', source_access: { source_tags: ['cn', 'relay', 'shared'], accounts: [] } }]))
    await waitFor(() => expect(screen.getByRole('status', { name: '未保存的变更' }).textContent).toBe('已保存'))
    expect((tick(/^relay/, box) as HTMLInputElement).checked).toBe(true)
    expect(screen.queryByText('未保存')).toBeNull()
  })

  test('what was ticked outlives another group and another tab, and can be given up', async () => {
    await open('/team')
    await click(tick(/^codex/, await canvas()))
    await click(screen.getByRole('link', { name: /relay-only/ }))
    await screen.findByRole('heading', { name: 'relay-only' })
    await act(async () => void fireEvent.mouseDown(screen.getByRole('tab', { name: '成员管理' }), { button: 0 }))
    await screen.findByRole('table', { name: '成员' })
    await act(async () => void fireEvent.mouseDown(screen.getByRole('tab', { name: '分组与分源' }), { button: 0 }))
    expect((tick(/^codex/, await canvas()) as HTMLInputElement).checked).toBe(true)
    await click(button('重置'))
    expect((tick(/^codex/, await canvas()) as HTMLInputElement).checked).toBe(false)
    expect(queries('updateGroup')).toHaveLength(0)
  })

  test('all accounts, chosen models and members are saved together', async () => {
    await open('/team')
    await canvas()
    const pick = (group: string, name: string) => click(within(screen.getByRole('radiogroup', { name: group })).getByText(name))
    await pick('账号', '全部账号')
    await pick('模型', '指定模型')
    const models = screen.getByRole('region', { name: '模型' })
    await click(tick(/^glm-5\.3/, models))
    await click(tick(/^wei/, await screen.findByRole('region', { name: '成员' })))
    expect(tick(/^cn/, await canvas())).toHaveProperty('disabled', true)
    expect(screen.getByRole('status', { name: '未保存的变更' }).textContent).toBe('改为全部账号改为指定 1 个模型成员 −1')
    await click(button('保存权限变更'))
    await waitFor(() => expect(last('updateGroup')).toEqual({ name: 'lab', source_access: { all: true }, model_access: { models: ['glm-5.3'] }, members: ['usr_lin'] }))
  })

  test('a refused save keeps the ticks and says why; a lost answer says it may be in force', async () => {
    await open('/team', { updateGroup: fail('forbidden', 403) })
    await click(tick(/^relay/, await canvas()))
    await click(button('保存权限变更'))
    expect((await screen.findByRole('alert')).textContent).toContain('你没有做这项修改的权限')
    expect((tick(/^relay/, await canvas()) as HTMLInputElement).checked).toBe(true)
    await leaveApp()
    await open('/team', { updateGroup: fail('network_error', 0) })
    await click(tick(/^relay/, await canvas()))
    await click(button('保存权限变更'))
    expect((await screen.findByRole('alert')).textContent).toContain('修改可能已经生效')
  })

  test('no part of the groups asks for a browser session', async () => {
    await open('/team')
    await canvas()
    expect(main().textContent).not.toContain(LOCK)
    await click(button('新建分组'))
    expect((await screen.findByRole('dialog')).textContent).not.toContain(LOCK)
  })

  test('a new group is checked, made and opened', async () => {
    await open('/team')
    await canvas()
    await click(button('新建分组'))
    const make = () => button('创建分组') as HTMLButtonElement
    type('名称', 'Lab')
    expect(make().disabled).toBe(true)
    type('名称', 'lab')
    expect(screen.getByText('已有同名分组')).toBeTruthy()
    type('名称', 'night-run')
    type('说明', '夜间任务')
    await click(make())
    await waitFor(() => expect(last('createGroup')).toEqual({ name: 'night-run', description: '夜间任务' }))
    expect(await screen.findByRole('heading', { name: 'night-run' })).toBeTruthy()
    expect(search().group).toBe('night-run')
  })

  test('a rename takes the ticks along and sends only the name', async () => {
    await open('/team')
    await click(tick(/^codex/, await canvas()))
    await click(button('编辑名称与说明'))
    type('名称', 'lab2')
    await click(button('保存'))
    await waitFor(() => expect(last('updateGroup')).toEqual({ name: 'lab', new_name: 'lab2' }))
    expect(await screen.findByRole('heading', { name: 'lab2' })).toBeTruthy()
    expect((tick(/^codex/, await canvas()) as HTMLInputElement).checked).toBe(true)
  })

  test('a group is deleted only after the question', async () => {
    await open('/team?group=lab')
    await canvas()
    await click(button('删除分组 lab'))
    const ask = await screen.findByRole('alertdialog')
    expect(ask.textContent).toContain('组内 2 名成员')
    expect(queries('deleteGroup')).toHaveLength(0)
    await click(button('删除分组', ask))
    await waitFor(() => expect(asked.deleteGroup).toEqual([{ name: 'lab' }]))
    expect(await screen.findByRole('heading', { name: 'relay-only' })).toBeTruthy()
    expect(search().group).toBeUndefined()
  })
})

describe('what is left in effect', () => {
  const layer = (name: string) => document.querySelector(`[data-layer="${name}"]`) as HTMLElement
  const count = (name: string): number => Number(/^(\d+) \//.exec(layer(name).querySelector('.team-bar__n')?.textContent ?? '')?.[1])
  const pick = (label: string, value: string) => fireEvent.change(within(screen.getByRole('region', { name: '实际可用范围' })).getByLabelText(label), { target: { value } })

  test('four bars, of which the last is what all the others let through', async () => {
    await open('/team')
    await waitFor(() => expect((within(screen.getByRole('region', { name: '实际可用范围' })).getByLabelText('项目') as HTMLSelectElement).value).toBe('beta'))
    expect([...document.querySelectorAll('[data-layer] dt')].map((e) => e.textContent)).toEqual(['项目', '权限组', 'Key', '实际'])
    pick('成员', '')
    pick('项目', '')
    const group = count('group')
    expect([count('key'), count('actual')]).toEqual([count('project'), group])
    pick('项目', 'lab/eval')
    expect(count('project')).toBe(2)
    expect(count('actual')).toBeLessThanOrEqual(2)
  })

  test('a member adds what is granted to them alone, and a key takes from it', async () => {
    await open('/team')
    const chosen = () => within(screen.getByRole('region', { name: '实际可用范围' })).getByLabelText('成员') as HTMLSelectElement
    await waitFor(() => expect(chosen().value).toBe('usr_lin'))
    const own = count('group')
    pick('成员', 'usr_wei')
    expect(count('group')).toBeLessThan(own)
    pick('成员', 'usr_lin')
    pick('项目', 'beta')
    pick('Key', 'key_lin_ci')
    expect([count('key'), count('actual')]).toEqual([1, 1])
  })

  test('an administrator is offered only the projects they are a member of', async () => {
    const api = createWorld({ me: 'usr_dev' })
    const groups = async () => ({ groups: (await api.teamGroups()).groups.map((g) => (g.name === 'lab' ? { ...g, members: [...g.members, { user_id: 'usr_dev', username: 'admin' }] } : g)) })
    await open('/team', { teamGroups: groups })
    const box = () => within(screen.getByRole('region', { name: '实际可用范围' }))
    await waitFor(() => expect(box().getByRole('option', { name: 'admin' })).toBeTruthy())
    pick('成员', 'usr_dev')
    expect([...(box().getByLabelText('项目') as HTMLSelectElement).options].map((o) => o.value).filter(Boolean)).toEqual(['~admin'])
  })

  test('it follows the ticks before they are saved', async () => {
    await open('/team')
    const box = await canvas()
    pick('成员', '')
    const before = count('group')
    await click(tick(/^cn/, box))
    await click(tick(/^shared/, box))
    expect(before).toBeGreaterThan(0)
    expect([count('group'), count('actual')]).toEqual([0, 0])
  })
})

describe('members', () => {
  const rows = () => within(screen.getByRole('table', { name: '成员' })).getAllByRole('row').slice(1).map((r) => r.querySelector('.row-link')?.firstChild?.firstChild?.textContent)

  test('are found by name, role and status', async () => {
    await open('/team?tab=members')
    await screen.findByRole('table', { name: '成员' })
    expect(rows()).toEqual(['admin', 'lin', 'wei', 'former'])
    expect(screen.getByText('待改密')).toBeTruthy()
    type('按用户名查找', 'W')
    expect(rows()).toEqual(['wei'])
    type('按用户名查找', 'nobody')
    expect(screen.getByText('没有符合条件的成员')).toBeTruthy()
    type('按用户名查找', '')
    await act(async () => void fireEvent.pointerDown(button('角色'), { button: 0, ctrlKey: false }))
    await click(await screen.findByRole('menuitem', { name: '管理员' }))
    expect(rows()).toEqual(['admin'])
  })

  test('the lock stands on the four things a browser session is needed for, and nowhere else', async () => {
    await open('/team?tab=members')
    const locked = (menu: HTMLElement) => within(menu).getAllByRole('menuitem').map((i) => [i.firstChild?.textContent, i.querySelector(`[aria-label="${LOCK}"]`) !== null])
    expect(locked(await openMenu('lin 的操作'))).toEqual([['查看与编辑权限', false], ['变更角色', true], ['重置密码', true], ['禁用用户', false]])
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
    expect(locked(await openMenu('former 的操作'))).toEqual([['查看与编辑权限', false], ['重新启用', true]])
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
    expect(document.querySelector('.team-new')?.textContent).toContain(LOCK)
    // One's own password is not reset here.
    expect(locked(await openMenu('admin 的操作')).map(([name]) => name)).toEqual(['查看与编辑权限', '变更角色', '禁用用户'])
  })

  test('disabling asks first, needs no browser session and says what is lost', async () => {
    await open('/team?tab=members&user=usr_lin')
    await click(button('禁用用户', await sheet('lin')))
    const ask = await screen.findByRole('alertdialog')
    expect(ask.textContent).toMatch(/会话.*永久吊销.*gwa_.*gwk_/)
    expect(ask.textContent).not.toContain(LOCK)
    await click(button('禁用用户', ask))
    await waitFor(() => expect(asked.disableUser).toEqual([{ id: 'usr_lin' }]))
    expect(await within(await sheet('lin')).findByText('已停用')).toBeTruthy()
  })

  test('the last administrator stays one', async () => {
    await open('/team?tab=members&user=usr_dev')
    await click(button('变更角色', await sheet('admin')))
    await click(button('改为成员'))
    expect((await screen.findByRole('alert')).textContent).toContain('最后一位启用的管理员')
  })

  test('becoming an administrator warns that the additions are cleared, and the sheet then has none', async () => {
    await open('/team?tab=members&user=usr_lin')
    const panel = await sheet('lin')
    expect(within(panel).getByText('个人附加')).toBeTruthy()
    await click(button('变更角色', panel))
    const ask = await sheet('把 lin 改为管理员？')
    expect(within(ask).getByRole('alert').textContent).toMatch(/会被清除.*将清除：来源/)
    expect(ask.textContent).toContain(LOCK)
    await click(button('改为管理员', ask))
    await waitFor(() => expect(last('changeUserRole')).toEqual({ id: 'usr_lin', role: 'admin' }))
    await waitFor(() => expect(within(panel).queryByText('个人附加')).toBeNull())
    expect(within(panel).getByText('个人限制')).toBeTruthy()
  })

  test('additions and limits are saved field by field', async () => {
    await open('/team?tab=members&user=usr_lin')
    const panel = await sheet('lin')
    const mode = (name: string, value: string) => click(within(within(panel).getByRole('radiogroup', { name })).getByText(value))
    const save = () => button('保存权限', panel) as HTMLButtonElement
    expect(save().disabled).toBe(true)
    expect(within(within(panel).getByRole('radiogroup', { name: '个人限制 来源' })).queryByText('全部')).toBeNull()
    await mode('个人附加 来源', '未设置')
    await mode('个人限制 模型', '指定')
    expect(within(panel).getByText('没有选，这位用户什么都用不了')).toBeTruthy()
    await click(tick('glm-5.3', panel))
    await click(save())
    await waitFor(() => expect(last('changeUserAccess')).toEqual({ id: 'usr_lin', extra_sources: null, restrict_models: { models: ['glm-5.3'] } }))
    await waitFor(() => expect(save().disabled).toBe(true))
    expect((tick('glm-5.3', panel) as HTMLInputElement).checked).toBe(true)
  })

  test('the sheet has the one primary button while it is open, closes from the address and by its button', async () => {
    await open('/team?tab=members&user=usr_wei')
    const panel = await sheet('wei')
    expect(solid()).toHaveLength(1)
    expect(document.querySelector('.dialog-overlay')).toBeNull()
    await click(button('关闭', panel))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(search()).toEqual({ tab: 'members' })
    expect(solid()).toHaveLength(1)
  })

  const passwords = (next: string, again = next) => {
    type('临时密码', next)
    type('确认临时密码', again)
  }

  test('names an administrator’s own projects and groups, each in a chip', async () => {
    await open('/team?tab=members&user=usr_dev')
    const panel = await sheet('admin')
    expect(panel.textContent).not.toContain('全部项目')
    await click(await screen.findByRole('link', { name: 'lin' }))
    const chips = [...(await sheet('lin')).querySelectorAll('.team-names')].map((l) => [...l.querySelectorAll('.chip')].map((c) => c.textContent))
    expect(chips).toEqual([['lab'], ['beta', 'lab/eval']])
  })

  test('sets every project in Sans, whatever its letters, and a group in Mono', async () => {
    const api = createWorld({ me: 'usr_dev' })
    await open('/team?tab=members&user=usr_lin', { teamUsers: async () => ({ users: (await api.teamUsers()).users.map((u) => (u.id === 'usr_lin' ? { ...u, projects: ['beta', 'lab/eval', '季度评测'] } : u)) }) })
    const [groups, projects] = [...(await sheet('lin')).querySelectorAll('.team-names')].map((l) => [...l.querySelectorAll('.chip')])
    expect(groups?.map((c) => [c.textContent, c.classList.contains('mono')])).toEqual([['lab', true]])
    expect(projects?.map((c) => [c.textContent, c.classList.contains('mono') || c.querySelector('.mono') !== null])).toEqual([['beta', false], ['lab/eval', false], ['季度评测', false]])
  })

  test('disabled from the sheet, the user stays open there with the focus in the sheet', async () => {
    await open('/team?tab=members&user=usr_lin')
    const panel = await sheet('lin')
    await click(button('禁用用户', panel))
    await click(button('禁用用户', await screen.findByRole('alertdialog')))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(panel))
    expect(within(panel).queryByRole('button', { name: '禁用用户' })).toBeNull()
  })

  test('opened from the row menu the sheet takes the focus, and gives it back to that menu', async () => {
    await open('/team?tab=members')
    for (const again of [false, true]) {
      await openMenu('wei 的操作')
      await click(screen.getByRole('menuitem', { name: '查看与编辑权限' }))
      const panel = await sheet('wei')
      await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
      await waitFor(() => expect(document.activeElement).toBe(panel))
      await act(async () => void (again ? fireEvent.click(button('关闭', panel)) : fireEvent.keyDown(panel, { key: 'Escape' })))
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      await waitFor(() => expect(document.activeElement).toBe(button('wei 的操作')))
    }
    // Opened by its row after that, it is the row that has the focus back.
    const link = screen.getByRole('link', { name: 'wei' })
    await click(link)
    const panel = await sheet('wei')
    await waitFor(() => expect(document.activeElement).toBe(panel))
    await act(async () => void fireEvent.keyDown(panel, { key: 'Escape' }))
    await waitFor(() => expect(document.activeElement).toBe(link))
  })

  test('saving and resetting leave the focus in the sheet, whose buttons are dead by then', async () => {
    await open('/team?tab=members&user=usr_lin')
    const panel = await sheet('lin')
    for (const name of ['保存权限', '重置']) {
      await click(within(within(panel).getByRole('radiogroup', { name: '个人限制 模型' })).getByText(name === '重置' ? '未设置' : '指定'))
      if (name !== '重置') await click(tick('glm-5.3', panel))
      const press = button(name, panel) as HTMLButtonElement
      press.focus()
      await click(press)
      await waitFor(() => expect(press.disabled).toBe(true))
      expect(document.activeElement).toBe(panel)
    }
  })

  test('a new user is checked, made and opened', async () => {
    await open('/team?tab=members')
    await click(await screen.findByRole('button', { name: '新建用户' }))
    const box = await sheet('新建用户')
    const make = () => button('创建用户', box) as HTMLButtonElement
    expect(box.textContent).toContain(LOCK)
    type('用户名', '9lives')
    passwords('example-pass', 'example-pas')
    fireEvent.blur(screen.getByLabelText('确认临时密码'))
    expect(screen.getByText('两次输入的密码不一样')).toBeTruthy()
    expect(make().disabled).toBe(true)
    passwords('example-pass')
    expect(make().disabled).toBe(true)
    type('用户名', 'lin')
    expect(screen.getByText('已有同名用户')).toBeTruthy()
    type('用户名', 'newbie')
    await click(make())
    await waitFor(() => expect(last('createUser')).toEqual({ username: 'newbie', role: 'member', password: 'example-pass' }))
    expect(await sheet('newbie')).toBeTruthy()
  })

  test('a password is reset, and forgotten with the dialog', async () => {
    await open('/team?tab=members&user=usr_lin')
    await click(button('重置密码', await sheet('lin')))
    const box = await sheet('重置 lin 的密码')
    expect(box.textContent).toContain(LOCK)
    passwords('short')
    expect((button('重置密码', box) as HTMLButtonElement).disabled).toBe(true)
    passwords('example-pass')
    await click(button('重置密码', box))
    await waitFor(() => expect(last('resetUserPassword')).toEqual({ id: 'usr_lin', password: 'example-pass' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重置 lin 的密码' })).toBeNull())
    expect(document.body.innerHTML).not.toContain('example-pass')
  })

  test('enabling again wants another password than the old one, and says so when refused', async () => {
    await open('/team?tab=members&user=usr_old', { enableUser: fail('bad_request', 400) })
    await click(button('重新启用', await sheet('former')))
    const box = await sheet('重新启用 former')
    expect(box.textContent).toContain('不能沿用停用前的密码')
    expect(box.textContent).toContain(LOCK)
    passwords('example-pass')
    await click(button('重新启用', box))
    expect((await within(box).findByRole('alert')).textContent).toContain('不能沿用停用前的密码')
    expect(last('enableUser')).toEqual({ id: 'usr_old', password: 'example-pass' })
  })

  test('a user who does not exist is said to be gone', async () => {
    await open('/team?tab=members&user=usr_ghost')
    expect(await screen.findByText('没有这位用户')).toBeTruthy()
  })
})

describe('projects', () => {
  const row = (name: string) => [...document.querySelectorAll('tbody tr')].find((r) => r.querySelector('.pname')?.textContent === name) as HTMLElement

  test('say where they are written, and are found by name and origin', async () => {
    await open('/team?tab=projects')
    await screen.findByRole('table', { name: '项目' })
    expect([...row('beta').querySelectorAll('td')].map((c) => c.textContent)).toEqual(['beta', 'store', 'online', '—', '8', '全部模型', '2'])
    expect(row('lab/eval').textContent).toContain('6 小时')
    expect(row('lab/eval').textContent).toContain('等 2 个')
    expect(row('eval').querySelector('.chip')?.textContent).toBe('config')
    expect(row('~lin').textContent).toContain('个人项目')
    expect(document.querySelector('.pname.mono, .pname .mono')).toBeNull()
    await act(async () => void fireEvent.pointerDown(button('来源'), { button: 0, ctrlKey: false }))
    await click(await screen.findByRole('menuitem', { name: '配置文件' }))
    expect(document.querySelectorAll('tbody tr')).toHaveLength(1)
    type('按项目名查找', 'beta')
    expect(screen.getByText('没有符合条件的项目')).toBeTruthy()
  })

  test('a stored project is sent only what changed', async () => {
    await open('/team?tab=projects&project=beta')
    const panel = await sheet('beta')
    const save = () => button('保存项目', panel) as HTMLButtonElement
    expect(save().disabled).toBe(true)
    expect(solid()).toHaveLength(1)
    type('并发上限', '1001')
    expect(within(panel).getByText('请填 0～1000 的整数')).toBeTruthy()
    type('并发上限', '')
    type('排队上限', '0')
    await click(within(within(panel).getByRole('radiogroup', { name: '截止时间的写法' })).getByText('指定'))
    type('截止时间', '30m')
    await click(save())
    await waitFor(() => expect(last('updateProject')).toEqual({ name: 'beta', deadline: '30m', max_concurrency: null, queue_limit: 0 }))
    await waitFor(() => expect(save().disabled).toBe(true))
  })

  test('saving by the button moves the focus to the sheet, Enter in a field leaves it there', async () => {
    await open('/team?tab=projects&project=beta')
    const panel = await sheet('beta')
    const save = button('保存项目', panel) as HTMLButtonElement
    type('并发上限', '9')
    save.focus()
    await click(save)
    await waitFor(() => expect(last('updateProject')).toEqual({ name: 'beta', max_concurrency: 9 }))
    await waitFor(() => expect(save.disabled).toBe(true))
    expect(document.activeElement).toBe(panel)
    type('并发上限', '10')
    const field = screen.getByLabelText('并发上限')
    field.focus()
    await act(async () => void (panel.querySelector('form') as HTMLFormElement).requestSubmit())
    await waitFor(() => expect(last('updateProject')).toEqual({ name: 'beta', max_concurrency: 10 }))
    await waitFor(() => expect(save.disabled).toBe(true))
    expect(document.activeElement).toBe(field)
  })

  test('models are all of them or at least one', async () => {
    await open('/team?tab=projects&project=beta')
    const panel = await sheet('beta')
    await click(within(within(panel).getByRole('radiogroup', { name: '允许模型' })).getByText('指定'))
    await click(button('保存项目', panel))
    expect(within(panel).getByText('至少选一个')).toBeTruthy()
    expect(queries('updateProject')).toHaveLength(0)
  })

  test('members are granted and removed at once', async () => {
    await open('/team?tab=projects&project=lab%2Feval')
    const panel = await sheet('lab/eval')
    await within(panel).findByRole('option', { name: 'wei' })
    expect(within(panel).queryByRole('option', { name: 'former' })).toBeNull()
    fireEvent.change(within(panel).getByLabelText('授予成员资格'), { target: { value: 'usr_wei' } })
    await click(button('授予', panel))
    await waitFor(() => expect(last('grantProjectMember')).toEqual({ user_id: 'usr_wei', project: 'lab/eval' }))
    await click(await within(panel).findByRole('button', { name: '移除 wei' }))
    await waitFor(() => expect(last('revokeProjectMember')).toEqual({ user_id: 'usr_wei', project: 'lab/eval' }))
    await waitFor(() => expect(within(panel).queryByRole('button', { name: '移除 wei' })).toBeNull())
  })

  test('a project of the configuration file is read only and still takes members', async () => {
    const granted = vi.fn(async (b: { user_id: string; project: string }) => ({ ...b, result: 'granted' as const }))
    await open('/team?tab=projects&project=eval', { grantProjectMember: granted })
    const panel = await sheet('eval')
    expect(within(panel).getByText('origin: config')).toBeTruthy()
    expect(panel.textContent).toContain('写在配置文件里，这里只读')
    expect(within(panel).queryByRole('button', { name: '保存项目' })).toBeNull()
    expect(within(panel).queryByRole('button', { name: '删除项目' })).toBeNull()
    expect(panel.querySelector('form, input')).toBeNull()
    await within(panel).findByRole('option', { name: 'lin' })
    fireEvent.change(within(panel).getByLabelText('授予成员资格'), { target: { value: 'usr_lin' } })
    await click(button('授予', panel))
    await waitFor(() => expect(granted).toHaveBeenCalledWith({ user_id: 'usr_lin', project: 'eval' }))
  })

  test('a personal project can be changed, and neither deleted nor shared', async () => {
    await open('/team?tab=projects&project=~lin')
    const panel = await sheet('~lin')
    expect(button('保存项目', panel)).toBeTruthy()
    expect(within(panel).queryByRole('button', { name: '删除项目' })).toBeNull()
    expect(within(panel).queryByLabelText('授予成员资格')).toBeNull()
    expect(panel.textContent).toContain('个人项目只属于 lin')
  })

  test('without the right to change them they are read only', async () => {
    await open('/team?tab=projects&project=beta', {}, without('projects.manage'))
    const panel = await sheet('beta')
    expect(screen.queryByRole('button', { name: '新建存储项目' })).toBeNull()
    expect(panel.querySelector('form')).toBeNull()
    expect(within(panel).queryByRole('button', { name: /移除/ })).toBeNull()
  })

  test('a new project names only what is set and opens beside the list', async () => {
    await open('/team?tab=projects')
    await click(await screen.findByRole('button', { name: '新建存储项目' }))
    const panel = await sheet('新建存储项目')
    await click(button('创建项目', panel))
    expect(within(panel).getByText('请填写项目名')).toBeTruthy()
    type('项目名', '~mine')
    expect(within(panel).getByText('以 ~ 开头的名称留给个人项目')).toBeTruthy()
    type('项目名', '夜间 评测')
    type('并发上限', '4')
    await click(button('创建项目', panel))
    await waitFor(() => expect(last('createProject')).toEqual({ name: '夜间 评测', max_concurrency: 4 }))
    expect(await sheet('夜间 评测')).toBeTruthy()
    expect(router.state.location.search).toEqual({ tab: 'projects', project: '夜间 评测' })
  })

  test('a project is deleted only after the question', async () => {
    await open('/team?tab=projects&project=beta')
    await click(button('删除项目', await sheet('beta')))
    const ask = await screen.findByRole('alertdialog')
    expect(ask.textContent).toContain('2 名成员')
    await click(button('删除项目', ask))
    await waitFor(() => expect(asked.deleteProject).toEqual([{ name: 'beta' }]))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(row('beta')).toBeUndefined()
  })
})

describe('a row that opens beside the list', () => {
  test.each([
    ['members', 'wei', 'usr_wei', { tab: 'members' }],
    ['projects', 'lab/eval', 'lab/eval', { tab: 'projects' }],
  ])('%s: keeps the page where it is scrolled, and has the focus back once the sheet is closed', async (tab, name, id, after) => {
    await open(`/team?tab=${tab}`)
    const link = await screen.findByRole('link', { name })
    expect(link.closest('tr')?.getAttribute('data-row-id')).toBe(id)
    const scrolled = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    try {
      for (const target of [link, link.closest('tr') as HTMLElement]) {
        for (const close of [(panel: HTMLElement) => fireEvent.keyDown(panel, { key: 'Escape' }), (panel: HTMLElement) => fireEvent.click(button('关闭', panel))]) {
          await click(target)
          const panel = await sheet(name)
          await waitFor(() => expect(panel.contains(document.activeElement)).toBe(true))
          await act(async () => void close(panel))
          await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
          await waitFor(() => expect(document.activeElement).toBe(link))
          expect(search()).toEqual(after)
        }
      }
      expect(scrolled).not.toHaveBeenCalled()
    } finally {
      scrolled.mockRestore()
    }
  })

  test('another row takes the sheet over, and it is that row the focus goes back to', async () => {
    await open('/team?tab=members')
    await click(await screen.findByRole('link', { name: 'wei' }))
    await sheet('wei')
    await click(screen.getByRole('link', { name: 'lin' }))
    const panel = await sheet('lin')
    await waitFor(() => expect(panel.contains(document.activeElement)).toBe(true))
    await act(async () => void fireEvent.keyDown(panel, { key: 'Escape' }))
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('link', { name: 'lin' })))
  })

  test('group and project dialogs restore focus on Escape and after deleting a group', async () => {
    await open('/team')
    await screen.findByRole('heading', { level: 2, name: 'lab' })

    const newBtn = button('新建分组')
    newBtn.focus()
    fireEvent.click(newBtn)
    const newDlg = await screen.findByRole('dialog', { name: '新建分组' })
    fireEvent.keyDown(newDlg, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新建分组' })).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(newBtn))

    const editBtn = button('编辑名称与说明')
    editBtn.focus()
    fireEvent.click(editBtn)
    const editDlg = await screen.findByRole('dialog', { name: '编辑分组' })
    fireEvent.keyDown(editDlg, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '编辑分组' })).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(editBtn))

    const delBtn = button('删除分组 lab')
    delBtn.focus()
    fireEvent.click(delBtn)
    const delDlg = await screen.findByRole('alertdialog')
    fireEvent.keyDown(delDlg, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(delBtn))

    delBtn.focus()
    fireEvent.click(delBtn)
    const delConfirm = await screen.findByRole('alertdialog')
    fireEvent.click(within(delConfirm).getByRole('button', { name: '删除分组' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(newBtn))

    await open('/team?tab=projects&project=beta')
    const panel = await sheet('beta')
    const delProjBtn = button('删除项目', panel)
    delProjBtn.focus()
    fireEvent.click(delProjBtn)
    const delProjDlg = await screen.findByRole('alertdialog')
    fireEvent.keyDown(delProjDlg, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(delProjBtn))
  })
})
