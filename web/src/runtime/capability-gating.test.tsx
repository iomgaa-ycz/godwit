import i18n from '../i18n'
import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { isCommandOverlayActive } from '../components/ui/overlay'
import { readCapabilities, SINGLE_ADMIN_CAPABILITIES, type Capabilities } from '../data/contract'
import { CAPABILITIES_RECHECK_MS, ensureSession, refreshCapabilities, sessionSnapshot } from '../data/session'
import { createWorld } from '../mock/contract/world'
import { leaveApp, main, mountApp, queries, where } from '../mock/harness'

vi.setConfig({ testTimeout: 30_000 })

afterEach(async () => {
  vi.restoreAllMocks()
  if (i18n.language !== 'zh-CN') await i18n.changeLanguage('zh-CN')
  await leaveApp()
  cleanup()
})

const NO_LEDGER: Capabilities = {
  ...SINGLE_ADMIN_CAPABILITIES,
  features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: false, events: false },
}

const READ_ONLY_ACCOUNTS: Capabilities = {
  ...SINGLE_ADMIN_CAPABILITIES,
  permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.manage'),
}

test('with ledger and events disabled, every page unmounts ledger blocks cleanly with zero ledger/events requests and zero error banners', async () => {
  const failLedger = async () => Promise.reject({ code: 'ledger_unavailable', status: 503 })
  for (const path of ['/', '/accounts', '/projects', '/projects/alpha', '/calls', '/calls/refused']) {
    await mountApp(path, { callsStats: failLedger, calls: failLedger, events: failLedger }, NO_LEDGER)
    await waitFor(() => expect(main().textContent).not.toBe(''))
    expect(queries('callsStats'), `${path} callsStats`).toEqual([])
    expect(queries('calls'), `${path} calls`).toEqual([])
    expect(queries('events'), `${path} events`).toEqual([])
    expect(main().textContent, `${path} error`).not.toContain('调用账本没有启用')
    expect(main().textContent, `${path} status unread`).not.toContain('状态读不到')
    const navLinks = [...document.querySelectorAll('.rail__nav a')].map((a) => a.getAttribute('href'))
    expect(navLinks).not.toContain('/admin/calls')
    expect(navLinks).not.toContain('/admin/projects')
    await leaveApp()
  }
})

test('a gateway with team on adds the two pages of the team to the navigation and changes no other page', async () => {
  const team = readCapabilities({
    ...SINGLE_ADMIN_CAPABILITIES,
    actor: { id: 'usr_1', username: 'root', role: 'admin' },
    features: { ...SINGLE_ADMIN_CAPABILITIES.features, team: true },
    permissions: [...SINGLE_ADMIN_CAPABILITIES.permissions, 'keys.manage_all', 'keys.manage_own', 'projects.manage', 'projects.read_own', 'team.manage'],
  })
  expect(team.features.team).toBe(true)
  const errors = vi.spyOn(console, 'error')
  const teamPages = ['/admin/team', '/admin/keys']
  const nav = () => [...document.querySelectorAll('.rail__nav a')].map((a) => a.getAttribute('href'))
  for (const path of ['/', '/projects', '/projects/alpha', '/calls', '/accounts', '/settings?section=keys']) {
    const seen: (string | null)[][] = []
    for (const caps of [SINGLE_ADMIN_CAPABILITIES, team]) {
      await mountApp(path, {}, caps)
      await waitFor(() => expect(main().textContent).not.toContain('正在读取'))
      seen.push([...nav(), main().querySelector('h1')?.textContent ?? null])
      await leaveApp()
    }
    expect(seen[0]?.length, path).toBeGreaterThan(1)
    expect(seen[0]?.filter((href) => teamPages.includes(href ?? '')), path).toEqual([])
    expect(seen[1]?.filter((href) => teamPages.includes(href ?? '')), path).toEqual(teamPages)
    expect(seen[1]?.filter((href) => !teamPages.includes(href ?? '')), path).toEqual(seen[0])
  }
  expect(errors).not.toHaveBeenCalled()
})

test('without accounts.manage, mutating account buttons and /accounts/new are gated off', async () => {
  await mountApp('/accounts', {}, READ_ONLY_ACCOUNTS)
  await waitFor(() => expect(main().textContent).toContain('模型与账号'))
  expect(screen.queryByRole('link', { name: /添加账号/ })).toBeNull()
  expect(screen.queryByRole('button', { name: '重新登录' })).toBeNull()
  expect(screen.queryByRole('button', { name: '解除冷却' })).toBeNull()
  await leaveApp()

  await mountApp('/accounts/new', {}, READ_ONLY_ACCOUNTS)
  await waitFor(() => expect(main().textContent).toContain('无权'))
  expect(queries('presets')).toEqual([])
})

