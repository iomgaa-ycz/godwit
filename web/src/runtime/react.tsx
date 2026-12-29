import type { Context } from '@deepseek-ai/cordis'
import { createContext, useContext, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { ErrorBoundary, type FallbackProps } from 'react-error-boundary'
import { useTranslation } from 'react-i18next'
import { CapabilitiesOverrideContext } from '../data/capabilities-context'
import { capsHasFeature, capsHasPermission, isMemberActor, type Capabilities, type CapabilitiesFeatures, type CapabilityPermission } from '../data/contract'
import { useSession } from '../data/session'
import { Button } from '../components/ui/button'
import { createConsoleContext, satisfiesGate, type CapabilityGate, type SlotMap, type SlotName } from './context'

const RuntimeContext = createContext<Context | null>(null)

export function ConsoleRuntimeProvider({
  registerModules,
  capabilitiesOverride,
  children,
}: {
  registerModules: (ctx: Context) => void
  capabilitiesOverride?: Capabilities | null
  children: ReactNode
}) {
  const session = useSession()
  const effective: Capabilities | null =
    capabilitiesOverride !== undefined
      ? capabilitiesOverride
      : session.phase === 'out'
        ? null
        : session.capabilities

  const [host] = useState(() => createConsoleContext(registerModules, effective))

  useEffect(() => {
    host.ensureMounted()
    return () => {
      host.dispose()
    }
  }, [host])

  useEffect(() => {
    host.ctx.capabilities.set(effective)
  }, [host, effective])

  return (
    <CapabilitiesOverrideContext.Provider value={effective}>
      <RuntimeContext.Provider value={host.ctx}>{children}</RuntimeContext.Provider>
    </CapabilitiesOverrideContext.Provider>
  )
}

export function useOptionalRuntime(): Context | null {
  return useContext(RuntimeContext)
}

export function useRuntime(): Context {
  const ctx = useContext(RuntimeContext)
  if (!ctx) throw new Error('useRuntime must be used inside ConsoleRuntimeProvider')
  return ctx
}

const NOOP_SUBSCRIBE = () => () => {}

export function useCapabilityState(): Capabilities | null {
  const ctx = useOptionalRuntime()
  const session = useSession()
  const fromCtx = useSyncExternalStore(
    ctx ? (cb) => ctx.capabilities.subscribe(cb) : NOOP_SUBSCRIBE,
    () => (ctx ? ctx.capabilities.get() : null),
  )
  return ctx ? fromCtx : session.phase === 'out' ? null : session.capabilities
}

export function useHasFeature(feature: keyof CapabilitiesFeatures): boolean {
  return capsHasFeature(useCapabilityState(), feature)
}

export function useHasPermission(permission: CapabilityPermission): boolean {
  return capsHasPermission(useCapabilityState(), permission)
}

/** Whether a member is signed in: a page of the team is not theirs, and the console asks nothing of the gateway on its behalf. */
export function useIsMember(): boolean {
  return isMemberActor(useCapabilityState())
}

/** Whether the session passes a gate, by the same rule that mounts the modules. */
export function useGate(gate: CapabilityGate): boolean {
  return satisfiesGate(useCapabilityState(), gate)
}

export function useSlotItems<K extends SlotName>(slot: K): readonly SlotMap[K][] {
  const ctx = useRuntime()
  return useSyncExternalStore(
    (cb) => ctx.slots.subscribe(cb),
    () => ctx.slots.list(slot),
  )
}

function SlotFallback({ resetErrorBoundary }: FallbackProps) {
  const { t } = useTranslation()
  return (
    <div role="alert" className="flex items-center justify-between gap-3 rounded-panel border border-line bg-wash px-4 py-3 text-[13px] text-ink-secondary">
      <span>{t('runtime.slotFailed')}</span>
      <Button variant="secondary" size="xs" onClick={resetErrorBoundary}>
        {t('runtime.slotRetry')}
      </Button>
    </div>
  )
}

export function SlotErrorBoundary({ resetKey, children }: { resetKey?: string; children: ReactNode }) {
  return (
    <ErrorBoundary FallbackComponent={SlotFallback} resetKeys={resetKey === undefined ? undefined : [resetKey]}>
      {children}
    </ErrorBoundary>
  )
}

function SlotItemRenderer<P>({ item, props }: { item: { render: (p: P) => ReactNode }; props: P }) {
  return <>{item.render(props)}</>
}

export function SlotOutlet<K extends 'overview:hero' | 'overview:pulse' | 'overview:left' | 'overview:right' | 'drawers'>({
  name,
  props,
}: {
  name: K
  props: SlotMap[K] extends { render: (p: infer P) => ReactNode } ? P : never
}) {
  const items = useSlotItems(name)
  if (items.length === 0) return null
  return (
    <>
      {items.map((item) => (
        <SlotErrorBoundary key={item.id} resetKey={item.id}>
          <SlotItemRenderer item={item as { render: (p: unknown) => ReactNode }} props={props} />
        </SlotErrorBoundary>
      ))}
    </>
  )
}

export function PageActionsOutlet({ page }: { page: string }) {
  const items = useSlotItems('page:actions').filter((item) => item.page === page)
  if (items.length === 0) return null
  return (
    <>
      {items.map((item) => (
        <SlotErrorBoundary key={item.id} resetKey={item.id}>
          <SlotItemRenderer item={item} props={undefined} />
        </SlotErrorBoundary>
      ))}
    </>
  )
}
