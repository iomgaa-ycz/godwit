import i18n from '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { changeKeyAccess, createKey, createMyKey, deriveKey, deriveMyKey, narrowMyKey, useTeamWrite, type KeyAccessFields } from '../../data'
import type { AdminApi } from '../../data/api'
import { injectBackend } from '../../data/backend'
import type { IssuedKey, IssuedMyKey } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { ADMIN_ID, MEMBER_ID } from '../../mock/contract/team'
import { createWorld } from '../../mock/contract/world'
import { TooltipProvider } from '../ui/tooltip'
import { KeyAccessForm, KeyDisableDialog, KeyRotateDialog, KeyScopeSummary, KeySecretCard, KeyTreeList, keyTree, type KeyChoices, type KeyFormTarget, type KeyItem, type KeyWriteState } from './index'

let world: ReturnType<typeof createWorld>
const inject = (over: Partial<AdminApi> = {}) => injectBackend({ ...fake, ...world, ...over })
beforeEach(() => {
  world = createWorld({ me: MEMBER_ID })
  inject()
})
afterEach(async () => {
  cleanup()
  injectBackend(null)
  if (i18n.language !== 'zh-CN') await act(async () => void (await i18n.changeLanguage('zh-CN')))
})

const show = (node: ReactNode) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TooltipProvider>{node}</TooltipProvider>
    </QueryClientProvider>,
  )
const teamKeys = async (): Promise<KeyItem[]> => (await world.teamKeys({ include_archived: true })).keys
const teamKey = (id: string): Promise<KeyItem> => world.teamKey(id)
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }))
const LOCK = '仅限当前浏览器登录会话'
const IDLE: KeyWriteState = { pending: false, error: null, failure: null, cls: null }
const failure = (error: string, status = 409): KeyWriteState => ({ pending: false, error, failure: { code: error, status }, cls: 'N' })

describe('the one-time card', () => {
  test('shows the plaintext in Mono with the warning, takes focus and can be copied', () => {
    show(<KeySecretCard name="ci" secret="gwk_example" onDismiss={() => {}} />)
    const card = screen.getByRole('group', { name: '“ci”已创建' })
    expect(document.activeElement).toBe(card)
    expect(within(card).getByText('gwk_example').className).toContain('mono')
    expect(card.textContent).toContain('关闭后无法再次查看完整明文，请立即妥善保存')
    expect(within(card).getByRole('button', { name: '复制 Key' })).toBeTruthy()
  })

  test('says the same in English', async () => {
    await act(async () => void (await i18n.changeLanguage('en')))
    show(<KeySecretCard rotated name="ci" secret="gwk_example" onDismiss={() => {}} />)
    expect(screen.getByRole('group', { name: '“ci” rotated' }).textContent).toContain('cannot be shown again')
  })

  test('dismissing it leaves the plaintext neither on the page nor in the write that got it', async () => {
    let held: unknown = null
    function Page() {
      const [run, state, reset] = useTeamWrite<Parameters<typeof createMyKey>, IssuedMyKey>('my_key', createMyKey)
      held = state.result
      return state.result ? <KeySecretCard name={state.result.item.name} secret={state.result.key} onDismiss={reset} /> : <button onClick={() => void run({ name: 'n', bound_project: 'beta' })}>go</button>
    }
    show(<Page />)
    press('go')
    await screen.findByText(/^gwk_/)
    press('我已保存，关闭')
    expect(document.body.textContent).not.toContain('gwk_')
    expect(held).toBeNull()
  })
})

