import { Context, Service } from '@deepseek-ai/cordis'
import type { LucideIcon } from 'lucide-react'
import type { ReactNode } from 'react'
import type { AttentionFailure, AttentionRow } from '../components/blocks/AttentionCard'
import type { CallDetail } from '../data/api'
import {
  isMemberActor,
  type CallAttemptRecord,
  type CallRow,
  type CallsStatsView,
  type Capabilities,
  type CapabilitiesFeatures,
  type CapabilityPermission,
  type MyCallDetail,
  type MyCallRow,
  type MyCallsStatsAnswer,
  type MyKeyDetail,
  type RateFields,
  type TeamKey,
} from '../data/contract'
import type { TopPage } from '../data/queries'
import type { WireAccount } from '../data/types'
import type { SettingsSection } from '../lib/links'

type PluginFork = ReturnType<Context['plugin']>

export type NavGroupId = 'runtime' | 'supply' | 'usage' | 'member' | 'footer'

export interface NavSlotItem {
  id: string
  group: NavGroupId
  order: number
  to: string
  labelKey: string
  icon: LucideIcon
  match: (path: string) => boolean
  badge?: () => ReactNode
  prefetchKey?: TopPage
}

export interface OverviewSlotProps {
  windowSearch: Record<string, string | number | boolean>
}

export interface RenderSlotItem<P = void> {
  id: string
  order: number
  render: (props: P) => ReactNode
}

export interface AttentionReport {
  rows: readonly AttentionRow[]
  failures: readonly AttentionFailure[]
  waiting: boolean
  note: string | null
}

export interface AttentionSlotItem {
  id: string
  order: number
  useReport: (props: OverviewSlotProps) => AttentionReport | null
}

export interface ColumnSlotItem<Row, C> {
  id: string
  order: number
  width?: number
  header: (context: C) => ReactNode
  cell: (row: Row, context: C) => ReactNode
  foot?: (context: C) => ReactNode
}

export interface MetricSlotItem<P> extends RenderSlotItem<P> {
  foot?: (props: P) => ReactNode
}

export interface CallSlotProps {
  call: CallDetail
}

export interface CallAttemptSlotProps extends CallSlotProps {
  record: CallAttemptRecord
}

export interface MyCallSlotProps {
  call: MyCallDetail
}

export interface MyCallAttemptSlotProps extends MyCallSlotProps {
  record: NonNullable<MyCallDetail['attempt_records']>[number]
}

export interface ProjectMetricsSlotProps {
  project: string
  stats: CallsStatsView | undefined
}

export interface AccountsColumnContext {
  day: CallsStatsView | undefined
  failed: boolean
}

export interface MyHomeMetricsSlotProps {
  stats: MyCallsStatsAnswer | undefined
}

export interface MyProjectMetricsSlotProps {
  project: string
  stats: MyCallsStatsAnswer | undefined
}

export interface KeySlotProps {
  item: TeamKey
}

export interface MyKeySlotProps {
  item: MyKeyDetail
}

export interface KitSlotProps {
  stats: CallsStatsView
}

export interface PageActionSlotItem {
  id: string
  page: string
  order: number
  render: () => ReactNode
}

export interface SettingsSectionSlotItem {
  id: string
  section: SettingsSection
  order: number
  labelKey: string
  render: (props: { slot?: string }) => ReactNode
}

export interface SlotMap {
  nav: NavSlotItem
  'overview:hero': RenderSlotItem<OverviewSlotProps>
  'overview:kpi': RenderSlotItem<OverviewSlotProps>
  'overview:pulse': RenderSlotItem<OverviewSlotProps>
  'overview:left': RenderSlotItem<OverviewSlotProps>
  'overview:right': RenderSlotItem<OverviewSlotProps>
  'overview:attention': AttentionSlotItem
  'calls:columns': ColumnSlotItem<CallRow, RateFields>
  'call:sections': RenderSlotItem<CallSlotProps>
  'call:attempt': RenderSlotItem<CallAttemptSlotProps>
  'project:metrics': MetricSlotItem<ProjectMetricsSlotProps>
  'accounts:columns': ColumnSlotItem<WireAccount, AccountsColumnContext>
  'my:calls:columns': ColumnSlotItem<MyCallRow, RateFields>
  'my:call:sections': RenderSlotItem<MyCallSlotProps>
  'my:call:attempt': RenderSlotItem<MyCallAttemptSlotProps>
  'my:home:metrics': MetricSlotItem<MyHomeMetricsSlotProps>
  'my:project:metrics': MetricSlotItem<MyProjectMetricsSlotProps>
  'key:sections': RenderSlotItem<KeySlotProps>
  'my:key:sections': RenderSlotItem<MyKeySlotProps>
  'kit:figures': RenderSlotItem<KitSlotProps>
  'page:actions': PageActionSlotItem
  'settings:sections': SettingsSectionSlotItem
  drawers: RenderSlotItem<void>
}

export type SlotName = keyof SlotMap

export type RenderSlotName = Exclude<SlotName, 'nav' | 'overview:attention' | 'calls:columns' | 'accounts:columns' | 'my:calls:columns' | 'page:actions' | 'settings:sections'>

