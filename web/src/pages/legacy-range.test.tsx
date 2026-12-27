import '../i18n'
import { waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../app/router'
import { entries, leaveApp, main, mountApp, queries, search, settled, where } from '../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const PAGES = [
  ['home', '/', '/admin/'],
  ['project', '/projects/alpha', '/admin/projects/alpha'],
  ['project by name', '/projects/by-name?name=a%2Fb', '/admin/projects/by-name'],
  ['refused', '/calls/refused', '/admin/calls/refused'],
] as const

const sep = (path: string): string => (path.includes('?') ? '&' : '?')

test.each(PAGES)('%s: the old range word is written once as period=24h, with no new history entry', async (_page, path, base) => {
  await mountApp(`${path}${sep(path)}range=24h`)
  await settled()
  await waitFor(() => expect(search()).toMatchObject({ period: '24h' }))
  expect(search()).not.toHaveProperty('range')
  expect(where().startsWith(base)).toBe(true)
  if (path.includes('name=')) expect(search()).toMatchObject({ name: 'a/b' })
  expect(where()).toContain('period=24h')
  expect(entries()).toBe(1)
  const href = where()
  await settled()
  expect(where()).toBe(href)
  expect(entries()).toBe(1)
})

test.each(PAGES)('%s: range=12h reads as the last day too, and a period or a span in the address wins', async (_page, path) => {
  const open = async (query: string) => {
    await mountApp(`${path}${sep(path)}${query}`)
    await settled()
    await waitFor(() => expect(search()).not.toHaveProperty('range'))
    const found = { ...search() }
    await leaveApp()
    return found
  }
  expect(await open('range=12h')).toMatchObject({ period: '24h' })
  expect(await open('range=24h&period=7d')).toMatchObject({ period: '7d' })
  const span = await open('range=24h&from=1000&to=2000')
  expect(span).toMatchObject({ from: 1000, to: 2000 })
  expect(span).not.toHaveProperty('period')
})

test.each(PAGES)('%s: an end of a span without the other end does not make a span, so the word still becomes period=24h', async (_page, path) => {
  await mountApp(`${path}${sep(path)}range=24h&from=5000`)
  await waitFor(() => expect(search()).not.toHaveProperty('range'))
  expect(search()).toMatchObject({ from: 5000, period: '24h' })
})

test.each(PAGES)('%s: a span the page refuses stays in the address as written, and only the word goes', async (_page, path) => {
  await mountApp(`${path}${sep(path)}range=24h&from=5000&to=1000`)
  await waitFor(() => expect(search()).not.toHaveProperty('range'))
  expect(search()).toMatchObject({ from: 5000, to: 1000 })
  expect(search()).not.toHaveProperty('period')
})

test('a project page that has no name is still rewritten, so the rewrite does not depend on the name being there', async () => {
  await mountApp('/projects/by-name?range=24h')
  await waitFor(() => expect(search()).toMatchObject({ period: '24h' }))
  expect(search()).not.toHaveProperty('range')
  expect(entries()).toBe(1)
})

test('the other keys of the project page and the hash stay as they were', async () => {
  await mountApp('/projects/alpha?tab=calls&result=recovered&page=2&range=24h#note')
  await waitFor(() => expect(search()).toMatchObject({ period: '24h' }))
  expect(search()).toMatchObject({ tab: 'calls', result: 'recovered', page: 2 })
  expect(where()).toContain('#note')
  expect(entries()).toBe(1)
})

test('after the rewrite the switcher on the project page shows the last 24 hours and the counts are asked for that window', async () => {
  await mountApp('/projects/alpha?range=24h')
  await settled()
  await waitFor(() => expect(search()).toMatchObject({ period: '24h' }))
  const chosen = [...main().querySelectorAll('.seg__item')].find((b) => b.getAttribute('aria-checked') === 'true')
  expect(chosen?.textContent).toBe('过去 24 小时')
  expect(queries('callsStats').find((q) => q.project === 'alpha')).toMatchObject({ period: 'last:24h' })
  expect(queries('callsStats').some((q) => q.period === '7d')).toBe(false)
})

test('after the rewrite the switcher on the home page shows the last 24 hours', async () => {
  await mountApp('/?range=24h')
  await settled()
  await waitFor(() => expect(search()).toMatchObject({ period: '24h' }))
  const chosen = [...main().querySelectorAll('.seg__item')].find((b) => b.getAttribute('aria-checked') === 'true')
  expect(chosen?.textContent).toBe('过去 24 小时')
  expect(router.state.location.pathname).toBe('/')
})
