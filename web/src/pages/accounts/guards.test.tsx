import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { TooltipProvider } from '../../components/ui/tooltip'
import { confirmLogin, ensureSession, signOut, trackNormal } from '../../data/session'
import type { AdminApi } from '../../data/api'
import { injectBackend, type Backend } from '../../data/backend'
import type { AccountDetailView, Discovery, WriteResult } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'
import AccountEditPage from './edit'
import AccountNewPage from './new'

// The guards of the form: a check that outlives its session or its page, a save or a delete that
// is in flight while something else is started, and an excluded name with a space or a comma in it.

const KEY = 'TEST-ONLY-key-g1'
const EMPTY: Discovery = { models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null }
const APPLIED = (account: string): WriteResult => ({ account, result: 'applied', reload: { results: [], watch_errors: [] } })
const fail = (code: string, status: number) => ({ code, status })

type Log = { name: string; arg: unknown }[]
const calls = (log: Log, name: string) => log.filter((c) => c.name === name).map((c) => c.arg)
const deferred = <T,>() => {
  let done!: (v: T) => void
  const promise = new Promise<T>((r) => (done = r))
  return { promise, done }
}

function backendOf(over: Partial<AdminApi>, log: Log): Backend {
  const world: AdminApi = { ...createWorld(), ...over }
  const api: AdminApi = {
    ...world,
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
  }
  // The session is the tab's own: a sign-out in one case does not end the next case's.
  return { ...fake, ...api, signOut: async () => {}, probeSession: fake.probeSession, confirmSession: fake.confirmSession }
}

const withFile = (file: AccountDetailView['file']): Partial<AdminApi> => {
  const world = createWorld()
  return { account: async (id, o) => ({ ...(await world.account(id, o)), discovery: EMPTY, file, file_status: 'current' }) }
}

function makeRouter(path: string) {
  const root = createRootRoute({ component: Outlet })
  const page = (p: string, component: () => React.ReactNode) => createRoute({ getParentRoute: () => root, path: p, validateSearch: (s: Record<string, unknown>) => ({ preset: typeof s.preset === 'string' ? s.preset : undefined }), component })
  return createRouter({
    routeTree: root.addChildren([page('accounts', () => <p>LIST PAGE</p>), page('accounts/new', AccountNewPage), page('accounts/$id', () => <p>DETAIL PAGE</p>), page('accounts/$id/edit', AccountEditPage)]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
}

let client: QueryClient

/** Every case starts in a fresh signed-in session: some of them end it. */
async function open(path: string, backend: Backend) {
  injectBackend(backend)
  await ensureSession('/')
  expect((await confirmLogin()).kind).toBe('ok')
  const router = makeRouter(path)
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await screen.findByLabelText('可用模型')
  return router
}

const field = (name: string): HTMLInputElement => screen.getByLabelText(name)
const type = (name: string, value: string) => fireEvent.change(field(name), { target: { value } })
const submit = () => fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
const checkButton = () => screen.findByRole('button', { name: '核对' })
const settle = () => act(() => new Promise((r) => setTimeout(r, 30)))

afterEach(() => {
  cleanup()
  injectBackend(null)
  vi.restoreAllMocks()
})

// ---------------------------------------------------------------- the check belongs to its page and its session

/** A create that ended unknown, and the lists read of the check held back until `gate` is released. */
async function checkHeldBack() {
  const log: Log = []
  const gate = deferred<void>()
  const world = createWorld()
  let held = false
  const router = await open(
    '/accounts/new?preset=glm-coding',
    backendOf(
      {
        createAccount: () => Promise.reject(fail('network_error', 0)),
        accounts: async (o) => {
          if (held) await gate.promise
          return world.accounts(o)
        },
      },
      log,
    ),
  )
  type('API key', KEY)
  submit()
  const button = await checkButton()
  held = true
  fireEvent.click(button)
  await settle()
  return { log, gate, router, button }
}

test('a check whose page is left while it waits sends no read afterwards', async () => {
  const { log, gate, router } = await checkHeldBack()
  expect(calls(log, 'account')).toEqual([])
  await act(() => router.navigate({ to: '/accounts' }))
  await screen.findByText('LIST PAGE')
  gate.done()
  await settle()
  expect(calls(log, 'account')).toEqual([])
})

test('a check overtaken by a sign-out sends no read afterwards, and the form unmounts closed', async () => {
  const { log, gate, button } = await checkHeldBack()
  void signOut()
  gate.done()
  await settle()
  expect(calls(log, 'account')).toEqual([])
  await waitFor(() => expect(button.isConnected).toBe(false))
  expect(screen.queryByText(/网关里/)).toBeNull()
})

test('a check whose lists read ends the session with a 401 sends no read afterwards', async () => {
  const log: Log = []
  const gate = deferred<void>()
  let held = false
  await open(
    '/accounts/new?preset=glm-coding',
    backendOf(
      {
        createAccount: () => Promise.reject(fail('network_error', 0)),
        accounts: async () => {
          if (!held) return createWorld().accounts()
          await gate.promise
          return trackNormal(() => Promise.reject(fail('unauthorized', 401)))
        },
      },
      log,
    ),
  )
  type('API key', KEY)
  submit()
  const button = await checkButton()
  held = true
  fireEvent.click(button)
  await settle()
  gate.done()
  await settle()
  expect(calls(log, 'account')).toEqual([])
  expect(screen.queryByText(/网关里/)).toBeNull()
})

test('a create that ends as a changed file of the same name offers the check, which reads and writes nothing', async () => {
  const log: Log = []
  await open('/accounts/new?preset=glm-coding', backendOf({ createAccount: () => Promise.reject(fail('account_changed', 409)) }, log))
  type('API key', KEY)
  submit()
  fireEvent.click(await checkButton())
  await screen.findByText('网关里没有 acct-01')
  expect(calls(log, 'create')).toHaveLength(1)
  expect(calls(log, 'account')).toEqual(['acct-01'])
})

// ---------------------------------------------------------------- a save or a delete in flight locks what would clash

test('while a save is in flight the key, the proxy and the delete entry are locked, and the key typed before it is cleared once', async () => {
  const log: Log = []
  const gate = deferred<WriteResult>()
  await open('/accounts/glm-main/edit', backendOf({ ...withFile({ adapter: 'openai-compat', models: ['glm-5.3'] }), updateAccount: () => gate.promise }, log))
  type('API key', KEY)
  submit()
  await waitFor(() => expect(calls(log, 'update')).toHaveLength(1))
  expect(field('API key').disabled).toBe(true)
  expect(field('代理地址').disabled).toBe(true)
  expect((screen.getByRole('button', { name: '删除账号' }) as HTMLButtonElement).disabled).toBe(true)
  gate.done(APPLIED('glm-main'))
  await screen.findByText('已保存')
  await waitFor(() => expect(field('API key').disabled).toBe(false))
  expect(field('API key').value).toBe('')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: { credential: KEY } }])
})

