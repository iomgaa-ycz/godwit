import '../i18n'
import type { Context } from '@deepseek-ai/cordis'
import { execFileSync } from 'node:child_process'
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { Activity, Layers } from 'lucide-react'
import { afterEach, expect, test, vi } from 'vitest'
import { readCapabilities, SINGLE_ADMIN_CAPABILITIES, type Capabilities } from '../data/contract'
import {
  ConsoleRuntimeProvider,
  createConsoleContext,
  registerSlot,
  SlotErrorBoundary,
  SlotOutlet,
  useHasFeature,
  useHasPermission,
  useSlotItems,
  whenCapability,
} from './index'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

const registerSampleModules = (ctx: Context) => {
  whenCapability(ctx, { name: 'overview', permission: 'gateway.read' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'overview',
      group: 'runtime',
      order: 10,
      to: '/',
      labelKey: 'nav.overview',
      icon: Activity,
      match: (p) => p === '/',
    })
  })
  whenCapability(ctx, { name: 'calls', feature: 'ledger', permission: 'calls.read_all' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'calls',
      group: 'runtime',
      order: 20,
      to: '/calls',
      labelKey: 'nav.calls',
      icon: Layers,
      match: (p) => p.startsWith('/calls'),
    })
    registerSlot(sub, 'overview:hero', {
      id: 'ledger-hero',
      order: 10,
      render: () => <div data-testid="ledger-hero">LEDGER HERO</div>,
    })
  })
  whenCapability(ctx, { name: 'events', feature: 'events', permission: 'accounts.read_all' }, (sub) => {
    registerSlot(sub, 'overview:right', {
      id: 'events-block',
      order: 20,
      render: () => <div data-testid="events-block">RECENT EVENTS</div>,
    })
  })
}

function Probe() {
  const nav = useSlotItems('nav')
  const canManageAccounts = useHasPermission('accounts.manage')
  const hasLedger = useHasFeature('ledger')
  return (
    <div>
      <div data-testid="nav-ids">{nav.map((n) => n.id).join(',')}</div>
      <div data-testid="can-manage">{String(canManageAccounts)}</div>
      <div data-testid="has-ledger">{String(hasLedger)}</div>
      <SlotOutlet name="overview:hero" props={{ windowSearch: {} }} />
      <SlotOutlet name="overview:right" props={{ windowSearch: {} }} />
    </div>
  )
}

test('Cordis plugins mount and cascade-unmount cleanly when features, permissions or session change', async () => {
  const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  const { rerender } = render(
    <ConsoleRuntimeProvider registerModules={registerSampleModules} capabilitiesOverride={SINGLE_ADMIN_CAPABILITIES}>
      <Probe />
    </ConsoleRuntimeProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('nav-ids').textContent).toBe('overview,calls'))
  expect(screen.getByTestId('can-manage').textContent).toBe('true')
  expect(screen.getByTestId('has-ledger').textContent).toBe('true')
  expect(screen.getByTestId('ledger-hero')).toBeTruthy()
  expect(screen.getByTestId('events-block')).toBeTruthy()

  const noEvents: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    features: { ...SINGLE_ADMIN_CAPABILITIES.features, events: false },
  }
  rerender(
    <ConsoleRuntimeProvider registerModules={registerSampleModules} capabilitiesOverride={noEvents}>
      <Probe />
    </ConsoleRuntimeProvider>,
  )
  await waitFor(() => expect(screen.queryByTestId('events-block')).toBeNull())
  expect(screen.getByTestId('nav-ids').textContent).toBe('overview,calls')
  expect(screen.getByTestId('ledger-hero')).toBeTruthy()

  const noLedger: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: false, events: false },
    permissions: ['gateway.read'],
  }
  rerender(
    <ConsoleRuntimeProvider registerModules={registerSampleModules} capabilitiesOverride={noLedger}>
      <Probe />
    </ConsoleRuntimeProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('nav-ids').textContent).toBe('overview'))
  expect(screen.getByTestId('can-manage').textContent).toBe('false')
  expect(screen.getByTestId('has-ledger').textContent).toBe('false')
  expect(screen.queryByTestId('ledger-hero')).toBeNull()

  rerender(
    <ConsoleRuntimeProvider registerModules={registerSampleModules} capabilitiesOverride={null}>
      <Probe />
    </ConsoleRuntimeProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('nav-ids').textContent).toBe(''))
  expect(errSpy).not.toHaveBeenCalled()
})

test('SlotErrorBoundary degrades a single crashing slot in place without breaking siblings and recovers on retry', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  let broken = true
  function Flaky() {
    if (broken) throw new Error('slot crash')
    return <div data-testid="recovered-slot">RECOVERED</div>
  }
  render(
    <div>
      <div data-testid="shell-header">SHELL OK</div>
      <SlotErrorBoundary>
        <Flaky />
      </SlotErrorBoundary>
      <SlotErrorBoundary>
        <div data-testid="sibling-slot">SIBLING OK</div>
      </SlotErrorBoundary>
    </div>,
  )
  expect(screen.getByTestId('shell-header')).toBeTruthy()
  expect(screen.getByTestId('sibling-slot')).toBeTruthy()
  expect(screen.getByRole('alert').textContent).toContain('此区块暂时无法显示')

  broken = false
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  expect(screen.getByTestId('recovered-slot')).toBeTruthy()
  expect(screen.queryByRole('alert')).toBeNull()
})

