import i18n from '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { installSessionGuard } from '../../app/session'
import { CodexLoginDialog, type LoginInit } from '../../components/data/CodexLogin'
import { TooltipProvider } from '../../components/ui/tooltip'
import { ensureSession, useAction, useWrite } from '../../data'
import { injectBackend, type Backend } from '../../data/backend'
import type { CodexLoginStatus, CreateAccountBody, UpdateAccountBody, WriteResult } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { activeHold, retryHold, settleRead, stamp } from '../../data/poll'

const STARTED = { session: 's1', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2026-12-17T08:15:00.000000000Z' }
const at = (status: CodexLoginStatus['status']): CodexLoginStatus => ({ session: 's1', account: 'acct-01', status })
const APPLIED = (account: string): WriteResult => ({ account, result: 'applied', reload: { results: [], watch_errors: [] } })
const hang = <T,>() => {
  let resolve: (v: T) => void = () => undefined
  const promise = new Promise<T>((r) => (resolve = r))
  return { promise, resolve }
}

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
const guards: (() => void)[] = []
afterEach(async () => {
  cleanup()
  guards.splice(0).forEach((g) => g())
  await retryHold()
  injectBackend(null)
  vi.useRealTimers()
})

const NET = { code: 'network_error', status: 0 }
const GONE = { code: 'login_session_not_found', status: 404 }
const BAN = { code: 'banned', status: 403 }

/** The dialog before "start". `patch` is the limit patch waiting for the login to end. */
async function open(over: Partial<Backend>, init: Partial<LoginInit> = {}) {
  const patched: UpdateAccountBody[] = []
  injectBackend({ ...fake, startCodexLogin: async () => STARTED, updateAccount: async (b) => (patched.push(b), APPLIED(b.account)), ...over })
  await ensureSession('/')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  const closed = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <CodexLoginDialog init={{ body: { account: 'acct-01', models: ['gpt-5.5-codex'] }, patch: { max_concurrency: 3 }, ...init }} onClose={closed} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const keys = () => invalidate.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey))
  const poll = (ms = 1_600) => act(() => vi.advanceTimersByTimeAsync(ms))
  return { client, patched, keys, poll, closed }
}

/** The dialog after "start": the status poll is armed. */
async function mount(over: Partial<Backend>, init: Partial<LoginInit> = {}) {
  const o = await open(over, init)
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  return o
}

/** A status that counts its requests and how many were in flight at once; `answers[n]` is the nth answer, the last one repeats. */
function statusLog(answers: (() => Promise<CodexLoginStatus>)[]) {
  const log = { calls: 0, active: 0, most: 0 }
  const read = () => {
    const answer = answers[Math.min(log.calls, answers.length - 1)]
    log.calls++
    log.most = Math.max(log.most, ++log.active)
    return answer().finally(() => log.active--)
  }
  return { log, read }
}
const keysOf = (keys: string[], key: string) => keys.filter((k) => k === key)

test('a cancel the gateway answers with writing is not a cancel: no cancelled words, still writing, no cancel button, nothing patched or marked stale', async () => {
  const { patched, keys, poll } = await mount({ codexLoginStatus: async () => at('pending'), cancelCodexLogin: async () => at('writing') })
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  expect(await screen.findByText('正在写入凭据…')).toBeTruthy()
  await poll()
  expect(screen.queryByText('登录已取消。')).toBeNull()
  expect(screen.queryByRole('button', { name: '取消' })).toBeNull()
  expect([patched, keys()]).toEqual([[], []])
})

test.each(['in the same turn', 'one render later'] as const)('two answers that end the login (%s) act once: the first terminal answer decides, one patch, each key marked stale once by the login and once by the patch', async (when) => {
  const status = hang<CodexLoginStatus>()
  const cancel = hang<CodexLoginStatus>()
  const { patched, keys, poll } = await mount({ codexLoginStatus: () => status.promise, cancelCodexLogin: () => cancel.promise })
  await poll()
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  if (when === 'in the same turn') {
    // Outside act, so no render can come between the two answers.
    status.resolve(at('done'))
    cancel.resolve(at('done'))
  } else {
    await act(async () => status.resolve(at('done')))
    await screen.findByText(/登录好了/)
    await act(async () => cancel.resolve(at('cancelled')))
  }
  await screen.findByText('设置都已生效')
  expect(screen.queryByText('登录已取消。')).toBeNull()
  expect(patched).toEqual([{ account: 'acct-01', patch: { max_concurrency: 3 } }])
  for (const key of ['["accounts"]', '["account",{"id":"acct-01"}]', '["status"]']) expect(keys().filter((k) => k === key)).toHaveLength(2)
})

