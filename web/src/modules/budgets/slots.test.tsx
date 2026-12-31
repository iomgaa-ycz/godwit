import '../../i18n'
import { act, screen, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, beforeEach, describe, expect, test } from 'vitest'
import type { AdminApi } from '../../data/api'
import type { Capabilities } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { asked, leaveApp, main, MEMBER_CAPABILITIES, mountApp, settled, TEAM_ADMIN_CAPABILITIES, withBudgets, withoutLedger, withPricing } from '../../mock/harness'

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
})

const ADMIN = withBudgets(TEAM_ADMIN_CAPABILITIES)
const MEMBER = withBudgets(MEMBER_CAPABILITIES)

describe('with budgets on, and pricing and the ledger off', () => {
  test.each([
    ['/projects/beta', ADMIN, '.lone-metrics .proj-kpis'],
    ['/my', MEMBER, '.my-sums'],
    ['/my/projects/beta', MEMBER, '.lone-metrics .my-kpis'],
    ['/keys?key=key_lin_main', ADMIN, '.keys-insp'],
    ['/my/keys?key=key_lin_main', MEMBER, '.keys-insp'],
  ])('%s still has its slot, with every word there in both languages', async (path, caps, at) => {
    for (const [lang, words, count] of [['zh-CN', '团队额度', /\d+ 条额度/], ['en', 'Team budgets', /\d+ budgets?/]] as const) {
      await act(async () => void (await i18n.changeLanguage(lang)))
      await mountApp(path, {}, withoutLedger(caps))
      await waitFor(() => expect(main().querySelector(at)?.textContent).toMatch(count))
      expect(main().querySelector(at)?.textContent).toContain(words)
      expect(asked.callsStats ?? asked.myCallsStats).toBeUndefined()
      await leaveApp()
    }
    expect(missing).toEqual([])
  })
})

const never = () => new Promise<never>(() => {})
const NONE = { from: '2026-12-17T08:00:00.000Z', to: '2026-12-17T08:00:00.000Z' }

describe('with budgets, pricing and the ledger on, a project page without statistics', () => {
  const cases: [string, Capabilities, keyof AdminApi, string][] = [
    ['/projects/beta', ADMIN, 'callsStats', '.lone-metrics .proj-kpis'],
    ['/my/projects/beta', MEMBER, 'myCallsStats', '.lone-metrics .my-kpis'],
  ]
  test.each(cases)('%s stands while they are read, when they fail and when the window is empty, and shows no spend', async (path, caps, method, at) => {
    const world = createWorld({ me: caps.actor?.id, pricing: 'on', budgets: 'on' })
    const empty = async (query: never) => {
      const answer = await (world[method] as (q: never) => Promise<{ window: object }>)(query)
      return { ...answer, window: { ...answer.window, ...NONE }, buckets: [] }
    }
    for (const answer of [never, async () => Promise.reject({ code: 'ledger_not_ready', status: 503 }), empty]) {
      await mountApp(path, { [method]: answer }, withPricing(caps))
      await waitFor(() => expect(main().querySelector(at)?.textContent).toMatch(/团队额度\d+ 条额度/))
      expect(main().querySelector(at)?.textContent).not.toMatch(/花费|¥/)
      expect(main().textContent).not.toContain('此区块暂时无法显示')
      await leaveApp()
    }
  })

  test('with statistics the budgets stand beside the spend, in the place they had', async () => {
    await mountApp('/projects/beta', {}, withPricing(ADMIN))
    await settled()
    expect(main().querySelector('.lone-metrics')).toBeNull()
    expect(main().querySelector('.proj-hero .proj-kpis')?.textContent).toMatch(/花费.*团队额度\d+ 条额度/)
  })
})

describe('the page of the budgets', () => {
  test('an administrator reaches it from the side bar', async () => {
    await mountApp('/budgets', {}, ADMIN)
    expect(await screen.findByRole('heading', { level: 1, name: '团队额度' })).toBeTruthy()
    await waitFor(() => expect(main().textContent).toMatch(/\d+ 条额度/))
    const link = within(document.querySelector('.rail') as HTMLElement).getByRole('link', { name: '团队额度' })
    expect([link.getAttribute('href'), link.getAttribute('aria-current')]).toEqual(['/admin/budgets', 'page'])
  })

  test.each<[string, Capabilities, string]>([
    ['the plugin off', TEAM_ADMIN_CAPABILITIES, '这个网关没有启用团队额度'],
    ['no permission', { ...ADMIN, permissions: ADMIN.permissions.filter((p) => p !== 'budgets.read_all') }, '你没有查看这一页的权限'],
  ])('with %s it says so, reads nothing and has no entry', async (_, caps, words) => {
    await mountApp('/budgets', {}, caps)
    await waitFor(() => expect(main().textContent).toContain(words))
    expect(asked.budgets).toBeUndefined()
    expect(document.querySelector('.rail a[href="/admin/budgets"]')).toBeNull()
  })
})
