import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { closeCodexLogin, CodexLoginHost } from '../../components/data/AccountAction'
import { TooltipProvider } from '../../components/ui/tooltip'
import { ensureSession } from '../../data'
import type { AdminApi } from '../../data/api'
import { injectBackend, type Backend } from '../../data/backend'
import { retryHold, settleRead, stamp } from '../../data/poll'
import type { AccountDetailView, Discovery, RefreshModels, Reload, UpdateAccountBody, WriteResult } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { DISCOVERY_WHY } from '../../data/views/formWords'
import i18n from '../../i18n'
import { createWorld } from '../../mock/contract/world'
import AccountEditPage from './edit'
import AccountNewPage from './new'

const KEY = 'TEST-ONLY-key-1'
const NEW_KEY = 'TEST-ONLY-key-2'
const EMPTY: Discovery = { models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null }
const APPLIED = (account: string, reload: Reload = { results: [], watch_errors: [] }): WriteResult => ({ account, result: 'applied', reload })
const fail = (code: string, status: number, message?: string) => (message === undefined ? { code, status } : { code, status, message })
const failedTest = (last_error: NonNullable<Discovery['last_error']>, over: Partial<Discovery> = {}): RefreshModels => ({ account: 'acct-01', result: 'failed', discovery: { ...EMPTY, last_error, ...over } })

type Log = { name: string; arg: unknown }[]
const calls = (log: Log, name: string) => log.filter((c) => c.name === name).map((c) => c.arg)

/** The development gateway with every call written down; `over` replaces what a case needs to answer differently. */
function backendOf(over: Partial<AdminApi> = {}, log: Log = []): Backend {
  const world: AdminApi = { ...createWorld(), ...over }
  const api: AdminApi = {
    ...world,
    // A freshly written account lists models, as it does at a real gateway.
    account: async (id, o) => {
      log.push({ name: 'account', arg: id })
      const d = await world.account(id, o)
      return over.account ? d : { ...d, discovery: d.discovery ?? EMPTY }
    },
    accounts: (o) => {
      log.push({ name: 'accounts', arg: null })
      return world.accounts(o)
    },
    createAccount: (b) => {
      log.push({ name: 'create', arg: b })
      return world.createAccount(b)
    },
    updateAccount: (b) => {
      log.push({ name: 'update', arg: b })
      return world.updateAccount(b)
    },
    deleteAccount: (b) => {
      log.push({ name: 'delete', arg: b })
      return world.deleteAccount(b)
    },
    refreshModels: (b) => {
      log.push({ name: 'refresh', arg: b })
      return world.refreshModels(b)
    },
    startCodexLogin: (b) => {
      log.push({ name: 'start', arg: b })
      return world.startCodexLogin(b)
    },
  }
  return { ...fake, ...api }
}

