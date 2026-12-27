// @vitest-environment node
// The session check index.html sends before the console's scripts are read: the first probe of a load takes its answer.
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

const URL_PRESETS = '/admin/v1/presets'
const presets = { presets: [{ id: 'openai', adapter: 'openai-compat', description: 'OpenAI', settings: {} }] }
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const refused = (status: number, code: string) => json(status, { error: { code, message: 'm' } })

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(1_000_000)
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

/** A console just loaded: a fresh module graph over a fetch double that answers every request with these presets. */
async function load(answer?: Response | Error, age = 0) {
  vi.resetModules()
  const session = await import('./session')
  const { injectBackend } = await import('./backend')
  const http = await import('./http')
  const sent: string[] = []
  vi.stubGlobal('fetch', async (url: string) => (sent.push(url), json(200, { presets: [] })))
  injectBackend(http.backend)
  const kept: unknown[] = []
  session.setSessionEffects({ reset: () => {}, navigate: () => {}, presets: (p) => kept.push(p) })
  const at = Date.now() - age
  if (answer) {
    const promise = answer instanceof Error ? Promise.reject(answer) : Promise.resolve(answer)
    promise.catch(() => {})
    http.adoptPageCheck({ at, answer: promise })
  }
  return { ...session, http, injectBackend, sent, kept }
}

test('the first check of a load takes the answer the page asked for, with its presets; the check after it asks for itself', async () => {
  const c = await load(json(200, presets))
  expect(await c.ensureSession('/here')).toEqual({ kind: 'pass' })
  expect([c.sessionSnapshot().phase, c.sent, c.kept]).toEqual(['in', [], [presets]])
  vi.setSystemTime(Date.now() + c.SESSION_RECHECK_MS + 1)
  expect(await c.ensureSession('/here')).toEqual({ kind: 'pass' })
  expect([c.sent, c.kept]).toEqual([[URL_PRESETS], [presets, { presets: [] }]])
})

test('checks that run together share the one answer', async () => {
  const c = await load(json(200, presets))
  expect(await Promise.all([c.ensureSession('/a'), c.ensureSession('/b')])).toEqual([{ kind: 'pass' }, { kind: 'pass' }])
  expect([c.sent, c.kept]).toEqual([[], [presets]])
})

test('a page check that finds no session sends the visit to the sign-in page, and the sign-in then makes a check of its own', async () => {
  const c = await load(refused(401, 'unauthorized'))
  expect(await c.ensureSession('/calls')).toEqual({ kind: 'signin', next: '/calls' })
  expect([c.sessionSnapshot().phase, c.sessionSnapshot().hasSession, c.sent, c.kept]).toEqual(['out', false, [], []])
  expect(await c.confirmLogin()).toEqual({ kind: 'ok' })
  expect(c.sent).toEqual([URL_PRESETS])
})

test.each(['banned', 'insecure_transport', 'cross_origin', 'remote_disabled'])('a page check refused as %s ends as a check of the console itself would', async (code) => {
  const c = await load(refused(403, code))
  await c.ensureSession('/')
  expect([c.sent, c.kept]).toEqual([[], []])
  const own = await load()
  vi.stubGlobal('fetch', async () => refused(403, code))
  await own.ensureSession('/')
  expect(c.sessionSnapshot()).toEqual(own.sessionSnapshot())
  expect(c.sessionSnapshot()).toMatchObject({ phase: 'faulted', fault: code, hasSession: false })
})

test('a page check that did not reach the gateway, or got a page of something else, is a fault; the retry asks the gateway', async () => {
  for (const [answer, fault] of [[new TypeError('offline'), 'network_error'], [new Response('<html>', { status: 200 }), 'gateway'], [new Response('down', { status: 503 }), 'gateway']] as const) {
    const c = await load(answer)
    await c.ensureSession('/')
    expect(c.sessionSnapshot()).toMatchObject({ phase: 'faulted', fault })
    expect(c.sent).toEqual([])
    expect(await c.ensureSession('/')).toEqual({ kind: 'pass' })
    expect([c.sessionSnapshot().phase, c.sent]).toEqual(['in', [URL_PRESETS]])
  }
})

test('an answer older than a check may stand is not taken, nor is one a tab comes back to after its scripts were slow', async () => {
  const fresh = await load(json(200, presets), 30_000)
  await fresh.ensureSession('/')
  expect(fresh.sent).toEqual([])
  const old = await load(json(200, presets), 30_001)
  await old.ensureSession('/')
  expect([old.sent, old.kept]).toEqual([[URL_PRESETS], [{ presets: [] }]])
})

test('once something is known of the session the page check is left alone: a sign-in is confirmed by a request of its own', async () => {
  const c = await load(refused(401, 'unauthorized'))
  expect(await c.confirmLogin()).toEqual({ kind: 'ok' })
  expect(c.sent).toEqual([URL_PRESETS])
  vi.setSystemTime(Date.now() + c.SESSION_RECHECK_MS + 1)
  expect(await c.ensureSession('/')).toEqual({ kind: 'pass' })
  expect(c.sent).toEqual([URL_PRESETS, URL_PRESETS])
})

test('presets of a shape the console cannot read still prove the session, and are kept for nobody', async () => {
  const c = await load(json(200, { presets: 'none' }))
  expect(await c.ensureSession('/')).toEqual({ kind: 'pass' })
  expect([c.sessionSnapshot().phase, c.kept]).toEqual(['in', []])
})

test('a console without a page check, or over another backend, does not use one', async () => {
  const none = await load()
  await none.ensureSession('/')
  expect(none.sent).toEqual([URL_PRESETS])
  const other = await load(refused(401, 'unauthorized'))
  let probes = 0
  other.injectBackend({ ...other.http.backend, probeSession: async () => void probes++ })
  expect(await other.ensureSession('/')).toEqual({ kind: 'pass' })
  expect([probes, other.sent, other.kept]).toEqual([1, [], []])
})
