import '../i18n'
import type { Context } from '@deepseek-ai/cordis'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES } from '../data/contract'
import { MEMBER_CAPABILITIES } from '../mock/contract/samples'
import { leaveApp, main, mountApp, settled, withPricing } from '../mock/harness'
import { registerSlot, type AttentionReport } from './index'

vi.setConfig({ testTimeout: 30_000 })

const say = vi.hoisted(() => ({ report: null as AttentionReport | null, broken: false, brokenRow: '' }))
vi.mock('../modules/pricing/overview/register', () => ({
  registerPricingOverview: (ctx: Context) =>
    registerSlot(ctx, 'overview:attention', {
      id: 'probe',
      order: 5,
      useReport: () => {
        if (say.broken) throw new Error('probe broke')
        return say.report
      },
    }),
}))
vi.mock('../modules/pricing/settings/register', () => ({
  registerPricingSettings: (ctx: Context) => registerSlot(ctx, 'settings:sections', { id: 'pricing', section: 'pricing', order: 50, labelKey: 'pricing:section', render: () => <p>probe section</p> }),
}))
vi.mock('../modules/pricing/calls/register', () => ({
  registerPricingCalls: (ctx: Context) => {
    registerSlot(ctx, 'calls:columns', { id: 'probe', order: 10, header: () => 'PROBE', cell: (row, rates) => `${row.id} ${rates.currency} ${row.cost_micros}`, foot: (rates) => <p>foot {rates.display_currency}</p> })
    registerSlot(ctx, 'call:sections', { id: 'probe', order: 10, render: ({ call }) => <p>section {call.id}</p> })
    registerSlot(ctx, 'call:attempt', { id: 'probe', order: 10, render: ({ call, record }) => <p>attempt {call.id} {record.seq}</p> })
  },
}))
vi.mock('../modules/pricing/projects/register', () => ({
  registerPricingProjects: (ctx: Context) => registerSlot(ctx, 'project:metrics', { id: 'probe', order: 10, render: ({ project, stats }) => <p>metric {project} {stats?.currency}</p>, foot: () => <p>metric foot</p> }),
}))
vi.mock('../modules/pricing/accounts/register', () => ({
  registerPricingAccounts: (ctx: Context) => registerSlot(ctx, 'accounts:columns', { id: 'probe', order: 10, header: () => 'PROBE', cell: (a, { day }) => `${a.id} ${day?.currency}`, foot: () => <p>accounts foot</p> }),
}))
vi.mock('../modules/pricing/member/register', () => ({
  registerPricingMember: (ctx: Context) => {
    registerSlot(ctx, 'my:calls:columns', { id: 'probe', order: 10, header: () => 'PROBE', cell: (row) => {
      if (row.id === say.brokenRow) throw new Error('one cell broke')
      return `${row.id} ${row.list_cost_micros}`
    } })
    registerSlot(ctx, 'my:call:sections', { id: 'probe', order: 10, render: ({ call }) => <p>section {call.id}</p> })
    registerSlot(ctx, 'my:call:attempt', { id: 'probe', order: 10, render: ({ record }) => <p>attempt {record.seq}</p> })
    registerSlot(ctx, 'my:home:metrics', { id: 'probe', order: 10, render: () => <div><dt>probe</dt><dd>home metric</dd></div>, foot: ({ stats }) => <p>home foot {stats?.currency}</p> })
    registerSlot(ctx, 'my:project:metrics', { id: 'probe', order: 10, render: ({ project }) => <p>metric {project}</p>, foot: () => <p>project foot</p> })
  },
}))

afterEach(async () => {
  say.report = null
  say.broken = false
  vi.restoreAllMocks()
  await leaveApp()
})

const ADMIN = withPricing(SINGLE_ADMIN_CAPABILITIES)
const MEMBER = withPricing(MEMBER_CAPABILITIES)
const clear = { accounts: async () => ({ snapshot_at: '2026-12-17T00:00:00.000Z', discovery_storage: 'file' as const, accounts: [] }) }
const attention = () => main().querySelector('.ov-lower__left') as HTMLElement