function makeRouter(path: string) {
  const root = createRootRoute({ component: Outlet })
  const page = (p: string, component: () => React.ReactNode) => createRoute({ getParentRoute: () => root, path: p, validateSearch: (s: Record<string, unknown>) => ({ preset: typeof s.preset === 'string' ? s.preset : undefined }), component })
  return createRouter({
    routeTree: root.addChildren([
      page('accounts', () => <p>LIST PAGE</p>),
      page('accounts/new', AccountNewPage),
      page('accounts/$id', () => <p>DETAIL PAGE</p>),
      page('accounts/$id/detail', () => <p>DETAIL PAGE</p>),
      page('accounts/$id/edit', AccountEditPage),
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
}

async function open(path: string, backend: Backend) {
  injectBackend(backend)
  expect((await ensureSession('/')).kind).toBe('pass')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const spies = { invalidate: vi.spyOn(client, 'invalidateQueries'), remove: vi.spyOn(client, 'removeQueries') }
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={makeRouter(path)} />
        <CodexLoginHost />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  return { client, spies }
}

const keyOf = (c: unknown[]): string => JSON.stringify((c[0] as { queryKey: unknown }).queryKey)
const invalidated = (spies: { invalidate: { mock: { calls: unknown[][] } } }) => spies.invalidate.mock.calls.map(keyOf)
const field = (name: string): HTMLInputElement => screen.getByLabelText(name)
const type = (name: string, value: string) => fireEvent.change(field(name), { target: { value } })
const submit = () => fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
const text = (re: RegExp | string) => screen.findByText(re)

async function addForm(preset: string, backend: Backend) {
  const ctx = await open(`/accounts/new?preset=${preset}`, backend)
  await screen.findByLabelText('可用模型')
  return ctx
}

async function editForm(id: string, backend: Backend) {
  const ctx = await open(`/accounts/${id}/edit`, backend)
  await screen.findByLabelText('可用模型')
  return ctx
}

/** A file as the gateway reports it: no credential, aliases in the models, both watchdogs set. */
const FILE: AccountDetailView['file'] = {
  adapter: 'openai-compat',
  models: ['glm-5.3', { name: 'glm-5.3-air', alias: 'air' }],
  settings: { base_url: 'https://file.example/v1', plan: 'glm-coding' },
  first_event_wait: 45,
  event_gap_wait: 20,
  max_concurrency: 6,
}
const withFile = (file: AccountDetailView['file'], status: AccountDetailView['file_status'] = 'current'): Partial<AdminApi> => {
  const world = createWorld()
  return { account: async (id, o) => ({ ...(await world.account(id, o)), discovery: EMPTY, file, file_status: status }) }
}

beforeEach(() => void closeCodexLogin())
afterEach(() => {
  cleanup()
  closeCodexLogin()
  injectBackend(null)
  vi.restoreAllMocks()
})

// ---------------------------------------------------------------- the entry

test('the first step lists presets by group and two custom endpoints, and sends none of them anywhere', async () => {
  await open('/accounts/new', backendOf())
  for (const title of ['套餐', '按量付费', '登录', '自定义端点']) expect(await screen.findByRole('heading', { name: title })).toBeTruthy()
  expect(screen.getByText('GLM Coding Plan')).toBeTruthy()
  expect(screen.getByText('OpenAI 兼容端点')).toBeTruthy()
  expect(screen.getByText('Anthropic 端点')).toBeTruthy()
})

// ---------------------------------------------------------------- add

test('a preset account is created with its key and suggested models, then tested, and the two results are told apart', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({}, log))
  expect((field('可用模型')).value).toBe('glm-5.3')
  type('API key', KEY)
  submit()
  await text('已保存为')
  await text('连接测试：通了，可用模型 2 个')
  expect(calls(log, 'create')).toEqual([{ account: 'acct-01', preset: 'glm-coding', definition: { credential: KEY, models: ['glm-5.3'] } }])
  expect(calls(log, 'refresh')).toEqual([{ account: 'acct-01' }])
  expect(screen.queryByText(/加进项目的账号名单/)).toBeNull()
})

test('models left empty are not sent at all, and nothing in the body is null or a runtime limit', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({}, log))
  type('可用模型', '')
  type('API key', KEY)
  submit()
  await text('已保存为')
  const body = JSON.stringify(calls(log, 'create')[0])
  expect(body).not.toMatch(/"models"|null|queue_wait_s|queue_wait_seconds|auto_models/)
})

test('a custom endpoint names its adapter, needs its address, and accepts a loopback http one', async () => {
  const log: Log = []
  await addForm('custom-openai', backendOf({}, log))
  type('API key', KEY)
  submit()
  expect(await text('要填地址')).toBeTruthy()
  expect(calls(log, 'create')).toEqual([])
  type('地址', 'http://127.0.0.1:8000/v1')
  submit()
  await text('已保存为')
  expect(calls(log, 'create')).toEqual([{ account: 'acct-01', definition: { adapter: 'openai-compat', credential: KEY, settings: { base_url: 'http://127.0.0.1:8000/v1' } } }])
})

test('an unknown preset and a missing key are said, and nothing is sent', async () => {
  const log: Log = []
  await open('/accounts/new?preset=nope', backendOf({}, log))
  expect(await text('没有预设 nope')).toBeTruthy()
  cleanup()
  await addForm('glm-coding', backendOf({}, log))
  submit()
  expect(await text('要填 key')).toBeTruthy()
  expect(calls(log, 'create')).toEqual([])
})

test('a name already taken goes back to the name field, and nothing is overwritten', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail('account_exists', 409)) }, log))
  type('API key', KEY)
  submit()
  expect(await text('已有同名账号')).toBeTruthy()
  await waitFor(() => expect(document.activeElement).toBe(field('账号名')))
  expect(calls(log, 'refresh')).toEqual([])
})

test('a same-named file whose state cannot be confirmed is not an overwrite: the lists are read again and the name field gets the focus', async () => {
  const log: Log = []
  const { spies } = await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail('account_changed', 409)) }, log))
  type('API key', KEY)
  submit()
  expect(await text('无法确认同名文件的状态，请核对')).toBeTruthy()
  await waitFor(() => expect(document.activeElement).toBe(field('账号名')))
  expect(invalidated(spies)).toEqual(expect.arrayContaining(['["accounts"]', '["account",{"id":"acct-01"}]']))
  expect(invalidated(spies)).not.toContain('["status"]')
  expect(calls(log, 'refresh')).toEqual([])
})

