import i18n from '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { CodexLoginDialog, type LoginInit } from '../../components/data/CodexLogin'
import { TooltipProvider } from '../../components/ui/tooltip'
import { ensureSession } from '../../data'
import { injectBackend, type Backend } from '../../data/backend'
import type { CodexLoginStatus, LoginError } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { activeHold, retryHold, settleRead, stamp } from '../../data/poll'

const STARTED = { session: 's1', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2026-12-17T08:15:00.000000000Z' }
const at = (status: CodexLoginStatus['status'], error?: LoginError): CodexLoginStatus => ({ session: 's1', account: 'acct-01', status, ...(error ? { error } : {}) })
const NET = { code: 'network_error', status: 0 }
const GONE = { code: 'login_session_not_found', status: 404 }
const SECRETS = ['sk-TEST-ONLY-token', 'TEST-ONLY-chatgpt-id', 'TEST-ONLY@example.invalid']
const DETAIL = { id: 'acct-01', file: { adapter: 'codex', credential: SECRETS[0], chatgpt_account_id: SECRETS[1], email: SECRETS[2] } } as unknown as Awaited<ReturnType<Backend['account']>>
const UNCHANGED = '新凭据没有生效，账号保持原样。'
const OLD_WORDS = ['login.verify.found', 'login.verify.none', 'login.verify.unknown', 'login.needsCheck', 'login.error.write_uncertain', 'login.sessionGone', 'login.leave'].map((k) => i18n.t(k))

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  cleanup()
  await retryHold()
  injectBackend(null)
  vi.useRealTimers()
  vi.restoreAllMocks()
})

async function open(over: Partial<Backend> = {}, init: Partial<LoginInit> = {}) {
  const calls = { start: [] as unknown[], relogin: [] as unknown[], status: [] as unknown[], cancel: [] as unknown[], account: [] as string[], update: [] as unknown[] }
  injectBackend({
    ...fake,
    startCodexLogin: async (b) => (calls.start.push(b), STARTED),
    startCodexRelogin: async (b) => (calls.relogin.push(b), STARTED),
    codexLoginStatus: async (b) => (calls.status.push(b), at('pending')),
    cancelCodexLogin: async (b) => (calls.cancel.push(b), at('cancelled')),
    account: async (id) => (calls.account.push(id), DETAIL),
    updateAccount: async (b) => (calls.update.push(b), { account: b.account, result: 'applied', reload: { results: [], watch_errors: [] } }),
    ...over,
  })
  await ensureSession('/')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  const closed = vi.fn()
  const done = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <CodexLoginDialog init={{ body: { account: 'acct-01' }, patch: null, mode: 'relogin', onDone: done, ...init }} onClose={closed} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const keys = () => invalidate.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey))
  const poll = (ms = 1_600) => act(() => vi.advanceTimersByTimeAsync(ms))
  return { calls, client, keys, poll, closed, done }
}

async function begin(over: Partial<Backend> = {}, init: Partial<LoginInit> = {}) {
  const o = await open(over, init)
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  return o
}

const text = () => document.body.textContent ?? ''
const noOldWords = () => OLD_WORDS.forEach((w) => expect(text()).not.toContain(w))