export interface CapabilityGate {
  name?: string
  feature?: keyof CapabilitiesFeatures | readonly (keyof CapabilitiesFeatures)[]
  permission?: CapabilityPermission | readonly CapabilityPermission[]
  anyPermission?: readonly CapabilityPermission[]
  role?: 'admin' | 'member'
}

const CAP_AUTH_TOKEN = 'cap:authenticated'
const featureToken = (feature: keyof CapabilitiesFeatures) => `cap:feature:${feature}`
const permissionToken = (permission: CapabilityPermission) => `cap:perm:${permission}`

const roleToken = (role: 'admin' | 'member') => `cap:role:${role}`
const anyPermissionToken = (group: readonly CapabilityPermission[]) => `cap:anyperm:${[...new Set(group)].sort().join('|')}`

function gateTokens(gate: CapabilityGate): string[] {
  const tokens = ['slots', CAP_AUTH_TOKEN]
  if (gate.feature !== undefined) {
    const features: readonly (keyof CapabilitiesFeatures)[] = Array.isArray(gate.feature) ? gate.feature : [gate.feature]
    for (const f of features) tokens.push(featureToken(f))
  }
  if (gate.permission !== undefined) {
    const permissions: readonly CapabilityPermission[] = Array.isArray(gate.permission) ? gate.permission : [gate.permission]
    for (const p of permissions) tokens.push(permissionToken(p))
  }
  if (gate.anyPermission !== undefined) tokens.push(anyPermissionToken(gate.anyPermission))
  if (gate.role !== undefined) tokens.push(roleToken(gate.role))
  return tokens
}

function activeTokensOf(caps: Capabilities | null, anyGroups: Iterable<readonly CapabilityPermission[]>): Set<string> {
  const active = new Set<string>()
  if (!caps || !caps.authenticated || caps.must_change_password) return active
  active.add(CAP_AUTH_TOKEN)
  for (const [key, enabled] of Object.entries(caps.features)) {
    if (enabled) active.add(featureToken(key as keyof CapabilitiesFeatures))
  }
  for (const perm of caps.permissions) {
    active.add(permissionToken(perm))
  }
  for (const group of anyGroups) if (group.some((p) => caps.permissions.includes(p))) active.add(anyPermissionToken(group))
  active.add(roleToken(isMemberActor(caps) ? 'member' : 'admin'))
  return active
}

export function satisfiesGate(caps: Capabilities | null, gate: CapabilityGate): boolean {
  if (!caps || !caps.authenticated || caps.must_change_password) return false
  if (gate.feature !== undefined) {
    const required: readonly (keyof CapabilitiesFeatures)[] = Array.isArray(gate.feature) ? gate.feature : [gate.feature]
    for (const f of required) {
      if (!caps.features[f]) return false
    }
  }
  if (gate.permission !== undefined) {
    const required: readonly CapabilityPermission[] = Array.isArray(gate.permission) ? gate.permission : [gate.permission]
    for (const p of required) {
      if (!caps.permissions.includes(p)) return false
    }
  }
  if (gate.anyPermission !== undefined && !gate.anyPermission.some((p) => caps.permissions.includes(p))) return false
  if (gate.role !== undefined && (gate.role === 'member') !== isMemberActor(caps)) return false
  return true
}

export class SlotRegistry extends Service {
  private readonly items = new Map<SlotName, SlotMap[SlotName][]>()
  private readonly snapshots = new Map<SlotName, readonly SlotMap[SlotName][]>()
  private readonly listeners = new Set<() => void>()
  private readonly errors: unknown[] = []

  constructor(ctx: Context) {
    super(ctx, 'slots')
  }

  recordError(error: unknown): void {
    this.errors.push(error)
    this.emitChange()
  }

  lastError(): unknown {
    return this.errors.at(-1)
  }

  register<K extends SlotName>(slot: K, item: SlotMap[K]): () => void {
    const list = this.items.get(slot) ?? []
    const next = [...list.filter((entry) => entry.id !== item.id), item].sort((a, b) => a.order - b.order)
    this.items.set(slot, next)
    this.snapshots.set(slot, Object.freeze(next.slice()))
    this.emitChange()
    return () => {
      const current = this.items.get(slot)
      if (!current) return
      const filtered = current.filter((entry) => entry !== item)
      this.items.set(slot, filtered)
      this.snapshots.set(slot, Object.freeze(filtered.slice()))
      this.emitChange()
    }
  }

  list<K extends SlotName>(slot: K): readonly SlotMap[K][] {
    const cached = this.snapshots.get(slot)
    if (cached) return cached as readonly SlotMap[K][]
    const empty = Object.freeze([] as SlotMap[K][])
    this.snapshots.set(slot, empty)
    return empty
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  private emitChange(): void {
    for (const listener of this.listeners) listener()
  }
}

const tokenServiceCache = new Map<string, new (ctx: Context) => Service>()

function tokenServiceFor(token: string): new (ctx: Context) => Service {
  const existing = tokenServiceCache.get(token)
  if (existing) return existing
  const TokenService = class extends Service {
    constructor(ctx: Context) {
      super(ctx, token)
    }
  }
  tokenServiceCache.set(token, TokenService)
  return TokenService
}

export class CapabilitiesService extends Service {
  private current: Capabilities | null = null
  private readonly listeners = new Set<() => void>()
  private readonly tokenForks = new Map<string, PluginFork>()
  private readonly disposingTokens = new Set<string>()
  private readonly anyGroups = new Map<string, readonly CapabilityPermission[]>()