test.each([
  ['models: required', '这个账号要写至少一个模型', '可用模型'],
  ['credential: invalid seed', '凭据不合法', 'API key'],
  ['proxy: invalid', '代理地址不合法', '代理地址'],
  ['first_event_wait: invalid', '首个事件等待要写 1 到 3600 的整数秒', '首个事件等待（秒）'],
  ['exclude_models: requires auto_models', '排除模型要同时开启自动发现', '排除的模型'],
])('the phrase %s is shown by its words at its own field', async (message, words, label) => {
  await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail('invalid_account', 400, message)) }))
  type('API key', KEY)
  submit()
  const shown = await text(words)
  expect(shown.closest('.field')?.contains(field(label))).toBe(true)
  expect(screen.getByText('没有保存，请改正标出的项')).toBeTruthy()
  expect(document.body.textContent).not.toContain(message)
})

test.each([
  ['definition: invalid', '账号内容不合法'],
  ['models[2]: unknown field "x"', '账号内容不合法，请检查各项'],
])('the phrase %s is the form\'s own problem, and the server\'s text is not shown', async (message, words) => {
  await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail('invalid_account', 400, message)) }))
  type('API key', KEY)
  submit()
  expect(await text(words)).toBeTruthy()
  expect(document.body.textContent).not.toContain(message)
})

test.each([
  ['unknown_preset', 400, '预设已不存在，请刷新预设列表'],
  ['adapter_unavailable', 400, '网关里没有这个适配器'],
  ['bad_request', 400, '网关没有接受这个请求，这是控制台的问题'],
])('the 400 code %s has its words and invalidates nothing', async (code, status, words) => {
  const { spies } = await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail(code, status)) }))
  type('API key', KEY)
  submit()
  expect(await text(words)).toBeTruthy()
  expect(invalidated(spies)).toEqual([])
})

test.each([
  ['account_refused', 409, '写入没有确认成功'],
  ['account_write_failed', 500, '写入没有确认成功'],
  ['internal_error', 500, '写入没有确认成功'],
  ['reload_unavailable', 503, '网关没有确认是否已生效'],
  ['reload_timeout', 504, '网关没有确认是否已生效'],
  ['network_error', 0, '没有收到网关的完整回答'],
  ['bad_answer', 200, '没有收到网关的完整回答'],
])('a create that ends in %s offers a check, never writes again, and tests nothing', async (code, status, words) => {
  const log: Log = []
  const { spies } = await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail(code, status)) }, log))
  type('API key', KEY)
  submit()
  expect(await text(new RegExp(words))).toBeTruthy()
  fireEvent.click(await screen.findByRole('button', { name: '核对' }))
  await text('网关里没有 acct-01')
  expect(calls(log, 'create')).toHaveLength(1)
  expect(calls(log, 'refresh')).toEqual([])
  expect(invalidated(spies)).toEqual(expect.arrayContaining(['["accounts"]', '["account",{"id":"acct-01"}]', '["status"]']))
})

test('the reload that follows a save is listed source by source beside "saved", and an empty one adds nothing', async () => {
  const reload: Reload = {
    results: [
      { source: 'accounts/other.json', result: 'invalid', reason: 'unknown field (line 7)' },
      { source: 'godwit.yaml', result: 'refused', reason: null },
      { source: 'accounts/skip.json', result: 'skipped', reason: null },
      { source: 'accounts/acct-01.json', result: 'applied', reason: null },
    ],
    watch_errors: ['/private/path: boom'],
  }
  await addForm('glm-coding', backendOf({ createAccount: async (b) => APPLIED(b.account, reload) }))
  type('API key', KEY)
  submit()
  await text('已保存为')
  expect(screen.getByText('accounts/other.json：没有通过校验')).toBeTruthy()
  expect(screen.getByText(/有不认识的字段 \(第 7 行\)/)).toBeTruthy()
  expect(screen.getByText('godwit.yaml：网关没有接受')).toBeTruthy()
  expect(screen.getByText('accounts/skip.json：已跳过')).toBeTruthy()
  expect(screen.queryByText(/acct-01.json/)).toBeNull()
  expect(screen.getByText('文件监视报告了 1 个错误')).toBeTruthy()
  expect(screen.getByText('/private/path: boom')).toBeTruthy()
  expect(screen.queryByText(/没有保存/)).toBeNull()
  cleanup()
  await addForm('glm-coding', backendOf())
  type('API key', KEY)
  submit()
  await text('已保存为')
  expect(screen.queryByText('重新加载时，这些来源没有生效：')).toBeNull()
})