test('a pending status that lands in the same turn as a done cancel does not undo it: done stays, one patch, the poll is over', async () => {
  const status = hang<CodexLoginStatus>()
  const cancel = hang<CodexLoginStatus>()
  const { patched, poll } = await mount({ codexLoginStatus: () => status.promise, cancelCodexLogin: () => cancel.promise })
  await poll()
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  // Outside act, so no render comes between the two answers.
  cancel.resolve(at('done'))
  for (let i = 0; i < 20; i++) await Promise.resolve()
  status.resolve(at('pending'))
  await screen.findByText('设置都已生效')
  expect(screen.queryByText('等你在浏览器里确认…')).toBeNull()
  expect(patched).toHaveLength(1)
  await poll(6_000)
  expect(patched).toHaveLength(1)
  expect(screen.queryByText('等你在浏览器里确认…')).toBeNull()
})

test.each([
  ['a network failure', NET, true],
  ['a ban', BAN, false],
])('a cancel that fails with %s never starts a second status read beside the one in flight', async (_, failure, readsAgain) => {
  const first = hang<CodexLoginStatus>()
  const { log, read } = statusLog([() => first.promise, async () => at('pending')])
  const { poll } = await mount({ codexLoginStatus: read, cancelCodexLogin: () => Promise.reject(failure) })
  await poll()
  expect(log.calls).toBe(1)
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  await act(() => vi.advanceTimersByTimeAsync(10))
  expect(log.calls).toBe(1)
  if (readsAgain) expect(screen.getByText(i18n.t('login.cancelUnsure'))).toBeTruthy()
  first.resolve(at('pending'))
  await poll(50)
  // Only an unknown outcome is asked about, once, at once; a refused cancel changed nothing.
  expect(log.calls).toBe(readsAgain ? 2 : 1)
  expect(log.most).toBe(1)
  await poll(1_000)
  expect(log.calls).toBe(readsAgain ? 2 : 1)
  if (!readsAgain) expect(screen.queryByText(i18n.t('login.cancelUnsure'))).toBeNull()
})

test('the cancel button is locked while a cancel is being sent', async () => {
  const cancel = hang<CodexLoginStatus>()
  const asked = vi.fn(() => cancel.promise)
  await mount({ codexLoginStatus: async () => at('pending'), cancelCodexLogin: asked })
  const button = screen.getByRole('button', { name: '取消' })
  fireEvent.click(button)
  fireEvent.click(button)
  await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
  expect(button.hasAttribute('disabled')).toBe(true)
  fireEvent.click(button)
  await act(() => vi.advanceTimersByTimeAsync(10))
  expect(asked).toHaveBeenCalledTimes(1)
})

test.each([
  ['status', { codexLoginStatus: () => Promise.reject(GONE) }],
  ['cancel', { codexLoginStatus: async () => at('pending'), cancelCodexLogin: () => Promise.reject(GONE) }],
] as const)('a %s that finds no session ends the tracking, takes the old code and link off the page, says to check the list, and marks the list stale once', async (from, over) => {
  const { keys, poll } = await mount(over)
  if (from === 'status') await poll()
  else fireEvent.click(screen.getByRole('button', { name: '取消' }))
  expect(await screen.findByText('登录会话已结束，请到账号列表核对')).toBeTruthy()
  expect(screen.queryByText('ABCD-1234')).toBeNull()
  expect(screen.queryByText(STARTED.verification_url)).toBeNull()
  expect(screen.getByRole('button', { name: '关闭' })).toBeTruthy()
  await poll(6_000)
  expect(keysOf(keys(), '["accounts"]')).toHaveLength(1)
})

