import { act } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'
import { router } from '../app/router'
import { leaveApp, mountApp, search, settled, where } from '../mock/harness'
import { accountEditLink, myPricingGapLink, pricingGapLink, accountLink, callLink, callsLink, eventSheetLink, hrefOf, keysLink, linkTo, myCallLink, myCallsLink, myHomeLink, myKeysLink, myProjectLink, myProjectsLink, plainLink, projectLink, refusedLink, settingsLink, teamLink, unpricedPricesLink, wantsUnpriced, withHash } from './links'

afterEach(leaveApp)

test('a plain href is mounted under the console base', () => {
  expect(hrefOf(callLink('100003', '2026-12-16T01:00:00.000000001Z'))).toBe('/admin/calls/100003?process=2026-12-16T01%3A00%3A00.000000001Z')
  expect(hrefOf(plainLink('/accounts', { section: 'modes' }))).toBe('/admin/accounts?section=modes')
  expect(hrefOf(projectLink('demo'))).toBe('/admin/projects/demo')
})

test('a plain href carries params, search and hash', () => {
  const link = withHash(linkTo('/projects/$name', { period: '7d' }, { name: 'a b' }, {}), 'top')
  expect(hrefOf(link)).toBe('/admin/projects/a%20b?period=7d#top')
})

test('a plain href never doubles the base separator', () => {
  expect(hrefOf(plainLink('/calls'))).toBe('/admin/calls')
  expect(hrefOf(plainLink('/calls', { period: '24h' }))).toBe('/admin/calls?period=24h')
})

test('an account link keeps its ID whole, and an ID that reads as the add page goes to the detail path', () => {
  expect(hrefOf(accountLink('glm-1'))).toBe('/admin/accounts/glm-1')
  for (const id of ['new', 'New', 'NEW']) expect(hrefOf(accountLink(id))).toBe(`/admin/accounts/${id}/detail`)
  for (const id of ['by', 'edit']) expect(hrefOf(accountLink(id))).toBe(`/admin/accounts/${id}`)
  expect(hrefOf(accountLink('qwen.backup'))).toBe('/admin/accounts/qwen.backup')
  expect(hrefOf(accountEditLink('qwen.backup'))).toBe('/admin/accounts/qwen.backup/edit')
})

test('a call link keeps the process start whole, so two processes in the same millisecond stay two calls', () => {
  const a = callLink('7', '2026-12-16T01:00:00.123000001Z')
  const b = callLink('7', '2026-12-16T01:00:00.123000002Z')
  expect(a.search).toEqual({ process: '2026-12-16T01:00:00.123000001Z' })
  expect(b.search).toEqual({ process: '2026-12-16T01:00:00.123000002Z' })
  expect(hrefOf(a)).not.toBe(hrefOf(b))
})

test('a call link puts the id alone in the path and the process start in the query, never in the path', () => {
  const link = callLink('12345678901234567890123456789012', '2026-12-16T01:00:00.000000001Z')
  expect(link.to).toBe('/calls/$id')
  expect(link.params).toEqual({ id: '12345678901234567890123456789012' })
  expect(hrefOf(link)).not.toContain('@')
  expect(callLink('5').search).toEqual({})
})

test('a project name that is a safe path segment has its own path, and every other name goes through the query', () => {
  for (const name of ['smoke-a', 'a_b', 'A1', 'None']) expect([projectLink(name).to, projectLink(name).params]).toEqual(['/projects/$name', { name }])
  for (const name of ['.', '..', 'a/b', 'a\\b', '.hidden', 'a.b', 'a%2Fb', '中文', 'by-name', 'By-Name', 'x'.repeat(2) + ' y']) {
    const link = projectLink(name)
    expect([link.to, link.search.name], name).toEqual(['/projects/by-name', name])
    expect(link.params).toBeUndefined()
  }
  expect(hrefOf(projectLink('a/b'))).toBe('/admin/projects/by-name?name=a%2Fb')
})

test('the no-project group is the calls list for that group', () => {
  for (const name of [null, 'none']) expect([projectLink(name).to, projectLink(name).search.project]).toEqual(['/calls', 'none'])
})

test('the calls link carries the current window, except for running calls and links that set their own', () => {
  expect(callsLink({ result: 'running' }).search).toEqual({ result: 'running' })
  expect(callsLink({ period: '24h', result: 'recovered' }).search).toEqual({ period: '24h', result: 'recovered' })
  expect(refusedLink().to).toBe('/calls/refused')
})

