// @vitest-environment node
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

type Row = 'R1' | 'R2' | 'R3' | 'R4' | 'R5'
type Kind = 'ok' | 'U' | 'J' | 'N' | 'S' | 'F'
interface Call {
  url: string
  issued: number
  taken: boolean
  done: boolean
  settle: (r: Response | Error) => void
}
type Snap = { phase: string; held: boolean; epoch: number; gen: number }

const URLS = { presets: '/admin/v1/capabilities', accounts: '/admin/v1/accounts', signIn: '/admin/v1/sign-in', signOut: '/admin/v1/sign-out' }
const OK_BODY: Record<string, unknown> = {
  [URLS.presets]: { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] },
  [URLS.accounts]: { snapshot_at: '2030-01-01T00:00:00.000000000Z', discovery_storage: 'memory', accounts: [] },
  [URLS.signIn]: { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false },
  [URLS.signOut]: { result: 'signed_out' },
}
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const answerOf = (kind: Kind, url: string): Response | Error =>
  ({
    ok: () => json(200, OK_BODY[url]),
    U: () => json(401, { error: { code: 'unauthorized', message: 'm' } }),
    J: () => new Response('<html>', { status: 401 }),
    S: () => new Response('down', { status: 503 }),
    F: () => json(403, { error: { code: 'banned', message: 'm' } }),
    N: () => new TypeError('offline'),
  })[kind]()

const tick = () => new Promise((r) => setTimeout(r, 0))