test('before the start it says what happens, has no proxy input, and sends only the account name', async () => {
  const { calls } = await open()
  expect(screen.getByRole('dialog', { name: '重新登录 acct-01' })).toBeTruthy()
  expect(screen.getByText(i18n.t('login.relogin.intro'))).toBeTruthy()
  expect(screen.queryByLabelText('出站代理')).toBeNull()
  expect(screen.queryByRole('textbox')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  expect(calls.relogin).toEqual([{ account: 'acct-01' }])
  expect(calls.start).toEqual([])
  expect(screen.getByText('ABCD-1234')).toBeTruthy()
  expect(screen.getByText('https://auth.example.com/device')).toBeTruthy()
  expect(screen.getByRole('button', { name: '取消' })).toBeTruthy()
})

test('the status is read one request after the other, every 1.5 seconds', async () => {
  let active = 0
  let most = 0
  let reads = 0
  await begin({
    codexLoginStatus: async () => {
      reads++
      most = Math.max(most, ++active)
      await new Promise((r) => setTimeout(r, 400))
      active--
      return at('pending')
    },
  })
  await act(() => vi.advanceTimersByTimeAsync(6_000))
  expect(reads).toBeGreaterThanOrEqual(3)
  expect(reads).toBeLessThanOrEqual(5)
  expect(most).toBe(1)
})

test.each([
  ['the models are discovered', true, true],
  ['the models are not', false, false],
  ['nothing is known about them', undefined, false],
])('done says the settings are unchanged, writes nothing and tells the form once; the model line only when %s', async (_, autoModels, line) => {
  const { calls, keys, poll, done } = await begin({ codexLoginStatus: async () => at('done') }, { autoModels, patch: { max_concurrency: 3 } })
  await poll()
  expect(await screen.findByText('已重新登录。账号的设置没有改动。')).toBeTruthy()
  expect(screen.queryByText('模型列表正在重新获取，片刻后恢复。') !== null).toBe(line)
  await poll(6_000)
  expect(calls.update).toEqual([])
  expect(done).toHaveBeenCalledTimes(1)
  expect(done).toHaveBeenCalledWith('acct-01')
  for (const key of ['["accounts"]', '["account",{"id":"acct-01"}]', '["status"]', '["events"]']) expect(keys().filter((k) => k === key)).toHaveLength(1)
  expect(text()).not.toContain(i18n.t('login.done', { account: 'acct-01' }))
  noOldWords()
})

test('a mismatch says nothing was written and reads nothing', async () => {
  const { calls, poll } = await begin({ codexLoginStatus: async () => at('failed', 'account_mismatch') })
  await poll()
  expect(await screen.findByText(i18n.t('login.relogin.mismatch'))).toBeTruthy()
  await poll(6_000)
  expect(calls.account).toEqual([])
  expect(screen.queryByRole('button', { name: '核对' })).toBeNull()
  expect(text()).not.toContain('已写入')
  noOldWords()
})

test('a changed file offers to look at the account, and reads it only when asked', async () => {
  const { calls, client, poll } = await begin({ codexLoginStatus: async () => at('failed', 'account_changed') })
  await poll()
  expect(await screen.findByText(i18n.t('login.relogin.changed'))).toBeTruthy()
  await poll(6_000)
  expect(calls.account).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: '看一下账号' }))
  expect(await screen.findByText(i18n.t('login.relogin.verify.found'))).toBeTruthy()
  expect(calls.account).toEqual(['acct-01'])
  expect(client.getQueryData(['account', { id: 'acct-01' }])).toBe(DETAIL)
  noOldWords()
})

test.each([
  ['denied', '你在浏览器里拒绝了登录'],
  ['token_exchange_failed', '换取凭据失败'],
  ['upstream_failed', '上游出错'],
  ['invalid_account', '账号设置不合法'],
  ['adapter_unavailable', '网关里没有这个适配器'],
  ['account_write_failed', '写入账号文件失败'],
] as const)('%s: the old words, then that the account is unchanged; no check, no read', async (error, words) => {
  const { calls, poll } = await begin({ codexLoginStatus: async () => at('failed', error) })
  await poll()
  expect(await screen.findByText(words)).toBeTruthy()
  expect(screen.getByText(UNCHANGED)).toBeTruthy()
  await poll(6_000)
  expect(calls.account).toEqual([])
  expect(screen.queryByRole('button', { name: '核对' })).toBeNull()
  noOldWords()
})

test.each([
  ['expired', '设备码过期了，再试一次。'],
  ['cancelled', '登录已取消。'],
] as const)('%s ends with the old words and that the account is unchanged', async (state, words) => {
  const { calls, poll } = await begin({ codexLoginStatus: async () => at(state) })
  await poll()
  expect(await screen.findByText(words)).toBeTruthy()
  expect(screen.getByText(UNCHANGED)).toBeTruthy()
  expect(calls.account).toEqual([])
  noOldWords()
})

test('a cancel the user asks for ends as cancelled with the account unchanged', async () => {
  const { calls } = await begin()
  fireEvent.click(screen.getByRole('button', { name: '取消' }))
  expect(await screen.findByText('登录已取消。')).toBeTruthy()
  expect(screen.getByText(UNCHANGED)).toBeTruthy()
  expect(calls.cancel).toEqual([{ session: 's1' }])
})

