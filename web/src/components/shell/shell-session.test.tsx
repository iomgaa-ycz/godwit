import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { zhCN } from '../../i18n/zh-CN'

// Every reachable cell of the session tables on the whole stack: the real
// session module, router, query cache and login dialog, with only `fetch`
// replaced. The id set is derived on its own from rows x columns minus the
// unreachable set; each cell checks the state, what the user sees and, after
// every step, the invariants of the session.

type Row = 'R1' | 'R2' | 'R3' | 'R4' | 'R5'
type Kind = 'ok' | 'U' | 'J' | 'N' | 'S' | 'F' | 'B'
interface Call {
  url: string
  issued: number
  done: boolean
  taken: boolean
  settle: (r: Response | Error) => void
}
const URL = { presets: '/admin/v1/capabilities', accounts: '/admin/v1/accounts', signIn: '/admin/v1/sign-in', signOut: '/admin/v1/sign-out' }
const BODY: Record<string, unknown> = {
  [URL.presets]: { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] },
  [URL.accounts]: { snapshot_at: '2030-01-01T00:00:00Z', discovery_storage: 'memory', accounts: [] },
  [URL.signIn]: { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false },
  [URL.signOut]: { result: 'signed_out' },
}
const ANSWERS: Record<Kind, (url: string) => Response | Error> = {
  ok: (url) => new Response(JSON.stringify(BODY[url]), { status: 200 }),
  U: () => new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'm' } }), { status: 401 }),
  J: () => new Response('<html>', { status: 401 }),
  S: () => new Response('down', { status: 503 }),
  F: () => new Response(JSON.stringify({ error: { code: 'banned', message: 'm' } }), { status: 403 }),
  N: () => new TypeError('offline'),
  B: () => new Response('<html>proxy</html>', { status: 200 }),
}
const KINDS: Kind[] = ['ok', 'U', 'J', 'N', 'F']
const FAULT = ['', '', 'gateway', 'network_error', 'banned'] as const
const EXPIRED = zhCN.signIn.expired
const tick = () => new Promise((r) => setTimeout(r, 0))
const unmounts: (() => void)[] = []