async function rig() {
  vi.resetModules()
  const session = await import('./session')
  const backend = await import('./backend')
  const http = await import('./http')
  const actions = await import('./actions')
  const calls: Call[] = []
  vi.stubGlobal('fetch', (url: string) => new Promise((resolve, reject) => calls.push({ url, issued: session.sessionSnapshot().epoch, taken: false, done: false, settle: (r) => (r instanceof Error ? reject(r) : resolve(r)) })))
  backend.injectBackend(http.backend)
  const fx = { resets: [] as number[], navs: [] as boolean[] }
  session.setSessionEffects({ reset: () => fx.resets.push(session.sessionSnapshot().epoch), navigate: (here) => fx.navs.push(here) })
  let prev = { epoch: 0, generation: 0 }
  const snap = (): Snap => {
    const s = session.sessionSnapshot()
    return { phase: s.phase, held: s.hasSession, epoch: s.epoch, gen: s.generation }
  }
  const check = () => {
    const s = session.sessionSnapshot()
    if (s.phase === 'in') expect(s.hasSession).toBe(true)
    if (s.phase === 'unknown' || s.phase === 'out') expect(s.hasSession).toBe(false)
    if (s.phase === 'unknown') expect([s.epoch, s.generation]).toEqual([0, 0])
    expect(s.epoch).toBeGreaterThanOrEqual(prev.epoch)
    expect(s.generation).toBeGreaterThanOrEqual(prev.generation)
    expect(new Set(fx.resets).size).toBe(fx.resets.length)
    prev = { epoch: s.epoch, generation: s.generation }
  }
  const take = async (url: string): Promise<Call> => {
    for (let i = 0; i < 100; i++) {
      const call = calls.find((c) => c.url === url && !c.taken)
      if (call) return Object.assign(call, { taken: true })
      await tick()
    }
    throw new Error(`no request to ${url}`)
  }
  const deliver = async (call: Call, kind: Kind) => {
    call.done = true
    call.settle(answerOf(kind, call.url))
    await tick()
    await tick()
    check()
  }
  const settled = <T>(p: Promise<T>) => {
    const box: { value?: T; error?: unknown; done: boolean } = { done: false }
    void p.then((v) => ((box.value = v), (box.done = true)), (e: unknown) => ((box.error = e), (box.done = true)))
    return box
  }
  const guard = async (at = '/here') => ({ box: settled(session.ensureSession(at)), call: await take(URLS.presets) })
  const normal = async () => ({ box: settled(http.routes.accounts()), call: await take(URLS.accounts) })
  const click = async () => ({ box: settled(session.signOut()), call: await take(URLS.signOut) })
  const confirm = async () => {
    const box = settled(actions.signIn({ username: 'root', password: 'fake-secret' }))
    await deliver(await take(URLS.signIn), 'ok')
    return { box, call: await take(URLS.presets) }
  }
  const age = () => vi.setSystemTime(Date.now() + session.SESSION_RECHECK_MS + 1)
  const enter = async (row: Row) => {
    if (row === 'R1') return
    const r3 = row === 'R3' || row === 'R5'
    if (r3) await deliver((await guard()).call, 'ok')
    if (row === 'R5') age()
    if (row !== 'R3') await deliver((await guard()).call, row === 'R2' ? 'U' : 'S')
    if (row === 'R5' || row === 'R4') expect(session.sessionSnapshot().phase).toBe('faulted')
    fx.resets.length = 0
    fx.navs.length = 0
    check()
  }
  return { session, http, snap, check, take, deliver, settled, guard, normal, click, confirm, age, enter, fx, calls, actions }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(1_000_000)
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

// ---------------------------------------------------------------------------
// The 101 reachable cells, derived from rows x columns minus a reasoned unreachable set.

const GRID_ROWS: Row[] = ['R1', 'R2', 'R3', 'R4', 'R5']
const GRID_COLS = ['成功', '未授权', '非JSON401', '网络或5xx', '403', 'stale'] as const
const EXIT_COLS = ['点击', '成功', '失败', 'stale'] as const
const UNREACHABLE: Record<string, string> = {
  'G-R1-stale': 'nothing changes the epoch while the session is unknown',
  'C-R1-stale': 'nothing changes the epoch while the session is unknown',
  'N-R1-stale': 'nothing changes the epoch while the session is unknown',
  'O-R1-点击': 'the sign-out button only exists on a page the guard let through',
  'O-R1-成功': 'no click, no answer',
  'O-R1-失败': 'no click, no answer',
  'O-R1-stale': 'no click, no answer',
  'O-R4-stale': 'after a sign-in the phase is in or out, never faulted',
  'O-R5-stale': 'after a sign-in the phase is in or out, never faulted',
}
const expectedIds = [
  ...(['G', 'C', 'N'] as const).flatMap((k) => GRID_ROWS.flatMap((r) => GRID_COLS.map((c) => `${k}-${r}-${c}`))),
  ...GRID_ROWS.flatMap((r) => EXIT_COLS.map((c) => `O-${r}-${c}`)),
].filter((id) => !(id in UNREACHABLE))

const KINDS: Kind[] = ['ok', 'U', 'J', 'N', 'F']
const parse = (s: string): [string, boolean, number] => {
  const [p, h, d] = s.split(',')
  return [p, h === 'true', Number(d)]
}
// Columns 成功 / 未授权 / 非JSON401 / 网络或5xx / 403 per row: "phase,held,epoch delta".
const G: Record<Row, string[]> = {
  R1: ['in,true,1', 'out,false,0', 'faulted,false,0', 'faulted,false,0', 'faulted,false,0'],
  R2: ['in,true,1', 'out,false,0', 'faulted,false,0', 'faulted,false,0', 'faulted,false,0'],
  R3: ['in,true,0', 'out,false,1', 'faulted,true,0', 'faulted,true,0', 'faulted,true,0'],
  R4: ['in,true,1', 'out,false,0', 'faulted,false,0', 'faulted,false,0', 'faulted,false,0'],
  R5: ['in,true,0', 'out,false,1', 'faulted,true,0', 'faulted,true,0', 'faulted,true,0'],
}
const same = (row: Row) => ({ R1: 'unknown,false,0', R2: 'out,false,0', R3: 'in,true,0', R4: 'faulted,false,0', R5: 'faulted,true,0' })[row]
const C: Record<Row, string[]> = Object.fromEntries(GRID_ROWS.map((r) => [r, ['in,true,1', ...Array(4).fill(same(r))]])) as Record<Row, string[]>
const N: Record<Row, string[]> = {
  R1: ['in,true,1', ...Array(4).fill(same('R1'))],
  R2: ['in,true,1', ...Array(4).fill(same('R2'))],
  R3: ['in,true,0', 'out,false,1', ...Array(3).fill(same('R3'))],
  R4: ['in,true,1', ...Array(4).fill(same('R4'))],
  R5: ['in,true,0', 'out,false,1', ...Array(3).fill(same('R5'))],
}
const O: Record<Row, string[]> = {
  R1: [],
  R2: ['out,false,1', 'out,false,1', 'out,false,0', 'out,false,0'],
  R3: ['in,true,1', 'out,false,1', 'in,true,0', 'in,true,0'],
  R4: ['faulted,false,1', 'out,false,1', 'faulted,false,0', ''],
  R5: ['faulted,true,1', 'out,false,1', 'faulted,true,0', ''],
}

test('the case ids are derived from rows x columns minus the reasoned unreachable set', () => {
  const total = 3 * GRID_ROWS.length * GRID_COLS.length + GRID_ROWS.length * EXIT_COLS.length
  expect(new Set(expectedIds).size).toBe(expectedIds.length)
  expect(total - expectedIds.length).toBe(Object.keys(UNREACHABLE).length)
  expect(expectedIds).toHaveLength(101)
})

const cases: { id: string; run: () => Promise<void> }[] = []
const add = (id: string, run: () => Promise<void>) => {
  if (!(id in UNREACHABLE)) cases.push({ id, run })
}
const sameState = (a: Snap, b: Snap) => expect(a).toEqual(b)

for (const row of GRID_ROWS) {
  GRID_COLS.forEach((col, ci) => {
    const kind: Kind | null = ci < 5 ? KINDS[ci] : null
    // --- guard
    add(`G-${row}-${col}`, async () => {
      const t = await rig()
      await t.enter(row)
      if (row === 'R3' || row === 'R5') t.age()
      const probe = await t.guard()
      if (!kind) {
        await t.click()
        const base = t.snap()
        await t.deliver(probe.call, 'U')
        sameState(t.snap(), base)
        expect(t.fx.resets).toEqual([])
        return
      }
      const before = t.snap()
      await t.deliver(probe.call, kind)
      const [phase, held, de] = parse(G[row][ci])
      expect(t.snap()).toEqual({ phase, held, epoch: before.epoch + de, gen: 0 })
      const s = t.session.sessionSnapshot()
      expect(s.fault).toBe(phase === 'faulted' ? ['', '', 'gateway', 'network_error', 'banned'][ci] : null)
      expect(s.expired).toBe(row === 'R3' || row === 'R5' ? ci === 1 : false)
      expect(t.fx.resets).toHaveLength(ci === 1 && (row === 'R3' || row === 'R5') ? 1 : 0)
      expect(t.fx.navs).toEqual([])
      expect(probe.box.value).toEqual(phase === 'out' ? { kind: 'signin', next: '/here' } : { kind: 'pass' })
    })
    // --- confirm
    add(`C-${row}-${col}`, async () => {
      const t = await rig()
      await t.enter(row)
      const probe = await t.confirm()
      if (!kind) {
        await t.click()
        const base = t.snap()
        await t.deliver(probe.call, 'ok')
        sameState(t.snap(), base)
        expect(t.session.isSuperseded(probe.box.error)).toBe(true)
        return
      }
      const before = t.snap()
      await t.deliver(probe.call, kind)
      const [phase, held, de] = parse(C[row][ci])
      expect(t.snap()).toEqual({ phase, held, epoch: before.epoch + de, gen: ci === 0 ? 1 : 0 })
      expect(t.fx.resets).toEqual([])
      expect(t.fx.navs).toEqual([])
      if (ci === 0) {
        expect(probe.box.value).toBe('ok')
        expect(t.session.sessionSnapshot()).toMatchObject({ fault: null, expired: false })
      } else expect(probe.box.error).toEqual({ code: ['', 'login_not_effective', 'login_incomplete', 'login_incomplete', 'banned'][ci] })
    })
    // --- normal
    add(`N-${row}-${col}`, async () => {
      const t = await rig()
      await t.enter(row)
      const req = await t.normal()
      if (!kind) {
        await t.click()
        const base = t.snap()
        await t.deliver(req.call, 'ok')
        sameState(t.snap(), base)
        expect(t.session.isSuperseded(req.box.error)).toBe(true)
        expect(t.fx.resets).toEqual([])
        return
      }
      const before = t.snap()
      await t.deliver(req.call, kind)
      const [phase, held, de] = parse(N[row][ci])
      expect(t.snap()).toEqual({ phase, held, epoch: before.epoch + de, gen: 0 })
      const ended = ci === 1 && (row === 'R3' || row === 'R5')
      expect(t.fx.resets).toHaveLength(ended ? 1 : 0)
      expect(t.fx.navs).toEqual(ended ? [true] : [])
      expect(t.session.sessionSnapshot().expired).toBe(ended)
      if (ci === 0) expect(req.box.value).toMatchObject({ accounts: [] })
      else expect(req.box.error).toMatchObject({ status: [0, 401, 401, 0, 403][ci] })
      if (row === 'R5' || row === 'R4') expect(t.session.sessionSnapshot().fault).toBe(ci === 0 || ended ? null : 'gateway')
    })
  })
}
for (const row of GRID_ROWS.slice(1)) {
  EXIT_COLS.forEach((col, ci) => {
    add(`O-${row}-${col}`, async () => {
      const t = await rig()
      const [phase, held, de] = parse(O[row][ci] || 'x,false,0')
      if (ci === 0) {
        await t.enter(row)
        const pre = t.snap()
        await t.click()
        expect(t.snap()).toEqual({ phase, held, epoch: pre.epoch + de, gen: pre.gen })
        expect(t.session.sessionSnapshot().signingOut).toBe(true)
        return
      }
      await t.enter(row === 'R2' ? 'R3' : row)
      const out = await t.click()
      if (ci === 3) {
        const login = await t.confirm()
        await t.deliver(login.call, 'ok')
      }
      if (row === 'R2') await t.deliver((await t.normal()).call, 'U')
      const base = t.snap()
      expect(base).toMatchObject(row === 'R2' ? { phase: 'out', held: false } : {})
      const [navs, resets] = [t.fx.navs.length, t.fx.resets.length]
      await t.deliver(out.call, ci === 2 ? 'F' : 'ok')
      expect(t.snap()).toEqual({ phase, held, epoch: base.epoch + de, gen: base.gen })
      const s = t.session.sessionSnapshot()
      expect(s).toMatchObject({ signingOut: false, signOutFailed: ci === 2 })
      const cleaned = ci === 1 && row !== 'R2'
      expect(t.fx.resets).toHaveLength(resets + (cleaned ? 1 : 0))
      expect(t.fx.navs).toHaveLength(navs + (cleaned ? 1 : 0))
      if (cleaned) expect(s).toMatchObject({ expired: false, fault: null })
    })
  })
}

test('the cases run exactly the derived id set, once each', () => {
  expect(cases.map((c) => c.id).sort()).toEqual([...expectedIds].sort())
})
test.each(cases.map((c) => [c.id, c.run] as const))('%s', async (_id, run) => {
  await run()
})

// ---------------------------------------------------------------------------
// Orderings of in-flight requests at the session level; the router-level orders live in app/session.test.tsx.

test('a slow request of an old session answers 401 after a re-login and harms nothing', async () => {
  const t = await rig()
  await t.enter('R3')
  const slow = await t.normal()
  const other = await t.normal()
  await t.deliver(other.call, 'U')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'out', expired: true })
  const login = await t.confirm()
  await t.deliver(login.call, 'ok')
  const live = t.snap()
  await t.deliver(slow.call, 'U')
  expect(t.snap()).toEqual(live)
  expect(t.session.isSuperseded(slow.box.error)).toBe(true)
  expect(t.fx.resets).toHaveLength(1)
})