describe('the tree', () => {
  const rows = () => screen.queryAllByRole('button').map((b) => b.querySelector('.keytree__name')?.textContent)
  const rowOf = (name: string) => screen.getAllByRole('button').find((b) => b.querySelector('.keytree__name')?.textContent === name) as HTMLElement

  test('puts a derived key under its own, one level down, and one whose parent is not listed by itself', async () => {
    const keys = await teamKeys()
    expect(keyTree(keys).find((b) => b.key.id === 'key_lin_main')?.children.map((c) => c.id)).toEqual(['key_lin_ci'])
    show(<KeyTreeList keys={keys} selected={null} onSelect={() => {}} />)
    expect(rowOf('nightly').closest('.keytree__child')).not.toBeNull()
    expect(rowOf('nightly').textContent).toContain('workstation 的子 Key')
    expect(rowOf('workstation').closest('.keytree__child')).toBeNull()
    cleanup()
    show(<KeyTreeList keys={keys.filter((k) => k.id === 'key_lin_ci')} selected={null} onSelect={() => {}} />)
    expect(rowOf('nightly').closest('.keytree__child')).toBeNull()
  })

  test('names the project a key is bound to or how many it may use, its status, and its owner where that is asked for', async () => {
    const keys = await teamKeys()
    const { rerender } = show(<KeyTreeList keys={keys} selected={null} onSelect={() => {}} showOwner />)
    expect(rowOf('nightly').textContent).toContain('beta')
    expect(rowOf('workstation').textContent).toContain('2 个项目')
    expect(rowOf('demo').textContent).toContain('已过期')
    expect(rowOf('laptop').textContent).toContain('已禁用')
    expect(rowOf('ops').querySelector('.keytree__owner')?.textContent).toBe('admin')
    rerender(
      <QueryClientProvider client={new QueryClient()}>
        <TooltipProvider>
          <KeyTreeList keys={keys} selected={null} onSelect={() => {}} />
        </TooltipProvider>
      </QueryClientProvider>,
    )
    expect(document.querySelector('.keytree__owner')).toBeNull()
  })

  test('marks the chosen key and tells which one was pressed', async () => {
    const onSelect = vi.fn()
    show(<KeyTreeList keys={await teamKeys()} selected="key_lin_ci" onSelect={onSelect} />)
    expect(document.querySelectorAll('[aria-current="true"]')).toHaveLength(1)
    expect(rowOf('nightly').getAttribute('aria-current')).toBe('true')
    fireEvent.click(rowOf('ops'))
    expect(onSelect).toHaveBeenCalledWith(expect.objectContaining({ id: 'key_adm_ops' }))
  })

  test('draws each share of the requests of the listed keys, and no traffic at all without the counts', async () => {
    const keys = await teamKeys()
    show(<KeyTreeList keys={keys} selected={null} onSelect={() => {}} calls={new Map([['key_lin_main', 1500], ['key_lin_ci', 500], ['someone else', 9000]])} />)
    const fill = (name: string) => (rowOf(name).querySelector('.keytree__fill') as HTMLElement).style.width
    expect([fill('workstation'), fill('nightly'), fill('ops')]).toEqual(['75%', '25%', '0%'])
    const calls = rowOf('workstation').querySelector('.keytree__calls') as HTMLElement
    expect(calls.textContent).toBe('1,500 次请求')
    expect(calls.className).toContain('tnum')
    expect(calls.className).not.toContain('mono')
    cleanup()
    show(<KeyTreeList keys={keys} selected={null} onSelect={() => {}} calls={new Map()} />)
    expect(fill('workstation')).toBe('0%')
    cleanup()
    show(<KeyTreeList keys={keys} selected={null} onSelect={() => {}} />)
    expect(document.querySelector('.keytree__use')).toBeNull()
  })

  test('a search finds by name, owner and project, and a derived key keeps the one above it', async () => {
    show(<KeyTreeList keys={await teamKeys()} selected={null} onSelect={() => {}} showOwner />)
    const search = screen.getByRole('searchbox')
    fireEvent.change(search, { target: { value: 'NIGHT' } })
    expect(rows()).toEqual(['workstation', 'nightly'])
    fireEvent.change(search, { target: { value: 'admin' } })
    expect(rows()).toEqual(['ops'])
    fireEvent.change(search, { target: { value: 'lab/eval' } })
    expect(rows()).toEqual(expect.arrayContaining(['workstation', 'demo']))
    fireEvent.change(search, { target: { value: 'nothing like it' } })
    expect(document.body.textContent).toContain('没有匹配“nothing like it”的 Key')
  })

  test('archived keys are asked for by the page; without a handler there is no switch', async () => {
    const onArchivedChange = vi.fn()
    show(<KeyTreeList keys={[]} selected={null} onSelect={() => {}} archived={false} onArchivedChange={onArchivedChange} />)
    fireEvent.click(screen.getByRole('checkbox', { name: '包含已归档' }))
    expect(onArchivedChange).toHaveBeenCalledWith(true)
    expect(document.body.textContent).toContain('还没有 Key')
    cleanup()
    show(<KeyTreeList keys={[]} selected={null} onSelect={() => {}} />)
    expect(screen.queryByRole('checkbox')).toBeNull()
  })
})