async function deleteInFlight() {
  const log: Log = []
  const gate = deferred<{ account: string; result: 'applied'; reload: WriteResult['reload'] }>()
  const router = await open('/accounts/glm-main/edit', backendOf({ ...withFile({ adapter: 'openai-compat', models: ['glm-5.3'] }), deleteAccount: () => gate.promise }, log))
  fireEvent.click(await screen.findByRole('button', { name: '删除账号' }))
  const dialog = await screen.findByRole('alertdialog')
  fireEvent.click(within(dialog).getByRole('button', { name: '删除' }))
  await waitFor(() => expect(calls(log, 'delete')).toHaveLength(1))
  return { log, gate, router, dialog }
}

test('a delete in flight survives closing the dialog: there is no way to send a second one, and the save is locked too', async () => {
  const { log, gate, dialog } = await deleteInFlight()
  fireEvent.click(within(dialog).getByRole('button', { name: '取消' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect((screen.getByRole('button', { name: '删除账号' }) as HTMLButtonElement).disabled).toBe(true)
  expect((screen.getByRole('button', { name: '测试并保存' }) as HTMLButtonElement).disabled).toBe(true)
  fireEvent.click(screen.getByRole('button', { name: '删除账号' }))
  await settle()
  expect(screen.queryByRole('alertdialog')).toBeNull()
  gate.done({ account: 'glm-main', result: 'applied', reload: { results: [], watch_errors: [] } })
  await screen.findByText('LIST PAGE')
  expect(calls(log, 'delete')).toHaveLength(1)
})

test('a delete that answers after its page was left does not take the user to the list', async () => {
  const { gate, router } = await deleteInFlight()
  await act(() => router.navigate({ to: '/accounts/$id', params: { id: 'other' }, search: {} }))
  await screen.findByText('DETAIL PAGE')
  gate.done({ account: 'glm-main', result: 'applied', reload: { results: [], watch_errors: [] } })
  await settle()
  expect(screen.queryByText('LIST PAGE')).toBeNull()
  expect(screen.getByText('DETAIL PAGE')).toBeTruthy()
})

// ---------------------------------------------------------------- excluded names round-trip

test('excluded names with a space, a comma or a regex come back whole, and adding one sends them all', async () => {
  const log: Log = []
  const names = ['vendor/model v2', 're:^a{1,3}$', 'plain', '"quoted"']
  await open('/accounts/glm-main/edit', backendOf(withFile({ adapter: 'openai-compat', models: ['glm-5.3'], auto_models: true, exclude_models: names }), log))
  submit()
  await screen.findByText('已保存')
  expect(calls(log, 'update')).toEqual([{ account: 'glm-main', patch: {} }])
  type('排除的模型', `${field('排除的模型').value}, other`)
  submit()
  await waitFor(() => expect(calls(log, 'update')).toHaveLength(2))
  expect(calls(log, 'update')[1]).toEqual({ account: 'glm-main', patch: { exclude_models: [...names, 'other'] } })
})

// ---------------------------------------------------------------- reload, save and delete exclude one another

/** An edit that met a changed file: the reload offered, and the read it makes held back until `gate` is released. */
async function reloadHeldBack(over: Partial<AdminApi> = {}) {
  const log: Log = []
  const gate = deferred<void>()
  const world = createWorld()
  let reads = 0
  let hold = false
  const router = await open(
    '/accounts/glm-main/edit',
    backendOf(
      {
        account: async (id, o) => {
          reads++
          if (hold) await gate.promise
          return { ...(await world.account(id, o)), discovery: EMPTY, file: { adapter: 'openai-compat', models: [hold ? 'from-file' : 'glm-5.3'] }, file_status: 'current' }
        },
        updateAccount: () => Promise.reject(fail('account_changed', 409)),
        ...over,
      },
      log,
    ),
  )
  type('可用模型', 'typed')
  submit()
  const reload = await screen.findByRole('button', { name: '重新载入' })
  hold = true
  return { log, gate, router, reload, reads: () => reads }
}

test('while a reload waits for its read the inputs, the save and the delete entry are locked, and the late read fills the form once', async () => {
  const { log, gate, reload } = await reloadHeldBack()
  fireEvent.click(reload)
  await settle()
  for (const name of ['可用模型', '排除的模型', '地址', 'API key', '代理地址']) {
    const input = screen.queryByLabelText<HTMLInputElement>(name)
    if (input) expect(input.disabled).toBe(true)
  }
  expect((screen.getByRole('button', { name: '测试并保存' }) as HTMLButtonElement).disabled).toBe(true)
  const del = screen.getByRole('button', { name: '删除账号' }) as HTMLButtonElement
  expect(del.disabled).toBe(true)
  fireEvent.click(del)
  await settle()
  expect(screen.queryByRole('dialog')).toBeNull()
  gate.done()
  await waitFor(() => expect(field('可用模型').value).toBe('from-file'))
  expect(field('可用模型').disabled).toBe(false)
  expect(calls(log, 'delete')).toEqual([])
})

test('a delete in flight keeps the reload from starting, so the delete is not forgotten and cannot go out twice', async () => {
  const del = deferred<WriteResult>()
  const { log, reload, reads } = await reloadHeldBack({ deleteAccount: () => del.promise })
  fireEvent.click(screen.getByRole('button', { name: '删除账号' }))
  const dialog = await screen.findByRole('alertdialog')
  fireEvent.click(within(dialog).getByRole('button', { name: '删除' }))
  await waitFor(() => expect(calls(log, 'delete')).toHaveLength(1))
  fireEvent.click(within(dialog).getByRole('button', { name: '取消' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  const before = reads()
  expect((reload as HTMLButtonElement).disabled).toBe(true)
  fireEvent.click(reload)
  await settle()
  expect(reads()).toBe(before)
  expect((screen.getByRole('button', { name: '删除账号' }) as HTMLButtonElement).disabled).toBe(true)
  del.done(APPLIED('glm-main'))
  await screen.findByText('LIST PAGE')
  expect(calls(log, 'delete')).toHaveLength(1)
})

// ---------------------------------------------------------------- a check says only what its own read found

test('a check overtaken by a new submit with another name leaves nothing of its answer for the new name', async () => {
  const log: Log = []
  const gate = deferred<void>()
  const world = createWorld()
  await open(
    '/accounts/new?preset=glm-coding',
    backendOf(
      {
        createAccount: () => Promise.reject(fail('network_error', 0)),
        account: async (id, o) => {
          if (id !== 'aaa') return world.account(id, o)
          await gate.promise
          return { ...(await world.account('glm-main', o)), id, discovery: EMPTY }
        },
      },
      log,
    ),
  )
  type('账号名', 'aaa')
  type('API key', KEY)
  submit()
  fireEvent.click(await checkButton())
  await waitFor(() => expect(calls(log, 'account')).toEqual(['aaa']))
  type('账号名', 'bbb')
  submit()
  await waitFor(() => expect(calls(log, 'create')).toHaveLength(2))
  gate.done()
  await settle()
  expect(screen.queryByText(/网关里/)).toBeNull()
  expect(screen.queryByRole('link', { name: '去编辑' })).toBeNull()
  fireEvent.click(await checkButton())
  await screen.findByText('网关里没有 bbb')
  expect(calls(log, 'account')).toEqual(['aaa', 'bbb'])
})

// ---------------------------------------------------------------- the delete in flight belongs to the account

test('a delete in flight stays in flight when a refetch turns the file unreadable: the other branch cannot send it again', async () => {
  const del = deferred<WriteResult>()
  const world = createWorld()
  let missing = false
  const log: Log = []
  await open(
    '/accounts/glm-main/edit',
    backendOf(
      {
        deleteAccount: () => del.promise,
        account: async (id, o) => ({ ...(await world.account(id, o)), discovery: EMPTY, ...(missing ? { file: null, file_status: 'missing' as const } : {}) }),
      },
      log,
    ),
  )
  fireEvent.click(screen.getByRole('button', { name: '删除账号' }))
  const dialog = await screen.findByRole('alertdialog')
  fireEvent.click(within(dialog).getByRole('button', { name: '删除' }))
  await waitFor(() => expect(calls(log, 'delete')).toHaveLength(1))
  missing = true
  await act(() => client.invalidateQueries({ queryKey: ['account', { id: 'glm-main' }] }))
  await screen.findByText(/账号文件不见了/)
  const again = within(await screen.findByRole('alertdialog')).getByRole('button', { name: '删除' }) as HTMLButtonElement
  expect(again.disabled).toBe(true)
  fireEvent.click(again)
  await settle()
  expect(calls(log, 'delete')).toHaveLength(1)
  del.done(APPLIED('glm-main'))
  await screen.findByText('LIST PAGE')
  expect(calls(log, 'delete')).toHaveLength(1)
})

test('a reload whose read was held back by the session guard fills nothing: what was typed stays, and the reload is offered again', async () => {
  const { superseded } = await import('../../data/session')
  const world = createWorld()
  const log: Log = []
  let held = false
  await open(
    '/accounts/glm-main/edit',
    backendOf(
      {
        account: async (id, o) => {
          if (held) throw superseded()
          return { ...(await world.account(id, o)), discovery: EMPTY, file: { adapter: 'openai-compat', models: ['glm-5.3'] }, file_status: 'current' }
        },
        updateAccount: () => Promise.reject(fail('account_changed', 409)),
      },
      log,
    ),
  )
  type('可用模型', 'typed')
  submit()
  const reload = await screen.findByRole('button', { name: '重新载入' })
  held = true
  fireEvent.click(reload)
  await settle()
  expect(field('可用模型').value).toBe('typed')
  expect(screen.getByRole('button', { name: '重新载入' })).toBeTruthy()
})

test('a delete that timed out keeps its check when the refetch finds the file gone: the dialog stays and the check reads only', async () => {
  const world = createWorld()
  let missing = false
  const log: Log = []
  await open(
    '/accounts/glm-main/edit',
    backendOf(
      {
        deleteAccount: async () => {
          missing = true
          throw fail('reload_timeout', 504)
        },
        account: async (id, o) => ({ ...(await world.account(id, o)), discovery: EMPTY, ...(missing ? { file: null, file_status: 'missing' as const } : {}) }),
      },
      log,
    ),
  )
  fireEvent.click(screen.getByRole('button', { name: '删除账号' }))
  const dialog = await screen.findByRole('alertdialog')
  fireEvent.click(within(dialog).getByRole('button', { name: '删除' }))
  await screen.findByText(/账号文件不见了/)
  const check = await within(screen.getByRole('alertdialog')).findByRole('button', { name: '核对' })
  fireEvent.click(check)
  await settle()
  expect(calls(log, 'delete')).toHaveLength(1)
})