test('a ban while the credentials are being written shows its reason and a retry in the dialog, and lets the user leave without a cancel', async () => {
  const cancel = vi.fn()
  const { poll, closed } = await mount({ codexLoginStatus: async () => at('writing'), cancelCodexLogin: cancel })
  await poll()
  await screen.findByText('正在写入凭据…')
  expect(screen.queryByRole('button', { name: '关闭' })).toBeNull()
  await act(() => settleRead(stamp(), Promise.reject(BAN)).catch(() => undefined))
  expect(await screen.findByText(i18n.t('session.fault.banned'))).toBeTruthy()
  expect(screen.getByText(i18n.t('login.needsCheck'))).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(activeHold()).toBeNull())
  await act(() => settleRead(stamp(), Promise.reject(BAN)).catch(() => undefined))
  fireEvent.click(await screen.findByRole('button', { name: '关闭' }))
  expect(closed).toHaveBeenCalledTimes(1)
  expect(cancel).not.toHaveBeenCalled()
})

test('the limit patch says it is being written and the dialog cannot be closed until it ends', async () => {
  const patch = hang<WriteResult>()
  const { poll, closed } = await mount({ codexLoginStatus: async () => at('done'), updateAccount: () => patch.promise })
  await poll()
  expect(await screen.findByText(i18n.t('login.patchSending'))).toBeTruthy()
  const close = screen.getByRole('button', { name: '关闭' })
  expect(close.hasAttribute('disabled')).toBe(true)
  fireEvent.keyDown(document.body, { key: 'Escape' })
  expect(closed).not.toHaveBeenCalled()
  await act(async () => patch.resolve(APPLIED('acct-01')))
  await screen.findByText('设置都已生效')
  expect(screen.getByRole('button', { name: '关闭' }).hasAttribute('disabled')).toBe(false)
})

const fileOf = (file: Record<string, unknown> | null, id = 'acct-01') => async () => ({ id, file }) as Awaited<ReturnType<Backend['account']>>

test.each([
  ['holds the whole patch', { adapter: 'codex', max_concurrency: 3 }, null],
  ['lacks it', { adapter: 'codex' }, 'max_concurrency'],
])('an account_changed answer reads the new file first; a file that %s offers only what is missing', async (_, file, missing) => {
  const { poll, keys } = await mount({ codexLoginStatus: async () => at('done'), updateAccount: () => Promise.reject({ code: 'account_changed', status: 409 }), account: fileOf(file) })
  await poll()
  if (missing === null) {
    await screen.findByText('设置都已生效')
    expect(screen.queryByRole('button', { name: '补写剩余设置' })).toBeNull()
  } else {
    expect(await screen.findByText(new RegExp(`这些设置还没有生效：${missing}`))).toBeTruthy()
    expect(screen.getByRole('button', { name: '补写剩余设置' })).toBeTruthy()
  }
  expect(keysOf(keys(), '["account",{"id":"acct-01"}]').length).toBeGreaterThan(0)
})

test('a patch the gateway says has no account removes the cached file and says to check the list', async () => {
  const { poll, client } = await open({ codexLoginStatus: async () => at('done'), updateAccount: () => Promise.reject({ code: 'account_not_found', status: 404 }) })
  client.setQueryData(['account', { id: 'acct-01' }], { id: 'acct-01' })
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  await poll()
  expect(await screen.findByText('登录会话已结束，请到账号列表核对')).toBeTruthy()
  expect(client.getQueryData(['account', { id: 'acct-01' }])).toBeUndefined()
  expect(screen.queryByRole('button', { name: '补写剩余设置' })).toBeNull()
})

test('a check that reads no file proves nothing: the patch stays unverified and is not offered as missing, and the next readable file settles it', async () => {
  let file: Record<string, unknown> | null = null
  const { poll } = await mount({ codexLoginStatus: async () => at('done'), updateAccount: () => Promise.reject(NET), account: () => fileOf(file)() })
  await poll()
  const check = await screen.findByRole('button', { name: '核对' })
  expect(screen.getByText(i18n.t('login.needsCheck'))).toBeTruthy()
  fireEvent.click(check)
  await screen.findByRole('button', { name: '核对' })
  expect(screen.queryByRole('button', { name: '补写剩余设置' })).toBeNull()
  file = { adapter: 'codex', max_concurrency: 3 }
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await screen.findByText('设置都已生效')
})

