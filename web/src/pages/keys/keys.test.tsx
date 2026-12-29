import i18n from '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import type { AdminApi } from '../../data/api'
import type { CallRow, TeamKey } from '../../data'
import { asked, comeBack, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, search, settled, TEAM_ADMIN_CAPABILITIES, where } from '../../mock/harness'
import { createWorld } from '../../mock/contract/world'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  await act(() => i18n.changeLanguage('zh-CN'))
})

const LOCK = '仅限当前浏览器登录会话'
const LEDGER_OFF = { ...TEAM_ADMIN_CAPABILITIES, features: { ...TEAM_ADMIN_CAPABILITIES.features, ledger: false, events: false } }
const world = (): AdminApi => createWorld({ me: 'usr_dev' }) as AdminApi

/** The calls of the sample world, under the IDs of the team's own keys. */
const SAMPLE: Record<string, string> = { key_lin_main: 'team-a', key_lin_ci: 'team-b' }
function ledgerOf(api: AdminApi): Partial<AdminApi> {
  const named = Object.fromEntries(Object.entries(SAMPLE).map(([id, key]) => [key, id]))
  return {
    callsStats: async (q) => {
      const answer = await api.callsStats(q.key_id === undefined ? q : { ...q, key_id: SAMPLE[q.key_id] ?? 'nobody' })
      return answer.groups === undefined ? answer : { ...answer, groups: answer.groups.map((g) => ({ ...g, key: g.key === null ? null : (named[g.key] ?? g.key) })) }
    },
    calls: (q) => api.calls(q.key_id === undefined ? q : { ...q, key_id: SAMPLE[q.key_id] ?? 'nobody' }),
  }
}
async function open(path = '/keys', over: Partial<AdminApi> = {}, caps = TEAM_ADMIN_CAPABILITIES) {
  await mountApp(path, { ...ledgerOf(world()), ...over }, caps)
  await screen.findByRole('heading', { level: 1, name: 'API Keys' })
  await settled()
}

const inspector = () => screen.getByRole('region', { name: 'Key 详情' })
const tree = () => screen.getByRole('list', { name: 'Key 列表' })
const names = () => [...tree().querySelectorAll('.keytree__name')].map((n) => n.textContent)
const rowOf = (name: string) => [...tree().querySelectorAll('.keytree__name')].find((n) => n.textContent === name)?.closest('button') as HTMLButtonElement
const pick = async (name: string) => {
  fireEvent.click(rowOf(name))
  await within(inspector()).findByRole('heading', { level: 2, name })
  await settled()
}
const press = (name: string) => fireEvent.click(within(inspector()).getByRole('button', { name }))
const fact = (label: string) => within(inspector()).getAllByText(label, { selector: 'dt' })[0]?.nextElementSibling as HTMLElement
const secretCard = () => screen.queryByRole('group', { name: /已创建$/ })

test('without the permission or the team the page says so and asks for no key', async () => {
  for (const caps of [MEMBER_CAPABILITIES, { ...TEAM_ADMIN_CAPABILITIES, features: { ...TEAM_ADMIN_CAPABILITIES.features, team: false } }]) {
    await mountApp('/keys', {}, caps)
    await waitFor(() => expect(document.body.textContent).not.toContain('正在读取'))
    expect(screen.queryByRole('list', { name: 'Key 列表' })).toBeNull()
    expect([asked.teamKeys, asked.teamKey, asked.teamUsers]).toEqual([undefined, undefined, undefined])
    await leaveApp()
  }
})

test('the first key is chosen on opening, and a derived key hangs under its parent', async () => {
  await open()
  const child = rowOf('nightly').closest('.keytree__child')
  expect(child?.parentElement?.closest('li')?.querySelector('.keytree__name')?.textContent).toBe('workstation')
  await waitFor(() => expect(search().key).toBeTruthy())
  expect(names()[0]).toBe(within(inspector()).getByRole('heading', { level: 2 }).textContent)
  expect(tree().querySelectorAll('[aria-current="true"]')).toHaveLength(1)
})

