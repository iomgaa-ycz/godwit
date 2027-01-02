import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { MEMBER_CAPABILITIES } from '../mock/contract/samples'
import type { Capabilities } from './contract'

const NAME = `评${String.fromCodePoint(0x2028)}测`
const PULSE = { started: 0, released: 0, switched: 0, ended: 0, recovered: 0, not_recovered: 0 }
const FRAME = { snapshot_at: 's', in_flight: 1, queued: 0, waiting: 0, attempting: 1, streaming: 0, retrying: 0, pulse: PULSE, recent: { window_s: 10, ended: 0, recovered: 0, not_recovered: 0 }, flows: [], omitted: { flows: 0, calls: 0 } }
const frame = (over: object = {}): string => `event: frame\ndata: ${JSON.stringify({ ...FRAME, ...over })}\n\n`
const refused = (status: number, code: string, headers?: Record<string, string>) => new Response(JSON.stringify({ error: { code, message: 'm' } }), { status, headers })

interface Link {
  url: string
  after: number
  aborted: boolean
  send(text: string | Uint8Array): void
  end(): void
}
let visibility: DocumentVisibilityState = 'visible'
beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(Math, 'random').mockReturnValue(0.5)
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility)
})
afterEach(() => {
  cleanup()
  visibility = 'visible'
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

async function rig(caps?: Capabilities) {
  vi.resetModules()
  const [session, poll, backend, http, live, samples] = await Promise.all([import('./session'), import('./poll'), import('./backend'), import('./http'), import('./live'), import('../mock/contract/samples')])
  backend.injectBackend(http.backend)
  const links: Link[] = []
  const say = { answer: null as (() => Response) | null }
  let last = performance.now()
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    if (url === '/admin/v1/capabilities') return new Response(JSON.stringify(caps ?? samples.CAPABILITIES))
    const now = performance.now()
    const link: Link = { url, after: now - last, aborted: false, send: () => {}, end: () => {} }
    last = now
    links.push(link)
    init.signal?.addEventListener('abort', () => (link.aborted = true))
    if (say.answer) return say.answer()
    const body = new ReadableStream<Uint8Array>({
      start(to) {
        link.send = (text) => to.enqueue(typeof text === 'string' ? new TextEncoder().encode(text) : text)
        link.end = () => to.close()
        init.signal?.addEventListener('abort', () => to.error(init.signal?.reason), { once: true })
      },
    })
    return new Response(body, { headers: { 'content-type': 'text/event-stream' } })
  })
  const effects = { navigate: vi.fn(), reset: vi.fn() }
  session.setSessionEffects(effects)
  await session.ensureSession('/')
  const flush = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms))
  const show = async (next: DocumentVisibilityState) => {
    visibility = next
    await act(async () => void document.dispatchEvent(new Event('visibilitychange')))
  }
  const send = async (text: string | Uint8Array) => {
    links.at(-1)?.send(text)
    await flush()
  }
  return { session, poll, live, links, say, effects, flush, show, send }
}
const opened = async (caps?: Capabilities) => {
  const r = await rig(caps)
  const { result, unmount } = renderHook(() => r.live.useLive())
  await r.flush()
  return { ...r, view: () => result.current, unmount }
}

test('the newest frame is shown whole, however the bytes are cut, with the counts left out as 0', async () => {
  const r = await opened()
  expect([r.links[0].url, r.view()]).toEqual(['/admin/v1/live/stream', { link: 'connecting', frame: null }])
  const bytes = new TextEncoder().encode(`retry: 3000\r\n\r\n${frame({ flows: [{ project: NAME, model: 'm', account: null, attempting: 1, pulse: { started: 1 } }] }).replaceAll('\n', '\r\n')}: beat\r\n\r\n`)
  for (const byte of bytes) r.links[0].send(new Uint8Array([byte]))
  await r.flush()
  expect(r.view().link).toBe('open')
  expect(r.view().frame?.flows).toEqual([{ project: NAME, model: 'm', account: null, queued: 0, waiting: 0, attempting: 1, streaming: 0, retrying: 0, pulse: { ...PULSE, started: 1 } }])
  await r.send(`event: note\ndata: ignore\n\nevent: frame\ndata: ${JSON.stringify({ ...FRAME, in_flight: 2 })}\n\nevent: frame\ndata: {\ndata: ${JSON.stringify({ ...FRAME, in_flight: 3 }).slice(1)}\n\n`)
  expect(r.view().frame?.in_flight).toBe(3)
})

test('5 s without a first frame, or 25 s without any byte, is a broken link, and a beat counts as a byte', async () => {
  const r = await opened()
  await r.send(': beat\n\n')
  await r.flush(4_999)
  expect(r.view().link).toBe('connecting')
  await r.flush(1)
  expect([r.view(), r.links[0].aborted]).toEqual([{ link: 'broken', frame: null }, true])
  await r.flush(1_000)
  expect(r.links).toHaveLength(2)
  await r.send(frame())
  for (let i = 0; i < 3; i++) {
    await r.flush(24_000)
    await r.send(':\n\n')
  }
  expect(r.view().link).toBe('open')
  await r.flush(24_999)
  expect(r.view().link).toBe('open')
  await r.flush(1)
  expect(r.view()).toEqual({ link: 'broken', frame: null })
})