test('a failed test keeps the account; the next save is an update with only the new key, then a second test', async () => {
  const log: Log = []
  let n = 0
  const refreshModels = async (): Promise<RefreshModels> => {
    n++
    return n === 1 ? failedTest('http_status', { last_error_status: 401, models: ['kept-1', 'kept-2'] }) : { account: 'acct-01', result: 'succeeded', discovery: { ...EMPTY, models: ['m'] } }
  }
  await addForm('glm-coding', backendOf({ refreshModels }, log))
  type('API key', KEY)
  submit()
  await text('已保存为')
  await text('连接测试没通：上游回了状态 401；网关保留着之前的 2 个模型')
  expect(calls(log, 'delete')).toEqual([])
  expect(calls(log, 'create')).toHaveLength(1)
  expect(field('API key').value).toBe('')
  type('API key', NEW_KEY)
  submit()
  await text('连接测试：通了，可用模型 1 个')
  expect(calls(log, 'create')).toHaveLength(1)
  expect(calls(log, 'update')).toEqual([{ account: 'acct-01', patch: { credential: NEW_KEY } }])
  expect(calls(log, 'refresh')).toHaveLength(2)
  expect(screen.queryByText(/没有通/)).toBeNull()
})

test('a test that fails again leaves the saved account as it is, with the failure and the saved line side by side', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ refreshModels: async () => failedTest('timeout') }, log))
  type('API key', KEY)
  submit()
  await text('连接测试没通：上游超时')
  expect(screen.getByText('已保存为')).toBeTruthy()
  submit()
  await waitFor(() => expect(calls(log, 'refresh')).toHaveLength(2))
  expect(calls(log, 'update')).toEqual([{ account: 'acct-01', patch: {} }])
  expect(calls(log, 'create')).toHaveLength(1)
})

test('an account that cannot list models is saved and not tested', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ account: async (id) => ({ ...(await createWorld().account('glm-main')), id, discovery: null }) }, log))
  type('API key', KEY)
  submit()
  await text('这类账号不能列出模型，没有做连接测试')
  expect(calls(log, 'refresh')).toEqual([])
})

test('an update that is not applied is not followed by a test', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ refreshModels: async () => failedTest('timeout'), updateAccount: async () => Promise.reject(fail('account_changed', 409)) }, log))
  type('API key', KEY)
  submit()
  await text('连接测试没通：上游超时')
  type('API key', NEW_KEY)
  submit()
  await text('账号文件在你编辑期间被改动，请重新载入后再改')
  expect(calls(log, 'refresh')).toHaveLength(1)
})

test.each([
  [{ code: 'template_account', status: 400 }, '模板账号不做连接测试'],
  [{ code: 'discovery_unsupported', status: 400 }, '这类账号不能列出模型，没有做连接测试'],
  [{ code: 'discovery_in_progress', status: 409 }, '正在拉取模型，稍后再测'],
  [{ code: 'generation_changed', status: 409 }, '账号刚被改动，再点一次测试并保存'],
  [{ code: 'discovery_unavailable', status: 503 }, '网关现在不能刷新模型'],
  [{ code: 'internal_error', status: 500 }, '连接测试没有得到结果；账号已保存'],
  [{ code: 'network_error', status: 0 }, '连接测试没有得到结果；账号已保存'],
  [{ code: 'banned', status: 403 }, '网关现在不能刷新模型'],
])('a refresh answered by %j says its words and keeps the account', async (failure, words) => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ refreshModels: async () => Promise.reject(failure) }, log))
  type('API key', KEY)
  submit()
  expect(await text(words)).toBeTruthy()
  expect(screen.getByText('已保存为')).toBeTruthy()
  expect(calls(log, 'delete')).toEqual([])
})

test('each of the eight failure categories has its words in both languages, and only http_status carries a code', async () => {
  for (const lng of ['zh-CN', 'en']) {
    for (const why of DISCOVERY_WHY) expect(i18n.t(`form.t.why.${why}`, { ns: 'accounts', lng, status: 418 })).not.toMatch(/^form\./)
    expect(i18n.t('form.t.why.http_status', { ns: 'accounts', lng, status: 418 })).toContain('418')
  }
  await addForm('glm-coding', backendOf({ refreshModels: async () => failedTest('no_valid_names') }))
  type('API key', KEY)
  submit()
  await text('连接测试没通：上游列出的名字都不能用')
})

test('advanced fields set by the person are sent as typed, the watchdogs as whole seconds, and a bad one is refused before sending', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({}, log))
  type('API key', KEY)
  type('并发上限', '4')
  type('首个事件等待（秒）', '3601')
  submit()
  expect(await text('要写 1 到 3600 的整数秒')).toBeTruthy()
  expect(calls(log, 'create')).toEqual([])
  type('首个事件等待（秒）', '60')
  type('事件间隔等待（秒）', '15')
  submit()
  await text('已保存为')
  expect(calls(log, 'create')).toEqual([{ account: 'acct-01', preset: 'glm-coding', definition: { credential: KEY, models: ['glm-5.3'], max_concurrency: 4, first_event_wait: 60, event_gap_wait: 15 } }])
})