async function stack(row: Row) {
  vi.resetModules()
  const calls: Call[] = []
  vi.stubGlobal('fetch', (url: string) => new Promise((resolve, reject) => calls.push({ url, issued: -1, done: false, taken: false, settle: (r) => (r instanceof Error ? reject(r) : resolve(r)) })))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const effects = { resets: 0 }
  vi.doMock('../../data', async (original) => {
    const real = await original<typeof import('../../data')>()
    return { ...real, setSessionEffects: (e: Parameters<typeof real.setSessionEffects>[0]) => real.setSessionEffects({ ...e, reset: () => { effects.resets++; e.reset() } }) }
  })
  const { router } = await import('../../app/router')
  const guard = await import('../../app/session')
  const data = await import('../../data')
  const session = await import('../../data/session')
  const backend = await import('../../data/backend')
  const http = await import('../../data/http')
  const dialog = await import('../data/AccountAction')
  const { TooltipProvider } = await import('../ui/tooltip')
  backend.injectBackend(http.backend)
  const client = new QueryClient({ defaultOptions: { queries: { retry: data.shouldRetryQuery, refetchOnWindowFocus: data.shouldRefetchOnFocus } } })
  router.update({ history: createMemoryHistory({ initialEntries: [row === 'R1' ? '/admin/sign-in' : '/admin/calls'] }) })
  const spies = [vi.spyOn(router.history, 'push'), vi.spyOn(router.history, 'replace')]
  const hits = () => spies.flatMap((s) => s.mock.calls).filter((c) => String(c[0]).includes('/sign-in')).length
  unmounts.push(guard.installSessionGuard(router, client))
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const snapshot = () => data.sessionSnapshot()
  const snap = () => ({ phase: snapshot().phase, held: snapshot().hasSession, epoch: snapshot().epoch, gen: snapshot().generation })
  const where = () => router.history.location.href
  const age = () => vi.setSystemTime(Date.now() + data.SESSION_RECHECK_MS + 1)
  const mark = { barrier: -1, clickGen: -1, resets: 0, prev: { epoch: 0, generation: 0 } }

  // The invariants of the session, after every step.
  const check = () => {
    const s = snapshot()
    if (s.phase === 'in') expect(s.hasSession).toBe(true)
    if (s.phase === 'unknown' || s.phase === 'out') expect(s.hasSession).toBe(false)
    if (s.phase === 'unknown') expect([s.epoch, s.generation]).toEqual([0, 0])
    expect(s.epoch).toBeGreaterThanOrEqual(mark.prev.epoch)
    expect(s.generation).toBeGreaterThanOrEqual(mark.prev.generation)
    if (s.signingOut && s.generation !== mark.clickGen) expect(['in', 'out']).toContain(s.phase)
    mark.prev = { epoch: s.epoch, generation: s.generation }
    expect(effects.resets - mark.resets).toBeLessThanOrEqual(1)
    mark.resets = effects.resets
  }
  const take = async (url: string, from = 0): Promise<Call> => {
    for (let i = 0; i < 100; i++) {
      const call = calls.find((c, at) => at >= from && c.url === url && !c.done && !c.taken)
      if (call) {
        call.taken = true
        call.issued = call.issued < 0 ? snapshot().epoch : call.issued
        return call
      }
      await tick()
    }
    throw new Error(`no request to ${url}`)
  }
  const deliver = async (call: Call, kind: Kind) => {
    const before = snap()
    const ordinary = call.url === URL.presets || call.url === URL.accounts
    call.done = true
    await act(async () => {
      call.settle(ANSWERS[kind](call.url))
      await tick()
      await tick()
    })
    const after = snap()
    if (ordinary && call.issued < before.epoch) expect(after).toEqual(before)
    if (ordinary && kind !== 'ok' && call.issued === before.epoch && before.held !== after.held) expect([kind, before.held]).toEqual(['U', true])
    if (call.url === URL.signOut && kind === 'ok' && before.gen === mark.clickGen && after.phase === 'out') mark.barrier = after.epoch
    if (ordinary && call.issued < mark.barrier) expect([after.phase, after.held]).toEqual([before.phase, before.held])
    check()
  }
  const settled = <T,>(p: Promise<T>) => {
    const box: { value?: T; error?: unknown } = {}
    void p.then((v) => (box.value = v), (e: unknown) => (box.error = e))
    return box
  }
  const guardCall = async () => {
    if (row === 'R3' || row === 'R5') age()
    const target = router.history.location.pathname.endsWith('/calls') ? '/accounts' : '/calls'
    void router.navigate({ to: target })
    return { call: await take(URL.presets), target }
  }
  // The request is the one this call just sent (fetch runs inside the call), not an earlier page read of the same URL.
  const normal = async () => {
    const from = calls.length
    const box = settled(http.routes.accounts())
    return { box, call: await take(URL.accounts, from) }
  }
  const click = async () => {
    mark.clickGen = snapshot().generation
    const button = screen.queryByRole('button', { name: '退出登录', hidden: true })
    if (button) fireEvent.click(button)
    else void data.signOut()
    return { call: await take(URL.signOut), button }
  }
  const confirm = async () => {
    const box = settled(data.signIn({ username: 'root', password: 'fake-secret' }))
    await deliver(await take(URL.signIn), 'ok')
    return { box, call: await take(URL.presets) }
  }
  const reply = async (kind: Kind, url: string) => deliver(await take(url), kind)

  // Enter the row through the real entrances.
  if (row === 'R1') await screen.findByLabelText('密码')
  if (row === 'R2') {
    await reply('U', URL.presets)
    await screen.findByLabelText('密码')
  }
  if (row === 'R3' || row === 'R5') {
    await reply('ok', URL.presets)
    await screen.findByRole('button', { name: '退出登录', hidden: true })
  }
  if (row === 'R4') {
    await reply('S', URL.presets)
    await screen.findByText(zhCN.session.fault.gateway)
  }
  if (row === 'R5') {
    age()
    void router.navigate({ to: '/accounts' })
    await reply('S', URL.presets)
    await screen.findByText(zhCN.session.fault.gateway)
  }
  if (row === 'R3' || row === 'R4' || row === 'R5') {
    client.setQueryData(['seed'], 1)
    dialog.openCodexLogin({ body: { account: 'a' }, patch: null })
    await screen.findByRole('dialog')
  }
  check()
  const base = { resets: effects.resets, hits: hits() }
  const rebase = () => Object.assign(base, { resets: effects.resets, hits: hits() })
  /** What the session end did since the row was entered: its resets and its sign-in navigations. */
  const since = () => ({ resets: effects.resets - base.resets, signIns: hits() - base.hits })

  // What the user sees, read from the real objects.
  const seen: { kept: () => void; gone: () => void; ended: (next: string) => Promise<void>; banner: (fault: string | null) => void } = {
    kept: () => {
      expect(client.getQueryData(['seed'])).toBe(1)
      expect(screen.queryByRole('dialog')).not.toBeNull()
    },
    gone: () => {
      expect(client.getQueryCache().getAll()).toHaveLength(0)
      const host = render(<dialog.CodexLoginHost />)
      expect(screen.queryByRole('dialog')).toBeNull()
      host.unmount()
    },
    ended: async (next: string) => {
      await waitFor(() => expect(where()).toBe(`/admin/sign-in?next=${encodeURIComponent(next)}`))
      await screen.findByText(EXPIRED)
      seen.gone()
    },
    banner: (fault: string | null) => {
      for (const key of Object.keys(zhCN.session.fault)) {
        const text = zhCN.session.fault[key as keyof typeof zhCN.session.fault]
        expect(screen.queryByText(text) !== null, key).toBe(key === fault)
      }
    },
  }
  return { router, client, data, superseded: session.isSuperseded, since, rebase, http, calls, snap, where, age, check, take, deliver, settled, guardCall, normal, click, confirm, seen, snapshot }
}
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(2_000_000)
})
afterEach(() => {
  cleanup()
  unmounts.splice(0).forEach((u) => u())
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.doUnmock('../../data')
})

