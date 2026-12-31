import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../data/api'
import type { Capabilities, IssuedMyKey, MyCallDetail, MyCallsStatsAnswer, MyKeyDetail, MyProject, MySource, MyStatsQuery } from '../../data/contract'
import { asked, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, search, settled, TEAM_ADMIN_CAPABILITIES, where } from '../../mock/harness'
import { createWorld } from '../../mock/contract/world'
import { KEY_HOLDER, modelsOf, snippetOf } from './connect'
import { ownAddress } from './data'
import { ownModels } from './models'
import { stepsOf } from './timeline'

vi.setConfig({ testTimeout: 30_000 })
beforeEach(() => void (Element.prototype.scrollIntoView = () => {}))
afterEach(async () => {
  vi.restoreAllMocks()
  await leaveApp()
  await act(async () => void (await i18n.changeLanguage('zh-CN')))
})

const world = () => createWorld({ me: 'usr_lin' })
const noLedger: Capabilities = { ...MEMBER_CAPABILITIES, features: { ...MEMBER_CAPABILITIES.features, ledger: false } }
const ALICE: Capabilities = { ...MEMBER_CAPABILITIES, actor: { ...MEMBER_CAPABILITIES.actor!, username: 'alice' } }
const ADMIN_ROUTES = ['status', 'accounts', 'account', 'config', 'events', 'calls', 'call', 'callsStats', 'teamUsers', 'teamGroups', 'teamProjects', 'teamKeys']
const FORBIDDEN_FILTERS = ['while_full', 'account', 'adapter', 'skip_reason', 'event', 'event_impact']

const onlyOwn = () => {
  for (const route of ADMIN_ROUTES) expect(asked[route] ?? [], route).toHaveLength(0)
  expect(Object.keys(asked).filter((k) => k !== 'capabilities' && !k.startsWith('my'))).toEqual([])
  for (const q of [...queries('myCalls'), ...queries('myCallsStats')]) for (const key of FORBIDDEN_FILTERS) expect(q, key).not.toHaveProperty(key)
}
const button = (name: string | RegExp, root: HTMLElement = main()) => within(root).getByRole('button', { name })
const region = (name: string) => within(main()).getByRole('region', { name })

const oneCall = async (): Promise<MyCallDetail> => {
  const api = world()
  const { rows } = await api.myCalls({ period: '7d', limit: 50 })
  for (const row of rows) {
    const call = await api.myCall(row.id)
    if ((call.attempt_records ?? []).length > 1) return call
  }
  throw new Error('no call with several attempts in the development world')
}

describe.each([
  ['zh-CN', { home: '工作台', keys: '我的 Keys', projects: '我的项目', calls: '调用记录' }],
  ['en', { home: 'Workspace', keys: 'My keys', projects: 'My projects', calls: 'Calls' }],
])('the workspace in %s', (lang) => {
  test('every page is drawn whole and asks only what is the user’s own', async () => {
    await act(async () => void (await i18n.changeLanguage(lang)))
    const call = await oneCall()
    for (const [path, title] of [
      ['/my', i18n.t('nav.my')],
      ['/my/keys', i18n.t('nav.myKeys')],
      ['/my/projects', i18n.t('nav.myProjects')],
      ['/my/projects/beta', 'beta'],
      ['/my/projects/beta?tab=calls', 'beta'],
      ['/my/projects/beta?tab=rules', 'beta'],
      ['/my/calls', i18n.t('nav.myCalls')],
      [`/my/calls/${call.id}?process=${encodeURIComponent(call.process_start)}`, call.id],
      [`/my/calls/${call.id}?tab=received`, call.id],
      [`/my/calls/${call.id}?tab=raw`, call.id],
    ]) {
      await mountApp(path, {}, MEMBER_CAPABILITIES)
      await screen.findByRole('heading', { level: 1, name: title })
      await waitFor(() => expect(main().textContent).not.toMatch(/正在读取|Loading/))
      expect(main().textContent, path).not.toMatch(/\b(models|source|connect|mykeys|keys|projects|project|calls|call|tl|received|editorial|result)\.[a-z][A-Za-z_]+/)
      if (lang === 'en' && !path.includes('raw')) expect(main().textContent, path).not.toMatch(/[一-鿿]/)
      onlyOwn()
      await leaveApp()
    }
  })
})