test.each([
  ['write_uncertain', 'login.relogin.uncertain', null],
  ['internal_error', 'login.error.internal_error', 'login.relogin.needsCheck'],
  ['account_exists', 'login.failed', 'login.relogin.needsCheck'],
] as const)('%s: not-known words, one automatic read of the account, its result, and a check button that reads again', async (error, words, extra) => {
  const { calls, poll } = await begin({ codexLoginStatus: async () => at('failed', error) })
  await poll()
  expect(await screen.findByText(i18n.t(words))).toBeTruthy()
  if (extra) expect(screen.getByText(i18n.t(extra))).toBeTruthy()
  expect(await screen.findByText(i18n.t('login.relogin.verify.found'))).toBeTruthy()
  await poll(6_000)
  expect(calls.account).toEqual(['acct-01'])
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(calls.account).toEqual(['acct-01', 'acct-01']))
  expect(text()).not.toContain(UNCHANGED)
  noOldWords()
})

test('a session that is gone says the result is unknown and reads the account once', async () => {
  const { calls, poll } = await begin({ codexLoginStatus: () => Promise.reject(GONE) })
  await poll()
  expect(await screen.findByText(i18n.t('login.relogin.sessionGone'))).toBeTruthy()
  expect(await screen.findByText(i18n.t('login.relogin.verify.found'))).toBeTruthy()
  await poll(6_000)
  expect(calls.account).toEqual(['acct-01'])
  noOldWords()
})

test.each([
  ['the account is gone', () => Promise.reject({ code: 'account_not_found', status: 404 }), 'none'],
  ['the read fails', () => Promise.reject(NET), 'unknown'],
  ['the answer has no file', async () => ({ id: 'acct-01', file: null }) as Awaited<ReturnType<Backend['account']>>, 'unknown'],
  ['the answer is another account', async () => ({ id: 'other', file: {} }) as Awaited<ReturnType<Backend['account']>>, 'unknown'],
] as const)('a check when %s says so and drops the cached account only when it is gone', async (_, account, verdict) => {
  const { client, keys, poll } = await begin({ codexLoginStatus: async () => at('failed', 'write_uncertain'), account })
  client.setQueryData(['account', { id: 'acct-01' }], DETAIL)
  await poll()
  expect(await screen.findByText(i18n.t(`login.relogin.verify.${verdict}`))).toBeTruthy()
  expect(client.getQueryData(['account', { id: 'acct-01' }]) === undefined).toBe(verdict === 'none')
  await waitFor(() => expect(keys().filter((k) => k === '["accounts"]')).toHaveLength(2))
  expect(keys().filter((k) => k === '["status"]')).toHaveLength(2)
  expect(keys().filter((k) => k === '["events"]')).toHaveLength(2)
  noOldWords()
})

test.each([
  ['account_not_found', 404, undefined, '找不到这个账号，可能已被删除。'],
  ['template_account', 400, undefined, '模板账号不能重新登录。'],
  ['invalid_account', 400, 'settings: bad', 'login.relogin.invalidAccount'],
  ['login_in_progress', 409, undefined, '上一次登录仍在进行，等它结束或过期后再试'],
] as const)('a refused start (%s) is worded under the intro, with no proxy input', async (code, status, message, words) => {
  const { client, keys } = await open({ startCodexRelogin: () => Promise.reject({ code, status, ...(message ? { message } : {}) }) })
  client.setQueryData(['account', { id: 'acct-01' }], DETAIL)
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  expect(await screen.findByText(i18n.t(words))).toBeTruthy()
  expect(screen.getByText(i18n.t('login.relogin.intro'))).toBeTruthy()
  expect(screen.queryByRole('textbox')).toBeNull()
  expect(keys().includes('["accounts"]')).toBe(code === 'account_not_found')
  expect(client.getQueryData(['account', { id: 'acct-01' }]) === undefined).toBe(code === 'account_not_found')
  expect(text()).not.toContain('settings: bad')
})

test('closing while the login waits says the login may still replace the credential, in the sign-in-again words', async () => {
  const { closed } = await begin()
  fireEvent.keyDown(document.body, { key: 'Escape' })
  expect(await screen.findByText(i18n.t('login.relogin.leave'))).toBeTruthy()
  expect(text()).not.toContain(i18n.t('login.leave'))
  expect(closed).not.toHaveBeenCalled()
})