test('the strip counts the keys that work, points to the read-only ones and ranks the traffic', async () => {
  await open()
  const strip = within(screen.getByRole('region', { name: 'Key 总览' }))
  expect(strip.getByText('活跃 Key').nextElementSibling?.textContent).toBe('3')
  expect(strip.getByText('主 Key 2 · 子 Key 1')).toBeTruthy()
  expect(strip.getByText(/存储 3 · 配置文件 2/)).toBeTruthy()
  expect(strip.getByRole('link', { name: '查看只读 Key' }).getAttribute('href')).toContain('section=keys')
  expect(strip.getByText('7 天请求占比')).toBeTruthy()
  expect(strip.getByText('workstation')).toBeTruthy()
  expect(queries('callsStats')).toContainEqual({ dimension: 'key_id', period: '7d' })
})

test('the owner and the archive filters are read from the address and written to it', async () => {
  await open('/keys?owner=usr_dev')
  expect(names()).toEqual(['ops'])
  expect(queries('teamKeys')[0]).toMatchObject({ owner: 'usr_dev' })
  fireEvent.change(screen.getByRole('combobox', { name: '归属人' }), { target: { value: 'usr_lin' } })
  await waitFor(() => expect(names()).toContain('workstation'))
  expect(search()).toMatchObject({ owner: 'usr_lin' })
  await waitFor(() => expect(search().key).not.toBe('key_adm_ops'))
  expect(names()).not.toContain('laptop')
  fireEvent.click(screen.getByRole('checkbox', { name: '包含已归档' }))
  await waitFor(() => expect(names()).toContain('laptop'))
  expect(search()).toMatchObject({ owner: 'usr_lin', include_archived: true })
  await pick('laptop')
  expect(within(inspector()).getByText('这把 Key 已禁用并归档，不能恢复。')).toBeTruthy()
  expect(within(inspector()).queryByRole('group', { name: 'Key 操作' })).toBeNull()
  expect(fact('归档时间').textContent).toMatch(/^2026/)
})

test('a root key counts its active derived keys, a derived one leads back to its parent', async () => {
  await open('/keys?key=key_lin_main')
  expect(fact('活跃子 Key').textContent).toBe('1 / 16')
  expect(within(inspector()).getAllByText(/^到期/)).toHaveLength(1)
  expect(fact('归属人').querySelector('a')?.getAttribute('href')).toMatch(/\/team\?tab=members&user=usr_lin$/)
  expect(within(inspector()).getByRole('button', { name: '复制 Key ID' })).toBeTruthy()
  await pick('nightly')
  expect(within(inspector()).queryByText('活跃子 Key')).toBeNull()
  expect((within(inspector()).getByRole('button', { name: '派生子 Key' }) as HTMLButtonElement).disabled).toBe(true)
  expect(within(inspector()).getByText('子 Key 不能再派生下一层')).toBeTruthy()
  fireEvent.click(fact('上级 Key').querySelector('a') as HTMLAnchorElement)
  await waitFor(() => expect(search().key).toBe('key_lin_main'))
})

test('sixteen active derived keys close the way to another, and say why', async () => {
  const api = world()
  const { keys } = await api.teamKeys({})
  const child = keys.find((k) => k.id === 'key_lin_ci') as TeamKey
  const more = Array.from({ length: 15 }, (_, i): TeamKey => ({ ...child, id: `key_more_${i}`, name: `more-${i}` }))
  const over = { ...child, id: 'key_gone', name: 'gone', status: 'expired' as const }
  await open('/keys?key=key_lin_main', { teamKeys: async () => ({ keys: [...keys, ...more, over] }) })
  expect(fact('活跃子 Key').textContent).toBe('16 / 16')
  const derive = within(inspector()).getByRole('button', { name: '派生子 Key' }) as HTMLButtonElement
  expect(derive.disabled).toBe(true)
  expect(document.getElementById(derive.getAttribute('aria-describedby') ?? '')?.textContent).toContain('已满 16 把')
})

test('an expired key may be adjusted and disabled, not derived from or rotated', async () => {
  await open('/keys?key=key_lin_exp')
  const off = (name: string) => (within(inspector()).getByRole('button', { name }) as HTMLButtonElement).disabled
  expect(['派生子 Key', '轮换', '调整权限', '禁用'].map(off)).toEqual([true, true, false, false])
})