test('a login the gateway accepted counts as begun for the shell, a dialog still asking for the proxy does not', async () => {
  const { leaveCodexLogin, loginStore, openCodexLogin } = await import('../../components/data/loginHost')
  const { CodexLoginHost } = await import('../../components/data/AccountAction')
  injectBackend({ ...fake, startCodexLogin: async () => STARTED, codexLoginStatus: async () => at('pending') })
  await ensureSession('/')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const host = () => (
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <CodexLoginHost />
      </TooltipProvider>
    </QueryClientProvider>
  )
  render(host())
  const init: LoginInit = { body: { account: 'acct-01', models: [] }, patch: null }
  act(() => openCodexLogin(init))
  await screen.findByRole('button', { name: '开始登录' })
  act(() => leaveCodexLogin())
  expect(loginStore.get()).toBeNull()
  act(() => openCodexLogin(init))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  act(() => leaveCodexLogin())
  expect(loginStore.get()).toBe(init)
})

test('a start that finds the name taken marks the account list stale, offers to go back and rename, and the login is not a done login', async () => {
  const onDone = vi.fn()
  const { keys, closed } = await open({ startCodexLogin: () => Promise.reject({ code: 'account_exists', status: 409 }) }, { onDone })
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  expect(await screen.findByText(/已有同名账号/)).toBeTruthy()
  expect(keysOf(keys(), '["accounts"]')).toHaveLength(1)
  fireEvent.click(screen.getByRole('button', { name: i18n.t('login.rename') }))
  expect(closed).toHaveBeenCalledTimes(1)
  expect(onDone).not.toHaveBeenCalled()
})

test('onDone is called once, by this dialog\'s own confirmed done, and not by a login that only failed', async () => {
  const done = vi.fn()
  const a = await mount({ codexLoginStatus: async () => at('done') }, { onDone: done })
  await a.poll()
  await screen.findByText('设置都已生效')
  await a.poll(6_000)
  expect(done.mock.calls).toEqual([['acct-01']])
  cleanup()
  const failed = vi.fn()
  const b = await mount({ codexLoginStatus: async () => ({ ...at('failed'), error: 'denied' }) }, { onDone: failed })
  await b.poll()
  await screen.findByText(/拒绝了登录/)
  expect(failed).not.toHaveBeenCalled()
})

const SECRET = 'TEST-ONLY-9f3a'
const BODY: CreateAccountBody = { account: 'acct-01', definition: { adapter: 'openai-compat', credential: SECRET } }
const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>

test.each([
  ['a failure that can be retried', () => Promise.reject({ code: 'reload_unavailable', status: 503 })],
  ['a refusal', () => Promise.reject({ code: 'invalid_account', status: 400 })],
  ['an applied answer', () => Promise.resolve(APPLIED('acct-01'))],
])('the state of a write that ends in %s never holds the request body: not in useWrite, not in useAction', async (_, answer) => {
  const write = renderHook(() => useWrite('create', (b: CreateAccountBody) => b.account, async (_b: CreateAccountBody) => answer()), { wrapper })
  const action = renderHook(() => useAction(async (_b: CreateAccountBody) => answer()), { wrapper })
  await act(() => write.result.current[0](BODY))
  await act(() => action.result.current[0](BODY))
  await waitFor(() => expect(write.result.current[1].pending).toBe(false))
  expect(write.result.current[1].cls).not.toBeNull()
  for (const state of [write.result.current[1], action.result.current[1]]) expect(JSON.stringify(state)).not.toContain(SECRET)
})

// ---- a failed session probe never locks the dialog

test('a session probe that fails while the credentials are being written shows its reason and a probe retry in the dialog, and lets the user leave without a cancel', async () => {
  let down = false
  const probes = vi.fn(async () => {
    if (down) throw NET
    return fake.probeSession()
  })
  const cancel = vi.fn()
  const { client, poll, closed } = await mount({ codexLoginStatus: async () => at('writing'), cancelCodexLogin: cancel, probeSession: probes })
  const root = createRootRoute({ component: Outlet })
  const router = createRouter({ routeTree: root.addChildren([createRoute({ getParentRoute: () => root, path: '/' })]), history: createMemoryHistory({ initialEntries: ['/'] }) })
  guards.push(installSessionGuard(router, client))
  await poll()
  await screen.findByText('正在写入凭据…')
  expect(screen.queryByRole('button', { name: '关闭' })).toBeNull()
  const fail = async () => {
    down = true
    const now = Date.now()
    const aged = vi.spyOn(Date, 'now').mockReturnValue(now + 31_000)
    await act(() => ensureSession('/').then(() => undefined))
    aged.mockRestore()
  }
  await fail()
  expect(await screen.findByText(i18n.t('session.fault.network_error'))).toBeTruthy()
  expect(screen.getByText(i18n.t('login.needsCheck'))).toBeTruthy()
  const asked = probes.mock.calls.length
  down = false
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(screen.queryByText(i18n.t('session.fault.network_error'))).toBeNull())
  expect(probes.mock.calls.length).toBeGreaterThan(asked)
  expect(screen.queryByRole('button', { name: '关闭' })).toBeNull()
  await fail()
  fireEvent.click(await screen.findByRole('button', { name: '关闭' }))
  expect(closed).toHaveBeenCalledTimes(1)
  expect(cancel).not.toHaveBeenCalled()
})