test('a ban while the credential is being written keeps the ban words and the sign-in-again check line, and reads nothing', async () => {
  const { calls, poll } = await begin({ codexLoginStatus: async () => at('writing') })
  await poll()
  await screen.findByText('正在写入凭据…')
  await act(() => settleRead(stamp(), Promise.reject({ code: 'banned', status: 403 })).catch(() => undefined))
  expect(await screen.findByText(i18n.t('session.fault.banned'))).toBeTruthy()
  expect(screen.getByText(i18n.t('login.relogin.needsCheck'))).toBeTruthy()
  expect(text()).not.toContain(i18n.t('login.needsCheck'))
  expect(calls.account).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(activeHold()).toBeNull())
})

test('a status the page does not know changes nothing: the dialog keeps waiting', async () => {
  const { poll, calls } = await begin({ codexLoginStatus: async () => ({ session: 's1', account: 'acct-01', status: 'weird' }) as unknown as CodexLoginStatus })
  await poll(4_000)
  expect(screen.getByText('等你在浏览器里确认…')).toBeTruthy()
  expect(calls.account).toEqual([])
})

test('nothing the account file or the answers hold of a token, ChatGPT account or mail reaches the dialog, the console or the requests', async () => {
  const log = ['log', 'info', 'warn', 'error', 'debug'].map((m) => vi.spyOn(console, m as 'log').mockImplementation(() => undefined))
  const sent: unknown[] = []
  const answers = { codexLoginStatus: async (b: { session: string }) => (sent.push(b), { ...at('failed', 'write_uncertain'), extra: SECRETS.join(' ') }) as CodexLoginStatus }
  const { calls, poll } = await begin(answers)
  await poll()
  await screen.findByText(i18n.t('login.relogin.verify.found'))
  const everything = JSON.stringify([calls.relogin, calls.status, calls.cancel, calls.account, calls.update, sent, log.map((l) => l.mock.calls)])
  for (const s of SECRETS) {
    expect(text()).not.toContain(s)
    expect(everything).not.toContain(s)
  }
  expect(calls.relogin).toEqual([{ account: 'acct-01' }])
  expect(sent).toEqual([{ session: 's1' }])
})

const later = <T,>() => {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((a, b) => ((resolve = a), (reject = b)))
  return { promise, resolve, reject }
}

test('two clicks on Start in one turn send one request', async () => {
  const req = later<typeof STARTED>()
  const sent: unknown[] = []
  await open({ startCodexRelogin: (b) => (sent.push(b), req.promise) })
  const button = screen.getByRole('button', { name: '开始登录' })
  act(() => {
    button.click()
    button.click()
  })
  await act(() => vi.advanceTimersByTimeAsync(10))
  expect(sent).toEqual([{ account: 'acct-01' }])
})

test('a refused start clears the close warning, so a retry that works still asks before closing', async () => {
  const first = later<typeof STARTED>()
  let n = 0
  const { closed } = await open({ startCodexRelogin: async () => (++n === 1 ? first.promise : STARTED) })
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  fireEvent.keyDown(document.body, { key: 'Escape' })
  expect(await screen.findByText(i18n.t('login.relogin.leave'))).toBeTruthy()
  await act(async () => first.reject({ code: 'login_upstream_failed', status: 502 }))
  expect(screen.queryByText(i18n.t('login.relogin.leave'))).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  fireEvent.keyDown(document.body, { key: 'Escape' })
  expect(closed).not.toHaveBeenCalled()
  expect(await screen.findByText(i18n.t('login.relogin.leave'))).toBeTruthy()
})

test.each(['account_changed', 'account_refused', 'account_write_failed'] as const)('%s marks no account detail stale; only the one read on the user\'s word touches it', async (error) => {
  const { keys, poll, calls } = await begin({ codexLoginStatus: async () => at('failed', error) })
  await poll()
  await screen.findByRole('button', { name: '关闭' })
  expect(keys().filter((k) => k.includes('"account"'))).toEqual([])
  expect(calls.account).toEqual([])
})

test('an uncertain write reads the account once and marks the lists and the events stale once the read is back', async () => {
  const { keys, poll, calls } = await begin({ codexLoginStatus: async () => at('failed', 'write_uncertain') })
  await poll()
  await screen.findByText('已写入新凭据，没等到网关加载的结果。新凭据是否已生效需要核对。')
  await waitFor(() => expect(screen.queryByText(i18n.t('login.relogin.verify.found'))).toBeTruthy())
  expect(calls.account).toEqual(['acct-01'])
  expect(keys().filter((k) => k.includes('"account"'))).toEqual([])
  expect(keys().filter((k) => k === '["accounts"]')).toHaveLength(2)
  expect(keys().filter((k) => k === '["status"]')).toHaveLength(2)
  expect(keys().filter((k) => k === '["events"]')).toHaveLength(2)
})