test('the lock stands with creating, deriving, rotating and adjusting, and never with disabling', async () => {
  await open('/keys?key=key_lin_main')
  expect(screen.getByRole('button', { name: '新建 Key' }).parentElement?.textContent).toContain(LOCK)
  const session = within(inspector()).getByRole('group', { name: '派生、轮换与调整权限' })
  expect(within(session).getByText(LOCK)).toBeTruthy()
  expect(within(session).getAllByRole('button').map((b) => b.textContent)).toEqual(['派生子 Key', '轮换', '调整权限'])
  const disable = within(inspector()).getByRole('button', { name: '禁用' })
  expect(session.contains(disable)).toBe(false)
  fireEvent.click(disable)
  expect((await screen.findByRole('alertdialog')).textContent).not.toContain(LOCK)
})

const fillNew = async (name: string, owner: string, project: string) => {
  fireEvent.click(screen.getByRole('button', { name: '新建 Key' }))
  const sheet = await screen.findByRole('dialog', { name: '新建 Key' })
  const form = await within(sheet).findByRole('form', { name: '新建 Key' })
  fireEvent.change(within(form).getByLabelText('名称'), { target: { value: name } })
  const submit = within(form).getByRole('button', { name: '创建 Key' }) as HTMLButtonElement
  expect(submit.disabled).toBe(true)
  fireEvent.change(within(form).getByLabelText('归属人'), { target: { value: owner } })
  const projects = within(form).getByRole('combobox', { name: '项目' })
  expect((within(form).getByLabelText('名称') as HTMLInputElement).value).toBe(name)
  fireEvent.change(projects, { target: { value: project } })
  await waitFor(() => expect(submit.disabled).toBe(false))
  return { sheet, form, submit }
}

test('creating asks whose key it is, selects the new key and shows its plaintext once', async () => {
  await open('/keys?key=key_lin_main')
  const { sheet, form, submit } = await fillNew('batch', 'usr_wei', 'beta')
  expect(sheet.className).toContain('sheet--floating')
  expect(document.querySelector('.dialog-overlay')).toBeNull()
  const offered = [...within(form).getByRole('combobox', { name: '项目' }).querySelectorAll('option')].map((o) => o.value)
  expect(offered).toEqual(expect.arrayContaining(['beta', '~wei']))
  expect(offered).not.toContain('lab/eval')
  fireEvent.click(submit)
  await waitFor(() => expect(secretCard()).toBeTruthy())
  expect(queries('createKey')).toEqual([expect.objectContaining({ owner_id: 'usr_wei', name: 'batch', bound_project: 'beta' })])
  expect(secretCard()?.textContent).toContain('gwk_')
  expect(inspector().contains(secretCard())).toBe(true)
  await within(inspector()).findByRole('heading', { level: 2, name: 'batch' })
  expect(where()).not.toContain('gwk_')
  expect(screen.queryByRole('dialog', { name: '新建 Key' })).toBeNull()
  await waitFor(() => expect(names()).toContain('batch'))

  await pick('ops')
  expect(document.body.textContent).not.toContain('example-only')
  await pick('batch')
  expect(secretCard()).toBeNull()
})

test('dismissing the card drops the plaintext, and so does another key in the address', async () => {
  await open()
  fireEvent.click((await fillNew('one', 'usr_wei', 'beta')).submit)
  await waitFor(() => expect(secretCard()).toBeTruthy())
  await act(() => router.navigate({ to: '/keys', search: { key: 'key_adm_ops' } }))
  await within(inspector()).findByRole('heading', { level: 2, name: 'ops' })
  expect(document.body.textContent).not.toContain('example-only')
  await act(() => router.history.back())
  await within(inspector()).findByRole('heading', { level: 2, name: 'one' })
  expect(secretCard()).toBeNull()

  fireEvent.click((await fillNew('two', 'usr_wei', 'beta')).submit)
  await waitFor(() => expect(secretCard()).toBeTruthy())
  fireEvent.click(within(secretCard() as HTMLElement).getByRole('button', { name: '我已保存，关闭' }))
  expect(document.body.textContent).not.toContain('example-only')
  expect(document.activeElement).toBe(screen.getByRole('button', { name: '新建 Key' }))
})