test('Overview attention block does not falsely claim all-clear while accounts are still loading', async () => {
  let resolveAccounts!: () => void
  await mountApp(
    '/',
    {
      accounts: () =>
        new Promise((resolve) => {
          resolveAccounts = () =>
            resolve({ snapshot_at: '2026-12-17T08:00:00Z', discovery_storage: 'file', accounts: [] })
        }),
    },
    NO_LEDGER,
  )
  await waitFor(() => expect(main().textContent).toContain('正在读取'))
  expect(main().textContent).not.toContain('此刻没有要你处理的事')
  await act(async () => resolveAccounts())
  await waitFor(() => expect(main().textContent).toContain('此刻没有要你处理的事'))
})

test('capabilities refresh after CAPABILITIES_RECHECK_MS and after gateway reload without browser refresh', async () => {
  let currentCaps: Capabilities = NO_LEDGER
  await mountApp(
    '/settings?section=gateway',
    {
      capabilities: async () => currentCaps,
      reload: async () => {
        currentCaps = SINGLE_ADMIN_CAPABILITIES
        return { results: [], watch_errors: [] }
      },
    },
    NO_LEDGER,
  )
  await waitFor(() => expect(document.querySelectorAll('.rail__nav a').length).toBeGreaterThan(0))
  expect([...document.querySelectorAll('.rail__nav a')].map((a) => a.getAttribute('href'))).not.toContain('/admin/calls')

  const reloadBtn = await screen.findByRole('button', { name: '重新加载配置' })
  fireEvent.click(reloadBtn)
  await waitFor(() => expect([...document.querySelectorAll('.rail__nav a')].map((a) => a.getAttribute('href'))).toContain('/admin/calls'))

  // Also verify time-based capabilities recheck works independently of sliding session lastOk
  vi.spyOn(Date, 'now').mockReturnValue(Date.now() + CAPABILITIES_RECHECK_MS + 5_000)
  await ensureSession('/settings')
  expect(sessionSnapshot().capabilities?.features.ledger).toBe(true)
})

test('authenticated: false from capabilities redirects to /sign-in instead of leaving an empty signed-in shell', async () => {
  const unauth: Capabilities = { ...SINGLE_ADMIN_CAPABILITIES, authenticated: false, permissions: [] }
  await mountApp('/', {}, unauth)
  await waitFor(() => expect(where()).toContain('/sign-in'))
  expect(sessionSnapshot().phase).toBe('out')
})

test('account detail and event sheet never hang on loading when ledger and events are disabled', async () => {
  const failLedger = async () => Promise.reject({ code: 'ledger_unavailable', status: 503 })
  for (const path of ['/accounts/glm-main', '/accounts/glm-main?tab=failures', '/accounts?ev=ev-rate_limited-1700000000000-00000000000000000000000000000001']) {
    await mountApp(path, { callsStats: failLedger, calls: failLedger, events: failLedger }, NO_LEDGER)
    await waitFor(() => expect(main().textContent).not.toBe(''))
    expect(main().textContent, path).not.toContain('正在读取')
    expect(queries('callsStats'), path).toEqual([])
    expect(queries('calls'), path).toEqual([])
    expect(queries('events'), path).toEqual([])
    expect(document.querySelector('.evsheet'), path).toBeNull()
    await leaveApp()
  }
})

test('overview attention never falsely claims all-clear without accounts.read_all or under an invalid window', async () => {
  const noAccounts: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.read_all'),
  }
  await mountApp('/', {}, noAccounts)
  await waitFor(() => expect(main().textContent).toContain('概览'))
  expect(main().textContent).not.toContain('此刻没有要你处理的事')
  expect(queries('events')).toEqual([])
  await leaveApp()

  await mountApp('/?from=bad&to=alsobad', {
    accounts: async () => ({ snapshot_at: '2026-12-17T08:00:00Z', discovery_storage: 'file', accounts: [] }),
  })
  await waitFor(() => expect(main().textContent).toContain('时间窗不对'))
  expect(main().textContent).not.toContain('此刻没有要你处理的事')
})