// ---- cancel, Escape and the backdrop end one way

const leave = () => i18n.t('login.leave')
const escape = () => fireEvent.keyDown(document.body, { key: 'Escape' })

test('Escape while the login waits in the browser does not close at once: it says the login may still run, and Close then leaves without a cancel', async () => {
  const cancel = vi.fn()
  const status = vi.fn(async () => at('pending'))
  const { closed } = await mount({ codexLoginStatus: status, cancelCodexLogin: cancel })
  escape()
  expect(await screen.findByText(leave())).toBeTruthy()
  expect(closed).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: '关闭' }))
  expect(closed).toHaveBeenCalledTimes(1)
  expect(cancel).not.toHaveBeenCalled()
})

test('leaving before the start has been answered says so too; a start that answers after the dialog is gone does not begin to follow a login', async () => {
  const start = hang<typeof STARTED>()
  const status = vi.fn(async () => at('pending'))
  const { closed, poll } = await open({ startCodexLogin: () => start.promise, codexLoginStatus: status })
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText(i18n.t('login.starting'))
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  expect(await screen.findByText(leave())).toBeTruthy()
  expect(closed).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: '关闭' }))
  expect(closed).toHaveBeenCalledTimes(1)
  cleanup()
  start.resolve(STARTED)
  await poll(6_000)
  expect(status).not.toHaveBeenCalled()
})

test('before any start, Cancel closes at once and says nothing', async () => {
  const { closed } = await open({})
  fireEvent.click(await screen.findByRole('button', { name: '取消' }))
  expect(closed).toHaveBeenCalledTimes(1)
  expect(screen.queryByText(leave())).toBeNull()
})

test('a cancel answer that comes after the dialog was left: no patch, no onDone, nothing marked stale', async () => {
  const cancel = hang<CodexLoginStatus>()
  const onDone = vi.fn()
  const { patched, keys, closed, poll } = await mount({ codexLoginStatus: async () => at('pending'), cancelCodexLogin: () => cancel.promise }, { onDone })
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  escape()
  expect(await screen.findByText(leave())).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '关闭' }))
  expect(closed).toHaveBeenCalledTimes(1)
  cleanup()
  await act(async () => cancel.resolve(at('done')))
  await poll(6_000)
  expect([patched, keys(), onDone.mock.calls]).toEqual([[], [], []])
})

// ---- a failed login with an uncertain file is checked by a real read

const failedWith = (error: CodexLoginStatus['error']) => async (): Promise<CodexLoginStatus> => ({ ...at('failed'), error })

test.each([
  ['a file that is there', fileOf({ adapter: 'codex' }), 'found'],
  ['no file', () => Promise.reject({ code: 'account_not_found', status: 404 }), 'none'],
  ['a read that fails', () => Promise.reject(NET), 'unknown'],
] as const)('a login that failed with write_uncertain reads the account file on its own and says what it found (%s); Check reads again', async (_, account, found) => {
  const asked: string[] = []
  const { poll } = await mount({ codexLoginStatus: failedWith('write_uncertain'), account: (id) => (asked.push(id), account()) })
  await poll()
  expect(await screen.findByText(i18n.t(`login.verify.${found}`))).toBeTruthy()
  expect(asked).toEqual(['acct-01'])
  expect(screen.getByText(i18n.t('login.needsCheck'))).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(asked).toHaveLength(2))
})