const CHOICES: KeyChoices = {
  projects: ['~lin', 'beta', 'lab/eval'],
  models: ['deepseek-v4-pro', 'glm-5.3'],
  source_tags: ['cn', 'shared'],
  accounts: [{ id: 'glm-main', source_tags: ['cn', 'shared'] }, { id: 'custom-a', source_tags: [] }],
}
type Sent = (access: KeyAccessFields, name: string) => void
const form = (target: KeyFormTarget, onSubmit: Sent = () => {}, more: { state?: KeyWriteState; project?: string; complete?: boolean; children?: ReactNode; choices?: KeyChoices } = {}) => (
  <KeyAccessForm {...target} choices={CHOICES} state={IDLE} onSubmit={onSubmit} onCancel={() => {}} {...more} />
)
const pick = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const choose = (group: string, option: string) => fireEvent.click(within(screen.getByRole('radiogroup', { name: group })).getByRole('radio', { name: option }))
const tick = (name: string | RegExp) => fireEvent.click(screen.getByRole('checkbox', { name }))
const values = (label: string) => [...(screen.getByLabelText(label) as HTMLSelectElement).options].map((o) => o.value)
const send = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name })
const TITLE = { create: '新建 Key', derive: '派生子 Key', adjust: '调整权限', narrow: '收窄权限' }