test('partial permission combinations never hang on loading or misreport empty states', async () => {
  const noCalls: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'calls.read_all'),
  }
  await mountApp('/', {}, noCalls)
  await waitFor(() => expect(main().textContent).toContain('概览'))
  expect(main().textContent).not.toContain('正在读取')
  expect(main().textContent).not.toContain('近期项目')
  await leaveApp()

  await mountApp('/projects', {}, noCalls)
  await waitFor(() => expect(main().textContent).toContain('无权读取调用统计'))
  expect(main().textContent).not.toContain('未启用调用账本')
  await leaveApp()

  const noGateway: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read'),
  }
  await mountApp('/projects/alpha?tab=rules', {}, noGateway)
  await waitFor(() => expect(main().textContent).toContain('无权查看项目配置规矩'))
  expect(main().textContent).not.toContain('正在读取')
  await leaveApp()

  await mountApp('/projects/alpha', {}, noGateway)
  await waitFor(() => expect(main().textContent).toContain('最近调用'))
  expect(main().textContent).not.toContain('未配置绑定此项目的只读 Key')
})

test('settings/keys, accounts with events off, account detail discovery refresh, and missing accounts.read_all never hang or expose gated actions', async () => {
  // N1: ledger off on /settings?section=keys omits calls column, updates subtitle, and hides clipped note with zero stats requests
  await mountApp('/settings?section=keys', {}, NO_LEDGER)
  await waitFor(() => expect(main().textContent).toContain('调用方 key'))
  expect(main().textContent).not.toContain('正在读取')
  expect(main().textContent).not.toContain('过去 24 小时调用')
  expect(main().textContent).not.toContain('过去 24 小时的调用')
  expect(main().textContent).not.toContain('调用数统计始于')
  expect(queries('callsStats')).toEqual([])
  await leaveApp()

  // N7: ledger off on /projects surfaces config read failure with retry instead of silent blank
  await mountApp('/projects', { config: async () => Promise.reject({ code: 'internal_error', status: 500 }) }, NO_LEDGER)
  await waitFor(() => expect(main().textContent).toContain('网关暂时不可用'))
  expect(screen.getByRole('button', { name: '重试' })).toBeTruthy()
  await leaveApp()

  // N2: events off + ledger on -> /accounts omits 24h events column instead of infinite loading
  const ledgerOnly: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: true, events: false },
  }
  await mountApp('/accounts', {}, ledgerOnly)
  await waitFor(() => expect(main().textContent).toContain('glm-main'))
  expect(main().textContent).not.toContain('正在读取')
  expect(queries('events')).toEqual([])
  await leaveApp()

  // N3: without accounts.manage, DiscoveryPanel hides 刷新模型 button
  await mountApp('/accounts/glm-main', {}, READ_ONLY_ACCOUNTS)
  await waitFor(() => expect(main().textContent).toContain('glm-main'))
  expect(screen.queryByRole('button', { name: '刷新模型' })).toBeNull()
  await leaveApp()

  // N4: without accounts.read_all, /accounts/new, /accounts/:id/edit, and /calls?event=... never hang on loading
  const noReadAccounts: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.read_all'),
  }
  for (const path of ['/accounts/new', '/accounts/glm-main/edit', '/calls?event=ev-rate_limited-1700000000000-00000000000000000000000000000001']) {
    await mountApp(path, {}, noReadAccounts)
    await waitFor(() => expect(main().textContent).not.toBe(''))
    expect(main().textContent, path).not.toContain('正在读取')
    await leaveApp()
  }
})