// ---------------------------------------------------------------------------
// The reachable ids, derived from rows x columns minus a reasoned unreachable set.

const ROWS: Row[] = ['R1', 'R2', 'R3', 'R4', 'R5']
const COLS = ['成功', '未授权', '非JSON401', '网络或5xx', '403', 'stale'] as const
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
  ...(['G', 'C', 'N'] as const).flatMap((k) => ROWS.flatMap((r) => COLS.map((c) => `${k}-${r}-${c}`))),
  ...ROWS.flatMap((r) => EXIT_COLS.map((c) => `O-${r}-${c}`)),
].filter((id) => !(id in UNREACHABLE))

// Expected "phase,held,epoch step" per row and column (成功 / 未授权 / 非JSON401 / 网络或5xx / 403).
const rest = (row: Row) => ({ R1: 'unknown,false,0', R2: 'out,false,0', R3: 'in,true,0', R4: 'faulted,false,0', R5: 'faulted,true,0' })[row]
const G: Record<Row, string[]> = {
  R1: ['in,true,1', 'out,false,0', ...Array<string>(3).fill('faulted,false,0')],
  R2: ['in,true,1', 'out,false,0', ...Array<string>(3).fill('faulted,false,0')],
  R3: ['in,true,0', 'out,false,1', ...Array<string>(3).fill('faulted,true,0')],
  R4: ['in,true,1', 'out,false,0', ...Array<string>(3).fill('faulted,false,0')],
  R5: ['in,true,0', 'out,false,1', ...Array<string>(3).fill('faulted,true,0')],
}
const C = Object.fromEntries(ROWS.map((r) => [r, ['in,true,1', ...Array<string>(4).fill(rest(r))]])) as Record<Row, string[]>
const N: Record<Row, string[]> = {
  R1: ['in,true,1', ...Array<string>(4).fill(rest('R1'))],
  R2: ['in,true,1', ...Array<string>(4).fill(rest('R2'))],
  R3: ['in,true,0', 'out,false,1', ...Array<string>(3).fill(rest('R3'))],
  R4: ['in,true,1', ...Array<string>(4).fill(rest('R4'))],
  R5: ['in,true,0', 'out,false,1', ...Array<string>(3).fill(rest('R5'))],
}
// Exit: 点击 / 成功 / 失败 / stale.
const O: Record<Row, string[]> = {
  R1: [],
  R2: ['out,false,1', 'out,false,1', 'out,false,0', 'out,false,0'],
  R3: ['in,true,1', 'out,false,1', 'in,true,0', 'in,true,0'],
  R4: ['faulted,false,1', 'out,false,1', 'faulted,false,0', ''],
  R5: ['faulted,true,1', 'out,false,1', 'faulted,true,0', ''],
}
const parse = (s: string) => {
  const [phase, held, step] = s.split(',')
  return { phase, held: held === 'true', step: Number(step) }
}
const holds = (row: Row) => row === 'R3' || row === 'R5'
const shown = (row: Row) => row === 'R3' || row === 'R4' || row === 'R5'

