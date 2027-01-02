import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../data/api'
import type { Capabilities } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { asked, comeBack, leaveApp, main, mountApp, queries, search, settled, TEAM_ADMIN_CAPABILITIES, withBudgets, withoutLedger, withPricing } from '../../mock/harness'
import { aliasesOf } from './roster'

const missing: string[] = []
const onMissing = (_: unknown, ns: string, key: string) => void missing.push(`${ns}:${key}`)

beforeEach(() => {
  missing.length = 0
  i18n.options.saveMissing = true
  i18n.on('missingKey', onMissing)
})
afterEach(async () => {
  i18n.off('missingKey', onMissing)
  i18n.options.saveMissing = false
  await leaveApp()
  await act(async () => void (await i18n.changeLanguage('zh-CN')))
  expect(missing).toEqual([])
})

const ADMIN = withPricing(withBudgets(TEAM_ADMIN_CAPABILITIES))
const NO_PRICING = withBudgets(TEAM_ADMIN_CAPABILITIES)
const READER: Capabilities = { ...ADMIN, permissions: ADMIN.permissions.filter((p) => p !== 'budgets.manage') }

const table = () => screen.getByRole('table', { name: '全部额度' })
const rows = () => [...table().querySelectorAll('tbody tr[data-row-id]')].map((r) => r.getAttribute('data-row-id'))
const row = (id: string) => table().querySelector(`[data-row-id="${id}"]`) as HTMLElement
const attention = () => screen.getByRole('region', { name: '需要处理' })
const matter = (title: string) => within(attention()).getByRole('heading', { name: title }).closest('li') as HTMLElement
const drawer = () => screen.getByRole('dialog')
const behind = (trigger: Element | null | undefined): HTMLElement => {
  fireEvent.click(trigger as Element)
  const card = document.querySelector('.figcard')?.cloneNode(true) as HTMLElement
  fireEvent.click(trigger as Element)
  return card
}
const press = (name: string, at: HTMLElement = document.body) => fireEvent.click(within(at).getByRole('button', { name }))
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

async function open(path = '/budgets', caps = ADMIN, over: Partial<AdminApi> = {}, script: Parameters<typeof mountApp>[3] = {}) {
  await mountApp(path, over, caps, script)
  await screen.findByRole('table', { name: '全部额度' })
  await settled()
}

const patched = (patch: Partial<Awaited<ReturnType<AdminApi['budgets']>>>, only?: string[]): Partial<AdminApi> => ({
  budgets: async () => {
    const answer = await createWorld({ pricing: 'on', budgets: 'on' }).budgets()
    return { ...answer, rules: only ? answer.rules.filter((r) => only.includes(r.id)) : answer.rules, ...patch }
  },
})

test('behind a reset is the time it happens and its zone, with no amount that would need its rate', async () => {
  await open()
  const resets = [...table().querySelectorAll('tbody tr[data-row-id] td:nth-child(5) button')]
  expect(resets.length).toBeGreaterThan(0)
  for (const cell of resets) {
    const card = behind(cell)
    expect(card.textContent).toContain('时区')
    expect(card.textContent).not.toMatch(/已用|上限|[$¥€]/)
  }
})