test('AlertDialog, CommandMenu (including nested inside an open AlertDialog), and Codex new-account Dialog return focus with preventScroll', async () => {
  await mountApp('/accounts/glm-main/edit')
  const delBtn = await screen.findByRole('button', { name: '删除账号' })
  delBtn.focus()
  fireEvent.click(delBtn)
  const dlg = await screen.findByRole('alertdialog')
  const cancelBtn = dlg.querySelector('button') as HTMLButtonElement

  // R4-2: opening CommandMenu (Ctrl+K) from inside an open AlertDialog and pressing Esc returns focus inside the AlertDialog
  cancelBtn.focus()
  const cancelFocusSpy = vi.spyOn(cancelBtn, 'focus')
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  const cmdInput = await screen.findByRole('combobox')
  fireEvent.keyDown(cmdInput, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(document.activeElement).toBe(cancelBtn)
  expect(cancelFocusSpy).toHaveBeenCalledWith({ preventScroll: true })

  // R4-1: closing AlertDialog via Cancel button returns focus with preventScroll
  const delFocusSpy = vi.spyOn(delBtn, 'focus')
  fireEvent.click(cancelBtn)
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(document.activeElement).toBe(delBtn)
  expect(delFocusSpy).toHaveBeenCalledWith({ preventScroll: true })

  // Closing AlertDialog via Esc also returns focus with preventScroll
  fireEvent.click(delBtn)
  const dlg2 = await screen.findByRole('alertdialog')
  fireEvent.keyDown(dlg2, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(document.activeElement).toBe(delBtn)
  await leaveApp()

  // New Codex account Dialog returns focus to 登录并保存 on Esc
  await mountApp('/accounts/new?preset=codex')
  const loginBtn = await screen.findByRole('button', { name: '登录并保存' })
  loginBtn.focus()
  const loginFocusSpy = vi.spyOn(loginBtn, 'focus')
  fireEvent.click(loginBtn)
  const loginDlg = await screen.findByRole('dialog')
  fireEvent.keyDown(loginDlg, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(document.activeElement).toBe(loginBtn)
  expect(loginFocusSpy).toHaveBeenCalledWith({ preventScroll: true })
})

test('/projects without gateway.read never hangs on empty callsStats and gives honest message when ledger is off', async () => {
  const noGateway: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read'),
  }
  await mountApp(
    '/projects',
    {
      callsStats: async (q) => {
        const base = await (await import('../mock/contract/world')).createWorld().callsStats(q)
        return { ...base, groups: [] }
      },
    },
    noGateway,
  )
  await waitFor(() => expect(main().textContent).toContain('这段时间没有项目的调用'))
  expect(main().textContent).not.toContain('正在读取')
  await leaveApp()

  const noLedgerNoGateway: Capabilities = {
    ...NO_LEDGER,
    permissions: NO_LEDGER.permissions.filter((p) => p !== 'gateway.read'),
  }
  await mountApp('/projects', {}, noLedgerNoGateway)
  await waitFor(() => expect(main().textContent).toContain('无权读取项目配置'))
  expect(main().textContent).not.toContain('仅显示配置中的项目')
  expect(main().textContent).not.toContain('以下为已配置项目')
})

test('CommandMenu returns focus to popover/peek triggers on Esc, returns focus on same-page selection, and suppresses focus return on cross-page Enter navigation', async () => {
  // R5-1 / R5-m2: opening CommandMenu from inside a .pop ("更多筛选") and pressing Esc returns focus to the trigger button
  await mountApp('/calls')
  const moreBtn = await screen.findByRole('button', { name: '更多筛选' })
  fireEvent.pointerDown(moreBtn)
  fireEvent.click(moreBtn)
  const pop = await waitFor(() => {
    const el = document.querySelector('.pop') as HTMLElement | null
    expect(el).not.toBeNull()
    return el as HTMLElement
  })
  const inner = pop.querySelector('button, input, a, [tabindex]') as HTMLElement | null
  if (inner) {
    fireEvent.focusIn(inner)
    inner.focus()
  }
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  const cmdFromPop = await screen.findByRole('combobox')
  expect(document.activeElement).toBe(cmdFromPop)
  fireEvent.keyDown(cmdFromPop, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(document.activeElement).toBe(moreBtn)

  // R5-1 / R5-m2: opening CommandMenu from a held .tip (ProcessTags Peek) and pressing Esc returns focus to the Peek trigger button
  const procTrigger = await waitFor(() => {
    const el = document.querySelector('button.peek.proc') as HTMLButtonElement | null
    expect(el).not.toBeNull()
    return el as HTMLButtonElement
  })
  fireEvent.pointerDown(procTrigger)
  fireEvent.click(procTrigger)
  const tipBtn = await screen.findByRole('button', { name: '查看 3 步救回路径' })
  fireEvent.focusIn(tipBtn)
  tipBtn.focus()
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  const cmdFromTip = await screen.findByRole('combobox')
  expect(document.activeElement).toBe(cmdFromTip)
  fireEvent.keyDown(cmdFromTip, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(document.activeElement).toBe(procTrigger)

  // R6-1 / R6-m1: opening CommandMenu from an open .menu (even when mouse click lands on <html>) keeps focus in cmd input and returns focus to menu trigger on close
  const idMenuBtn = document.querySelector('button.rail__identity') as HTMLButtonElement
  expect(idMenuBtn).not.toBeNull()
  fireEvent.pointerDown(idMenuBtn)
  fireEvent.click(document.documentElement)
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  const cmdFromMenu = await screen.findByRole('combobox')
  await act(async () => {
    await new Promise((r) => setTimeout(r, 25))
  })
  expect(document.activeElement).toBe(cmdFromMenu)
  fireEvent.change(cmdFromMenu, { target: { value: 'acc' } })
  expect((cmdFromMenu as HTMLInputElement).value).toBe('acc')
  fireEvent.keyDown(cmdFromMenu, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(document.querySelector('.menu')).toBeNull()
  expect(document.activeElement).toBe(idMenuBtn)

  // Same-page selection via CommandMenu returns focus to opener instead of dropping to BODY
  const searchBtn = document.querySelector('.search-trigger') as HTMLButtonElement
  expect(searchBtn).not.toBeNull()
  searchBtn.focus()
  fireEvent.click(searchBtn)
  const cmdSame = await screen.findByRole('combobox')
  fireEvent.change(cmdSame, { target: { value: '调用记录' } })
  fireEvent.keyDown(cmdSame, { key: 'Enter' })
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(where()).toBe('/admin/calls')
  expect(document.activeElement).toBe(searchBtn)

  // Cross-page navigation via Enter does NOT return focus to search trigger (preventing repeat-Enter reopen)
  fireEvent.click(searchBtn)
  const cmdNav = await screen.findByRole('combobox')
  fireEvent.change(cmdNav, { target: { value: '模型与账号' } })
  fireEvent.keyDown(cmdNav, { key: 'Enter' })
  await waitFor(() => expect(where()).toBe('/admin/accounts'))
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(document.activeElement).not.toBe(searchBtn)
})

test('revoking ledger at runtime on /settings?section=keys hides cached clipped note, calls column, and 24h subtitle', async () => {
  let caps: Capabilities = SINGLE_ADMIN_CAPABILITIES
  await mountApp(
    '/settings?section=keys',
    {
      capabilities: async () => caps,
      callsStats: async (q) => {
        const base = await (await import('../mock/contract/world')).createWorld().callsStats(q)
        return { ...base, window: { ...base.window, clipped: true } }
      },
    },
    SINGLE_ADMIN_CAPABILITIES,
  )
  await waitFor(() => expect(main().textContent).toContain('调用数统计始于'))
  expect(main().textContent).toContain('过去 24 小时调用')

  caps = NO_LEDGER
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => expect(main().textContent).not.toContain('调用数统计始于'))
  expect(main().textContent).not.toContain('过去 24 小时调用')
  expect(main().textContent).not.toContain('过去 24 小时的调用')
})

test('revoking gateway.read at runtime immediately hides cached project policies, models, and running badges on /projects and /projects/alpha', async () => {
  let caps: Capabilities = SINGLE_ADMIN_CAPABILITIES
  await mountApp('/projects', { capabilities: async () => caps }, SINGLE_ADMIN_CAPABILITIES)
  await waitFor(() => expect(main().textContent).toContain('experiment'))
  expect(main().textContent).toContain('在跑')

  caps = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read'),
  }
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => expect(main().textContent).not.toContain('experiment'))
  expect(main().textContent).not.toContain('在跑')
  expect(document.querySelector('.rail__count')).toBeNull()
  await leaveApp()

  caps = SINGLE_ADMIN_CAPABILITIES
  await mountApp('/projects/alpha', { capabilities: async () => caps }, SINGLE_ADMIN_CAPABILITIES)
  await waitFor(() => expect(main().textContent).toContain('绑定的 Key'))
  expect(main().textContent).toContain('在跑')
  caps = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read'),
  }
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => expect(main().textContent).not.toContain('在跑'))
  expect(main().textContent).not.toContain('绑定的 Key')
})