describe('the workspace', () => {
  const source = (id: string, rest: Partial<MySource> = {}): MySource => ({
    id, preset: null, matched_source_tags: [], models: ['glm-5.3'], state: 'normal', scoped_callable: true, cooldown_until: null, model_cooldowns: [], breaker_state: 'closed', admission: { active: 1, queued: 0 }, ...rest,
  })

  test('a model is one row over the accounts that serve it, told by the one that can serve it, or by the first to be back', () => {
    const soon = '2026-12-16T10:00:00Z'
    const late = '2026-12-16T12:00:00Z'
    const [glm] = ownModels([
      source('a', { state: 'cooling', scoped_callable: false, cooldown_until: late, matched_source_tags: ['cn'] }),
      source('b', { models: ['GLM-5.3'], model_cooldowns: [{ model: 'glm-5.3', until: soon }], matched_source_tags: ['shared'], admission: { active: 2, queued: 3 } }),
    ])
    expect(glm).toMatchObject({ callable: 0, active: 3, queued: 3, tags: ['cn', 'shared'], lead: { state: 'cooling', until: soon } })
    expect(ownModels([source('a', { state: 'locked', scoped_callable: false }), source('b')])[0]).toMatchObject({ callable: 1, lead: { state: 'normal', callable: true } })
  })

  test('the strip of a model is the user’s own day: 24 hours of their calls, the refused ones taken out', async () => {
    const [from, to] = ['2026-12-15T10:00:00.000000000Z', '2026-12-16T10:00:00.000000000Z']
    const bucket = (hour: number, calls: number, not_recovered: number, other: number) => {
      const start = Date.parse(from) + hour * 3_600_000
      return { from: new Date(start).toISOString(), to: new Date(start + 3_600_000).toISOString(), calls, segments: { first_try: calls - not_recovered - other, recovered: 0, not_recovered, other, undetermined: 0 }, list_cost_micros: null }
    }
    const api = world()
    const stats = async (q: MyStatsQuery): Promise<MyCallsStatsAnswer> => {
      const real = await api.myCallsStats(q)
      if (q.dimension !== 'model') return real
      const buckets = q.outcome === 'refused' ? [bucket(3, 4, 0, 4)] : [bucket(3, 4, 0, 4), bucket(5, 12, 2, 0)]
      const calls = buckets.reduce((n, b) => n + b.calls, 0)
      const metrics = { ...real.total, calls, outcomes: { refused: 4 } }
      return { ...real, window: { from, to, requested_from: from, period: 'last:24h', clipped: false }, bucket_ms: 3_600_000, total: metrics, buckets, groups: [{ ...metrics, key: 'GLM-5.3', buckets }] }
    }
    await mountApp('/my', { myCallsStats: stats }, MEMBER_CAPABILITIES)
    const strip = await screen.findByRole('img', { name: 'glm-5.3：过去 24 小时 12 个调用，2 个没救回来' })
    const hours = [...strip.children].map((e) => e.className)
    expect(hours).toHaveLength(24)
    expect(hours[3]).toBe('band__hour band__hour--idle')
    expect(hours[5]).toBe('band__hour band__hour--on-2 has-lost')
    const day = queries('myCallsStats').filter((q) => q.dimension === 'model')
    expect(day[0]).toEqual({ dimension: 'model', period: 'last:24h' })
    expect(day[1]).toEqual({ dimension: 'model', outcome: 'refused', start_time: from, end_time: to })
    onlyOwn()
  })

  test('a row opens a panel beside the page with the accounts granted to the user, and no scrim', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    fireEvent.click(await screen.findByRole('button', { name: '查看 glm-5.3 的账号' }))
    const sheet = await screen.findByRole('dialog', { name: 'glm-5.3' })
    expect(sheet.className).toContain('sheet--floating')
    expect(sheet.getAttribute('aria-modal')).not.toBe('true')
    expect(document.querySelector('.scrim, [class*="overlay"]')).toBeNull()
    for (const word of ['glm-main', 'glm-spare', '熔断器', '并发在途', '分组标签']) expect(sheet.textContent).toContain(word)
    expect(sheet.textContent).not.toContain('codex-a')
    fireEvent.click(within(sheet).getByRole('button', { name: '关闭' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  test('a row opens from anywhere on it, its hours included, and a second press closes it', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    const open = await screen.findByRole('button', { name: '查看 glm-5.3 的账号' })
    await settled()
    const hour = open.closest('li')?.querySelector('.band__hour') as HTMLElement
    fireEvent.click(hour)
    await screen.findByRole('dialog', { name: 'glm-5.3' })
    fireEvent.click(hour)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  test('without a ledger the figures of calls are left out and nothing of them is asked', async () => {
    await mountApp('/my', {}, noLedger)
    await screen.findByRole('button', { name: '查看 glm-5.3 的账号' })
    await settled()
    expect(main().textContent).toContain('未启用调用账本，没有调用结果')
    expect(main().querySelectorAll('.band__hour')).toHaveLength(0)
    expect(queries('myCalls')).toEqual([])
    expect(queries('myCallsStats')).toEqual([])
  })

  test('the keys of the user are counted against 32, and a new one is made on their page', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    const keys = await waitFor(() => region('我的 Keys'))
    await waitFor(() => expect(keys.textContent).toContain('2 / 32'))
    expect(keys.querySelector('.acct-lock')?.textContent).toBe('仅限网页登录操作')
    expect(within(keys).getByRole('link', { name: 'workstation' }).getAttribute('href')).toBe('/admin/my/keys?key=key_lin_main')
    fireEvent.click(within(keys).getByRole('link', { name: '新建 Key' }))
    await waitFor(() => expect(where()).toBe('/admin/my/keys'))
    await screen.findByRole('form', { name: '新建 Key' })
  })

  test('the code to paste holds the chosen model and project and never a key', async () => {
    await mountApp('/my', {}, MEMBER_CAPABILITIES)
    const block = await waitFor(() => region('接入你的工具'))
    await within(block).findByLabelText('Key')
    fireEvent.change(within(block).getByLabelText('项目'), { target: { value: 'lab/eval' } })
    const code = () => within(block).getByLabelText('接入代码').textContent ?? ''
    expect(code()).toContain(`ANTHROPIC_BASE_URL='${window.location.origin}'`)
    expect(code()).toContain('X-Godwit-Project: lab/eval')
    expect(code()).toContain(KEY_HOLDER)
    fireEvent.change(within(block).getByLabelText('Key'), { target: { value: 'key_lin_ci' } })
    expect(within(block).queryByLabelText('项目')).toBeNull()
    expect(within(block).getByLabelText<HTMLSelectElement>('模型').options).toHaveLength(1)
    expect(code()).toContain(`ANTHROPIC_MODEL='glm-5.3'`)
  })

  test('a snippet keeps a name with a quote whole', () => {
    expect(snippetOf('curl', 'http://h', 'm', "o'b")).toContain(`'X-Godwit-Project: o'\\''b'`)
    expect(snippetOf('openai', 'http://h', 'm"', null)).toContain('model="m\\""')
    expect(snippetOf('openai', 'http://h', 'm', null)).toContain('base_url="http://h/v1"')
  })

  test('a project in other letters than ASCII goes to the OpenAI SDK as bytes', () => {
    const line = (project: string) => snippetOf('openai', 'http://h', 'm', project).split('\n').find((l) => l.includes('X-Godwit-Project'))
    expect(line('lab/eval')).toBe('    default_headers={"X-Godwit-Project": "lab/eval"},')
    expect(line('中文项目-季度评测')).toBe('    default_headers={"X-Godwit-Project": "中文项目-季度评测".encode()},')
    expect(snippetOf('curl', 'http://h', 'm', '中文')).toContain("'X-Godwit-Project: 中文'")
  })

  test('Claude Code cannot name such a project, and the page says what to use instead', async () => {
    const api = world()
    const myKeys = async (q: Parameters<typeof api.myKeys>[0]) => {
      const answer = await api.myKeys(q)
      return { ...answer, keys: answer.keys.map((k) => (k.id === 'key_lin_main' ? { ...k, projects: ['beta', '季度评测'] } : k)) }
    }
    await mountApp('/my', { myKeys }, MEMBER_CAPABILITIES)
    const block = await waitFor(() => region('接入你的工具'))
    await within(block).findByLabelText('Key')
    const name = (project: string) => fireEvent.change(within(block).getByLabelText('项目'), { target: { value: project } })
    name('beta')
    expect(within(block).queryByRole('note')).toBeNull()
    name('季度评测')
    expect(within(block).getByRole('note').textContent).toMatch(/只能用 ASCII 字符.*“季度评测”.*直接绑定/)
    fireEvent.mouseDown(within(block).getByRole('tab', { name: 'OpenAI SDK' }), { button: 0 })
    await waitFor(() => expect(within(block).getByLabelText('接入代码').textContent).toContain('"季度评测".encode()'))
    expect(within(block).queryByRole('note')).toBeNull()
  })

  test('a key calls no model that the key above it leaves out', async () => {
    const [keys, sources] = [(await world().myKeys({})).keys, (await world().mySources()).sources]
    const child = keys.find((k) => k.id === 'key_lin_ci') as MyKeyDetail
    const parent = { ...(keys.find((k) => k.id === 'key_lin_main') as MyKeyDetail), model_access: { all: false, models: ['deepseek-v4-pro'] } }
    expect(modelsOf(child, keys, sources)).toEqual(['glm-5.3'])
    expect(modelsOf(child, [parent, child], sources)).toEqual([])
  })
})

describe('the keys', () => {
  const SECRET = 'gwk_example-only-plaintext'
  const issue = (name: string): IssuedMyKey['item'] => ({ id: 'key_new', name, owner_id: 'usr_lin', parent_id: null, origin: 'store', bound_project: 'beta', projects: [], no_project: null, model_access: null, source_access: null, has_revoked_entries: false, allowed_cidrs: [], status: 'active', created_at: '2026-12-16T10:00:00Z', expires_at: null, archived_at: null })
  const withNew = () => {
    const api = world()
    const item = issue('fresh')
    let made = false
    return {
      myKeys: async (q: Parameters<typeof api.myKeys>[0]) => {
        const answer = await api.myKeys(q)
        return made ? { ...answer, keys: [...answer.keys, item] } : answer
      },
      createMyKey: async () => {
        made = true
        return { key: SECRET, item } as IssuedMyKey
      },
    }
  }
  const create = async () => {
    await mountApp('/my/keys', withNew(), MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    fireEvent.click(button('新建 Key'))
    fireEvent.change(await screen.findByLabelText('名称'), { target: { value: 'fresh' } })
    const form = screen.getByRole('form', { name: '新建 Key' })
    const project = within(form).queryByLabelText<HTMLSelectElement>('项目')
    if (project?.tagName === 'SELECT') fireEvent.change(project, { target: { value: 'beta' } })
    fireEvent.submit(form)
    await waitFor(() => expect(main().textContent).toContain(SECRET))
    await waitFor(() => expect(search()).toMatchObject({ key: 'key_new' }))
  }

  test('the strip counts the user’s own active keys against 32, and the children of a key against 16 stand with the key', async () => {
    await mountApp('/my/keys', {}, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    const strip = region('有效 Key')
    expect(strip.textContent).toContain('2 / 32')
    expect(strip.textContent).toBe('2 / 32有效 Key')
    expect(screen.getByPlaceholderText('搜索名称或项目')).toBeTruthy()
    const inspector = region('Key 详情')
    expect(inspector.textContent).toContain('1 / 16')
    expect(within(inspector).getByRole('link', { name: 'lab/eval' }).getAttribute('href')).toContain('/admin/my/projects/by-name?name=')
    expect(inspector.querySelector('.capsules')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /nightly/ }))
    await screen.findByRole('heading', { level: 2, name: 'nightly' })
    expect(region('Key 详情').textContent).not.toContain('/ 16')
    onlyOwn()
  })

  test('access can only be narrowed; the lock stands with what a browser session alone may do, and not with disabling', async () => {
    await mountApp('/my/keys?key=key_lin_main', {}, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    const inspector = region('Key 详情')
    const session = within(inspector).getByRole('group', { name: '签发与权限' })
    for (const name of ['派生子 Key', '轮换', '收窄权限']) button(name, session)
    expect(session.querySelector('.acct-lock')).not.toBeNull()
    const stop = button('禁用', inspector)
    expect(session.contains(stop)).toBe(false)
    expect(inspector.querySelectorAll('.acct-lock')).toHaveLength(1)
    expect(main().textContent).not.toContain('调整权限')
    fireEvent.click(stop)
    const ask = await screen.findByRole('alertdialog')
    expect(ask.querySelector('.acct-lock')).toBeNull()
    expect(ask.textContent).toContain('它的 1 把子 Key 会一并禁用')
    fireEvent.click(within(ask).getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    fireEvent.click(button('收窄权限'))
    const form = await screen.findByRole('form', { name: '收窄权限' })
    expect(form.textContent).toContain('只能去掉现有权限，不能增加')
    expect(form.textContent).not.toContain('codex-a')
  })

  test('once a key is disabled the focus is in the panel, not lost with the button', async () => {
    const api = world()
    let slow = false
    const over: Partial<AdminApi> = {
      myKeys: async (q) => {
        if (slow) await new Promise((done) => setTimeout(done, 60))
        return api.myKeys(q)
      },
      myKey: api.myKey,
      disableMyKey: async (id) => {
        slow = true
        return api.disableMyKey(id)
      },
    }
    await mountApp('/my/keys?key=key_lin_main', over, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    const inspector = region('Key 详情')
    fireEvent.click(button('禁用', inspector))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: '禁用' }))
    await waitFor(() => expect(within(inspector).queryByRole('button', { name: '禁用' })).toBeNull())
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(document.activeElement).toBe(inspector)
  })

  test('a key that lost some of its access says so and tells no name of what it lost', async () => {
    await mountApp('/my/keys?key=key_lin_old', {}, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'laptop' })
    expect(main().querySelector('.keyscope__revoked')).not.toBeNull()
    expect(within(region('Key 详情')).queryByRole('button', { name: '禁用' })).toBeNull()
  })

  test('the plaintext of a new key is wiped when it is dismissed', async () => {
    await create()
    fireEvent.click(button('我已保存，关闭'))
    expect(document.body.textContent).not.toContain(SECRET)
    expect(document.activeElement).toBe(button('新建 Key'))
    fireEvent.click(screen.getByRole('button', { name: /^workstation/ }))
    await waitFor(() => expect(search()).toMatchObject({ key: 'key_lin_main' }))
    fireEvent.click(screen.getByRole('button', { name: /fresh/ }))
    await screen.findByRole('heading', { level: 2, name: 'fresh' })
    expect(document.body.textContent).not.toContain(SECRET)
  })

  test('rotating keeps focus inside the plaintext dialog, and closing create, derive or narrow returns focus', async () => {
    await mountApp('/my/keys?key=key_lin_main', {}, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    const inspector = region('Key 详情')

    const rotateBtn = button('轮换', inspector)
    rotateBtn.focus()
    fireEvent.click(rotateBtn)
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: '轮换' }))
    const dialog = await screen.findByRole('dialog', { name: '新的 Key 明文' })
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true))
    fireEvent.click(within(dialog).getByRole('button', { name: '我已保存，关闭' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新的 Key 明文' })).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(button('轮换', inspector)))

    const createBtn = button('新建 Key')
    createBtn.focus()
    fireEvent.click(createBtn)
    const createForm = await screen.findByRole('form', { name: '新建 Key' })
    fireEvent.click(within(createForm).getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.queryByRole('form', { name: '新建 Key' })).toBeNull())
    expect(document.activeElement).toBe(createBtn)

    fireEvent.click(button('派生子 Key', inspector))
    const deriveForm = await screen.findByRole('form', { name: '派生子 Key' })
    fireEvent.click(within(deriveForm).getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.queryByRole('form', { name: '派生子 Key' })).toBeNull())
    expect(document.activeElement).toBe(inspector)

    fireEvent.click(button('收窄权限', inspector))
    const narrowForm = await screen.findByRole('form', { name: '收窄权限' })
    fireEvent.click(within(narrowForm).getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.queryByRole('form', { name: '收窄权限' })).toBeNull())
    expect(document.activeElement).toBe(inspector)

    fireEvent.click(button('收窄权限', inspector))
    const narrowSave = await screen.findByRole('form', { name: '收窄权限' })
    fireEvent.change(within(narrowSave).getByLabelText('允许的来源 IP'), { target: { value: '10.0.0.0/8' } })
    fireEvent.click(within(narrowSave).getByRole('button', { name: '保存' }))
    await waitFor(() => expect(screen.queryByRole('form', { name: '收窄权限' })).toBeNull())
    expect(document.activeElement).toBe(inspector)
  })

  test('the plaintext of a new key is wiped when another key is chosen, and does not come back', async () => {
    await create()
    fireEvent.click(screen.getByRole('button', { name: /^workstation/ }))
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    expect(document.body.textContent).not.toContain(SECRET)
    fireEvent.click(screen.getByRole('button', { name: /fresh/ }))
    await screen.findByRole('heading', { level: 2, name: 'fresh' })
    expect(document.body.textContent).not.toContain(SECRET)
  })

  test('a refused creation keeps the form and says why', async () => {
    await mountApp('/my/keys', { createMyKey: async () => Promise.reject({ code: 'name_conflict', status: 409 }) }, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    fireEvent.click(button('新建 Key'))
    fireEvent.change(await screen.findByLabelText('名称'), { target: { value: 'workstation' } })
    const form = screen.getByRole('form', { name: '新建 Key' })
    const project = within(form).queryByLabelText<HTMLSelectElement>('项目')
    if (project?.tagName === 'SELECT') fireEvent.change(project, { target: { value: 'beta' } })
    fireEvent.submit(form)
    await waitFor(() => expect(screen.getByRole('form', { name: '新建 Key' }).textContent).toContain('已有同名的 Key'))
  })
})