describe('the access form', () => {
  test('every mode is marked as the browser session’s', async () => {
    const base = await teamKey('key_lin_main')
    const targets: KeyFormTarget[] = [{ mode: 'create', scope: 'admin' }, { mode: 'derive', scope: 'member', base }, { mode: 'adjust', scope: 'admin', base }, { mode: 'narrow', scope: 'member', base }]
    for (const target of targets) {
      show(form(target))
      const it = screen.getByRole('form', { name: TITLE[target.mode] })
      expect(it.textContent, target.mode).toContain(LOCK)
      expect(it.querySelector('.acct-lock svg'), target.mode).not.toBeNull()
      cleanup()
    }
  })

  test('a new key bound to one project: nothing can be sent before it has a name and the project', async () => {
    const onSubmit = vi.fn<Sent>()
    show(form({ mode: 'create', scope: 'member' }, onSubmit))
    expect(send('创建 Key').disabled).toBe(true)
    pick('名称', '  ci  ')
    expect(send('创建 Key').disabled).toBe(true)
    pick('项目', 'beta')
    fireEvent.submit(screen.getByRole('form'))
    expect(onSubmit).toHaveBeenCalledWith({ bound_project: 'beta' }, 'ci')
    const { item, key } = await createMyKey({ name: 'ci', ...onSubmit.mock.calls[0]?.[0] })
    expect([item.bound_project, item.no_project, key.startsWith('gwk_')]).toEqual(['beta', null, true])
  })

  test('a new key for several projects, with limits, is one the gateway takes', async () => {
    const onSubmit = vi.fn<Sent>()
    show(form({ mode: 'create', scope: 'admin' }, onSubmit))
    pick('名称', 'agents')
    choose('项目方式', '可报多个项目')
    expect(document.body.textContent).toContain('至少选一个项目')
    tick('beta')
    pick('调用没报项目时', 'personal')
    choose('模型限制', '只允许选中的')
    expect(send('创建 Key').disabled).toBe(true)
    tick('glm-5.3')
    choose('账号来源限制', '只允许选中的')
    tick('cn')
    tick('custom-a')
    pick('允许的来源 IP', '10.0.0.0/8\n::1')
    press('创建 Key')
    const [access, name] = onSubmit.mock.calls[0] ?? []
    expect([name, access]).toEqual(['agents', { projects: ['beta'], no_project: 'personal', model_access: { models: ['glm-5.3'] }, source_access: { source_tags: ['cn'], accounts: ['custom-a'] }, allowed_cidrs: ['10.0.0.0/8', '::1'] }])
    expect((await createKey({ owner_id: MEMBER_ID, name: 'agents', ...access })).item).toMatchObject({ projects: ['beta'], no_project: 'personal' })
  })

  test('switching a limit off again sends none', () => {
    const onSubmit = vi.fn<Sent>()
    show(form({ mode: 'create', scope: 'admin' }, onSubmit, { project: 'beta' }))
    pick('名称', 'x')
    choose('模型限制', '只允许选中的')
    tick('glm-5.3')
    choose('模型限制', '不另设限')
    press('创建 Key')
    expect(onSubmit).toHaveBeenCalledWith({ bound_project: 'beta' }, 'x')
  })

  test('the page’s own field holds the form back until it is filled', () => {
    show(form({ mode: 'create', scope: 'admin' }, undefined, { project: 'beta', complete: false, children: <label>归属人<input /></label> }))
    pick('名称', 'x')
    expect(screen.getByLabelText('归属人')).toBeTruthy()
    expect(send('创建 Key').disabled).toBe(true)
  })

  test('a derived key is offered no more than the key above it and may take its limits as they are', async () => {
    const base: KeyItem = { ...(await teamKey('key_lin_main')), model_access: { all: false, models: ['glm-5.3'] } }
    const onSubmit = vi.fn<Sent>()
    show(form({ mode: 'derive', scope: 'member', base: { ...base, projects: ['beta'] } }, onSubmit))
    expect(document.body.textContent).toContain('workstation')
    expect(values('项目')).toEqual(['', '~lin', 'beta'])
    expect(within(screen.getByRole('radiogroup', { name: '模型限制' })).getByRole('radio', { name: '同上级 Key' })).toBeTruthy()
    choose('模型限制', '只允许选中的')
    expect(screen.queryByRole('checkbox', { name: 'deepseek-v4-pro' })).toBeNull()
    tick('glm-5.3')
    pick('名称', 'child')
    pick('项目', 'beta')
    press('派生子 Key')
    const [access, name] = onSubmit.mock.calls[0] as [KeyAccessFields, string]
    expect((await deriveMyKey({ parent_id: base.id, name, ...access })).item).toMatchObject({ parent_id: base.id, bound_project: 'beta', model_access: { models: ['glm-5.3'] } })
  })

  test('below a key bound to one project there is nothing to choose about the project', async () => {
    const onSubmit = vi.fn<Sent>()
    const base = await teamKey('key_adm_ops')
    await world.grantProjectMember({ user_id: base.owner_id, project: 'beta' })
    show(form({ mode: 'derive', scope: 'admin', base }, onSubmit))
    expect(screen.queryByRole('radio', { name: '可报多个项目' })).toBeNull()
    expect(values('项目')).toEqual(['beta'])
    pick('名称', 'child')
    press('派生子 Key')
    expect(base.owner_id).toBe(ADMIN_ID)
    expect((await deriveKey({ parent_id: base.id, name: 'child', ...onSubmit.mock.calls[0]?.[0] })).item.bound_project).toBe('beta')
  })

  test.each<['adjust' | 'narrow', 'key_lin_main' | 'key_lin_ci']>([['adjust', 'key_lin_main'], ['adjust', 'key_lin_ci'], ['narrow', 'key_lin_main'], ['narrow', 'key_lin_ci']])('%s: %s keeps its kind, has no name to change, and sends nothing while nothing changed', async (mode, id) => {
    const base = await teamKey(id)
    show(form(mode === 'adjust' ? { mode, scope: 'admin', base } : { mode, scope: 'member', base }))
    expect(screen.queryByRole('radio', { name: '可报多个项目' })).toBeNull()
    expect(document.body.textContent).toContain(base.bound_project === null ? '不能改成绑定单个项目' : '不能改成多项目')
    expect(screen.queryByLabelText('名称')).toBeNull()
    expect(send('保存').disabled).toBe(true)
  })

  test('an administrator may widen a key', async () => {
    const onSubmit = vi.fn<Sent>()
    const base = await teamKey('key_lin_ci')
    show(form({ mode: 'adjust', scope: 'admin', base, parent: await teamKey('key_lin_main') }, onSubmit))
    pick('项目', 'lab/eval')
    choose('模型限制', '同上级 Key')
    press('保存')
    expect(onSubmit).toHaveBeenCalledWith({ bound_project: 'lab/eval', model_access: null }, 'nightly')
    expect(await changeKeyAccess({ id: base.id, ...onSubmit.mock.calls[0]?.[0] })).toMatchObject({ bound_project: 'lab/eval', model_access: null })
  })

  test('a member can only take away: limits stay, the project stays, the end comes no later', async () => {
    const base: KeyItem = { ...(await teamKey('key_lin_ci')), expires_at: '2126-01-01T00:00:00.000Z', allowed_cidrs: ['10.0.0.0/8'] }
    show(form({ mode: 'narrow', scope: 'member', base }))
    expect(document.body.textContent).toContain('只能去掉现有权限，不能增加')
    expect(screen.queryByRole('radio')).toBeNull()
    expect((screen.getByLabelText('项目') as HTMLSelectElement).disabled).toBe(true)
    expect(screen.queryByRole('checkbox', { name: 'deepseek-v4-pro' })).toBeNull()
    expect(values('有效期')).toEqual(['keep', '30', '90', '365', 'custom'])
    pick('有效期', 'custom')
    pick('到期时刻', '2127-01-01T00:00')
    expect(screen.getByRole('alert').textContent).toContain('不能晚于现有的到期时刻')
    pick('有效期', 'keep')
    pick('允许的来源 IP', '11.0.0.1')
    expect(screen.getByRole('alert').textContent).toContain('超出了现有的 IP 范围')
    expect(send('保存').disabled).toBe(true)
  })

  test('what a member narrowed is what the gateway keeps', async () => {
    const onSubmit = vi.fn<Sent>()
    const base = await teamKey('key_lin_main')
    show(form({ mode: 'narrow', scope: 'member', base }, onSubmit))
    tick('lab/eval')
    pick('调用没报项目时', 'reject')
    expect(values('调用没报项目时')).toEqual(['reject', 'personal'])
    press('保存')
    expect(onSubmit).toHaveBeenCalledWith({ projects: ['beta'], no_project: 'reject' }, 'workstation')
    expect(await narrowMyKey({ id: base.id, projects: ['beta'], no_project: 'reject' })).toMatchObject({ projects: ['beta'], no_project: 'reject' })
  })

  test('what the owner has lost since is still listed, and said to be lost', async () => {
    show(form({ mode: 'adjust', scope: 'admin', base: await teamKey('key_lin_main') }, undefined, { choices: { ...CHOICES, projects: ['beta'] } }))
    expect(screen.getByRole('checkbox', { name: /lab\/eval/ }).closest('label')?.textContent).toContain('已不在授权范围内')
    expect(screen.getByRole('checkbox', { name: 'beta' }).closest('label')?.textContent).not.toContain('已不在授权范围内')
  })

  test.each<[string, KeyWriteState, string]>([
    ['a limit reached', failure('key_limit_exceeded'), '数量已到上限'],
    ['a scope refused', failure('invalid_scope', 400), '超出了可用范围'],
    ['a name taken', failure('name_conflict'), '已有同名的 Key'],
    ['a management token', failure('browser_session_required', 403), LOCK],
    ['no answer', { ...failure('network_error', 0), cls: 'U' }, 'Key 可能已经建好'],
  ])('%s is told in words, never as a code', (_what, state, words) => {
    show(form({ mode: 'create', scope: 'admin' }, undefined, { state }))
    expect(screen.getByRole('alert').textContent).toContain(words)
    expect(document.body.textContent).not.toContain(state.error)
  })

  test('another key is another form', async () => {
    const [a, b] = [await teamKey('key_lin_ci'), await teamKey('key_adm_ops')]
    function Page() {
      const [base, setBase] = useState(a)
      return (
        <>
          <button onClick={() => setBase(b)}>other</button>
          {form({ mode: 'adjust', scope: 'admin', base })}
        </>
      )
    }
    show(<Page />)
    pick('允许的来源 IP', '10.0.0.1')
    press('other')
    expect((screen.getByLabelText('允许的来源 IP') as HTMLTextAreaElement).value).toBe('')
  })

  test('a long list can be filtered and keeps what was ticked', () => {
    const onSubmit = vi.fn<Sent>()
    show(form({ mode: 'create', scope: 'admin' }, onSubmit, { project: 'beta', choices: { ...CHOICES, models: Array.from({ length: 12 }, (_, i) => `m-${i}`) } }))
    pick('名称', 'x')
    choose('模型限制', '只允许选中的')
    tick('m-3')
    fireEvent.change(screen.getByRole('searchbox', { name: '筛选 模型' }), { target: { value: 'm-11' } })
    expect(screen.queryByRole('checkbox', { name: 'm-3' })).toBeNull()
    tick('m-11')
    press('创建 Key')
    expect(onSubmit.mock.calls[0]?.[0].model_access).toEqual({ models: ['m-3', 'm-11'] })
  })
})