test('a link carries the current span only when both ends are whole millisecond counts a request can name', () => {
  const at = (query: string) => {
    window.history.replaceState(null, '', `/admin/${query}`)
    return callsLink({}).search
  }
  try {
    expect(at('?from=1000&to=2000')).toMatchObject({ from: 1000, to: 2000 })
    expect(at('?from=1000&to=10000000000000')).toMatchObject({ from: 1000, to: 10_000_000_000_000 })
    for (const query of ['?from=1000&to=9999999999999999', '?from=1e12&to=2e12', '?from=-5&to=100', '?from=1000', '?from=abc&to=2000', '?from=01000&to=02000', '?from=0&to=1000', '?from=2000&to=1000', '?from=1000&to=253402300800000']) expect(at(query), query).not.toHaveProperty('from')
  } finally {
    window.history.replaceState(null, '', '/')
  }
})

test('the event panel link is the page the reader is on with ev added, other keys kept, and an earlier ev replaced', () => {
  const at = { pathname: '/accounts', search: { bucket: 'attention', ev: 'old' } }
  expect(eventSheetLink('ev-x', at)).toEqual({ to: '/accounts', search: { bucket: 'attention', ev: 'ev-x' } })
  expect(hrefOf(eventSheetLink('ev-x', { pathname: '/calls/100006', search: { process: 'p', tab: undefined } }))).toBe('/admin/calls/100006?process=p&ev=ev-x')
})

test('the pages of the team and of a member have links of their own', () => {
  expect(hrefOf(teamLink())).toBe('/admin/team')
  expect(hrefOf(teamLink('groups', { group: 'a b' }))).toBe('/admin/team?tab=groups&group=a+b')
  expect(hrefOf(teamLink('members', { user: 'usr_1' }))).toBe('/admin/team?tab=members&user=usr_1')
  expect(hrefOf(keysLink())).toBe('/admin/keys')
  expect(hrefOf(keysLink('key_1', { owner: 'usr_1' }))).toBe('/admin/keys?owner=usr_1&key=key_1')
  expect(hrefOf(myHomeLink())).toBe('/admin/my')
  expect(hrefOf(myKeysLink('key_1'))).toBe('/admin/my/keys?key=key_1')
  expect(hrefOf(myProjectsLink())).toBe('/admin/my/projects')
  expect(hrefOf(myCallLink('7', '2026-12-16T01:00:00.123000001Z'))).toBe('/admin/my/calls/7?process=2026-12-16T01%3A00%3A00.123000001Z')
  expect(hrefOf(myCallLink('7'))).toBe('/admin/my/calls/7')
})

test('a project of a member follows the rule of the projects: a personal or unsafe name goes through the query, none is a filter of the calls', () => {
  expect(hrefOf(myProjectLink('beta'))).toBe('/admin/my/projects/beta')
  for (const name of ['~lin', 'lab/eval', 'by-name', '.', '..']) {
    const link = myProjectLink(name)
    expect([link.to, link.search.name], name).toEqual(['/my/projects/by-name', name])
  }
  for (const link of [projectLink('.'), projectLink('..'), myProjectLink('.'), myProjectLink('..')]) expect(new URL(hrefOf(link), 'http://h').pathname).toMatch(/\/projects\/by-name$/)
  for (const name of [null, 'none']) expect(myProjectLink(name)).toMatchObject({ to: '/my/calls', search: { project: 'none' } })
})

test('the calls of a member carry the window except for the calls in flight', () => {
  expect(myCallsLink({ project: 'beta' })).toEqual({ ...callsLink({ project: 'beta' }), to: '/my/calls' })
  expect(myCallsLink({ result: 'running' }).search).toEqual({ result: 'running' })
})

test('each count of calls with no money opens the calls it counted, inside the scope it was counted in', () => {
  const at = { period: '7d', project: 'alpha' }
  expect(hrefOf(pricingGapLink('unpriced_calls', at))).toBe('/admin/calls?period=7d&project=alpha&pricing_status=unpriced')
  expect(hrefOf(pricingGapLink('list_unpriced_calls', at))).toBe('/admin/calls?period=7d&project=alpha&list_unpriced=1')
  expect(hrefOf(pricingGapLink('cost_missing_calls', at))).toBe('/admin/calls?period=7d&project=alpha&cost_missing=1')
  expect(hrefOf(myPricingGapLink('list_unpriced_calls', at))).toBe('/admin/my/calls?period=7d&project=alpha&list_unpriced=1')
  expect(hrefOf(myPricingGapLink('cost_missing_calls'))).toBe('/admin/my/calls?cost_missing=1')
})

test('what the link to the missing prices asks for is still there once the settings page is open, and no other link to it asks', async () => {
  for (const [link, asks] of [[unpricedPricesLink(), true], [settingsLink('pricing'), false]] as const) {
    await mountApp('/')
    await act(() => router.navigate({ to: link.to, search: link.search, hash: link.hash } as never))
    await settled()
    expect([where(), search().section, wantsUnpriced(router.state.location)]).toEqual([hrefOf(link), 'pricing', asks])
    await leaveApp()
  }
})