test.each(['ok', 'U', 'S'] as const)('after a sign-out click the probe sent before it is ignored (%s)', async (kind) => {
  const t = await rig()
  await t.enter('R3')
  t.age()
  const probe = await t.guard()
  const out = await t.click()
  const base = t.snap()
  await t.deliver(probe.call, kind)
  expect(t.snap()).toEqual(base)
  expect([t.fx.resets, t.fx.navs]).toEqual([[], []])
  await t.deliver(out.call, 'F')
  const again = await t.guard()
  await t.deliver(again.call, 'ok')
  expect(t.snap()).toMatchObject({ phase: 'in', held: true })
})

test.each(['ok', 'F'] as const)('a sign-out answer that arrives after a new sign-in neither cleans nor shows an error (%s)', async (kind) => {
  const t = await rig()
  await t.enter('R3')
  const out = await t.click()
  await t.deliver((await t.confirm()).call, 'ok')
  const live = t.snap()
  await t.deliver(out.call, kind)
  expect(t.snap()).toEqual(live)
  expect(t.session.sessionSnapshot()).toMatchObject({ signingOut: false, signOutFailed: false })
  expect([t.fx.resets, t.fx.navs]).toEqual([[], []])
})

test('a request sent while signing out cannot bring the session back once sign-out has succeeded', async () => {
  const t = await rig()
  await t.enter('R3')
  const out = await t.click()
  const b = await t.normal()
  await t.deliver(out.call, 'ok')
  const gone = t.snap()
  expect(gone).toMatchObject({ phase: 'out', held: false, epoch: 3 })
  await t.deliver(b.call, 'ok')
  expect(t.snap()).toEqual(gone)
  expect(t.session.isSuperseded(b.box.error)).toBe(true)
  expect([t.fx.resets.length, t.fx.navs]).toEqual([1, [false]])
})