  constructor(ctx: Context) {
    super(ctx, 'capabilities')
  }

  get(): Capabilities | null {
    return this.current
  }

  set(next: Capabilities | null): void {
    if (sameCapabilities(this.current, next)) return
    this.current = next
    this.reconcileTokens()
    for (const listener of this.listeners) listener()
  }

  watchAny(group: readonly CapabilityPermission[]): void {
    const token = anyPermissionToken(group)
    if (this.anyGroups.has(token)) return
    this.anyGroups.set(token, group)
    this.reconcileTokens()
  }

  private reconcileTokens(): void {
    const desired = activeTokensOf(this.current, this.anyGroups.values())
    for (const [token, fork] of this.tokenForks) {
      if (!desired.has(token)) {
        this.tokenForks.delete(token)
        this.disposingTokens.add(token)
        void Promise.resolve(fork.dispose()).finally(() => {
          this.disposingTokens.delete(token)
          this.reconcileTokens()
        })
      }
    }
    for (const token of desired) {
      if (!this.tokenForks.has(token) && !this.disposingTokens.has(token)) {
        const fork = this.ctx.plugin(tokenServiceFor(token))
        this.tokenForks.set(token, fork)
      }
    }
  }

  hasFeature(feature: keyof CapabilitiesFeatures): boolean {
    return Boolean(this.current?.authenticated && !this.current.must_change_password && this.current.features[feature])
  }

  hasPermission(permission: CapabilityPermission): boolean {
    return Boolean(this.current?.authenticated && !this.current.must_change_password && this.current.permissions.includes(permission))
  }

  matches(gate: CapabilityGate): boolean {
    return satisfiesGate(this.current, gate)
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  clearTokens(): void {
    for (const fork of this.tokenForks.values()) {
      void fork.dispose()
    }
    this.tokenForks.clear()
  }
}

function sameCapabilities(a: Capabilities | null, b: Capabilities | null): boolean {
  if (a === b) return true
  if (!a || !b) return false
  return JSON.stringify(a) === JSON.stringify(b)
}

declare module '@deepseek-ai/cordis' {
  interface Context {
    slots: SlotRegistry
    capabilities: CapabilitiesService
  }
}

export type ConsolePlugin = (ctx: Context) => void

export function registerSlot<K extends SlotName>(ctx: Context, slot: K, item: SlotMap[K]): void {
  ctx.effect(() => ctx.slots.register(slot, item))
}

export function whenCapability(ctx: Context, gate: CapabilityGate, plugin: ConsolePlugin): PluginFork {
  const slots = ctx.slots
  if (gate.anyPermission !== undefined) ctx.capabilities.watchAny(gate.anyPermission)
  return ctx.plugin({
    name: gate.name ?? 'capability-gated-module',
    inject: gateTokens(gate),
    apply: (inner) => {
      try {
        const res = plugin(inner) as unknown
        if (res && typeof (res as PromiseLike<unknown>).then === 'function') {
          void Promise.resolve(res).catch((error: unknown) => {
            slots.recordError(error)
            console.error(`[godwit-runtime] async module "${gate.name ?? 'anonymous'}" failed:`, error)
          })
        }
      } catch (error) {
        slots.recordError(error)
        console.error(`[godwit-runtime] module "${gate.name ?? 'anonymous'}" failed:`, error)
      }
    },
  })
}

export interface ConsoleHost {
  readonly ctx: Context
  ensureMounted: () => void
  dispose: () => void
}

export function createConsoleContext(
  registerModules?: (ctx: Context) => void,
  initialCapabilities: Capabilities | null = null,
): ConsoleHost {
  const ctx = new Context()
  new SlotRegistry(ctx)
  new CapabilitiesService(ctx)
  ctx.logger.exporter({
    export(message) {
      if (message.type === 'error') {
        const err = message.args[0] ?? message
        ctx.slots.recordError(err)
        console.error('[godwit-runtime]', ...message.args)
      }
    },
  })
  ctx.capabilities.set(initialCapabilities)
  const mount = (fn: (c: Context) => void) =>
    ctx.plugin((inner) => {
      try {
        fn(inner)
      } catch (error) {
        inner.slots.recordError(error)
        console.error('[godwit-runtime] module registration failed:', error)
      }
    })
  let fork = registerModules ? mount(registerModules) : null
  return {
    ctx,
    ensureMounted() {
      if (!fork && registerModules) {
        fork = mount(registerModules)
      }
    },
    dispose() {
      if (fork) {
        const current = fork
        fork = null
        void current.dispose()
      }
    },
  }
}