describe('what needs attention', () => {
  test('it comes before the table and names the budgets that are used up, over while observing, or without a target', async () => {
    await open()
    expect(attention().compareDocumentPosition(table()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(matter('1 条额度已满').textContent).toMatch(/命中的新调用会被拒绝.*用户 lin · 全部模型 · 每天调用次数.*222 \/ 222 次/)
    expect(matter('1 条只观察的额度已超出').textContent).toMatch(/444 万 \/ 333 万 标准 token.*如果执行，本周期会拒绝 17 次/)
    expect(matter('1 条额度的目标已停用或删除').textContent).toContain('Key laptop（lin） · 全部模型 · 累计标准 token')
    fireEvent.click(within(matter('1 条额度已满')).getByRole('link'))
    await waitFor(() => expect(search().rule).toBe('bud_linday00'))
    expect(drawer().textContent).toContain('用户 lin')
  })

  test('models without a list price are listed with the upstream name and the way to price them, never with a key of the config file or an account', async () => {
    const unpriced = [{ model: 'claude-sonnet-5-5', upstream_models: ['glm-relay-5', 'glm-relay-6'] }]
    await open('/budgets', ADMIN, patched({ unpriced_models: unpriced }))
    const item = matter('1 个模型缺少全局参考价')
    expect(item.textContent).toMatch(/claude-sonnet-5-5.*glm-relay-5.*glm-relay-6/)
    expect(item.textContent).toMatch(/都没有全局参考价时.*只缺一部分时照常放行.*计价与额度同步恢复/)
    expect(item.textContent).not.toMatch(/账号|pricing\.models|写入/)
    expect(within(item).getByRole('link', { name: '查看计价设置' }).getAttribute('href')).toBe('/admin/settings?section=pricing#unpriced')
  })

  test('a gateway that lets unpriced calls through does not say they are refused', async () => {
    await open('/budgets', ADMIN, patched({ unpriced: 'allow', unpriced_models: [{ model: 'm', upstream_models: ['m'] }] }))
    expect(matter('1 个模型缺少全局参考价').textContent).toContain('缺价的尝试按 0 计入')
    expect(attention().textContent).not.toContain('参考花费额度会拒绝')
  })

  test.each([
    ['currency_changed', ADMIN, /记账币种已不是 EUR.*命中的新调用会被拒绝/],
    ['on', NO_PRICING, /计价没有启用，这条额度不能计量.*命中的新调用会被拒绝/],
  ] as const)('money budgets that cannot count (%s) are one matter with the reason, and the first few of them', async (budgets, caps, words) => {
    await open('/budgets', caps, {}, { budgets })
    const item = matter('5 条额度不能计量')
    expect(item.textContent).toMatch(words)
    expect(within(item).getAllByRole('link')).toHaveLength(3)
    press('另外 2 项', item)
    expect(within(item).getAllByRole('link')).toHaveLength(5)
    expect(row('all-month').textContent).toMatch(budgets === 'on' ? /US\$|\$/ : /€/)
  })

  test('failing writes of the count log are told with their start and number', async () => {
    await open('/budgets', ADMIN, {}, { budgets: 'log_failing' })
    expect(matter('计数写不进磁盘').textContent).toMatch(/^计数写不进磁盘从.*\d\d:\d\d 开始失败，累计 12 次写入错误.*会少计这段用量.*on_write_error 决定：degrade（缺省）照常放行；deny 时.*返回 503/)
  })

  test('nothing in the section is red, and with nothing to do it says so', async () => {
    await open()
    expect(main().querySelector('.badge--red, .tone-bad, .bar--bad')).toBeNull()
    await leaveApp()
    await open('/budgets', ADMIN, patched({ unpriced_models: [] }, ['bud_alltoken']))
    expect(attention().textContent).toBe('需要处理没有需要处理的额度')
  })
})

describe('the table and its filters', () => {
  test('six columns say how much is used as it is, whose budget it is, and what an observing one would refuse', async () => {
    await open()
    expect(within(table()).getAllByRole('columnheader')).toHaveLength(6)
    expect(rows()).toHaveLength(15)
    expect(row('bud_linwatch').textContent).toMatch(/444 万 \/ 333 万133\.3%.*只观察，已超出如果执行，本周期会拒绝 17 次/)
    expect(row('bud_linwatch').querySelector('.bar--warn')).toBeTruthy()
    expect(row('bud_betaweek').textContent).toMatch(/≈ .*快满了金额偏低：3 次尝试没有参考价/)
    expect(row('bud_betaglms').textContent).toContain('有 1 个别名没有覆盖')
    expect(row('bud_minemain').textContent).toContain('成员自管')
    expect(row('all-month').textContent).toContain('配置文件')
    expect(main().textContent).not.toContain('余额')
  })

  test('one that only observes and is close to its cap says both, and is found under either state', async () => {
    const { rules } = await createWorld({ pricing: 'on', budgets: 'on' }).budgets()
    const close = rules.map((r) => (r.id === 'bud_linwatch' ? { ...r, used: 3_000_000, cap_reached: false } : r))
    for (const state of ['near', 'watching']) {
      await open(`/budgets?state=${state}&metric=tokens&user=usr_lin`, ADMIN, patched({ rules: close }))
      expect(rows()).toEqual(['bud_linwatch'])
      expect(row('bud_linwatch').textContent).toContain('只观察，快满了')
      await leaveApp()
    }
  })

  test('on a phone each row still tells its reset and who manages it', async () => {
    vi.stubGlobal('matchMedia', (media: string) => ({ matches: /max-width: (767|1199)px/.test(media), media, addEventListener() {}, removeEventListener() {} }))
    await open()
    expect(within(table()).getAllByRole('columnheader')).toHaveLength(2)
    expect(row('all-month').textContent).toMatch(/每月参考花费(01-01|12-31) \d\d:\d\d 重置配置文件（只读）/)
    expect(row('bud_betaweek').textContent).toMatch(/每周参考花费周[一日] \d\d:\d\d 重置管理员/)
    expect(row('bud_mineold0').textContent).toMatch(/累计标准 token不会自动重置成员自管/)
  })

  const BANK = 'a[href*="ecb.europa.eu"][target="_blank"][rel="noopener noreferrer"]'
  const quiet = () => expect(main().textContent).not.toMatch(/欧洲央行|汇率|不是账单|两处的数不同|时区重置|×4/)
  const cards = (id: string) => [...row(id).querySelectorAll('.figure')].map((trigger) => [trigger.textContent, behind(trigger)] as const)

  test('the page is free of notes: the weights stand behind the metric, the day and the rate behind the use, the time zone behind the reset', async () => {
    await open('/budgets', ADMIN, {}, { rate: 'live' })
    quiet()
    const [weights, use, zone] = cards('bud_alltoken')
    expect(weights?.[0]).toBe('每天标准 token')
    expect(weights?.[1].textContent).toMatch(/输出 ×4.*合计不加权，两个数不相同$/)
    expect(use?.[1].textContent).toMatch(/两处的数不同$/)
    expect(zone?.[1].textContent).toMatch(/按 Asia\/Shanghai 时区重置$/)
    const money = cards('all-month')
    expect(money.map(([, card]) => card.querySelectorAll(BANK).length)).toEqual([1, 0])
    expect(money[0]?.[1].textContent).toMatch(/两处的数不同.*汇率更新于.*按官方价估算，不是账单.*不是套餐实付/)
  })

  test('on a phone one card, behind the use, holds every note', async () => {
    vi.stubGlobal('matchMedia', (media: string) => ({ matches: /max-width: (767|1199)px/.test(media), media, addEventListener() {}, removeEventListener() {} }))
    await open('/budgets', ADMIN, {}, { rate: 'live' })
    quiet()
    expect(rows().map((id) => cards(id ?? '').length)).toEqual(Array(15).fill(1))
    expect(cards('bud_alltoken')[0]?.[1].textContent).toMatch(/输出 ×4.*两处的数不同.*时区重置$/)
    expect(cards('all-month')[0]?.[1].querySelectorAll(BANK)).toHaveLength(1)
  })

  test('a count kept in memory alone is still said in the open', async () => {
    const { count_log } = await createWorld({ pricing: 'on', budgets: 'on' }).budgets()
    await open('/budgets', ADMIN, patched({ count_log: { ...count_log, storage: 'memory' } }))
    expect(main().querySelector('p.budg-quiet')?.textContent).toBe('计数只保存在内存里，网关重启后从 0 重新计')
  })

  test('an amount that is used up is converted in the section above too, and says by which rate', async () => {
    const { rules } = await createWorld({ pricing: 'on', budgets: 'on' }).budgets()
    await open('/budgets', ADMIN, patched({ rules: rules.map((r) => (r.id === 'bud_weimonth' ? { ...r, cap_reached: true } : r)) }))
    const figure = matter('2 条额度已满').querySelector('.figure')
    expect(figure?.textContent).toMatch(/^¥[\d.]+ \/ ¥[\d.]+$/)
    expect(behind(figure).querySelectorAll(BANK)).toHaveLength(1)
  })

  test('a budget still catching up is marked even when it is also over its cap', async () => {
    await open('/budgets', ADMIN, {}, { budgets: 'backfilling' })
    expect(row('bud_linwatch').textContent).toMatch(/只观察，已超出补算中/)
    expect(row('all-month').textContent).toContain('补算中')
  })

  test.each([
    ['scope=user_project', ['bud_linwatch']],
    ['project=beta', ['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek', 'bud_linwatch']],
    ['user=usr_wei', ['bud_weimonth']],
    ['key=key_lin_main&metric=list_cost', ['all-month', 'bud_betaweek', 'bud_linregex', 'bud_minemain']],
    ['key=not-in-the-store', []],
    ['state=full', ['bud_linday00']],
    ['state=watching', ['bud_linwatch']],
    ['managed_by=member', ['bud_mineci00', 'bud_minemain', 'bud_mineold0']],
    ['managed_by=config', ['all-month']],
  ])('the address %s narrows the table', async (query, ids) => {
    await open(`/budgets?${query}`)
    expect([...rows()].sort()).toEqual(ids)
  })

  test.each([
    ['/projects/beta', '5 条额度', '/admin/budgets?project=beta', '作用于项目beta5 条，含全站额度'],
    ['/keys?key=key_lin_ci', '在团队额度中查看', '/admin/budgets?key=key_lin_ci', '作用于 Keynightly（lin）9 条，含上级 Key、归属人、可用项目和全站的额度'],
  ])('from %s the link leads to as many budgets as were counted there', async (from, name, href, words) => {
    await mountApp(from, {}, ADMIN)
    const link = await waitFor(() => within(main()).getByRole('link', { name }))
    expect(link.getAttribute('href')).toBe(href)
    const counted = Number(/(\d+) 条额度/.exec(main().textContent ?? '')?.[1])
    fireEvent.click(link)
    await waitFor(() => expect(rows()).toHaveLength(counted))
    expect(main().querySelector('.budg-only')?.textContent).toBe(words)
  })

  test('at most four filters are offered, one is written to the address, and a target from a link can be taken off', async () => {
    await open('/budgets?project=beta&scope=user')
    expect(main().querySelectorAll('.fpill')).toHaveLength(4)
    expect(rows()).toEqual([])
    expect(table().textContent).toContain('没有符合筛选条件的额度')
    press('去掉这个条件：beta')
    await waitFor(() => expect(search()).toEqual({ scope: 'user' }))
    fireEvent.keyDown(screen.getByRole('button', { name: /^计什么/ }), { key: 'Enter' })
    fireEvent.click(await screen.findByRole('menuitem', { name: '标准 token' }))
    await waitFor(() => expect(search()).toEqual({ scope: 'user', metric: 'tokens' }))
    expect(rows()).toEqual(['bud_linhides'])
    press('全部清除')
    await waitFor(() => expect(rows()).toHaveLength(15))
  })
})

describe('the drawer', () => {
  test('it shows the whole budget: models, missed aliases, currency, cycle, what is in flight and what is estimated', async () => {
    await open('/budgets?rule=bud_betaweek')
    expect(drawer().textContent).toMatch(/在途.*为上游未报用量的估算.*金额偏低：3 次尝试没有参考价/)
    expect(drawer().textContent).not.toMatch(/两处的数不同|欧洲央行/)
    expect(behind(drawer().querySelector('.figure')).textContent).toMatch(/两处的数不同.*时区重置.*欧洲央行/)
    expect(drawer().textContent).toMatch(/本周期.* – .*起计时刻.*拒绝新调用.*上限币种USD/)
    expect(within(drawer()).getByRole('link', { name: '查看项目' }).getAttribute('href')).toBe('/admin/projects/beta')
    fireEvent.click(within(row('bud_betaglms')).getByRole('link'))
    await waitFor(() => expect(drawer().textContent).toMatch(/glm-\*命中 1 个模型glm-5\.3没有覆盖这些别名：claude-sonnet-5-5/))
    press('关闭', drawer())
    await waitFor(() => expect(search().rule).toBeUndefined())
  })

  test('a budget of the config file can only be reset', async () => {
    await open('/budgets?rule=all-month')
    expect(within(drawer()).getAllByRole('button').map((b) => b.textContent).filter(Boolean)).toEqual([expect.stringMatching(/^≈ ¥/), '清零'])
    expect(drawer().textContent).toContain('写在配置文件里')
  })

  test('without the permission to manage there is nothing to press, and a link to a budget that is gone says so', async () => {
    await open('/budgets?rule=bud_betaweek', READER)
    for (const name of ['新建额度', '修改', '清零', '删除']) expect(screen.queryByRole('button', { name })).toBeNull()
    expect(document.body.textContent).not.toContain('仅限网页登录操作')
    await leaveApp()
    await open('/budgets?rule=bud_gone')
    expect(main().textContent).toContain('链接中的这条额度已经不在了')
  })

  test('an administrator changing a budget of a member is told that it can be changed back', async () => {
    await open('/budgets?rule=bud_mineci00')
    press('修改', drawer())
    expect(drawer().textContent).toContain('成员可以把它改回去。要固定上限，请另建一条')
    type('上限', '444')
    press('保存', drawer())
    await waitFor(() => expect(row('bud_mineci00').textContent).toContain('111 / 444'))
    expect(queries('updateBudget')).toEqual([{ id: 'bud_mineci00', cap: 444 }])
    expect(within(drawer()).getByRole('button', { name: '修改' })).toBeTruthy()
  })

  test('a reset asks first and says what it does; the budget is then no longer used up', async () => {
    await open('/budgets?rule=bud_linday00')
    press('清零', drawer())
    const dialog = screen.getByRole('alertdialog')
    expect(dialog.textContent).toMatch(/用户 lin · 全部模型 · 每天调用次数.*随即放行新调用.*不能撤销/)
    expect(asked.resetBudget).toBeUndefined()
    press('清零', dialog)
    await waitFor(() => expect(row('bud_linday00').textContent).toContain('0 / 222'))
    expect(queries('resetBudget')).toEqual([{ id: 'bud_linday00' }])
    expect(within(attention()).queryByRole('heading', { name: '1 条额度已满' })).toBeNull()
  })

  test('a delete asks first, can be left, and closes the drawer when done', async () => {
    await open('/budgets?rule=bud_mineold0')
    press('删除', drawer())
    press('取消', screen.getByRole('alertdialog'))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(asked.deleteBudget).toBeUndefined()
    press('删除', drawer())
    expect(screen.getByRole('alertdialog').textContent).toContain('不再限制命中的调用')
    press('删除', screen.getByRole('alertdialog'))
    await waitFor(() => expect(rows()).not.toContain('bud_mineold0'))
    expect(search().rule).toBeUndefined()
    expect(main().textContent).not.toContain('已经不在了')
  })
})

describe('a new budget', () => {
  const FILE = { adapter: 'openai-compat', models: ['glm-5.3', { name: 'glm-relay-5', alias: 'claude-sonnet-5-5' }, { name: 'glm-relay-5', alias: 'not-served' }] }

  test('only the aliases an account serves now count, under their upstream name', () => {
    expect(aliasesOf({ file: FILE, models: ['glm-5.3', 'Claude-Sonnet-5-5'] })).toEqual([{ alias: 'claude-sonnet-5-5', model: 'glm-relay-5' }])
    expect(aliasesOf({ file: null, models: ['glm-5.3'] })).toEqual([])
  })

  test('it starts from the project of the address, shows the models and missed aliases of a pattern, and opens once made', async () => {
    const world = createWorld({ pricing: 'on', budgets: 'on' })
    const account = vi.fn<AdminApi['account']>(async (id) => {
      const detail = await world.account(id)
      return { ...detail, file: detail.models.includes('claude-sonnet-5-5') ? FILE : detail.file }
    })
    await open('/budgets?project=beta', ADMIN, { account })
    expect(account).not.toHaveBeenCalled()
    press('新建额度')
    expect(screen.getByLabelText<HTMLSelectElement>('项目').value).toBe('beta')
    fireEvent.click(screen.getByRole('radio', { name: '指定模型' }))
    type('模型写法', 'glm-*')
    await waitFor(() => expect(drawer().textContent).toMatch(/命中 1 个模型glm-5\.3没有覆盖这些别名：claude-sonnet-5-5/))
    type('计什么', 'requests')
    type('上限', '777')
    press('新建', drawer())
    await waitFor(() => expect(queries('createBudget')).toEqual([{ project: 'beta', model_pattern: 'glm-*', metric: 'requests', cap: 777, cycle: 'month', enforce: true, note: '' }]))
    await waitFor(() => expect(search()).toEqual({ project: 'beta', rule: 'bud_dev00001' }))
    await waitFor(() => expect(row('bud_dev00001').textContent).toContain('0 / 777'))
  })

  test('a target of the address that is on no list is still shown as what will be sent', async () => {
    await open('/budgets?user=usr_old')
    press('新建额度')
    await waitFor(() => expect(within(screen.getByLabelText('用户')).getAllByRole('option').length).toBeGreaterThan(1))
    expect(screen.getByLabelText<HTMLSelectElement>('用户').value).toBe('usr_old')
  })

  test('users and keys are offered by name, and lists that cannot be read are told', async () => {
    await open('/budgets', ADMIN, { teamProjects: async () => Promise.reject({ code: 'internal', status: 500 }) })
    press('新建额度')
    expect(await screen.findByText(/有名单没有读到/)).toBeTruthy()
    type('作用于', 'key')
    const names = within(screen.getByLabelText('Key')).getAllByRole('option').map((o) => o.textContent)
    expect(names).toContain('workstation（lin）')
    expect(names).not.toContain('laptop（lin）')
  })

  test('the keys of the config file can be chosen beside those of the store, and are missed when it cannot be read', async () => {
    const config = await createWorld().config()
    const ids = () => within(screen.getByLabelText('Key')).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)
    await open('/budgets', ADMIN, { config: async () => ({ ...config, keys: [...config.keys, { ...config.keys[0]!, id: 'key_lin_main' }, { ...config.keys[0]!, id: 'key_lin_old', origin: 'store' }] }) })
    press('新建额度')
    type('作用于', 'key')
    await waitFor(() => expect(ids()).toEqual(expect.arrayContaining(['key_lin_main', 'team-a', 'lab'])))
    expect(ids()).not.toContain('key_lin_old')
    expect(ids().filter((id) => id === 'key_lin_main')).toHaveLength(1)
    await leaveApp()
    await open('/budgets', ADMIN, { config: async () => Promise.reject({ code: 'internal', status: 500 }) })
    press('新建额度')
    expect(await screen.findByText(/有名单没有读到/)).toBeTruthy()
  })
})

describe('what is missing around it', () => {
  test('with no budget at all the table stays, says so, and one can be made in either language', async () => {
    for (const [lang, none, make] of [['zh-CN', '还没有额度', '新建额度'], ['en', 'No budgets yet', 'New budget']] as const) {
      await act(async () => void (await i18n.changeLanguage(lang)))
      await mountApp('/budgets', {}, ADMIN, { budgets: 'empty' })
      await waitFor(() => expect(main().querySelector('table')?.textContent).toContain(none))
      expect(screen.getByRole('button', { name: make })).toBeTruthy()
      await leaveApp()
    }
  })

  test('without the ledger nothing speaks of call statistics, and without prices money cannot be chosen', async () => {
    await open('/budgets?rule=bud_alltoken', withoutLedger(NO_PRICING))
    expect(document.body.textContent).not.toContain('调用统计')
    press('新建额度')
    expect(await screen.findByText('计价没有启用，不能按参考花费设额度')).toBeTruthy()
  })

  test('while it is read and when it fails there is no table, and a later failure keeps what was read', async () => {
    let fail = true
    const world = createWorld({ pricing: 'on', budgets: 'on' })
    await mountApp('/budgets', { budgets: async () => (fail ? Promise.reject({ code: 'network_error', status: 0 }) : world.budgets()) }, ADMIN)
    const again = await screen.findByRole('button', { name: '重试' })
    expect(screen.queryByRole('table')).toBeNull()
    fail = false
    fireEvent.click(again)
    await screen.findByRole('table', { name: '全部额度' })
    fail = true
    await comeBack()
    expect(await screen.findByRole('button', { name: '重试' })).toBeTruthy()
    expect(rows()).toHaveLength(15)
  })

  test('English has every word of the page and the drawer', async () => {
    await act(async () => void (await i18n.changeLanguage('en')))
    await mountApp('/budgets?rule=bud_linwatch', {}, ADMIN, { budgets: 'log_failing', pricing: 'unpriced' })
    await waitFor(() => expect(drawer().textContent).toContain('17 calls would have been refused'))
    expect(document.body.textContent).toMatch(/Counts cannot be written to disk.*2 models have no global list price/)
    expect(document.body.textContent).not.toMatch(/[一-鿿]/)
  })
})