// ---------------------------------------------------------------- edit

test('the form is filled from the file only: aliases are kept, the row\'s served models are not used', async () => {
  await editForm('glm-main', backendOf(withFile(FILE)))
  expect(field('可用模型').value).toBe('glm-5.3, glm-5.3-air=air')
  expect(field('地址').value).toBe('https://file.example/v1')
  expect(field('首个事件等待（秒）').value).toBe('45')
  expect(field('事件间隔等待（秒）').value).toBe('20')
  expect(field('API key').value).toBe('')
  expect(screen.queryByText('文件已改动，尚未生效')).toBeNull()
})

test('saving without a change is an update with an empty patch, then a test; no proxy or key is in it', async () => {
  const log: Log = []
  await editForm('glm-main', backendOf(withFile(FILE), log))
  submit()
  await text('连接测试：通了，可用模型 2 个')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: {} }])
  expect(calls(log, 'refresh')).toEqual([{ account: 'glm-main' }])
})

test('only what changed is sent: a cleared watchdog is null and the other is left out, a changed address is one settings key', async () => {
  const log: Log = []
  await editForm('glm-main', backendOf(withFile(FILE), log))
  type('首个事件等待（秒）', '')
  type('地址', 'https://other.example/v1')
  submit()
  await text('已保存')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: { settings: { base_url: 'https://other.example/v1' }, first_event_wait: null } }])
})

test('the models travel whole with their alias, only when they changed', async () => {
  const log: Log = []
  await editForm('glm-main', backendOf(withFile(FILE), log))
  type('可用模型', 'glm-5.3, glm-5.3-air=air, glm-5.4')
  submit()
  await text('已保存')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: { models: ['glm-5.3', { name: 'glm-5.3-air', alias: 'air' }, 'glm-5.4'] } }])
})

test('a new key and an edited proxy are in the patch once each; an untouched proxy is not', async () => {
  const log: Log = []
  await editForm('glm-main', backendOf(withFile(FILE), log))
  type('API key', NEW_KEY)
  submit()
  await text('已保存')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: { credential: NEW_KEY } }])
  type('代理地址', 'http://127.0.0.1:7890')
  submit()
  await waitFor(() => expect(calls(log, 'update')).toHaveLength(2))
  expect(calls(log, 'update')[1]).toEqual({ account: 'glm-main', patch: { proxy: 'http://127.0.0.1:7890' } })
})

test('a file the gateway reports as changed shows the banner and is editable', async () => {
  await editForm('glm-main', backendOf(withFile(FILE, 'changed')))
  expect(screen.getByText('文件已改动，尚未生效')).toBeTruthy()
  expect(field('可用模型').value).toContain('glm-5.3')
})

test.each([
  ['missing', '账号文件不见了，不能编辑'],
  ['invalid', '账号文件不合法，不能在这里编辑'],
  ['unreadable', '账号文件读不了，不能编辑'],
] as const)('a %s file is not editable, shows no old text, and can still be deleted', async (status, words) => {
  await open('/accounts/glm-main/edit', backendOf(withFile(status === 'missing' ? null : FILE, status)))
  expect(await text(words)).toBeTruthy()
  expect(screen.queryByLabelText('可用模型')).toBeNull()
  expect(document.body.textContent).not.toContain('file.example')
  expect(screen.getByRole('button', { name: '删除账号' })).toBeTruthy()
  expect(Boolean(screen.queryByRole('link', { name: '重新添加' }))).toBe(status === 'missing')
})

test('an update in a changed file says to reload, and reloading fills the form again from the file now', async () => {
  let reads = 0
  const world = createWorld()
  const over: Partial<AdminApi> = {
    account: async (id, o) => {
      reads++
      return { ...(await world.account(id, o)), discovery: EMPTY, file: reads > 1 ? { ...FILE, max_concurrency: 9 } : FILE, file_status: 'current' }
    },
    updateAccount: async () => Promise.reject(fail('account_changed', 409)),
  }
  const log: Log = []
  await editForm('glm-main', backendOf(over, log))
  type('可用模型', 'changed')
  submit()
  await text('账号文件在你编辑期间被改动，请重新载入后再改')
  expect(calls(log, 'refresh')).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: '重新载入' }))
  await waitFor(() => expect(field('并发上限').value).toBe('9'))
  expect(field('可用模型').value).toBe('glm-5.3, glm-5.3-air=air')
})