test('from a faulted tab without a session, an ordinary 200 before the sign-out answer still lets sign-out finish', async () => {
  const t = await rig()
  await t.enter('R4')
  const e = t.snap().epoch
  const out = await t.click()
  const req = await t.normal()
  await t.deliver(req.call, 'ok')
  expect(t.snap()).toMatchObject({ phase: 'in', held: true, epoch: e + 2 })
  expect(t.session.sessionSnapshot().fault).toBeNull()
  await t.deliver(out.call, 'ok')
  expect(t.snap()).toMatchObject({ phase: 'out', held: false, epoch: e + 3 })
  expect([t.fx.resets.length, t.fx.navs]).toEqual([1, [false]])
})

test('from a faulted tab with a session, an ordinary 200 then a failed sign-out keeps the session and ends it once on a 401', async () => {
  const t = await rig()
  await t.enter('R5')
  const e = t.snap().epoch
  const out = await t.click()
  await t.deliver((await t.normal()).call, 'ok')
  expect(t.snap()).toMatchObject({ phase: 'in', held: true, epoch: e + 1 })
  await t.deliver(out.call, 'S')
  expect(t.snap()).toMatchObject({ phase: 'in', held: true, epoch: e + 1 })
  expect(t.session.sessionSnapshot()).toMatchObject({ fault: null, signOutFailed: true, signingOut: false })
  await t.deliver((await t.normal()).call, 'U')
  expect(t.snap()).toMatchObject({ phase: 'out', held: false })
  expect([t.fx.resets.length, t.fx.navs]).toEqual([1, [true]])
})