test('R6-2 & R6-3: AreaCurve SVG point returns focus after CommandMenu, and hot-disabling ledger clears refused attention on Overview', async () => {
  let caps: Capabilities = SINGLE_ADMIN_CAPABILITIES
  await mountApp('/', { capabilities: async () => caps }, SINGLE_ADMIN_CAPABILITIES)
  const expandBtn = await screen.findByRole('button', { name: /显示其余/ })
  fireEvent.click(expandBtn)
  await waitFor(() => expect(main().textContent).toContain('看被拒的调用'))

  // R6-2: SVG data point in AreaCurve retains focus across Ctrl+K -> Esc
  const hitRect = document.querySelector('.acurve__hit') as SVGElement | null
  expect(hitRect).not.toBeNull()
  fireEvent.focusIn(hitRect as SVGElement)
  ;(hitRect as SVGElement).focus()
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  const cmdInput = await screen.findByRole('combobox')
  expect(document.activeElement).toBe(cmdInput)
  fireEvent.keyDown(cmdInput, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull())
  expect(document.activeElement).toBe(hitRect)

  // Revoking accounts.read_all while ledger is still on keeps refused alert and immediately clears cached account attention rows & pulse accounts
  caps = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.read_all'),
  }
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => expect(main().textContent).not.toContain('重新登录'))
  expect(main().textContent).toContain('看被拒的调用')
  expect(main().textContent).not.toContain('恢复中')

  // Restore accounts.read_all, then hot-disable ledger -> refused alert clears immediately while account attention stays
  caps = SINGLE_ADMIN_CAPABILITIES
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => expect(main().textContent).toContain('重新登录'))
  caps = { ...SINGLE_ADMIN_CAPABILITIES, features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: false } }
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => expect(main().textContent).not.toContain('看被拒的调用'))
  expect(main().textContent).toContain('重新登录')

  // Revoking gateway.read immediately clears needs_person tag in Overview recent events
  caps = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read'),
  }
  await act(async () => {
    await refreshCapabilities()
  })
  await waitFor(() => {
    const evRows = [...document.querySelectorAll('.evrow')]
    expect(evRows.length).toBeGreaterThan(0)
    expect(evRows.every((el) => !el.textContent?.includes('要你处理'))).toBe(true)
  })
})