test('an update of an account that is gone says so', async () => {
  await editForm('glm-main', backendOf({ ...withFile(FILE), updateAccount: async () => Promise.reject(fail('account_not_found', 404)) }))
  submit()
  expect(await text('账号已被删除')).toBeTruthy()
})

test('the Codex account has no re-login button and no key field, only a line saying so', async () => {
  await editForm('codex-a', backendOf(withFile({ adapter: 'codex', models: ['gpt-5.5-codex'] })))
  expect(screen.getByText('Codex 账号用登录凭据，这里不能更换')).toBeTruthy()
  expect(screen.queryByLabelText('API key')).toBeNull()
  expect(screen.queryByRole('button', { name: /重新登录/ })).toBeNull()
})

// ---------------------------------------------------------------- delete

const openDelete = async (backend: Backend) => {
  const ctx = await editForm('glm-main', backend)
  fireEvent.click(await screen.findByRole('button', { name: '删除账号' }))
  const dialog = await screen.findByRole('alertdialog')
  return { ...ctx, dialog, confirm: () => fireEvent.click(within(dialog).getByRole('button', { name: '删除' })) }
}

test('a delete that is applied leaves for the list and drops the detail from the cache', async () => {
  const log: Log = []
  const { spies, confirm } = await openDelete(backendOf(withFile(FILE), log))
  confirm()
  expect(await text('LIST PAGE')).toBeTruthy()
  expect(calls(log, 'delete')).toEqual([{ account: 'glm-main' }])
  expect(spies.remove.mock.calls.map(keyOf)).toContain('["account",{"id":"glm-main"}]')
})

test('a delete of an account already gone leaves for the list too', async () => {
  const { confirm } = await openDelete(backendOf({ ...withFile(FILE), deleteAccount: async () => Promise.reject(fail('account_not_found', 404)) }))
  confirm()
  expect(await text('LIST PAGE')).toBeTruthy()
})

test.each([
  ['account_changed', 409],
  ['account_refused', 409],
  ['internal_error', 500],
  ['reload_unavailable', 503],
  ['reload_timeout', 504],
  ['network_error', 0],
])('a delete that ends in %s is not shown as done: the dialog stays, says to check, and keeps the detail cached', async (code, status) => {
  const log: Log = []
  const { spies, dialog, confirm } = await openDelete(backendOf({ ...withFile(FILE), deleteAccount: async () => Promise.reject(fail(code, status)) }, log))
  confirm()
  expect(await within(dialog).findByText('删除是否生效需要核对')).toBeTruthy()
  expect(screen.queryByText('LIST PAGE')).toBeNull()
  expect(spies.remove).not.toHaveBeenCalled()
  fireEvent.click(within(dialog).getByRole('button', { name: '核对' }))
  await within(dialog).findByText('网关里有 glm-main')
  expect(calls(log, 'delete')).toHaveLength(1)
})

// ---------------------------------------------------------------- the Codex login from the form

const DONE = { session: 's1', account: 'acct-01', status: 'done' as const }
const STARTED = { session: 's1', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2026-12-17T08:15:00.000000000Z' }

test('the Codex form has no key field; the start body names the account as `account` and carries the suggested models', async () => {
  const log: Log = []
  await addForm('codex', backendOf({}, log))
  expect(screen.queryByLabelText('API key')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(calls(log, 'start')).toHaveLength(1))
  const body = calls(log, 'start')[0] as Record<string, unknown>
  expect(body).toEqual({ account: 'acct-01', models: ['gpt-5.5-codex'] })
  expect('id' in body).toBe(false)
  expect(calls(log, 'create')).toEqual([])
})

test('the proxy typed in the dialog is in the start body once and in no other request', async () => {
  const log: Log = []
  await addForm('codex', backendOf({}, log))
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.change(await screen.findByLabelText('出站代理'), { target: { value: 'http://TEST-ONLY-proxy.invalid:7890' } })
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(calls(log, 'start')).toHaveLength(1))
  expect(calls(log, 'start')[0]).toEqual({ account: 'acct-01', models: ['gpt-5.5-codex'], proxy: 'http://TEST-ONLY-proxy.invalid:7890' })
  expect(JSON.stringify(log.filter((c) => c.name !== 'start'))).not.toContain('TEST-ONLY-proxy')
})