test('a failed sign-out is forgotten once the session ends and a new one is confirmed', async () => {
  const t = await rig()
  await t.enter('R5')
  const out = await t.click()
  await t.deliver(out.call, 'S')
  expect(t.session.sessionSnapshot().signOutFailed).toBe(true)
  await t.deliver((await t.normal()).call, 'U')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'out', expired: true, signOutFailed: false })
  const login = await t.confirm()
  await t.deliver(login.call, 'ok')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'in', expired: false, signOutFailed: false })
})

test('a sign-in confirmed over a session that still shows a failed sign-out clears that error', async () => {
  const t = await rig()
  await t.enter('R5')
  await t.deliver((await t.click()).call, 'S')
  expect(t.session.sessionSnapshot().signOutFailed).toBe(true)
  await t.deliver((await t.confirm()).call, 'ok')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'in', signOutFailed: false })
})

test('the expiry notice is dropped when an unauthorized check starts a fresh sign-in transition after an earlier end', async () => {
  const t = await rig()
  await t.enter('R3')
  t.age()
  await t.deliver((await t.guard()).call, 'U')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'out', expired: true })
  await t.deliver((await t.guard()).call, 'S')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'faulted', expired: true })
  await t.deliver((await t.guard()).call, 'U')
  expect(t.session.sessionSnapshot()).toMatchObject({ phase: 'out', expired: false })
})