describe('a gateway that does not take the keys it stores', () => {
  const off: Capabilities = { ...MEMBER_CAPABILITIES, features: { ...MEMBER_CAPABILITIES.features, team: false } }
  const disabled = (name: string) => (button(name) as HTMLButtonElement).disabled

  test('issues none, says why, and still shows, narrows and disables those there are', async () => {
    await mountApp('/my/keys', {}, off)
    await screen.findByRole('heading', { level: 2, name: 'workstation' })
    expect(within(main()).getByRole('note').textContent).toContain('已存储的 Key 暂时不能用于调用模型')
    expect(['新建 Key', '派生子 Key', '轮换', '收窄权限', '禁用'].map(disabled)).toEqual([true, true, true, false, false])
    expect(document.getElementById(button('新建 Key').getAttribute('aria-describedby') ?? '')?.textContent).toContain('请联系管理员启用')
  })

  test('has no way to a new key on the home page', async () => {
    await mountApp('/my', { myKeys: async () => ({ keys: [] }) }, off)
    const keys = await waitFor(() => region('我的 Keys'))
    await waitFor(() => expect(keys.textContent).toContain('网关未启用存储 Key 鉴权'))
    await waitFor(() => expect(region('接入你的工具').textContent).toContain('还没有有效的 Key'))
    expect(within(main()).queryByRole('link', { name: /新建/ })).toBeNull()
    expect(within(region('接入你的工具')).getByRole('note').textContent).toContain('暂时不能调用模型')
  })

  test.each([
    ['zh-CN', '还没有已存储的 Key', /先新建/],
    ['en', 'No stored keys yet', /create the first/i],
  ])('does not send a user without a key to a button that is dead (%s)', async (lang, words, wrong) => {
    await act(async () => void (await i18n.changeLanguage(lang)))
    await mountApp('/my/keys', { myKeys: async () => ({ keys: [] }) }, off)
    expect(await screen.findByText(words)).toBeTruthy()
    expect(main().textContent).not.toMatch(wrong)
  })
})