test.each([
  [0.5, [1, 2, 5, 15, 30, 30]],
  [0, [0.8, 1.6, 4, 12, 24, 24]],
  [1, [1.2, 2.4, 6, 18, 36, 36]],
])('a link that fails is tried again after longer and longer, within a fifth of it (draw %d), and a frame starts the count again', async (draw, waits) => {
  vi.mocked(Math.random).mockReturnValue(draw)
  const r = await rig()
  r.say.answer = () => refused(503, 'live_unavailable')
  renderHook(() => r.live.useLive())
  await r.flush(130_000)
  expect(r.links.slice(1, 7).map((l) => Math.round(l.after))).toEqual(waits.map((s) => s * 1000))
  r.say.answer = null
  const before = r.links.length
  while (r.links.length === before) await r.flush(1_000)
  await r.send(frame())
  r.links.at(-1)?.end()
  await r.flush(waits[0] * 1000)
  expect(r.links).toHaveLength(before + 2)
})

test.each([[429, 'live_streams_full'], [503, 'live_unavailable']])('a %i is not asked again before its Retry-After, keeps broken across visibility changes, and caps overflow delays', async (status, code) => {
  const r = await rig()
  r.say.answer = () => refused(status, code, { 'retry-after': '60' })
  const { result, unmount } = renderHook(() => r.live.useLive())
  await r.flush(30_000)
  expect(result.current.link).toBe('broken')
  await r.show('hidden')
  await r.show('visible')
  expect(result.current.link).toBe('broken')
  await r.flush(29_000)
  expect(r.links).toHaveLength(1)
  await r.flush(1_100)
  expect(r.links).toHaveLength(2)
  unmount()
  const capped = await rig()
  capped.say.answer = () => refused(status, code, { 'retry-after': '2147484' })
  renderHook(() => capped.live.useLive())
  await capped.flush(10_000)
  expect(capped.links).toHaveLength(1)
})

test('a new session replaces the link and clears prior Retry-After; recovery from a hold reconnects', async () => {
  const r = await rig()
  r.say.answer = () => refused(429, 'live_streams_full', { 'retry-after': '3600' })
  const { result } = renderHook(() => r.live.useLive())
  await r.flush()
  expect([result.current.link, r.links.length]).toEqual(['broken', 1])
  r.say.answer = null
  await act(async () => void (await r.session.confirmLogin()))
  await r.flush()
  expect(r.links).toHaveLength(2)
  await r.send(frame({ in_flight: 4 }))
  expect(result.current.link).toBe('open')
  await act(async () => void (await r.session.confirmLogin()))
  await r.flush()
  expect([r.links[1].aborted, r.links.length]).toEqual([true, 3])
  const held = await rig()
  held.say.answer = () => refused(403, 'banned')
  renderHook(() => held.live.useLive())
  await held.flush()
  expect(held.links).toHaveLength(1)
  held.say.answer = () => {
    held.say.answer = null
    void held.poll.recover()
    return refused(503, 'live_unavailable')
  }
  await act(async () => void (await held.poll.recover()))
  await held.flush(1_000)
  expect(held.links).toHaveLength(3)
})

test('a 403 is not tried again until the page is left and opened again', async () => {
  const r = await rig()
  r.say.answer = () => refused(403, 'forbidden')
  const first = renderHook(() => r.live.useLive())
  await r.flush(300_000)
  await r.show('hidden')
  await r.show('visible')
  expect([first.result.current.link, r.links.length]).toEqual(['refused', 1])
  first.unmount()
  r.say.answer = null
  renderHook(() => r.live.useLive())
  await r.flush()
  expect(r.links).toHaveLength(2)
})

test('a 401 ends the session as any other read does, and nothing is asked afterwards', async () => {
  const r = await rig()
  r.say.answer = () => refused(401, 'unauthorized')
  renderHook(() => r.live.useLive())
  await r.flush(300_000)
  expect(r.effects.reset).toHaveBeenCalled()
  expect(r.links).toHaveLength(1)
})

test('a hidden page holds no link, and one that is shown again connects at once', async () => {
  const r = await opened()
  await r.send(frame())
  await r.show('hidden')
  expect([r.view(), r.links[0].aborted]).toEqual([{ link: 'connecting', frame: null }, true])
  await r.flush(300_000)
  expect(r.links).toHaveLength(1)
  await r.show('visible')
  await r.flush()
  expect(r.links).toHaveLength(2)
  await r.send(frame())
  expect(r.view().link).toBe('open')
})

test.each([['a goodbye', 'event: bye\ndata: {}\n\n'], ['a frame that is no frame', 'event: frame\ndata: {"flows":1}\n\n'], ['a frame that is no JSON', 'event: frame\ndata: {\n\n']])('%s breaks the link, and the next attempt opens it', async (_what, text) => {
  const r = await opened()
  await r.send(frame())
  await r.send(text)
  expect([r.view(), r.links[0].aborted]).toEqual([{ link: 'broken', frame: null }, true])
  await r.flush(1_000)
  expect(r.view().link).toBe('broken')
  await r.send(frame())
  expect(r.view().link).toBe('open')
})

test('two readers share one link, which the last to leave takes down; a member reads their own', async () => {
  const r = await opened()
  const second = renderHook(() => r.live.useLive())
  await r.send(frame())
  expect(second.result.current).toBe(r.view())
  r.unmount()
  await r.flush()
  expect(r.links.map((l) => l.aborted)).toEqual([false])
  second.unmount()
  await r.flush(60_000)
  expect(r.links.map((l) => l.aborted)).toEqual([true])
  const member = await opened(MEMBER_CAPABILITIES)
  expect(member.links).toHaveLength(0)
  renderHook(() => member.live.useMyLive())
  await member.flush()
  expect(member.links.map((l) => l.url)).toEqual(['/admin/v1/my/live/stream'])
})