describe('disabling', () => {
  test('says that it is for good and takes the derived keys along, and is not marked as the browser’s alone', async () => {
    const [onClose, onDisabled] = [vi.fn(), vi.fn()]
    show(<KeyDisableDialog scope="admin" target={await teamKey('key_lin_main')} activeChildren={1} onClose={onClose} onDisabled={onDisabled} />)
    const dialog = screen.getByRole('alertdialog')
    expect(dialog.textContent).toContain('不能恢复')
    expect(dialog.textContent).toContain('1 把子 Key 会一并禁用')
    expect(dialog.textContent).not.toContain(LOCK)
    expect(dialog.querySelector('.acct-lock')).toBeNull()
    press('禁用')
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    expect(onDisabled).toHaveBeenCalledWith('key_lin_main')
    expect((await teamKey('key_lin_ci')).status).toBe('disabled')
  })

  test('goes over the route of whoever asks', async () => {
    const [disableKey, disableMyKey] = [vi.fn(world.disableKey), vi.fn(world.disableMyKey)]
    inject({ disableKey, disableMyKey })
    show(<KeyDisableDialog scope="member" target={await teamKey('key_lin_ci')} onClose={() => {}} />)
    press('禁用')
    await waitFor(() => expect(disableMyKey).toHaveBeenCalledTimes(1))
    expect(disableKey).not.toHaveBeenCalled()
  })

  test('a failure stays in the dialog', async () => {
    const onClose = vi.fn()
    inject({ disableKey: async () => Promise.reject({ code: 'not_found', status: 404 }) })
    show(<KeyDisableDialog scope="admin" target={await teamKey('key_lin_ci')} onClose={onClose} />)
    press('禁用')
    expect((await screen.findByRole('alert')).textContent).toContain('这把 Key 已经不在了')
    expect(onClose).not.toHaveBeenCalled()
  })
})