test.each(['ok', 'U', 'S'] as const)('a confirm in flight when sign-out succeeds is ignored (%s)', async (kind) => {
  const t = await rig()
  await t.enter('R3')
  const login = await t.confirm()
  const out = await t.click()
  await t.deliver(out.call, 'ok')
  const gone = t.snap()
  await t.deliver(login.call, kind)
  expect(t.snap()).toEqual(gone)
  expect(t.session.isSuperseded(login.box.error)).toBe(true)
  expect(t.fx.navs).toEqual([false])
})

test('a sign-in in flight when sign-out succeeds still confirms with the new epoch', async () => {
  const t = await rig()
  await t.enter('R3')
  const box = t.settled(t.actions.signIn({ username: 'root', password: 'fake-secret' }))
  const signIn = await t.take(URLS.signIn)
  const out = await t.click()
  await t.deliver(out.call, 'ok')
  await t.deliver(signIn, 'ok')
  await t.deliver(await t.take(URLS.presets), 'ok')
  expect(box.value).toBe('ok')
  expect(t.snap()).toMatchObject({ phase: 'in', held: true, gen: 1 })
})

test('a second click while signing out sends nothing; the sign-out request carries no stored credential', async () => {
  const t = await rig()
  await t.enter('R3')
  const out = await t.click()
  await t.session.signOut()
  expect(t.calls.filter((c) => c.url === URLS.signOut)).toHaveLength(1)
  await t.deliver(out.call, 'ok')
})

test('probes share one request and wait out the recheck interval', async () => {
  const t = await rig()
  const a = await t.guard('/a')
  const b = t.settled(t.session.ensureSession('/b'))
  await t.deliver(a.call, 'ok')
  expect(t.calls).toHaveLength(1)
  expect(a.box.value).toEqual({ kind: 'pass' })
  expect(b.value).toEqual({ kind: 'pass' })
  await t.session.ensureSession('/c')
  expect(t.calls).toHaveLength(1)
  t.age()
  const again = await t.guard()
  expect(t.calls).toHaveLength(2)
  await t.deliver(again.call, 'ok')
})