describe('the projects', () => {
  const alice: MyProject = { name: '~alice', is_personal: true, origin: 'store', policy: null, deadline: null, max_concurrency: 4, queue_limit: null, queue_wait_s: 30, models: ['glm-5.3'], own_summary: null }

  test('a row has where the project is written down, its models, and the user’s own figures', async () => {
    await mountApp('/my/projects', {}, MEMBER_CAPABILITIES)
    const list = await screen.findByRole('list', { name: '我的项目' })
    await settled()
    const row = (name: string) => within(list).getByRole('link', { name }).closest('li') as HTMLElement
    expect(row('~lin').textContent).toContain('个人项目')
    expect(row('beta').textContent).toContain('store')
    expect(row('beta').textContent).toContain('41')
    expect(within(row('beta')).getByRole('button', { name: 'beta 过去 7 天我的调用走势' })).toBeTruthy()
    expect(within(list).getByRole('link', { name: 'lab/eval' }).getAttribute('href')).toBe('/admin/my/projects/by-name?name=lab%2Feval')
    onlyOwn()
  })

  test('how many models there are stands apart from the names before it', async () => {
    await act(async () => void (await i18n.changeLanguage('en')))
    const api = world()
    await mountApp('/my/projects', { myProjects: async () => ({ projects: (await api.myProjects()).projects.map((p) => ({ ...p, models: ['a', 'b', 'c', 'd', 'e'] })) }) }, MEMBER_CAPABILITIES)
    await waitFor(() => expect(main().querySelector('.my-row__meta')?.textContent).toContain('a · b · c · 5 models in all'))
  })

  test.each([
    ['/my/projects/by-name?name=~alice&tab=rules', '~alice', { origin: '个人项目' }],
    ['/my/projects/by-name?name=lab%2Feval&tab=rules', 'lab/eval', { origin: '存储' }],
  ])('%s opens the project with only the rules that bear on the user', async (path, name, { origin }) => {
    const api = world()
    await mountApp(path, { myProjects: async () => ({ projects: [{ ...alice, accounts: ['secret-pool'], keys: ['key_other'] } as MyProject, ...(await api.myProjects()).projects] }) }, ALICE)
    await screen.findByRole('heading', { level: 1, name })
    await settled()
    const labels = [...main().querySelectorAll('.summary__label')].map((e) => e.textContent)
    expect(labels).toEqual(['来源', '默认失败模式', '截止时间', '并发上限', '排队上限', '最长排队', '我能用的模型'])
    expect(main().querySelector('.summary')?.textContent).toContain(origin)
    expect(main().textContent).not.toMatch(/secret-pool|key_other/)
    for (const q of queries('myCallsStats')) expect(q.project).toBe(name)
    onlyOwn()
  })

  test('a project that is not theirs reads as one that is not there, and nothing more is asked', async () => {
    await mountApp('/my/projects/hidden', {}, MEMBER_CAPABILITIES)
    await screen.findByText('没有这个项目，或不在你的权限内')
    expect(within(main()).getByRole('link', { name: '回到我的项目' }).getAttribute('href')).toBe('/admin/my/projects')
    expect(queries('myCallsStats')).toEqual([])
    expect(queries('myCalls')).toEqual([])
  })

  test.each(['.', '..'])('a project named %s is found, although no path can hold its name', async (name) => {
    const { routes } = await import('../../data/http')
    const paths: string[] = []
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      paths.push(new URL(String(input), 'http://gateway.test').pathname)
      return new Response(JSON.stringify({ projects: [{ ...alice, name, is_personal: false }] }), { status: 200, headers: { 'content-type': 'application/json' } })
    })
    await mountApp(`/my/projects/by-name?name=${name}&tab=rules`, { myProjects: routes.myProjects, myProject: routes.myProject }, MEMBER_CAPABILITIES)
    await screen.findByRole('heading', { level: 1, name })
    await waitFor(() => expect(main().querySelector('.summary')?.textContent).toContain('存储'))
    expect(main().textContent).not.toContain('没有这个项目')
    expect(new Set(paths)).toEqual(new Set(['/admin/v1/my/projects']))
  })

  test('a list that cannot be read is a failed read, not a project that is not there', async () => {
    await mountApp('/my/projects/beta', { myProjects: async () => Promise.reject({ code: 'gateway_unavailable', status: 503 }) }, MEMBER_CAPABILITIES)
    expect(await within(main()).findByRole('button', { name: '重试' })).toBeTruthy()
    expect(main().textContent).not.toContain('没有这个项目')
  })

  test('a result of the project narrows its own list', async () => {
    await mountApp('/my/projects/beta?tab=calls&result=recovered', {}, MEMBER_CAPABILITIES)
    await screen.findByRole('table', { name: '调用列表' })
    expect(queries('myCalls').find((q) => q.segment === 'recovered')).toMatchObject({ project: 'beta', segment: 'recovered' })
  })
})