test('a new key starts with the filtered owner; another owner starts the form over and takes the filter along', async () => {
  await open('/keys?owner=usr_dev')
  fireEvent.click(screen.getByRole('button', { name: '新建 Key' }))
  const form = () => within(screen.getByRole('form', { name: '新建 Key' }))
  await screen.findByRole('form', { name: '新建 Key' })
  expect((form().getByLabelText('归属人') as HTMLSelectElement).value).toBe('usr_dev')
  // An administrator without a membership is offered no shared project.
  expect([...form().getByRole('combobox', { name: '项目' }).querySelectorAll('option')].map((o) => o.value).filter(Boolean)).toEqual(['~admin'])
  fireEvent.change(form().getByRole('combobox', { name: '项目' }), { target: { value: '~admin' } })
  fireEvent.change(form().getByLabelText('归属人'), { target: { value: 'usr_wei' } })
  expect((form().getByRole('combobox', { name: '项目' }) as HTMLSelectElement).value).toBe('')
  fireEvent.change(form().getByLabelText('名称'), { target: { value: 'batch' } })
  fireEvent.change(form().getByRole('combobox', { name: '项目' }), { target: { value: 'beta' } })
  fireEvent.click(form().getByRole('button', { name: '创建 Key' }))
  await waitFor(() => expect(secretCard()).toBeTruthy())
  expect(search().owner).toBeUndefined()
  await waitFor(() => expect(names()).toContain('batch'))
})

test('the owner is walked through by the keyboard: the field stays, keeps the focus, and nothing else that was typed is lost', async () => {
  await open()
  fireEvent.click(screen.getByRole('button', { name: '新建 Key' }))
  const form = within(await screen.findByRole('form', { name: '新建 Key' }))
  const owner = form.getByLabelText('归属人') as HTMLSelectElement
  const name = form.getByLabelText('名称') as HTMLInputElement
  await waitFor(() => expect(document.activeElement).toBe(name))
  fireEvent.change(name, { target: { value: 'ci-runner' } })
  fireEvent.change(form.getByLabelText('有效期'), { target: { value: '90' } })
  owner.focus()
  for (const id of ['usr_dev', 'usr_lin', 'usr_wei', 'usr_lin']) {
    fireEvent.change(owner, { target: { value: id } })
    expect(form.getByLabelText('归属人')).toBe(owner)
    expect(document.activeElement).toBe(owner)
    expect([owner.value, name.value, (form.getByLabelText('有效期') as HTMLSelectElement).value]).toEqual([id, 'ci-runner', '90'])
  }
})

test('an owner disabled while the form is open is nobody any more, and what was ticked for them goes', async () => {
  const api = world()
  let gone = false
  await open('/keys', { teamUsers: async () => ({ users: (await api.teamUsers()).users.map((u) => (gone && u.id === 'usr_lin' ? { ...u, status: 'disabled' as const } : u)) }) })
  const { form, submit } = await fillNew('batch', 'usr_lin', 'beta')
  fireEvent.click(within(within(form).getByRole('radiogroup', { name: /来源限制/ })).getByRole('radio', { name: '只允许选中的' }))
  fireEvent.click(within(form).getByRole('checkbox', { name: 'custom-a' }))
  expect(submit.disabled).toBe(false)
  gone = true
  await comeBack()
  const owner = within(form).getByLabelText('归属人') as HTMLSelectElement
  await waitFor(() => expect(owner.value).toBe(''))
  expect(submit.disabled).toBe(true)
  expect(within(form).queryByRole('checkbox')).toBeNull()
  fireEvent.change(owner, { target: { value: 'usr_wei' } })
  fireEvent.change(within(form).getByRole('combobox', { name: '项目' }), { target: { value: 'beta' } })
  fireEvent.click(submit)
  await waitFor(() => expect(queries('createKey')).toEqual([{ owner_id: 'usr_wei', name: 'batch', bound_project: 'beta' }]))
})

test('what the gateway refused for one owner is not said of the next', async () => {
  await open('/keys', { createKey: async () => Promise.reject({ code: 'key_limit_exceeded', status: 409 }) })
  const { form, submit } = await fillNew('batch', 'usr_wei', 'beta')
  fireEvent.click(submit)
  await within(form).findByRole('alert')
  fireEvent.change(within(form).getByLabelText('归属人'), { target: { value: 'usr_lin' } })
  expect(within(form).queryByRole('alert')).toBeNull()
  fireEvent.change(within(form).getByRole('combobox', { name: '项目' }), { target: { value: 'beta' } })
  fireEvent.click(submit)
  expect(await within(form).findByRole('alert')).toBeTruthy()
})