test('limits and watchdogs set in the form are not in the start body; once the login is done they are written in one patch', async () => {
  const log: Log = []
  const row = (await createWorld().accounts()).accounts[0]
  let done = false
  const over: Partial<AdminApi> = {
    startCodexLogin: async () => STARTED,
    codexLoginStatus: async () => {
      done = true
      return DONE
    },
    accounts: async () => ({ snapshot_at: '2026-12-17T08:00:00.000000000Z', discovery_storage: 'file', accounts: done && row ? [{ ...(await createWorld().accounts()).accounts[0], id: 'acct-01' } as typeof row] : (await createWorld().accounts()).accounts }),
    updateAccount: async (b: UpdateAccountBody) => APPLIED(b.account),
  }
  await addForm('codex', backendOf(over, log))
  type('并发上限', '3')
  type('首个事件等待（秒）', '30')
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(calls(log, 'update')).toHaveLength(1), { timeout: 4000 })
  expect(calls(log, 'start')[0]).toEqual({ account: 'acct-01', models: ['gpt-5.5-codex'] })
  expect(calls(log, 'update')).toEqual([{ account: 'acct-01', patch: { max_concurrency: 3, first_event_wait: 30 } }])
  expect(await text('DETAIL PAGE')).toBeTruthy()
})

test('with no limit set, nothing is patched after the login', async () => {
  const log: Log = []
  await addForm('codex', backendOf({ startCodexLogin: async () => STARTED, codexLoginStatus: async () => DONE }, log))
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText(/登录好了/, undefined, { timeout: 4000 })
  expect(calls(log, 'update')).toEqual([])
})

test('a start that is refused as a duplicate name says where to sign in again on an existing account', async () => {
  await addForm('codex', backendOf({ startCodexLogin: async () => Promise.reject(fail('account_exists', 409)) }))
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  expect(await text('已有同名账号。要给它重新登录，请到它的详情页点“重新登录”。')).toBeTruthy()
})

// ---------------------------------------------------------------- fixes: the account a form writes to

const deferred = <T,>() => {
  let done: (v: T) => void = () => undefined
  const promise = new Promise<T>((r) => (done = r))
  return { promise, done }
}

test('a name typed while the create is in flight changes nothing: the test, the check and the next save all go to the account that was created', async () => {
  const log: Log = []
  const gate = deferred<WriteResult>()
  await addForm('glm-coding', backendOf({ createAccount: () => gate.promise, refreshModels: async () => failedTest('timeout') }, log))
  type('API key', KEY)
  submit()
  await waitFor(() => expect(calls(log, 'create')).toHaveLength(1))
  expect(field('账号名').disabled).toBe(true)
  type('账号名', 'acct-02')
  expect(field('账号名').value).toBe('acct-01')
  gate.done(APPLIED('acct-01'))
  await text('连接测试没通：上游超时')
  expect(calls(log, 'refresh')).toEqual([{ account: 'acct-01' }])
  expect(screen.getAllByText('打开 acct-01').length).toBeGreaterThan(0)
  type('API key', NEW_KEY)
  submit()
  await waitFor(() => expect(calls(log, 'update')).toHaveLength(1))
  expect(calls(log, 'update')).toEqual([{ account: 'acct-01', patch: { credential: NEW_KEY } }])
})

test('a failed create is checked at the name it was sent with, not at one typed afterwards', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ createAccount: async () => Promise.reject(fail('network_error', 0)) }, log))
  type('API key', KEY)
  submit()
  fireEvent.click(await screen.findByRole('button', { name: '核对' }))
  await text('网关里没有 acct-01')
  type('账号名', 'acct-02')
  expect(screen.getByText(/没有收到网关的完整回答/)).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(calls(log, 'account').filter((a) => a === 'acct-02')).toEqual([]))
})

// ---------------------------------------------------------------- fixes: reads after a save

test('the read after a save stops at a ban held in the meantime: no detail read, no model refresh', async () => {
  const log: Log = []
  const gate = deferred<WriteResult>()
  await addForm('glm-coding', backendOf({ createAccount: () => gate.promise }, log))
  type('API key', KEY)
  submit()
  await waitFor(() => expect(calls(log, 'create')).toHaveLength(1))
  const before = calls(log, 'account').length
  try {
    await settleRead(stamp(), Promise.reject({ code: 'banned', status: 403 })).catch(() => undefined)
    gate.done(APPLIED('acct-01'))
    await text('已保存为')
    await text('网关现在不能刷新模型')
    expect(calls(log, 'account')).toHaveLength(before)
    expect(calls(log, 'refresh')).toEqual([])
  } finally {
    await retryHold()
  }
})

const afterCreate = (log: Log, failure: unknown): Partial<AdminApi> => ({
  account: async (id) => (calls(log, 'create').length > 0 ? Promise.reject(failure) : { ...(await createWorld().account('glm-main')), id }),
})

test.each([
  [{ code: 'unauthorized', status: 401 }, '连接测试没有得到结果；账号已保存'],
  [{ code: 'banned', status: 403 }, '网关现在不能刷新模型'],
])('a detail read after a save that ends as %j is not followed by a refresh write', async (failure, words) => {
  const log: Log = []
  await addForm('glm-coding', backendOf(afterCreate(log, failure), log))
  type('API key', KEY)
  submit()
  expect(await text(words)).toBeTruthy()
  expect(calls(log, 'refresh')).toEqual([])
})