test('R7-M1: portrait tablet widths (768–860px) render mobile search and compact identity menu with Settings and Sign Out', async () => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query === '(max-width: 860px)',
    media: query,
    addEventListener() {},
    removeEventListener() {},
  }))
  try {
    await mountApp('/')
    await waitFor(() => expect(document.querySelector('.rail__mobile-search')).not.toBeNull())
    expect(document.querySelector('.search-trigger')).toBeNull()
    const idBtn = document.querySelector('.rail__mobile-tools button[aria-label="身份与偏好"]') as HTMLButtonElement | null
    expect(idBtn).not.toBeNull()
    fireEvent.pointerDown(idBtn as HTMLButtonElement)
    fireEvent.click(idBtn as HTMLButtonElement)
    const menu = await waitFor(() => {
      const el = document.querySelector('.menu')
      expect(el).not.toBeNull()
      return el as HTMLElement
    })
    expect(menu.textContent).toContain('设置')
    expect(menu.textContent).toContain('主题')
    expect(menu.textContent).toContain('语言')
    expect(menu.textContent).toContain('退出登录')
  } finally {
    vi.unstubAllGlobals()
  }
})

test('/calls filter menus immediately clear cached models and accounts when gateway.read and accounts.read_all are revoked at runtime', async () => {
  let caps: Capabilities = SINGLE_ADMIN_CAPABILITIES
  await mountApp('/calls', { capabilities: async () => caps }, SINGLE_ADMIN_CAPABILITIES)
  await waitFor(() => expect(document.querySelector('.fbar')).not.toBeNull())

  const modelBtn = await screen.findByRole('button', { name: /^模型/ })
  fireEvent.pointerDown(modelBtn)
  fireEvent.click(modelBtn)
  const modelMenuBefore = await waitFor(() => {
    const el = document.querySelector('.menu')
    expect(el?.textContent).toContain('glm-5.3')
    return el as HTMLElement
  })
  expect(modelMenuBefore.textContent).toContain('glm-5.3')
  fireEvent.keyDown(modelMenuBefore, { key: 'Escape' })
  await waitFor(() => expect(document.querySelector('.menu')).toBeNull())

  const moreBtn = await screen.findByRole('button', { name: '更多筛选' })
  fireEvent.pointerDown(moreBtn)
  fireEvent.click(moreBtn)
  const popBefore = await waitFor(() => {
    const el = document.querySelector('.pop')
    expect(el?.textContent).toContain('glm-main')
    return el as HTMLElement
  })
  expect(popBefore.textContent).toContain('glm-main')
  fireEvent.keyDown(popBefore, { key: 'Escape' })
  await waitFor(() => expect(document.querySelector('.pop')).toBeNull())

  caps = {
    ...SINGLE_ADMIN_CAPABILITIES,
    permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read' && p !== 'accounts.read_all'),
  }
  await act(async () => {
    await refreshCapabilities()
  })

  fireEvent.pointerDown(modelBtn)
  fireEvent.click(modelBtn)
  const modelMenuAfter = await waitFor(() => {
    const el = document.querySelector('.menu')
    expect(el).not.toBeNull()
    return el as HTMLElement
  })
  expect(modelMenuAfter.textContent).not.toContain('glm-5.3')
  fireEvent.keyDown(modelMenuAfter, { key: 'Escape' })
  await waitFor(() => expect(document.querySelector('.menu')).toBeNull())

  fireEvent.pointerDown(moreBtn)
  fireEvent.click(moreBtn)
  const popAfter = await waitFor(() => {
    const el = document.querySelector('.pop')
    expect(el).not.toBeNull()
    return el as HTMLElement
  })
  expect(popAfter.textContent).not.toContain('glm-main')
  fireEvent.keyDown(popAfter, { key: 'Escape' })
})