test('a refusal of the gateway is told in the form, which keeps what was typed', async () => {
  await open('/keys', { createKey: async () => Promise.reject({ code: 'key_limit_exceeded', status: 409 }) })
  const { form, submit } = await fillNew('batch', 'usr_wei', 'beta')
  fireEvent.click(submit)
  expect(await within(form).findByText(/有效 Key 的数量已到上限/)).toBeTruthy()
  expect((within(form).getByLabelText('名称') as HTMLInputElement).value).toBe('batch')
  expect(secretCard()).toBeNull()
})

test('deriving goes below the chosen key and lands on the new one', async () => {
  await open('/keys?key=key_lin_main')
  press('派生子 Key')
  const form = await screen.findByRole('form', { name: '派生子 Key' })
  expect(form.textContent).toContain('workstation')
  fireEvent.change(within(form).getByLabelText('名称'), { target: { value: 'weekly' } })
  fireEvent.change(within(form).getByRole('combobox', { name: '项目' }), { target: { value: 'beta' } })
  const submit = within(form).getByRole('button', { name: '派生子 Key' }) as HTMLButtonElement
  await waitFor(() => expect(submit.disabled).toBe(false))
  fireEvent.click(submit)
  await waitFor(() => expect(secretCard()?.textContent).toContain('gwk_'))
  expect(queries('deriveKey')).toEqual([expect.objectContaining({ parent_id: 'key_lin_main', name: 'weekly' })])
  await waitFor(() => expect(names()).toContain('weekly'))
  expect(fact('上级 Key').textContent).toBe('workstation')
})

test('adjusting sends what changed and the summary follows', async () => {
  await open('/keys?key=key_lin_main')
  press('调整权限')
  const form = await screen.findByRole('form', { name: '调整权限' })
  fireEvent.change(within(form).getByLabelText('允许的来源 IP'), { target: { value: '10.0.0.0/8' } })
  fireEvent.click(within(form).getByRole('button', { name: '保存' }))
  await waitFor(() => expect(screen.queryByRole('form', { name: '调整权限' })).toBeNull())
  expect(queries('changeKeyAccess')).toEqual([{ id: 'key_lin_main', allowed_cidrs: ['10.0.0.0/8'] }])
  expect(await within(inspector()).findByText('10.0.0.0/8')).toBeTruthy()
})

test('rotating asks first and shows the new plaintext; the card of the old one goes', async () => {
  await open()
  const { submit } = await fillNew('batch', 'usr_wei', 'beta')
  fireEvent.click(submit)
  await waitFor(() => expect(secretCard()).toBeTruthy())
  const rotateBtn = within(inspector()).getByRole('button', { name: '轮换' })
  rotateBtn.focus()
  fireEvent.click(rotateBtn)
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: '轮换' }))
  const card = await screen.findByRole('group', { name: '“batch”已轮换' })
  const dialog = await screen.findByRole('dialog', { name: '新的 Key 明文' })
  expect(card.textContent).toContain('gwk_r')
  await waitFor(() => expect(document.querySelectorAll('.keycard')).toHaveLength(1))
  await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true))
  fireEvent.click(within(card).getByRole('button', { name: '我已保存，关闭' }))
  await waitFor(() => expect(document.body.textContent).not.toContain('example-only'))
  await waitFor(() => expect(document.activeElement).toBe(within(inspector()).getByRole('button', { name: '轮换' })))
})

test('disabling warns of the derived keys, then shows the key as archived', async () => {
  // The list answers a moment after the dialog has closed, so the button outlives the dialog and goes only then.
  const api = world()
  let slow = false
  const teamKeys: AdminApi['teamKeys'] = async (q) => {
    if (slow) await new Promise((done) => setTimeout(done, 60))
    return api.teamKeys(q)
  }
  const disableKey: AdminApi['disableKey'] = async (id) => {
    slow = true
    return api.disableKey(id)
  }
  await open('/keys?key=key_lin_main', { ...ledgerOf(api), teamKeys, teamKey: api.teamKey, disableKey })
  press('禁用')
  const ask = await screen.findByRole('alertdialog')
  expect(ask.textContent).toContain('1 把子 Key 会一并禁用')
  fireEvent.click(within(ask).getByRole('button', { name: '禁用' }))
  await waitFor(() => expect(names()).not.toContain('workstation'))
  expect(queries('disableKey')).toHaveLength(1)
  expect(await within(inspector()).findByText('这把 Key 已禁用并归档，不能恢复。')).toBeTruthy()
  // The button that asked is gone; the panel it stood in has the focus.
  expect(document.activeElement).toBe(inspector())
})