describe('rotating', () => {
  test('asks first, marked as the browser’s alone, then shows the new plaintext once and forgets it', async () => {
    const target = await teamKey('key_lin_main')
    function Page() {
      const [open, setOpen] = useState(true)
      return (
        <>
          <button onClick={() => setOpen(true)}>again</button>
          <KeyRotateDialog scope="member" target={open ? target : null} onClose={() => setOpen(false)} />
        </>
      )
    }
    show(<Page />)
    const dialog = screen.getByRole('alertdialog')
    expect(dialog.textContent).toContain(LOCK)
    expect(dialog.textContent).toContain('旧明文立刻失效')
    press('轮换')
    const card = await screen.findByRole('group', { name: '“workstation”已轮换' })
    expect(card.textContent).toContain('gwk_')
    expect(screen.queryByRole('alertdialog')).toBeNull()
    await waitFor(() => expect(card.closest('[role="dialog"]')?.contains(document.activeElement)).toBe(true))
    press('我已保存，关闭')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(document.body.textContent).not.toContain('gwk_')
    press('again')
    expect((await screen.findByRole('alertdialog')).textContent).not.toContain('gwk_')
  })

  test('a failure stays in the question, and another key does not inherit it', async () => {
    inject({ rotateKey: async (): Promise<IssuedKey> => Promise.reject({ code: 'key_not_active', status: 409 }) })
    const [a, b] = [await teamKey('key_lin_ci'), await teamKey('key_adm_ops')]
    const wrap = (target: KeyItem) => (
      <QueryClientProvider client={client}>
        <KeyRotateDialog scope="admin" target={target} onClose={() => {}} />
      </QueryClientProvider>
    )
    const client = new QueryClient()
    const { rerender } = render(wrap(a))
    press('轮换')
    expect((await screen.findByRole('alert')).textContent).toContain('这把 Key 已失效')
    rerender(wrap(b))
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('the access of a key', () => {
  const row = (name: string) => screen.getByRole('rowheader', { name }).closest('tr') as HTMLElement

  test('a key by itself: each limit, and the words for none', async () => {
    show(<KeyScopeSummary item={await teamKey('key_lin_main')} />)
    expect(row('项目').textContent).toContain('beta')
    expect(row('没报项目时').textContent).toContain('记到个人项目')
    expect(row('模型').textContent).toContain('不另设限')
    expect(row('来源 IP').textContent).toContain('不限')
    expect(row('到期').textContent).toContain('永不过期')
    expect(screen.queryByRole('columnheader')).toBeNull()
    expect(document.querySelector('.capsules')).toBeNull()
  })

  test('beside the key above it: what was left out is struck through and counted', async () => {
    const parent: KeyItem = { ...(await teamKey('key_lin_main')), model_access: { all: false, models: ['glm-5.3', 'deepseek-v4-pro'] } }
    show(<KeyScopeSummary item={await teamKey('key_lin_ci')} parent={parent} />)
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['本 Key', '上级 Key workstation'])
    expect([...row('项目').querySelectorAll('s')].map((s) => s.textContent)).toEqual(['lab/eval'])
    expect([...row('模型').querySelectorAll('s')].map((s) => s.textContent)).toEqual(['deepseek-v4-pro'])
    expect(row('模型').textContent).toContain('比上级少 1 项')
    expect(row('模型').textContent).toContain('上级允许，本 Key 不允许')
    expect(row('没报项目时').textContent).toContain('已绑定')
  })

  test('an entry the key above has lost does nothing, and is said to', async () => {
    const parent: KeyItem = { ...(await teamKey('key_lin_main')), model_access: { all: false, models: ['deepseek-v4-pro'] } }
    show(<KeyScopeSummary item={await teamKey('key_lin_ci')} parent={parent} />)
    expect(row('模型').textContent).toContain('上级已不允许，不生效')
  })

  test('lost grants are told quietly', async () => {
    show(<KeyScopeSummary item={(await world.myKeys({ include_archived: true })).keys.find((k) => k.has_revoked_entries) as KeyItem} />)
    const notice = screen.getByText('部分原有授权已失效，未在这里列出')
    expect(notice.getAttribute('role')).toBeNull()
  })

  test('the accounts within reach are drawn where the page may see them', async () => {
    const { accounts } = await world.accounts()
    show(<KeyScopeSummary item={await teamKey('key_lin_ci')} parent={await teamKey('key_lin_main')} accounts={accounts} />)
    const drawn = [...document.querySelectorAll('.capsule')].map((c) => c.getAttribute('aria-label')?.split(' ')[0]).sort()
    expect(drawn).toEqual(accounts.filter((a) => a.source_tags.includes('cn')).map((a) => a.id).sort())
    expect(drawn.length).toBeGreaterThan(0)
    cleanup()
    show(<KeyScopeSummary item={await teamKey('key_lin_ci')} parent={await teamKey('key_lin_main')} accounts={accounts} ownerAccounts={new Set(['glm-main', 'codex-a'])} />)
    expect([...document.querySelectorAll('.capsule')].map((c) => c.getAttribute('aria-label')?.split(' ')[0])).toEqual(['glm-main'])
  })

  test('a name in other letters than ASCII is not set in Mono, struck through or not', async () => {
    const tags = (source_tags: string[]) => ({ all: false, source_tags, accounts: [] })
    show(<KeyScopeSummary item={{ ...(await teamKey('key_lin_ci')), source_access: tags(['国内', 'cn']) }} parent={{ ...(await teamKey('key_lin_main')), source_access: tags(['国内', 'cn', '中转']) }} />)
    const chips = [...row('账号来源').querySelectorAll('td:first-of-type .chip')]
    expect(chips.map((c) => [(c.querySelector('s') ?? c).textContent, c.classList.contains('mono')])).toEqual([['国内', false], ['cn', true], ['中转', false]])
  })
})