async function guardCell(row: Row, ci: number) {
  const t = await stack(row)
  const before = t.snap()
  const probe = await t.guardCall()
  if (ci === 5) {
    await t.click()
    const base = t.snap()
    await t.deliver(probe.call, 'U')
    expect(t.snap()).toEqual(base)
    expect(screen.queryByText(EXPIRED)).toBeNull()
    expect(t.since().resets).toBe(0)
    return
  }
  await t.deliver(probe.call, KINDS[ci])
  const want = parse(G[row][ci])
  expect(t.snap()).toEqual({ phase: want.phase, held: want.held, epoch: before.epoch + want.step, gen: 0 })
  const ended = holds(row) && ci === 1
  if (ended) await t.seen.ended(probe.target)
  else if (want.phase === 'out') {
    await waitFor(() => expect(t.where()).toBe(`/admin/sign-in?next=${encodeURIComponent(probe.target)}`))
    expect(screen.queryByText(EXPIRED)).toBeNull()
  } else {
    await waitFor(() => expect(t.where()).toBe(`/admin${probe.target}`))
    if (want.phase === 'in') await screen.findByRole('button', { name: '退出登录', hidden: true })
    t.seen.banner(FAULT[ci] || null)
    if (shown(row)) t.seen.kept()
  }
  expect(t.since()).toEqual({ resets: ended ? 1 : 0, signIns: want.phase === 'out' ? 1 : 0 })
}

async function confirmCell(row: Row, ci: number) {
  const t = await stack(row)
  const login = await t.confirm()
  const where = t.where()
  if (ci === 5) {
    await t.click()
    const base = t.snap()
    await t.deliver(login.call, 'ok')
    expect(t.snap()).toEqual(base)
    expect(t.superseded(login.box.error)).toBe(true)
    expect(t.since()).toEqual({ resets: 0, signIns: 0 })
    return
  }
  const before = t.snap()
  await t.deliver(login.call, KINDS[ci])
  const want = parse(C[row][ci])
  expect(t.snap()).toEqual({ phase: want.phase, held: want.held, epoch: before.epoch + want.step, gen: ci === 0 ? 1 : 0 })
  // The action itself never navigates; where a successful sign-in goes next is the sign-in page's job, tested with the form.
  expect(t.where()).toBe(where)
  expect(t.since()).toEqual({ resets: 0, signIns: 0 })
  expect(screen.queryByText(EXPIRED)).toBeNull()
  if (ci === 0) {
    expect(login.box.value).toBe('ok')
    t.seen.banner(null)
  } else {
    expect(login.box.error).toEqual({ code: ['', 'login_not_effective', 'login_incomplete', 'login_incomplete', 'banned'][ci] })
    if (row === 'R4' || row === 'R5') t.seen.banner('gateway')
  }
  if (shown(row)) t.seen.kept()
}

async function normalCell(row: Row, ci: number) {
  const t = await stack(row)
  const where = t.where()
  const req = await t.normal()
  if (ci === 5) {
    await t.click()
    const base = t.snap()
    await t.deliver(req.call, 'ok')
    expect(t.snap()).toEqual(base)
    expect(t.superseded(req.box.error)).toBe(true)
    expect(t.since()).toEqual({ resets: 0, signIns: 0 })
    return
  }
  const before = t.snap()
  await t.deliver(req.call, KINDS[ci])
  const want = parse(N[row][ci])
  expect(t.snap()).toEqual({ phase: want.phase, held: want.held, epoch: before.epoch + want.step, gen: 0 })
  const ended = holds(row) && ci === 1
  if (ended) await t.seen.ended(where.replace('/admin', ''))
  else {
    expect(t.where()).toBe(where)
    expect(screen.queryByText(EXPIRED)).toBeNull()
    if (shown(row)) t.seen.kept()
    if (row === 'R4' || row === 'R5') t.seen.banner(ci === 0 ? null : 'gateway')
  }
  expect(t.since()).toEqual({ resets: ended ? 1 : 0, signIns: ended ? 1 : 0 })
  if (ci === 0) expect(req.box.value).toEqual(BODY[URL.accounts])
  else expect(req.box.error).toMatchObject({ status: [0, 401, 401, 0, 403][ci] })
}