test('SlotOutlet isolates synchronous throws inside item.render(props) without crashing sibling slots', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const registerThrowingSlot = (ctx: Context) => {
    whenCapability(ctx, { name: 'mix', permission: 'gateway.read' }, (sub) => {
      registerSlot(sub, 'overview:hero', {
        id: 'bad-sync-render',
        order: 10,
        render: () => {
          throw new Error('sync render throw')
        },
      })
      registerSlot(sub, 'overview:hero', {
        id: 'good-sibling',
        order: 20,
        render: () => <div data-testid="good-sibling">STILL ALIVE</div>,
      })
    })
  }
  render(
    <ConsoleRuntimeProvider registerModules={registerThrowingSlot} capabilitiesOverride={SINGLE_ADMIN_CAPABILITIES}>
      <SlotOutlet name="overview:hero" props={{ windowSearch: {} }} />
    </ConsoleRuntimeProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('good-sibling')).toBeTruthy())
  expect(screen.getByRole('alert').textContent).toContain('此区块暂时无法显示')
})

test('CapabilitiesService recovers cleanly from rapid revoke-and-regrant across 0..10 microtasks (no stuck empty nav)', async () => {
  const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  const noLedger: Capabilities = {
    ...SINGLE_ADMIN_CAPABILITIES,
    features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: false, events: false },
    permissions: ['gateway.read'],
  }

  for (const mid of [null, noLedger] as const) {
    for (const delay of [0, 1, 2, 4, 8]) {
      const host = createConsoleContext(registerSampleModules, SINGLE_ADMIN_CAPABILITIES)
      await waitFor(() => expect(host.ctx.slots.list('nav').map((n) => n.id)).toEqual(['overview', 'calls']))
      host.ctx.capabilities.set(mid)
      for (let i = 0; i < delay; i++) await Promise.resolve()
      host.ctx.capabilities.set(SINGLE_ADMIN_CAPABILITIES)
      await waitFor(() => expect(host.ctx.slots.list('nav').map((n) => n.id)).toEqual(['overview', 'calls']))
      host.dispose()
    }
  }
  expect(errSpy).not.toHaveBeenCalled()
})

test('Cordis module apply errors (sync and async) are recorded and logged instead of vanishing silently', async () => {
  const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  const host = createConsoleContext((ctx) => {
    whenCapability(ctx, { name: 'broken-mod', permission: 'gateway.read' }, () => {
      throw new Error('module boot boom')
    })
    whenCapability(ctx, { name: 'broken-async-mod', permission: 'gateway.read' }, (async () => {
      throw new Error('async boot boom')
    }) as unknown as (sub: Context) => void)
  }, SINGLE_ADMIN_CAPABILITIES)
  await waitFor(() => expect(host.ctx.slots.lastError()).toBeInstanceOf(Error))
  expect(errSpy).toHaveBeenCalled()
  host.dispose()
})

test('readCapabilities rejects malformed payloads and handles ADR-0293 uninitialized and must_change_password rows fail-closed', () => {
  for (const bad of [{}, [], null, 'ok', { initialized: true }, { initialized: true, authenticated: true, must_change_password: false, actor: null, features: {}, permissions: [] }]) {
    expect(() => readCapabilities(bad)).toThrow()
  }
  const uninit = readCapabilities({ initialized: false })
  expect(uninit.initialized).toBe(false)
  expect(uninit.authenticated).toBe(false)
  expect(uninit.permissions).toEqual([])
  expect(uninit.features.ledger).toBe(false)

  const mustChange = readCapabilities({
    initialized: true,
    authenticated: true,
    must_change_password: true,
    actor: { id: 'u1', username: 'alice', role: 'member' },
    features: {},
    permissions: ['auth.change_own_password'],
  })
  expect(mustChange.must_change_password).toBe(true)
  expect(mustChange.features.ledger).toBe(false)
})

test('oxlint rejects real cross-domain imports in both src/modules/* and src/pages/* including nested paths and shared-layer bypasses', () => {
  const sandbox = mkdtempSync(join(tmpdir(), 'godwit-oxlint-'))
  try {
    copyFileSync(join(process.cwd(), '.oxlintrc.json'), join(sandbox, '.oxlintrc.json'))
    const fixtures = [
      { rel: 'src/modules/calls/probe.ts', code: "import { accountsModule } from '../accounts/plugin'\nexport const x = accountsModule\n" },
      { rel: 'src/pages/calls/probe.ts', code: "import { NS } from '../accounts/i18n'\nexport const x = NS\n" },
      { rel: 'src/pages/calls/sub/probe.ts', code: "import { NS } from '../../accounts/i18n'\nexport const x = NS\n" },
      { rel: 'src/pages/calls/dotprobe.ts', code: "import { NS } from './../accounts/i18n'\nexport const x = NS\n" },
      { rel: 'src/pages/calls/bounce.ts', code: "import { NS } from '../calls/../accounts/i18n'\nexport const x = NS\n" },
      { rel: 'src/components/shared-probe.ts', code: "import { NS } from '../pages/accounts/i18n'\nexport const x = NS\n" },
    ]
    for (const f of fixtures) {
      const full = join(sandbox, f.rel)
      mkdirSync(join(full, '..'), { recursive: true })
      writeFileSync(full, f.code, 'utf8')
      let failed = false
      let output = ''
      try {
        execFileSync(join(process.cwd(), 'node_modules/.bin/oxlint'), ['-c', join(sandbox, '.oxlintrc.json'), full], {
          cwd: sandbox,
          encoding: 'utf8',
          stdio: 'pipe',
        })
      } catch (err: unknown) {
        failed = true
        const e = err as { stdout?: string; stderr?: string }
        output = `${e.stdout ?? ''}${e.stderr ?? ''}`
      }
      expect(failed, `expected oxlint to reject ${f.rel}`).toBe(true)
      expect(output).toContain('no-restricted-imports')
    }
  } finally {
    rmSync(sandbox, { recursive: true, force: true })
  }
})