test('giving up on disabling leaves the focus on the button that asked, also after a key was disabled', async () => {
  await open('/keys?key=key_lin_ci')
  press('禁用')
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: '禁用' }))
  await waitFor(() => expect(document.activeElement).toBe(inspector()))
  await pick('ops')
  const button = within(inspector()).getByRole('button', { name: '禁用' })
  fireEvent.click(button)
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: '取消' }))
  await waitFor(() => expect(document.activeElement).toBe(button))
})

const hollow = () => [...inspector().querySelectorAll('.keys-out__capsule')].map((c) => c.getAttribute('aria-label'))
const solidOnes = () => [...inspector().querySelectorAll('.keyscope__pool .capsule')].map((c) => c.getAttribute('aria-label')?.split(' ')[0]).sort()

test('the accounts a derived key leaves out are told from those it reaches', async () => {
  await open('/keys?key=key_lin_ci')
  expect(await within(inspector()).findByRole('img', { name: 'deepseek-b：上级 Key 可用，这把 Key 已排除' })).toBeTruthy()
  expect(within(inspector()).queryByRole('img', { name: /^glm-main：/ })).toBeNull()
  expect(hollow()).toContain('codex-a：不在权限范围内')
})

test('an account the owner cannot reach is out of scope, although the key sets no limit', async () => {
  await open('/keys?key=key_lin_main')
  await waitFor(() => expect(hollow()).toContain('codex-a：不在权限范围内'))
  expect(hollow().every((word) => word?.endsWith('：不在权限范围内'))).toBe(true)
  expect(solidOnes()).toEqual(['custom-a', 'deepseek-b', 'glm-main', 'glm-spare', 'minimax-a'])
  await pick('ops')
  await waitFor(() => expect(hollow()).toEqual([]))
  expect(solidOnes()).toContain('codex-a')
})

test('until the reach of the owner is read no account is drawn, and a failed read is told', async () => {
  await open('/keys?key=key_lin_main', { teamGroups: async () => Promise.reject({ code: 'internal', status: 500 }) })
  expect(inspector().querySelector('.capsule')).toBeNull()
  expect(inspector().querySelector('.keys-part .empty-line')).toBeTruthy()
})

test('until the key above is read, what a derived key reaches is not drawn, and a failed read can be tried again', async () => {
  const api = world()
  const { keys } = await api.teamKeys({})
  const parent = keys.find((k) => k.id === 'key_lin_main') as TeamKey
  const main_ = { ...parent, source_access: { all: false, source_tags: ['cn'], accounts: [] } }
  const child = { ...(keys.find((k) => k.id === 'key_lin_ci') as TeamKey), source_access: null }
  let answer = async (): Promise<TeamKey> => new Promise(() => {})
  const teamKey = async (id: string) => (id === parent.id ? answer() : child)
  // The list is of another owner, so both keys are read one by one.
  const teamKeys = async (q: { owner?: string }) => ({ keys: q.owner === 'usr_dev' ? keys.filter((k) => k.owner_id === 'usr_dev') : [child] })
  await mountApp('/keys?owner=usr_dev&key=key_lin_ci', { ...ledgerOf(api), teamKeys, teamKey }, TEAM_ADMIN_CAPABILITIES)
  await within(await screen.findByRole('region', { name: 'Key 详情' })).findByRole('heading', { level: 2, name: 'nightly' })
  await waitFor(() => expect(within(inspector()).getByRole('table', { name: '权限范围' })).toBeTruthy())
  expect(inspector().querySelector('.capsule')).toBeNull()
  expect(within(inspector()).getByRole('row', { name: /^账号来源/ }).textContent).toContain('同上级 Key')
  await leaveApp()

  answer = async () => Promise.reject({ code: 'gateway_unavailable', status: 503 })
  await mountApp('/keys?owner=usr_dev&key=key_lin_ci', { ...ledgerOf(api), teamKeys, teamKey }, TEAM_ADMIN_CAPABILITIES)
  const again = await waitFor(() => within(inspector()).getByRole('button', { name: '重试' }))
  expect(inspector().querySelector('.capsule')).toBeNull()
  answer = async () => main_
  fireEvent.click(again)
  await waitFor(() => expect(solidOnes()).toEqual(['glm-main', 'glm-spare', 'minimax-a']))
  expect(hollow()).toContain('deepseek-b：不在权限范围内')
})

