import '../i18n'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'
import type { CallsStatsView } from '../data/contract'
import { createWorld } from '../mock/contract/world'
import { leaveApp, main, mountApp, settled } from '../mock/harness'

afterEach(leaveApp)

const world = createWorld()
const mono = (el: Element | null): boolean => el?.closest('.mono') != null

test('the reload reason on the gateway page is words, not set in Mono', async () => {
  const last = { results: [{ source: 'godwit.yaml', result: 'invalid' as const, reason: 'proxy is invalid' }], watch_errors: [], at: '2026-12-17T07:59:00.123Z' }
  await mountApp('/settings?section=gateway', { status: async () => ({ ...(await world.status()), last_reload: last }) })
  const words = await screen.findByText('proxy 不合法')
  expect(mono(words)).toBe(false)
})

test('the reload reason under the account form is words, not set in Mono', async () => {
  const reload = { results: [{ source: 'godwit.yaml', result: 'invalid' as const, reason: 'proxy is invalid' }], watch_errors: [] }
  await mountApp('/accounts/new?preset=glm-coding', { createAccount: async (b) => ({ account: b.account, result: 'applied', reload }) })
  fireEvent.change(await screen.findByLabelText('API key'), { target: { value: 'TEST-ONLY-fake-key' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  const words = await screen.findByText(/proxy 不合法/)
  expect(mono(words)).toBe(false)
})

const noKey = () => async (q: unknown): Promise<CallsStatsView> => {
  const a = await world.callsStats(q as Parameters<typeof world.callsStats>[0])
  const groups = (q as { dimension?: string }).dimension === 'key_id' ? [{ ...(a.groups?.[0] as NonNullable<CallsStatsView['groups']>[number]), key: null, calls: 3 }, { ...(a.groups?.[0] as NonNullable<CallsStatsView['groups']>[number]), key: 'team-a', calls: 2 }] : a.groups
  return { ...a, groups } as CallsStatsView
}

test('on the refused page the words for a call with no key are not in Mono, a key is', async () => {
  await mountApp('/calls/refused', { callsStats: noKey() })
  const none = await screen.findByText('没认出 key', { selector: '.lgroup__text' })
  expect(mono(none)).toBe(false)
  expect(mono(await screen.findByText('team-a', { selector: '.lgroup__text' }))).toBe(true)
})

test('on the home page the words for a refused call with no key are not in Mono, a key is', async () => {
  await mountApp('/', { callsStats: noKey() })
  await settled()
  fireEvent.click(await screen.findByRole('button', { name: /^显示其余 \d+ 项$/ }))
  const none = await screen.findByText('没认出 key')
  expect(mono(none)).toBe(false)
  expect(mono(await screen.findByText('team-a'))).toBe(true)
})

test('a project, model or key with a Chinese name is set in Sans on the calls and the call page', async () => {
  const names = { project: '文献筛查', model: '临床模型', key_id: '临床组' }
  const chinese = <T extends object>(call: T): T => ({ ...call, ...names })
  const shown = async (name: string) => {
    const found = (await screen.findAllByText(name)).map(mono)
    expect(found, name).toEqual(found.map(() => false))
  }
  await mountApp('/calls', {
    calls: async (q) => {
      const page = await world.calls(q)
      return { ...page, rows: page.rows.map(chinese) }
    },
  })
  await shown(names.project)
  await shown(names.model)
  await leaveApp()
  const id = (await world.calls({ period: '7d', limit: 1 })).rows[0]?.id as string
  await mountApp(`/calls/${id}`, { call: async (of) => chinese(await world.call(of)) })
  for (const name of Object.values(names)) await shown(name)
})

const withHeaders = (headers: Record<string, string>) => async (id: string) => ({ ...(await world.call(id)), sent_headers: headers })

test('a call that sent no headers says none outside Mono; headers are in Mono', async () => {
  const id = (await world.calls({ period: '7d', limit: 1 })).rows[0]?.id as string
  await mountApp(`/calls/${id}?tab=received`, { call: withHeaders({}) })
  const empty = (await screen.findByText('发出的 X-Godwit- 头')).nextElementSibling as HTMLElement
  expect(empty.textContent).toBe('没有')
  expect(empty.classList.contains('mono')).toBe(false)
  await leaveApp()
  await mountApp(`/calls/${id}?tab=received`, { call: withHeaders({ 'X-Godwit-Test': 'a' }) })
  const full = (await screen.findByText('发出的 X-Godwit- 头')).nextElementSibling as HTMLElement
  expect([...full.querySelectorAll('dt, dd')].map((el) => el.textContent)).toEqual(['X-Godwit-Test', 'a'])
  expect(full.classList.contains('mono')).toBe(true)
})

/** The two lines of the summary cell, each with whether any of it is in Mono. */
const presetCell = async (): Promise<[string | null, boolean][]> => {
  await waitFor(() => expect(main().querySelector('.acct-two')).not.toBeNull())
  return [...(main().querySelector('.acct-two') as HTMLElement).children].map((line) => [line.textContent, line.matches('.mono') || line.querySelector('.mono') !== null])
}

test('the name of a preset, or the words for none, is not in Mono; its IDs are', async () => {
  await mountApp('/accounts/custom-a')
  expect((await presetCell())[0]).toEqual(['自定义端点', false])
  await leaveApp()
  await mountApp('/accounts/glm-main')
  expect(await presetCell()).toEqual([
    ['GLM Coding Plan', false],
    ['glm-coding · openai-compat', true],
  ])
})
