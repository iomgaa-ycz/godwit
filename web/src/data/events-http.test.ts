// @vitest-environment node
import { afterEach, expect, test, vi } from 'vitest'
import { EVENT_IDS, eventDetail, eventsAnswer } from '../mock/contract/events'
import { routes } from './http'

const seen: string[] = []
function serve(answer: unknown): void {
  seen.length = 0
  vi.stubGlobal('fetch', async (url: string) => {
    seen.push(url)
    return new Response(JSON.stringify(answer), { status: 200 })
  })
}
afterEach(() => vi.unstubAllGlobals())

const LOCAL = { code: 'bad_request', status: 0, local: true }

test.each([
  ['six kinds', () => routes.events({ kind: 'quota_exhausted,rate_limited,upstream_down,credential_locked,slow_first_token,rate_limited' })],
  ['an empty kind', () => routes.events({ kind: 'rate_limited,,upstream_down' })],
  ['an unknown kind', () => routes.events({ kind: 'rate_limited,melted' })],
  ['a limit of zero', () => routes.events({ limit: 0 })],
  ['a limit of 501', () => routes.events({ limit: 501 })],
  ['a negative offset', () => routes.events({ offset: -1 })],
  ['a fractional offset', () => routes.events({ offset: 1.5 })],
  ['an unknown sort', () => routes.events({ sort_by: 'middle' as never })],
  ['an event ID with the wrong shape', () => routes.event('ev-rate_limited-1')],
  ['calls with none and an impact', () => routes.calls({ event: 'none', event_impact: 'absorbed' })],
  ['stats with none and an impact', () => routes.callsStats({ event: 'none', event_impact: 'absorbed' })],
])('%s is refused here and nothing is sent', async (_name, call) => {
  serve(eventsAnswer({}))
  await expect((async () => call())()).rejects.toEqual(LOCAL)
  expect(seen).toHaveLength(0)
})

test('a repeated kind is no error, and the rest of the event keys go as they are', async () => {
  serve(eventsAnswer({}))
  await routes.events({ kind: 'rate_limited,rate_limited' })
  expect(seen).toEqual(['/admin/v1/events?kind=rate_limited%2Crate_limited'])
})

test('a false "ongoing" is sent, and a period together with a span is sent whole', async () => {
  serve(eventsAnswer({}))
  await routes.events({ ongoing: false })
  expect(seen[0]).toContain('ongoing=false')
  await routes.events({ period: '7d', start_time: '2026-12-16T00:00:00Z' })
  expect(seen[1]).toBe('/admin/v1/events?period=7d&start_time=2026-12-16T00%3A00%3A00Z')
})

test('an answer without its parts, or whose parts lack theirs, or for another event, is a bad answer', async () => {
  const good = eventsAnswer({})
  const { partial: _p, ...noPartial } = good
  serve(noPartial)
  await expect(routes.events({})).rejects.toEqual({ code: 'bad_answer', status: 200 })
  const { account_spans: _s, ...bare } = good.events[0] as NonNullable<(typeof good.events)[number]>
  serve({ ...good, events: [bare] })
  await expect(routes.events({})).rejects.toEqual({ code: 'bad_answer', status: 200 })
  serve(eventDetail(EVENT_IDS.rate))
  await expect(routes.event(EVENT_IDS.lock)).rejects.toEqual({ code: 'bad_answer', status: 200 })
  const detail = eventDetail(EVENT_IDS.rate)
  const { totals: _t, ...noTotals } = detail
  serve(noTotals)
  await expect(routes.event(EVENT_IDS.rate)).rejects.toEqual({ code: 'bad_answer', status: 200 })
})