test('an open form has the one solid button of the page, whatever it is for', async () => {
  await open('/keys?key=key_lin_main')
  const solid = () => [...document.querySelectorAll('.btn--primary')].map((b) => b.textContent)
  expect(solid()).toEqual(['新建 Key'])
  for (const [name, own] of [['新建 Key', '创建 Key'], ['派生子 Key', '派生子 Key'], ['调整权限', '保存']] as const) {
    fireEvent.click(screen.getAllByRole('button', { name })[0] as HTMLElement)
    const form = await screen.findByRole('form', { name })
    expect(solid()).toEqual([own])
    fireEvent.click(within(form).getByRole('button', { name: '取消' }))
    await waitFor(() => expect(solid()).toEqual(['新建 Key']))
  }
})

test('seven days of the key, its last calls and the way to all of them', async () => {
  await open('/keys?key=key_lin_main')
  expect(queries('callsStats')).toContainEqual({ period: '7d', key_id: 'key_lin_main' })
  expect(queries('calls')).toContainEqual({ period: '7d', key_id: 'key_lin_main', sort_by: 'start', order: 'desc', limit: 8 })
  const box = within(inspector())
  for (const word of ['请求量', '交付率']) expect(box.getByText(word)).toBeTruthy()
  expect(box.getByRole('link', { name: '查看全部调用 →' }).getAttribute('href')).toContain('/calls?key_id=key_lin_main')
  const calls = box.getByRole('region', { name: '最近调用' })
  const rows = within(calls).getAllByRole('listitem')
  expect(rows.length).toBeGreaterThan(0)
  expect(rows.length).toBeLessThanOrEqual(8)
  expect(within(rows[0] as HTMLElement).getByRole('link').getAttribute('href')).toMatch(/\/calls\/\d+/)
  fireEvent.click(within(rows[0] as HTMLElement).getByRole('button'))
  await waitFor(() => expect(document.querySelector('.rescue-sheet')).toBeTruthy())
})

test('without the ledger the keys still stand, and no call is asked for', async () => {
  await open('/keys?key=key_lin_main', {}, LEDGER_OFF)
  expect(screen.getByText('未启用调用账本，不显示请求占比')).toBeTruthy()
  expect(within(inspector()).getByText('未启用调用账本，不显示用量和最近调用')).toBeTruthy()
  expect(tree().querySelector('.keytree__calls')).toBeNull()
  expect([asked.calls, asked.callsStats]).toEqual([undefined, undefined])
  expect(main().querySelector('[role="alert"]')).toBeNull()
})

test('a key no call was made with has a quiet note in place of a chart', async () => {
  const none = { calls: async () => ({ ...(await world().calls({ period: '7d' })), rows: [] as CallRow[], total: 0 }) }
  await open('/keys?key=key_adm_ops', none)
  expect(within(inspector()).getAllByText('这 7 天没有请求')).toHaveLength(2)
})

test('an owner without keys is offered the first one', async () => {
  await open('/keys?owner=usr_wei')
  expect(within(inspector()).getByText('这位归属人还没有 Key')).toBeTruthy()
  press('创建第一把 Key')
  const form = await screen.findByRole('form', { name: '新建 Key' })
  expect((within(form).getByLabelText('归属人') as HTMLSelectElement).value).toBe('usr_wei')
})

test('a key that is not there is said so', async () => {
  await open('/keys?key=key_nobody')
  expect(inspector().textContent).not.toBe('')
  expect(within(inspector()).queryByRole('heading', { level: 2 })).toBeNull()
})

test('the page speaks English', async () => {
  await act(() => i18n.changeLanguage('en'))
  await mountApp('/keys?key=key_lin_main', {}, TEAM_ADMIN_CAPABILITIES)
  await screen.findByRole('heading', { level: 2, name: 'workstation' })
  expect(screen.getByRole('combobox', { name: 'Owner' })).toBeTruthy()
  expect(screen.getByText('Active derived keys')).toBeTruthy()
  expect(screen.getByRole('region', { name: 'Key overview' }).textContent).toContain('Active keys')
  expect(main().textContent).not.toMatch(/[一-鿿]/)
})