test('a detail read that fails the ordinary way still lets the test go ahead', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf(afterCreate(log, fail('internal_error', 500)), log))
  type('API key', KEY)
  submit()
  await waitFor(() => expect(calls(log, 'refresh')).toHaveLength(1))
})

test('a test whose result is not known can be checked by reading, and the check writes nothing', async () => {
  const log: Log = []
  await addForm('glm-coding', backendOf({ refreshModels: async () => Promise.reject(fail('network_error', 0)) }, log))
  type('API key', KEY)
  submit()
  await text('连接测试没有得到结果；账号已保存')
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await text('网关里有 acct-01')
  expect(calls(log, 'create')).toHaveLength(1)
  expect(calls(log, 'update')).toEqual([])
  expect(calls(log, 'refresh')).toHaveLength(1)
})

// ---------------------------------------------------------------- fixes: the device login

test('a name that shows up in the list while the login dialog is open is not a finished login: the form stays', async () => {
  const log: Log = []
  const world = createWorld()
  let appeared = false
  const over: Partial<AdminApi> = {
    accounts: async () => {
      const list = await world.accounts()
      const row = list.accounts[0]
      return appeared && row ? { ...list, accounts: [...list.accounts, { ...row, id: 'acct-01' }] } : list
    },
  }
  const { client } = await addForm('codex', backendOf(over, log))
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  await screen.findByRole('dialog')
  appeared = true
  const reads = calls(log, 'accounts').length
  await client.invalidateQueries({ queryKey: ['accounts'] })
  await waitFor(() => expect(calls(log, 'accounts').length).toBeGreaterThan(reads))
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.queryByText('DETAIL PAGE')).toBeNull()
})

// ---------------------------------------------------------------- fixes: reloading after a conflict

test('on the add page, a conflict after the first save offers the reload and fills the form from the file as it is now', async () => {
  const world = createWorld()
  const over: Partial<AdminApi> = {
    refreshModels: async () => failedTest('timeout'),
    updateAccount: async () => Promise.reject(fail('account_changed', 409)),
    account: async (id, o) => ({ ...(await world.account('glm-main', o)), id, discovery: EMPTY, file: { adapter: 'openai-compat', models: ['reloaded-model'], max_concurrency: 9 }, file_status: 'current' }),
  }
  await addForm('glm-coding', backendOf(over))
  type('API key', KEY)
  submit()
  await text('连接测试没通：上游超时')
  type('可用模型', 'my-edit')
  submit()
  await text('账号文件在你编辑期间被改动，请重新载入后再改')
  fireEvent.click(screen.getByRole('button', { name: '重新载入' }))
  await waitFor(() => expect(field('可用模型').value).toBe('reloaded-model'))
  expect(field('并发上限').value).toBe('9')
})

test('a reload whose read fails leaves what was typed where it is and says so', async () => {
  const world = createWorld()
  let reads = 0
  const over: Partial<AdminApi> = {
    updateAccount: async () => Promise.reject(fail('account_changed', 409)),
    account: async (id, o) => {
      reads++
      if (reads > 1) return Promise.reject(fail('network_error', 0))
      return { ...(await world.account(id, o)), discovery: EMPTY, file: FILE, file_status: 'current' }
    },
  }
  await editForm('glm-main', backendOf(over))
  type('可用模型', 'typed-by-hand')
  submit()
  await text('账号文件在你编辑期间被改动，请重新载入后再改')
  fireEvent.click(screen.getByRole('button', { name: '重新载入' }))
  await text('没读到，稍后再核对')
  expect(field('可用模型').value).toBe('typed-by-hand')
})

// ---------------------------------------------------------------- fixes: models keep their shape

test('adding a model keeps the items of the file whole, whatever characters their names hold', async () => {
  const log: Log = []
  const models = [{ name: 'vendor/model v2', alias: 'main' }, 'plain', 'a=b', { name: 'x=y', alias: 'p=q' }, 'one, two', 'with"quote']
  await editForm('glm-main', backendOf(withFile({ ...FILE, models }), log))
  type('可用模型', `${field('可用模型').value}, glm-new`)
  submit()
  await text('已保存')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: { models: [...models, 'glm-new'] } }])
})

test('saving untouched models of such a file sends no models at all', async () => {
  const log: Log = []
  await editForm('glm-main', backendOf(withFile({ ...FILE, models: [{ name: 'vendor/model v2', alias: 'main' }, 'a=b'] }), log))
  submit()
  await text('已保存')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: {} }])
})