describe('the calls', () => {
  test('what is not a member’s to ask is dropped from an address', () => {
    expect(ownAddress({ account: 'a', adapter: 'b', skip_reason: 'c', event: 'd', event_impact: 'e', while_full: true, group: 1, model: 'm' })).toEqual({ model: 'm' })
    expect(ownAddress({ pricing_status: 'unpriced', sort_by: 'cost', cost_missing: true, list_unpriced: true })).toEqual({ cost_missing: true, list_unpriced: true })
    expect(ownAddress({ sort_by: 'list_cost' })).toEqual({ sort_by: 'list_cost' })
  })

  test('the page offers no filter that is not theirs, and its rows open their own page', async () => {
    await mountApp('/my/calls?account=glm-main&adapter=codex&skip_reason=rpm&event=none', {}, MEMBER_CAPABILITIES)
    const table = await screen.findByRole('table', { name: '调用列表' })
    await settled()
    const bar = main().querySelector('.fbar') as HTMLElement
    expect(bar.querySelectorAll('.fbar__pills > *').length).toBeLessThanOrEqual(5)
    fireEvent.click(within(bar).getByRole('button', { name: /更多筛选/ }))
    expect(document.body.textContent).not.toMatch(/适配器|池事件|跳过原因/)
    expect(within(table).getAllByRole('columnheader')).toHaveLength(7)
    expect(within(table).getAllByRole('link')[0].getAttribute('href')).toMatch(/^\/admin\/my\/calls\/\d+\?process=/)
    onlyOwn()
  })

  test('an account the user may no longer use is a dash in the list and in the call, and its header goes with it', async () => {
    const api = world()
    const call = await oneCall()
    const gone = {
      ...call,
      account: null,
      sent_headers: { 'X-Godwit-Account': 'revoked-account', 'X-Godwit-Call-Id': call.id },
      attempt_records: (call.attempt_records ?? []).map((a) => ({ ...a, account: null, judge: null, message: 'leaked-message', error: 'leaked-error', request_id: 'leaked-request', adapter: 'leaked-adapter' })),
      upstream_error_body: 'leaked-body',
      skips: [{ reason: 'leaked-skip' }],
    } as MyCallDetail
    const answer = await api.myCalls({ period: '7d', limit: 1 })
    const over = { myCalls: async () => ({ ...answer, total: 1, rows: [{ ...answer.rows[0], account: null }] }), myCall: async () => gone }
    await mountApp('/my/calls', over, MEMBER_CAPABILITIES)
    const table = await screen.findByRole('table', { name: '调用列表' })
    expect(within(table).getAllByRole('row')[1].querySelectorAll('td')[3].textContent).toBe('—')
    await leaveApp()

    await mountApp(`/my/calls/${call.id}`, over, MEMBER_CAPABILITIES)
    const steps = await screen.findByRole('list', { name: '这次调用的每一步' })
    expect(steps.textContent).toContain('—')
    expect(main().textContent).not.toMatch(/leaked-|glm-main|判定/)
    await waitFor(() => expect(search()).toEqual({ process: call.process_start }))
    fireEvent.mouseDown(within(main()).getByRole('tab', { name: '调用方收到的' }), { button: 0 })
    await waitFor(() => expect(main().textContent).toContain('X-Godwit-Call-Id'))
    expect(main().textContent).not.toMatch(/X-Godwit-Account|revoked-account|leaked-/)
    onlyOwn()
  })

  test.each([
    ['budget_exceeded', '网关拒绝了这个调用：团队额度已用满'],
    ['model_unpriced', '网关拒绝了这个调用：有按金额计的团队额度，而这个模型此刻算不出参考花费'],
    ['budget_log_unwritable', '网关拒绝了这个调用：团队额度的计数暂时写不进磁盘'],
  ])('a call refused with %s says which refusal it was', async (code, words) => {
    const call = await oneCall()
    await mountApp(`/my/calls/${call.id}`, { myCall: async () => ({ ...call, outcome: 'refused', stop: 'refused', code }) }, MEMBER_CAPABILITIES)
    expect(await screen.findByText(words)).toBeTruthy()
  })

  test('the raw record is the answer as it came', async () => {
    const call = await oneCall()
    await mountApp(`/my/calls/${call.id}?tab=raw&process=${encodeURIComponent(call.process_start)}`, { myCall: async () => call }, MEMBER_CAPABILITIES)
    const raw = await screen.findByLabelText('接口原文')
    expect(JSON.parse(raw.textContent ?? '')).toEqual(call)
  })

  test('the steps of a call stand in the order they began', () => {
    const wait = (seq: number, start: string) => ({ stage: 'round', account: null, seq, start, duration_ms: 1 }) as const
    const attempt = (seq: number, start: string) => ({ seq, start }) as NonNullable<MyCallDetail['attempt_records']>[number]
    const steps = stepsOf({ attempt_records: [attempt(1, '2026-12-16T10:00:00Z'), attempt(2, '2026-12-16T10:00:09Z')], waits: [wait(2, '2026-12-16T10:00:05Z')] })
    expect(steps.map((s) => `${s.kind} ${s.seq}`)).toEqual(['attempt 1', 'wait 2', 'attempt 2'])
  })

  test('without a ledger the page says so and asks nothing', async () => {
    for (const path of ['/my/calls', '/my/calls/7']) {
      await mountApp(path, {}, noLedger)
      await screen.findByRole('heading', { level: 1, name: '调用记录' })
      expect(main().textContent).toContain('网关没有启用调用账本')
      expect(Object.keys(asked).filter((k) => k.startsWith('my'))).toEqual([])
      await leaveApp()
    }
  })

  test('an administrator has the same pages over their own calls', async () => {
    await mountApp('/my/calls', {}, TEAM_ADMIN_CAPABILITIES)
    await screen.findByRole('heading', { level: 1, name: '调用记录' })
    expect(queries('calls')).toEqual([])
    expect(queries('myCalls').length).toBeGreaterThan(0)
  })
})