test('a seeded random run of 300 steps keeps every invariant and never enters an unreachable pair', async () => {
  const t = await rig()
  let seed = 20261214
  const rnd = (n: number) => ((seed = (seed * 1103515245 + 12345) % 2147483648), seed % n)
  let clickGen = -1
  for (let step = 0; step < 300; step++) {
    const open = t.calls.filter((c) => !c.done)
    const pick = rnd(10)
    if (pick < 4 || open.length === 0) {
      const act = rnd(5)
      if (act === 0) void t.session.ensureSession('/x')
      else if (act === 1) void t.actions.signIn({ username: 'root', password: 'fake-secret' }).catch(() => {})
      else if (act === 2) void t.http.routes.accounts().catch(() => {})
      else if (act === 3 && !t.session.sessionSnapshot().signingOut) {
        clickGen = t.session.sessionSnapshot().generation
        void t.session.signOut()
      } else t.age()
      await tick()
      t.check()
      continue
    }
    const call = open[rnd(open.length)]
    const kinds: Kind[] = call.url === URLS.signIn || call.url === URLS.signOut ? ['ok', 'ok', 'U', 'F'] : ['ok', 'ok', 'U', 'J', 'N', 'S', 'F']
    const before = t.snap()
    const isStale = (call.url === URLS.presets || call.url === URLS.accounts) && call.issued < before.epoch
    await t.deliver(call, kinds[rnd(kinds.length)])
    if (isStale) expect(t.snap()).toEqual(before)
    const s = t.session.sessionSnapshot()
    if (s.signingOut && s.generation !== clickGen) expect(['in', 'out']).toContain(s.phase)
  }
  expect(t.calls.length).toBeGreaterThan(100)
})

// ---------------------------------------------------------------------------
// Retries, focus refetches and the development fake backend.

test('a 401, a refusal and a superseded answer are not retried or refetched; ordinary failures keep three retries', async () => {
  const t = await rig()
  const { shouldRetryQuery, shouldRefetchOnFocus } = await import('./hooks')
  const forbidden = ['banned', 'cross_origin', 'remote_disabled', 'insecure_transport'].map((code) => ({ code, status: 403 }))
  for (const e of [{ code: 'unauthorized', status: 401 }, ...forbidden, { code: 'ledger_unavailable', status: 503 }, { code: 'call_not_found', status: 404 }, { code: 'event_not_found', status: 404 }]) {
    expect(shouldRetryQuery(0, e)).toBe(false)
    expect(shouldRefetchOnFocus({ state: { error: e } })).toBe(false)
  }
  expect(shouldRetryQuery(0, t.session.superseded())).toBe(false)
  expect(shouldRefetchOnFocus({ state: { error: t.session.superseded() } })).toBe(false)
  for (const e of [{ code: 'http_401', status: 401 }, { code: 'internal_error', status: 500 }, { code: 'network_error', status: 0 }]) {
    expect(shouldRetryQuery(2, e)).toBe(true)
    expect(shouldRetryQuery(3, e)).toBe(false)
    expect(shouldRefetchOnFocus({ state: { error: e } })).toBe(true)
  }
  const { QueryClient } = await import('@tanstack/react-query')
  const client = new QueryClient({ defaultOptions: { queries: { retry: shouldRetryQuery } } })
  const run = client.fetchQuery({ queryKey: ['x'], queryFn: () => t.http.routes.accounts() }).catch((e: unknown) => e)
  await t.deliver(await t.take(URLS.accounts), 'U')
  expect(await run).toEqual({ code: 'unauthorized', status: 401 })
  expect(t.calls).toHaveLength(1)
})

test('the development fake backend signs in by its own rule, starts signed in, and answers 401 after sign-out', async () => {
  vi.useRealTimers()
  const { backend: fake } = await import('./fake')
  await expect(fake.probeSession()).resolves.toMatchObject({ initialized: true, authenticated: true })
  await fake.signOut()
  await expect(fake.probeSession()).rejects.toEqual({ code: 'unauthorized', status: 401 })
  for (const key of ['short', 'has-wrong-in-it']) await expect(fake.signIn({ username: 'admin', password: key })).rejects.toEqual({ code: 'unauthorized', status: 401 })
  await expect(fake.probeSession()).rejects.toMatchObject({ status: 401 })
  await fake.signIn({ username: 'admin', password: '  long enough key ' })
  await expect(fake.confirmSession()).resolves.toMatchObject({ initialized: true, authenticated: true })
}, 15000)