test('a read of the account on the user\'s word marks the lists and the events stale, and an older read that comes back late changes nothing', async () => {
  const slow = later<typeof DETAIL>()
  let n = 0
  const { client, keys, poll } = await begin({
    codexLoginStatus: async () => at('failed', 'account_changed'),
    account: async () => (++n === 1 ? slow.promise : Promise.reject({ code: 'account_not_found', status: 404 })),
  })
  await poll()
  const look = await screen.findByRole('button', { name: '看一下账号' })
  act(() => {
    look.click()
    look.click()
  })
  expect(await screen.findByText('找不到这个账号，可能已被删除。')).toBeTruthy()
  await act(async () => slow.resolve(DETAIL))
  expect(client.getQueryData(['account', { id: 'acct-01' }])).toBeUndefined()
  expect(screen.getByText('找不到这个账号，可能已被删除。')).toBeTruthy()
  await waitFor(() => expect(keys().filter((k) => k === '["accounts"]')).toHaveLength(2))
  expect(keys().filter((k) => k === '["status"]')).toHaveLength(2)
  expect(keys().filter((k) => k === '["events"]')).toHaveLength(2)
})

test.each([
  ['account_exists', 409, undefined, 1, 0],
  ['account_not_found', 404, undefined, 1, 0],
  ['account_not_found', 404, 'relogin', 1, 1],
] as const)('a start refused after the dialog is gone (%s) still marks the account list stale, and drops the cached account only for a sign-in again', async (code, status, mode, lists, dropped) => {
  const req = later<typeof STARTED>()
  const { client, keys } = await open({ startCodexRelogin: () => req.promise, startCodexLogin: () => req.promise }, { mode })
  client.setQueryData(['account', { id: 'acct-01' }], DETAIL)
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  cleanup()
  await act(async () => req.reject({ code, status }))
  await waitFor(() => expect(keys().filter((k) => k === '["accounts"]')).toHaveLength(lists))
  expect(client.getQueryData(['account', { id: 'acct-01' }]) === undefined).toBe(dropped === 1)
})

test('a failed read of an older check that comes back late changes nothing: the newer found answer and the cached account stay', async () => {
  const slow = later<typeof DETAIL>()
  let n = 0
  const { client, poll } = await begin({
    codexLoginStatus: async () => at('failed', 'account_changed'),
    account: async () => (++n === 1 ? slow.promise : DETAIL),
  })
  await poll()
  const look = await screen.findByRole('button', { name: '看一下账号' })
  act(() => {
    look.click()
    look.click()
  })
  expect(await screen.findByText(i18n.t('login.relogin.verify.found'))).toBeTruthy()
  await act(async () => slow.reject({ code: 'account_not_found', status: 404 }))
  expect(screen.getByText(i18n.t('login.relogin.verify.found'))).toBeTruthy()
  expect(screen.queryByText(i18n.t('login.relogin.verify.none'))).toBeNull()
  expect(client.getQueryData(['account', { id: 'acct-01' }])).toBe(DETAIL)
})

test('an uncertain write says the new credential was written, and does not add the line that asks for a check', async () => {
  const { poll } = await begin({ codexLoginStatus: async () => at('failed', 'write_uncertain') })
  await poll()
  expect(await screen.findByText(i18n.t('login.relogin.uncertain'))).toBeTruthy()
  expect(screen.queryByText(i18n.t('login.relogin.needsCheck'))).toBeNull()
})

test('a refusal by the gateway says the new credential did not take effect and nothing about the account staying as it was; no check, no read', async () => {
  const { calls, poll } = await begin({ codexLoginStatus: async () => at('failed', 'account_refused') })
  await poll()
  expect(await screen.findByText('网关没有接受这个账号')).toBeTruthy()
  expect(screen.getByText('新凭据没有生效。')).toBeTruthy()
  expect(text()).not.toContain('账号保持原样')
  await poll(6_000)
  expect(calls.account).toEqual([])
  expect(screen.queryByRole('button', { name: '核对' })).toBeNull()
  noOldWords()
})