describe('what needs attention on the overview', () => {
  test('with pricing off the card has the rows it had, and a contribution that is not there adds none', async () => {
    say.report = { rows: [{ key: 'probe', body: 'probe row' }], failures: [], waiting: false, note: null }
    await mountApp('/')
    await settled()
    await waitFor(() => expect(attention().querySelectorAll('.attn__row').length).toBeGreaterThan(0))
    expect(attention().textContent).not.toContain('probe row')
  })

  test('rows of every contribution share one card, in the order the contributions are given', async () => {
    say.report = { rows: [{ key: 'probe', body: 'probe row' }], failures: [], waiting: false, note: null }
    await mountApp('/', {}, ADMIN)
    await waitFor(() => expect(attention().querySelectorAll('.attn__row').length).toBeGreaterThan(1))
    expect(attention().querySelectorAll('.attn')).toHaveLength(1)
    expect(attention().querySelector('.attn__row')?.textContent).toContain('probe row')
  })

  test('a contribution still waiting, one that could not look and one that broke each keep the card from saying all is clear', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const quiet = { ...clear, callsStats: async () => Promise.reject({ code: 'not_used', status: 500 }) }
    const noLedger = { ...ADMIN, features: { ...ADMIN.features, ledger: false } }
    say.report = { rows: [], failures: [], waiting: true, note: null }
    await mountApp('/', quiet, noLedger)
    await waitFor(() => expect(attention().querySelector('[aria-busy="true"]')?.textContent).toBe('正在读取'))
    await leaveApp()
    say.report = { rows: [], failures: [], waiting: false, note: 'probe could not look' }
    await mountApp('/', quiet, noLedger)
    await waitFor(() => expect(attention().textContent).toContain('probe could not look'))
    await leaveApp()
    say.report = null
    say.broken = true
    await mountApp('/', quiet, noLedger)
    await waitFor(() => expect(attention().textContent).toContain('此区块暂时无法显示'))
    say.broken = false
    await act(async () => fireEvent.click(within(attention()).getByRole('button', { name: '重试' })))
    await waitFor(() => expect(attention().textContent).toContain('此刻没有要你处理的事'))
  })
})

describe('where the slots of the other pages are', () => {
  test('calls: a right-aligned last column with the rates of the answer, a foot, a section and an extra for each attempt', async () => {
    await mountApp('/calls', {}, ADMIN)
    await settled()
    const heads = [...main().querySelectorAll('thead th')]
    expect(heads.at(-1)?.textContent).toBe('PROBE')
    const cell = main().querySelector('tbody tr td:last-child') as HTMLElement
    expect(cell.className).toContain('num')
    expect(cell.textContent).toMatch(/^\d+ USD (\d+|null)$/)
    expect(main().textContent).toContain('foot CNY')
    await leaveApp()
    await mountApp('/calls/100017', {}, ADMIN)
    await settled()
    expect(main().textContent).toContain('section 100017')
    for (const b of main().querySelectorAll('.calls-tl__toggle[aria-expanded="false"]')) fireEvent.click(b)
    expect(main().textContent).toContain('attempt 100017 1')
  })

  test('projects, accounts and settings', async () => {
    await mountApp('/projects/alpha', {}, ADMIN)
    await settled()
    expect(main().querySelector('.proj-kpis')?.textContent).toContain('metric alpha USD')
    expect(main().querySelector('.proj-hero')?.textContent).toContain('metric foot')
    await leaveApp()
    await mountApp('/accounts', {}, ADMIN)
    await settled()
    await waitFor(() => expect(main().querySelector('tbody')?.textContent).toMatch(/ USD/))
    expect(main().textContent).toContain('accounts foot')
    await leaveApp()
    await mountApp('/settings?section=pricing', {}, ADMIN)
    expect(await screen.findByText('probe section')).toBeTruthy()
    expect(within(main()).getByRole('link', { name: '价格' }).getAttribute('href')).toBe('/admin/settings?section=pricing')
  })

  test('the member pages have their own, and one broken cell leaves the others', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await mountApp('/my', {}, MEMBER)
    await settled()
    expect(main().querySelector('.my-sums')?.textContent).toContain('home metric')
    expect(main().textContent).toContain('home foot USD')
    await leaveApp()
    await mountApp('/my/projects/beta', {}, MEMBER)
    await settled()
    expect(main().querySelector('.my-kpis')?.textContent).toContain('metric beta')
    expect(main().textContent).toContain('project foot')
    await leaveApp()
    say.brokenRow = '100003'
    await mountApp('/my/calls', {}, MEMBER)
    await settled()
    const cells = [...main().querySelectorAll('tbody tr td:last-child')].map((c) => c.textContent)
    expect(cells.filter((c) => c === '此区块暂时无法显示')).toHaveLength(1)
    expect(cells.filter((c) => /^\d+ (\d+|null)$/.test(c ?? ''))).toHaveLength(cells.length - 1)
    await leaveApp()
    await mountApp(`/my/calls/${cells.find((c) => c !== '此区块暂时无法显示')?.split(' ')[0]}`, {}, MEMBER)
    await settled()
    expect(main().textContent).toMatch(/section \d+/)
    expect(main().querySelector('.my-tl')?.textContent).toContain('attempt 1')
  })
})