async function exitCell(row: Row, ci: number) {
  const t = await stack(ci === 0 || row !== 'R2' ? row : 'R3')
  const want = parse(O[row][ci] || 'x,false,0')
  if (ci === 0) {
    const pre = t.snap()
    const out = await t.click()
    expect(t.snap()).toEqual({ phase: want.phase, held: want.held, epoch: pre.epoch + want.step, gen: pre.gen })
    expect(t.snapshot().signingOut).toBe(true)
    if (out.button) expect((out.button as HTMLButtonElement).disabled).toBe(true)
    expect(t.since()).toEqual({ resets: 0, signIns: 0 })
    return
  }
  const out = await t.click()
  if (ci === 3) await t.deliver((await t.confirm()).call, 'ok')
  if (row === 'R2') await t.deliver((await t.normal()).call, 'U')
  const base = t.snap()
  if (row === 'R2') expect(base).toMatchObject({ phase: 'out', held: false })
  const where = t.where()
  t.rebase()
  await t.deliver(out.call, ci === 2 ? 'F' : 'ok')
  expect(t.snap()).toEqual({ phase: want.phase, held: want.held, epoch: base.epoch + want.step, gen: base.gen })
  expect(t.snapshot()).toMatchObject({ signingOut: false, signOutFailed: ci === 2 })
  if (ci === 1 && row !== 'R2') {
    await waitFor(() => expect(t.where()).toBe('/admin/sign-in'))
    expect(screen.queryByText(EXPIRED)).toBeNull()
    t.seen.gone()
  } else expect(t.where()).toBe(where)
  const cleaned = ci === 1 && row !== 'R2'
  expect(t.since()).toEqual({ resets: cleaned ? 1 : 0, signIns: cleaned ? 1 : 0 })
  if (ci === 2 && row !== 'R2') {
    await screen.findByText(zhCN.session.signOutFailed)
    if (row !== 'R3') t.seen.banner('gateway')
    expect((screen.getByRole('button', { name: '退出登录', hidden: true }) as HTMLButtonElement).disabled).toBe(false)
  }
  if (ci === 3 && row === 'R3') t.seen.kept()
}

const cases: { id: string; run: () => Promise<void> }[] = []
const add = (id: string, run: () => Promise<void>) => {
  if (!(id in UNREACHABLE)) cases.push({ id, run })
}
for (const row of ROWS) {
  COLS.forEach((col, ci) => {
    add(`G-${row}-${col}`, () => guardCell(row, ci))
    add(`C-${row}-${col}`, () => confirmCell(row, ci))
    add(`N-${row}-${col}`, () => normalCell(row, ci))
  })
  if (row !== 'R1') EXIT_COLS.forEach((col, ci) => add(`O-${row}-${col}`, () => exitCell(row, ci)))
}

test('the cell ids are derived from rows x columns minus the reasoned unreachable set, and the cases are exactly that set', () => {
  expect(new Set(expectedIds).size).toBe(expectedIds.length)
  expect(expectedIds.length).toBe(ROWS.length * COLS.length * 3 + ROWS.length * EXIT_COLS.length - Object.keys(UNREACHABLE).length)
  expect(expectedIds).toHaveLength(101)
  expect(cases.map((c) => c.id).sort()).toEqual([...expectedIds].sort())
})

test.each(cases.map((c) => [c.id, c.run] as const))('%s on the whole stack', async (_id, run) => {
  await run()
})

test('a request sent before the sign-out click or while it is pending cannot bring the session back when it answers after the sign-out succeeded', async () => {
  const t = await stack('R3')
  const early = await t.normal()
  const out = await t.click()
  const during = await t.normal()
  await t.deliver(out.call, 'ok')
  expect(t.snap()).toMatchObject({ phase: 'out', held: false })
  await waitFor(() => expect(t.where()).toBe('/admin/sign-in'))
  const gone = t.snap()
  for (const late of [early, during]) {
    await t.deliver(late.call, 'ok')
    expect(t.snap()).toEqual(gone)
    expect(t.superseded(late.box.error)).toBe(true)
  }
  expect(t.since()).toEqual({ resets: 1, signIns: 1 })
})

test('a 200 that is not JSON from the gateway is a failed check, never a session', async () => {
  const probe = await stack('R1')
  const target = await probe.guardCall()
  await probe.deliver(target.call, 'B')
  expect(probe.snap()).toMatchObject({ phase: 'faulted', held: false })
  await screen.findByText(zhCN.session.fault.gateway)
  cleanup()
  const login = await stack('R1')
  const check = await login.confirm()
  await login.deliver(check.call, 'B')
  expect(login.snap()).toMatchObject({ phase: 'unknown', held: false })
  expect(check.box.error).toEqual({ code: 'login_incomplete' })
})