test('a login that failed for a reason that leaves the file alone reads nothing', async () => {
  const read = vi.fn(fileOf({ adapter: 'codex' }))
  const { poll } = await mount({ codexLoginStatus: failedWith('denied'), account: read })
  await poll()
  await screen.findByText(/拒绝了登录/)
  await poll(3_000)
  expect(read).not.toHaveBeenCalled()
})

test('a patch whose outcome is unknown and whose file cannot be read is not said to be missing: it says it cannot tell, and a click on Check sends a read', async () => {
  const read = vi.fn(fileOf(null))
  const { poll } = await mount({ codexLoginStatus: async () => at('done'), updateAccount: () => Promise.reject(NET), account: read })
  await poll()
  expect(await screen.findByText(new RegExp(i18n.t('login.patchUnknown', { keys: 'max_concurrency' })))).toBeTruthy()
  expect(screen.queryByText(/还没有生效/)).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(read).toHaveBeenCalledTimes(1))
  expect(screen.queryByText(/还没有生效/)).toBeNull()
})

test('a patch with two keys of which the file already holds one: Check offers the other only, and writing sends that one key once', async () => {
  const sent: UpdateAccountBody[] = []
  const { poll } = await mount(
    {
      codexLoginStatus: async () => at('done'),
      updateAccount: async (b) => {
        sent.push(b)
        if (sent.length === 1) throw NET
        return APPLIED(b.account)
      },
      account: fileOf({ adapter: 'codex', max_concurrency: 3 }),
    },
    { patch: { max_concurrency: 3, weight: 2 } },
  )
  await poll()
  fireEvent.click(await screen.findByRole('button', { name: '核对' }))
  expect(await screen.findByText(new RegExp(`这些设置还没有生效：weight$`))).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '补写剩余设置' }))
  await screen.findByText('设置都已生效')
  expect(sent).toEqual([
    { account: 'acct-01', patch: { max_concurrency: 3, weight: 2 } },
    { account: 'acct-01', patch: { weight: 2 } },
  ])
})

test.each([
  ['account_changed reads', { updateAccount: () => Promise.reject({ code: 'account_changed', status: 409 }) }],
  ['a Check click reads', { updateAccount: () => Promise.reject(NET) }],
])('when %s a file that is another account\'s, it proves nothing: the patch is not taken for written, nothing more is sent, and the cached file is not replaced', async (_, over) => {
  const other = fileOf({ adapter: 'codex', max_concurrency: 3 }, 'acct-02')
  const { poll, patched } = await mount({ codexLoginStatus: async () => at('done'), account: other, ...over })
  await poll()
  if (_.startsWith('a Check')) fireEvent.click(await screen.findByRole('button', { name: '核对' }))
  expect(await screen.findByText(new RegExp(i18n.t('login.patchUnknown', { keys: 'max_concurrency' })))).toBeTruthy()
  expect(screen.queryByText('设置都已生效')).toBeNull()
  expect(screen.queryByRole('button', { name: '补写剩余设置' })).toBeNull()
  expect(patched.every((b) => b.account === 'acct-01')).toBe(true)
})

// ---- an answer about another session or account is no answer about this login

test.each([
  ['a status answer about another account', { codexLoginStatus: async () => ({ ...at('done'), account: 'other' }) }],
  ['a status answer about another session', { codexLoginStatus: async () => ({ ...at('done'), session: 's2' }) }],
])('%s starts nothing: no done, no patch, nothing marked stale, and the login is still followed', async (_, over) => {
  const { patched, keys, poll } = await mount(over)
  await poll(4_000)
  expect(screen.queryByText(/登录好了/)).toBeNull()
  expect(screen.getByText('等你在浏览器里确认…')).toBeTruthy()
  expect([patched, keys()]).toEqual([[], []])
})

test('a cancel answer about another account is not a cancel: it is not trusted, the unsure note shows and the status is read', async () => {
  const status = vi.fn(async () => at('pending'))
  const { patched, poll } = await mount({ codexLoginStatus: status, cancelCodexLogin: async () => ({ ...at('done'), account: 'other' }) })
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  expect(await screen.findByText(i18n.t('login.cancelUnsure'))).toBeTruthy()
  await poll(100)
  expect(status.mock.calls.length).toBeGreaterThan(0)
  expect(patched).toEqual([])
  expect(screen.queryByText(/登录好了/)).toBeNull()
})