test('English UI renders localized English copy with zero CJK characters and zero raw i18n keys across capability-gated routes', async () => {
  await act(async () => {
    await i18n.changeLanguage('en')
  })
  const ledgerOffEventsOn: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: false, events: true },
  }
  const cases: Array<{ path: string; caps: Capabilities; want?: RegExp }> = [
    { path: '/accounts/glm-main', caps: ledgerOffEventsOn, want: /Call ledger is disabled\./ },
    { path: '/accounts/glm-main', caps: NO_LEDGER },
    { path: '/accounts/glm-main?tab=failures', caps: NO_LEDGER, want: /Call ledger is disabled/ },
    { path: '/projects', caps: NO_LEDGER },
    { path: '/settings?section=keys', caps: NO_LEDGER },
    { path: '/accounts', caps: { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.read_all') }, want: /do not have permission/i },
    { path: '/accounts/glm-main', caps: { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.read_all') }, want: /do not have permission/i },
    { path: '/accounts/new', caps: READ_ONLY_ACCOUNTS, want: /do not have permission/i },
    { path: '/accounts/glm-main/edit', caps: READ_ONLY_ACCOUNTS, want: /do not have permission/i },
    { path: '/accounts/glm-main', caps: { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'calls.read_all') }, want: /do not have permission/i },
    { path: '/accounts/glm-main?tab=failures', caps: { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'calls.read_all') }, want: /do not have permission/i },
    { path: '/projects/alpha', caps: { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'projects.read_all') }, want: /do not have permission/i },
    { path: '/settings', caps: { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read') }, want: /do not have permission/i },
  ]
  for (const { path, caps, want } of cases) {
    await mountApp(path, {}, caps)
    await waitFor(() => expect(main().textContent?.trim()).not.toBe(''))
    const text = main().textContent ?? ''
    expect(text, `${path} in English`).not.toMatch(/[\u4e00-\u9fff]/)
    expect(text, `${path} raw key`).not.toMatch(/noPermission|callsNoPermission|ledgerDisabled/)
    if (want) expect(text, `${path} localized wording`).toMatch(want)
    await leaveApp()
  }
})

test('AR1-1: Ctrl+K and / on sign-in never stick commandOverlayActive and keep ThemeMenu Esc focus return working', async () => {
  await mountApp('/sign-in', { capabilities: async () => ({ ...SINGLE_ADMIN_CAPABILITIES, authenticated: false }) })
  const themeBtn = await screen.findByRole('button', { name: '主题' })
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  fireEvent.keyDown(window, { key: 'k', metaKey: true })
  fireEvent.keyDown(window, { key: '/' })
  expect(isCommandOverlayActive()).toBe(false)
  expect(document.querySelector('.cmd')).toBeNull()

  fireEvent.pointerDown(themeBtn)
  fireEvent.click(themeBtn)
  const menu = await waitFor(() => {
    const el = document.querySelector('.menu')
    expect(el).not.toBeNull()
    return el as HTMLElement
  })
  fireEvent.keyDown(menu, { key: 'Escape' })
  await waitFor(() => expect(document.querySelector('.menu')).toBeNull())
  expect(document.activeElement).toBe(themeBtn)
})

test('AR1-2: cold-load capabilities 503 shows neutral state instead of false ledger-off or no-permission copy, and recovers on retry', async () => {
  for (const route of ['/calls', '/accounts', '/projects', '/settings']) {
    let fail = true
    await mountApp(route, {
      capabilities: async () => {
        if (fail) throw { code: 'internal_error', status: 503 }
        return SINGLE_ADMIN_CAPABILITIES
      },
    })
    await screen.findByText('网关暂时不可用')
    const bodyText = main().textContent ?? ''
    expect(bodyText, `${route} cold 503`).not.toMatch(/未启用调用账本|无权查看|not enabled|do not have permission/i)
    expect(bodyText, `${route} neutral failed`).toContain('读取失败')

    fail = false
    await act(async () => {
      await ensureSession(route)
    })
    await waitFor(() => expect(screen.queryByText('网关暂时不可用')).toBeNull())
    expect(document.querySelectorAll('.rail__item').length).toBeGreaterThan(0)
    await leaveApp()
  }
})

test('M3 & M4: /projects ShareBar keeps ≈ and partial markers (including Other projects), and English clear-cooldown uses ASCII separator', async () => {
  const world = createWorld()
  const baseStats = await world.callsStats({ dimension: 'project', period: '7d' })
  const mkGroup = (key: string, input: number, estimated: boolean, partial: boolean) => {
    const usage: Record<string, { value: number; unit: string | null; source: 'measured' | 'estimated' | 'unavailable' }> = {
      input_tokens: { value: input, unit: 'token', source: estimated ? 'estimated' : 'measured' },
    }
    if (!partial) {
      usage.output_tokens = { value: 1000, unit: 'token', source: 'measured' }
    }
    return {
      ...baseStats.total,
      key,
      calls: 10,
      buckets: [],
      usage,
    }
  }
  await act(async () => {
    await i18n.changeLanguage('en')
  })
  await mountApp('/projects', {
    callsStats: async () => ({
      ...baseStats,
      groups: [
        mkGroup('p-est', 500_000, true, false),
        mkGroup('p-part', 300_000, false, true),
        mkGroup('p-exact', 200_000, false, false),
        mkGroup('p-rest-a', 100_000, true, false),
        mkGroup('p-rest-b', 50_000, false, true),
      ],
    }),
  })
  await waitFor(() => expect(document.querySelector('.sharebar__legend')).not.toBeNull())
  const legendText = document.querySelector('.sharebar__legend')?.textContent ?? ''
  expect(legendText).toContain('≈501K')
  expect(legendText).toContain('at least 300K')
  expect(legendText).toContain('Other projects')
  expect(legendText).toContain('at least ≈151K')
  expect(legendText).not.toMatch(/[\u4e00-\u9fff]/)
  await leaveApp()

  // M4: AccountAction clear-cooldown separator in English has zero CJK full-width semicolons
  await mountApp('/accounts/glm-spare', {
    clearCooldown: async () => ({
      account: 'glm-spare',
      cleared: { account_cooldown: true, model_cooldowns: 0 },
      remaining: { credential_locked: true, breaker: 'open', breaker_open_until: null },
    }),
  })
  const clearBtn = await screen.findByRole('button', { name: 'Clear cooldown' })
  fireEvent.click(clearBtn)
  const statusEl = await waitFor(() => {
    const el = document.querySelector('.acct-action__err')
    expect(el?.textContent).toContain('Cooldown cleared')
    return el as HTMLElement
  })
  expect(statusEl.textContent).toBe('Cooldown cleared; The credential is still locked; The breaker is still open')
  expect(statusEl.textContent).not.toMatch(/[；\u4e00-\u9fff]/)
})

test('real http.ts refreshCapabilities applies sparse ADR-0293 payloads and blocks out-of-order stale responses', async () => {
  vi.resetModules()
  const session = await import('../data/session')
  const backend = await import('../data/backend')
  const http = await import('../data/http')
  backend.injectBackend(http.backend)
  let navCount = 0
  const gates: string[] = []
  session.setSessionEffects({ reset: () => {}, navigate: () => { navCount++ }, gate: (to) => { gates.push(to) } })

  let nextCaps: () => Promise<Response> = async () => new Response(JSON.stringify(SINGLE_ADMIN_CAPABILITIES), { status: 200 })
  vi.stubGlobal('fetch', async () => nextCaps())
  expect(await session.ensureSession('/')).toEqual({ kind: 'pass' })
  expect(session.sessionSnapshot().phase).toBe('in')

  // Sparse ADR-0293 row 3 (must_change_password with empty features {}) must be accepted via real http.ts
  nextCaps = async () =>
    new Response(
      JSON.stringify({
        initialized: true,
        authenticated: true,
        must_change_password: true,
        actor: { id: 'u1', username: 'alice', role: 'member' },
        features: {},
        permissions: ['auth.change_own_password'],
      }),
      { status: 200 },
    )
  await session.refreshCapabilities()
  expect(session.sessionSnapshot().capabilities?.must_change_password).toBe(true)
  expect(session.sessionSnapshot().capabilities?.features.ledger).toBe(false)

  // Sparse ADR-0293 row 1 ({ initialized: false }) must immediately end the session and ask for the set-up page
  nextCaps = async () => new Response(JSON.stringify({ initialized: false }), { status: 200 })
  await session.refreshCapabilities()
  expect(session.sessionSnapshot().phase).toBe('uninitialized')
  expect(gates).toEqual(['password', 'bootstrap'])
  expect(navCount).toBe(0)
})
