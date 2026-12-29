import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { closeCodexLogin } from '../../components/data/AccountAction'
import { TooltipProvider } from '../../components/ui/tooltip'
import { ensureSession } from '../../data'
import type { AdminApi } from '../../data/api'
import { injectBackend, type Backend } from '../../data/backend'
import type { AccountBody, CodexStartBody, CreateAccountBody, Discovery, RefreshModels, UpdateAccountBody, WriteResult } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'

const EMPTY: Discovery = { models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null }
const APPLIED = (account: string): WriteResult => ({ account, result: 'applied', reload: { results: [], watch_errors: [] } })
const STARTED = { session: 's1', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2026-12-17T08:15:00.000000000Z' }
const FAILED_TEST: RefreshModels = { account: 'acct-01', result: 'failed', discovery: { ...EMPTY, last_error: 'http_status', last_error_status: 401 } }

const renderAt = async (entry: string, go: () => Promise<unknown>) => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [entry] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider delayDuration={300}>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await go()
}

const mount = async (id: string) => {
  await renderAt(`/admin/accounts/${id}/edit`, () => router.navigate({ to: '/accounts/$id/edit', params: { id } }))
  await screen.findByLabelText('可用模型')
}

const mountNew = async (preset: string) => {
  await renderAt(`/admin/accounts/new?preset=${preset}`, () => router.navigate({ to: '/accounts/new', search: { preset } }))
  await screen.findByLabelText('可用模型')
}

interface Seen {
  create: CreateAccountBody[]
  update: UpdateAccountBody[]
  refresh: AccountBody[]
  start: CodexStartBody[]
}

/** The development gateway behind the seam, every write recorded as its request body; `save` lets updates reach it, `extra` answers a route differently. */
const recording = (options: { save?: boolean; extra?: Partial<AdminApi> } = {}) => {
  const seen: Seen = { create: [], update: [], refresh: [], start: [] }
  const world = createWorld()
  const api: AdminApi = {
    ...world,
    account: async (id, o) => {
      const d = await world.account(id, o)
      return { ...d, discovery: d.discovery ?? EMPTY }
    },
    ...options.extra,
    createAccount: async (body) => {
      seen.create.push(body)
      return options.extra?.createAccount ? options.extra.createAccount(body) : world.createAccount(body)
    },
    updateAccount: async (body) => {
      seen.update.push(body)
      if (options.extra?.updateAccount) return options.extra.updateAccount(body)
      return options.save ? world.updateAccount(body) : APPLIED(body.account)
    },
    refreshModels: async (body) => {
      seen.refresh.push(body)
      return options.extra?.refreshModels ? options.extra.refreshModels(body) : world.refreshModels(body)
    },
    startCodexLogin: async (body) => {
      seen.start.push(body)
      return options.extra?.startCodexLogin ? options.extra.startCodexLogin(body) : world.startCodexLogin(body)
    },
  }
  injectBackend({ ...fake, ...api } satisfies Backend)
  return { seen, world }
}

/** Make one route answer with a definitive failure instead of its answer. */
const reject = (route: keyof AdminApi, failure: { code: string; status: number }, extra: Partial<AdminApi> = {}) => {
  recording({ extra: { ...extra, [route]: async () => Promise.reject(failure) } })
}

const openAdvanced = async () => {
  fireEvent.click(await screen.findByText('高级设置'))
  await screen.findByLabelText('代理地址')
}

afterEach(() => {
  cleanup()
  closeCodexLogin()
  vi.unstubAllGlobals()
  injectBackend(null)
  vi.unstubAllGlobals()
})

test('the address of a preset is said to be the preset\'s; only an endpoint of one\'s own is told what an address ends in', async () => {
  const hint = () => screen.getByLabelText('地址').closest('.field')?.querySelector('.field__hint')?.textContent
  const { world } = recording()
  await world.updateAccount({ account: 'glm-main', patch: { settings: { base_url: 'https://glm.example/v4' } } })
  await world.updateAccount({ account: 'custom-a', patch: { settings: { base_url: 'https://claude.example' } } })
  await mount('glm-main')
  await openAdvanced()
  expect(hint()).toBe('预设地址，一般不用改')
  expect(document.querySelector('.acct-form__who-preset')?.textContent).toBe('GLM Coding Plan')
  cleanup()
  await mount('custom-a')
  await openAdvanced()
  expect(hint()).toBe('Anthropic Messages 的地址，例如 https://api.example.com')
  cleanup()
  await mountNew('custom-openai')
  expect(hint()).toBe('以 /v1 结尾的兼容地址')
})

test('saving an edited account stores the edited base URL and sends the proxy address as a string', async () => {
  const { seen, world } = recording({ save: true })
  await world.updateAccount({ account: 'glm-main', patch: { settings: { base_url: 'https://old.example/v1' } } })
  await mount('glm-main')
  await openAdvanced()
  fireEvent.change(screen.getByLabelText('地址'), { target: { value: 'https://edited.example/v1' } })
  fireEvent.change(screen.getByLabelText('代理地址'), { target: { value: 'http://127.0.0.1:7890' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.update.length).toBe(1))
  expect(seen.update[0].patch.settings).toEqual({ base_url: 'https://edited.example/v1' })
  expect(seen.update[0].patch.proxy).toBe('http://127.0.0.1:7890')
  await expect(world.account('glm-main')).resolves.toMatchObject({ file: { settings: { base_url: 'https://edited.example/v1' } } })
})

test('a refresh after the create that fails is reported and the account stays; fixing the key and saving again is an update and tests again', async () => {
  let n = 0
  const { seen } = recording({
    extra: {
      refreshModels: async () => {
        n++
        return n === 1 ? FAILED_TEST : { account: 'acct-01', result: 'succeeded', discovery: { ...EMPTY, models: ['m'] } }
      },
    },
  })
  await mountNew('glm-coding')
  fireEvent.change(screen.getByLabelText('API key'), { target: { value: 'TEST-ONLY-key-1' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await screen.findByText('连接测试没通：上游回了状态 401')
  expect(screen.queryByText('正在测试连接…')).toBeNull()
  expect(screen.getByText('已保存为')).toBeTruthy()
  fireEvent.change(screen.getByLabelText('API key'), { target: { value: 'TEST-ONLY-key-2' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await screen.findByText('连接测试：通了，可用模型 1 个')
  expect(seen.create).toHaveLength(1)
  expect(seen.update).toEqual([{ account: 'acct-01', patch: { credential: 'TEST-ONLY-key-2' } }])
  expect(seen.refresh).toHaveLength(2)
})

test('a rejected delete keeps the dialog open and reports that the deletion needs checking', async () => {
  reject('deleteAccount', { code: 'account_changed', status: 409 })
  await mount('glm-main')
  fireEvent.click(await screen.findByRole('button', { name: '删除账号' }))
  const dialog = await screen.findByRole('alertdialog')
  fireEvent.click(within(dialog).getByRole('button', { name: '删除' }))
  await waitFor(() => expect(within(dialog).getByText('删除是否生效需要核对')).toBeTruthy())
  expect(screen.getByRole('alertdialog')).toBeTruthy()
})

test('the create payload carries the proxy address as a string in the definition', async () => {
  const { seen } = recording()
  await mountNew('glm-coding')
  fireEvent.change(screen.getByLabelText('API key'), { target: { value: 'sk-test' } })
  await openAdvanced()
  fireEvent.change(screen.getByLabelText('代理地址'), { target: { value: 'http://127.0.0.1:7890' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.create.length).toBe(1))
  expect(seen.create[0].definition.proxy).toBe('http://127.0.0.1:7890')
  expect(seen.create[0].account).toBe('acct-01')
})

test('the device-login start carries the proxy address as a string, and cancelling is final: no patch follows', async () => {
  const { seen } = recording({ extra: { startCodexLogin: async () => STARTED, cancelCodexLogin: async () => ({ session: 's1', account: 'acct-01', status: 'cancelled' }) } })
  expect((await ensureSession('/')).kind).toBe('pass')
  await mountNew('codex')
  fireEvent.change(screen.getByLabelText('并发上限'), { target: { value: '3' } })
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.change(await screen.findByLabelText('出站代理'), { target: { value: 'http://127.0.0.1:7890' } })
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(seen.start.length).toBe(1))
  expect(seen.start[0].proxy).toBe('http://127.0.0.1:7890')
  const dialog = await screen.findByRole('dialog')
  fireEvent.click(await within(dialog).findByRole('button', { name: '取消' }))
  await within(dialog).findByText('登录已取消。')
  expect(seen.update).toEqual([])
})

test('an untouched proxy box leaves the saved proxy alone: one update, no proxy key, then one test', async () => {
  const { seen } = recording()
  await mount('custom-a')
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.refresh.length).toBe(1))
  expect(seen.update).toHaveLength(1)
  expect('proxy' in seen.update[0].patch).toBe(false)
})

test('reopening the delete dialog does not show the previous failure', async () => {
  reject('deleteAccount', { code: 'account_changed', status: 409 })
  await mount('glm-main')
  fireEvent.click(await screen.findByRole('button', { name: '删除账号' }))
  const first = await screen.findByRole('alertdialog')
  fireEvent.click(within(first).getByRole('button', { name: '删除' }))
  await waitFor(() => expect(within(first).getByText('删除是否生效需要核对')).toBeTruthy())
  fireEvent.click(within(first).getByRole('button', { name: '取消' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  fireEvent.click(screen.getByRole('button', { name: '删除账号' }))
  const second = await screen.findByRole('alertdialog')
  expect(within(second).queryByText('删除是否生效需要核对')).toBeNull()
})

test('clearing an edited proxy sends null, which the gateway reads as removing the key, instead of leaving the saved one', async () => {
  const { seen } = recording()
  await mount('custom-a')
  await openAdvanced()
  fireEvent.change(screen.getByLabelText('代理地址'), { target: { value: 'http://127.0.0.1:7890' } })
  fireEvent.change(screen.getByLabelText('代理地址'), { target: { value: '' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.update.length).toBe(1))
  expect(seen.update[0].patch.proxy).toBeNull()
  expect('proxy' in seen.update[0].patch).toBe(true)
})

test('a rejected patch after the device login is reported and does not restart the login', async () => {
  const { seen } = recording({ extra: { startCodexLogin: async () => STARTED, codexLoginStatus: async () => ({ session: 's1', account: 'acct-01', status: 'done' }), updateAccount: async () => Promise.reject({ code: 'reload_timeout', status: 504 }) } })
  expect((await ensureSession('/')).kind).toBe('pass')
  await mountNew('codex')
  fireEvent.change(screen.getByLabelText('并发上限'), { target: { value: '3' } })
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText(/无法确认这些设置是否已生效：max_concurrency/, undefined, { timeout: 4000 })
  expect(seen.start).toHaveLength(1)
  expect(seen.update).toHaveLength(1)
})

test('a rejected account lookup while checking the patch after the device login is reported instead of becoming an unhandled rejection', async () => {
  const { seen } = recording({
    extra: {
      startCodexLogin: async () => STARTED,
      codexLoginStatus: async () => ({ session: 's1', account: 'acct-01', status: 'done' }),
      updateAccount: async () => Promise.reject({ code: 'network_error', status: 0 }),
      account: async () => Promise.reject({ code: 'network_error', status: 0 }),
    },
  })
  expect((await ensureSession('/')).kind).toBe('pass')
  await mountNew('codex')
  fireEvent.change(screen.getByLabelText('并发上限'), { target: { value: '3' } })
  fireEvent.click(screen.getByRole('button', { name: '登录并保存' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  const dialog = await screen.findByRole('dialog')
  await within(dialog).findByText(/无法确认这些设置是否已生效/, undefined, { timeout: 4000 })
  fireEvent.click(within(dialog).getAllByRole('button', { name: '核对' })[0])
  await waitFor(() => expect(within(dialog).getByText(/无法确认这些设置是否已生效/)).toBeTruthy())
  expect(seen.update).toHaveLength(1)
})

const tagBox = () => screen.getByLabelText('分组标签') as HTMLInputElement
const tags = () => [...document.querySelectorAll('.acct-tag__text')].map((e) => e.textContent)
const withFile = (file: Record<string, unknown>) => {
  const world = createWorld()
  return { account: async (id: string, o?: Parameters<AdminApi['account']>[1]) => ({ ...(await world.account(id, o)), discovery: EMPTY, file: { adapter: 'openai-compat', ...file } }) }
}

test('source tags join by Enter, by a comma, by the button and on leaving the box, and go with the new account', async () => {
  const { seen } = recording()
  await mountNew('glm-coding')
  fireEvent.change(screen.getByLabelText('API key'), { target: { value: 'TEST-ONLY-key' } })
  fireEvent.change(tagBox(), { target: { value: 'cn' } })
  fireEvent.keyDown(tagBox(), { key: 'Enter' })
  fireEvent.change(tagBox(), { target: { value: 'vip,' } })
  fireEvent.change(tagBox(), { target: { value: 'relay' } })
  fireEvent.click(screen.getByRole('button', { name: '加入标签' }))
  fireEvent.change(tagBox(), { target: { value: 'gone' } })
  fireEvent.blur(tagBox())
  expect(tags()).toEqual(['cn', 'vip', 'relay', 'gone'])
  expect(tagBox().value).toBe('')
  fireEvent.click(screen.getByRole('button', { name: '去掉标签 gone' }))
  expect(document.activeElement).toBe(tagBox())
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.create).toHaveLength(1))
  expect(seen.create[0].definition.source_tags).toEqual(['cn', 'vip', 'relay'])
})

test('a tag the gateway would refuse, or one that is there, stays in the box with the reason and nothing is sent', async () => {
  const { seen } = recording({ extra: withFile({ source_tags: ['cn'] }) })
  await mount('glm-main')
  for (const [typed, why] of [['VIP', /标签以小写字母或数字开头/], ['a b', /标签以小写字母或数字开头/], ['cn', /这个标签已经有了/]] as const) {
    fireEvent.change(tagBox(), { target: { value: typed } })
    fireEvent.keyDown(tagBox(), { key: 'Enter' })
    expect(tagBox().value).toBe(typed)
    expect(screen.getByText(why)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  }
  expect(tags()).toEqual(['cn'])
  expect(seen.update).toHaveLength(0)
})

test('an edit keeps the tags of the file, sends the new list when it changed, and an empty one when all are gone', async () => {
  const { seen } = recording({ extra: withFile({ source_tags: ['cn', 'shared'] }) })
  await mount('glm-main')
  expect(tags()).toEqual(['cn', 'shared'])
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.update).toHaveLength(1))
  expect(seen.update[0].patch).toEqual({})
  await screen.findByText(/连接测试/)
  fireEvent.keyDown(tagBox(), { key: 'Backspace' })
  fireEvent.click(screen.getByRole('button', { name: '去掉标签 cn' }))
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  await waitFor(() => expect(seen.update).toHaveLength(2))
  expect(seen.update[1].patch).toEqual({ source_tags: [] })
})

test('a template account takes no tags and says why', async () => {
  recording({ extra: withFile({ template: true }) })
  await mount('glm-main')
  expect(tagBox().disabled).toBe(true)
  expect(screen.getByText('模板账号不进共享账号池，不能设分组标签')).toBeTruthy()
  expect((screen.getByRole('button', { name: '加入标签' }) as HTMLButtonElement).disabled).toBe(true)
})

test('tags the gateway refuses are told at their box', async () => {
  recording({ extra: { updateAccount: async () => Promise.reject({ code: 'invalid_account', status: 400, message: 'source_tags: forbidden for template' }) } })
  await mount('glm-main')
  fireEvent.change(tagBox(), { target: { value: 'cn' } })
  fireEvent.blur(tagBox())
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  expect((await screen.findByText('模板账号不能设分组标签')).closest('.field')?.contains(tagBox())).toBe(true)
})
