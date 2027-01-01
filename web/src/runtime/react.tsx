import type { Context } from '@deepseek-ai/cordis'
import { createContext, useContext, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { ErrorBoundary, type FallbackProps } from 'react-error-boundary'
import { useTranslation } from 'react-i18next'
import { CapabilitiesOverrideContext } from '../data/capabilities-context'
import { capsHasFeature, capsHasPermission, isMemberActor, type Capabilities, type CapabilitiesFeatures, type CapabilityPermission } from '../data/contract'
import { useSession } from '../data/session'
import { Button } from '../components/ui/button'
import { createConsoleContext, satisfiesGate, type AttentionReport, type AttentionSlotItem, type CapabilityGate, type ColumnSlotItem, type OverviewSlotProps, type RenderSlotName, type SlotMap, type SlotName } from './context'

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

export function useIsMember(): boolean {
  return isMemberActor(useCapabilityState())
}

export function useGate(gate: CapabilityGate): boolean {
  return satisfiesGate(useCapabilityState(), gate)
}

const NO_ITEMS: readonly never[] = Object.freeze([])

export function useSlotItems<K extends SlotName>(slot: K): readonly SlotMap[K][] {
  const ctx = useOptionalRuntime()
  return useSyncExternalStore(
    ctx ? (cb) => ctx.slots.subscribe(cb) : NOOP_SUBSCRIBE,
    () => (ctx ? ctx.slots.list(slot) : NO_ITEMS),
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

export function SlotOutlet<K extends RenderSlotName>({
  name,
  props,
  className,
}: {
  name: K
  props: SlotMap[K] extends { render: (p: infer P) => ReactNode } ? P : never
  className?: string
}) {
  const items = useSlotItems(name)
  if (items.length === 0) return null
  const shown = items.map((item) => (
    <SlotErrorBoundary key={item.id} resetKey={item.id}>
      <SlotItemRenderer item={item as { render: (p: unknown) => ReactNode }} props={props} />
    </SlotErrorBoundary>
  ))
  return className === undefined ? <>{shown}</> : <div className={className}>{shown}</div>
}

export function SlotFeet<P>({ items, props }: { items: readonly { id: string; foot?: (props: P) => ReactNode }[]; props: P }) {
  return (
    <>
      {items.flatMap(({ id, foot }) =>
        foot === undefined
          ? []
          : [
              <SlotErrorBoundary key={id} resetKey={id}>
                <SlotItemRenderer item={{ render: foot }} props={props} />
              </SlotErrorBoundary>,
            ],
      )}
    </>
  )
}

function CellFallback() {
  const { t } = useTranslation()
  return <span>{t('runtime.slotFailed')}</span>
}

export function SlotHeader<Row, C>({ item, context }: { item: ColumnSlotItem<Row, C>; context: C }) {
  return (
    <ErrorBoundary FallbackComponent={CellFallback} resetKeys={[context]}>
      <SlotItemRenderer item={{ render: item.header }} props={context} />
    </ErrorBoundary>
  )
}

export function SlotCell<Row, C>({ item, row, context }: { item: ColumnSlotItem<Row, C>; row: Row; context: C }) {
  return (
    <ErrorBoundary FallbackComponent={CellFallback} resetKeys={[row, context]}>
      <SlotItemRenderer item={{ render: () => item.cell(row, context) }} props={undefined} />
    </ErrorBoundary>
  )
}

interface GatherProps {
  items: readonly AttentionSlotItem[]
  props: OverviewSlotProps
  gathered: readonly AttentionReport[]
  children: (reports: readonly AttentionReport[]) => ReactNode
}

function GatherOne({ item, items, props, gathered, children }: GatherProps & { item: AttentionSlotItem }) {
  const report = item.useReport(props)
  return (
    <Gather items={items} props={props} gathered={report === null ? gathered : [...gathered, report]}>
      {children}
    </Gather>
  )
}

function Gather({ items, props, gathered, children }: GatherProps) {
  const { t } = useTranslation()
  const [item, ...rest] = items
  if (item === undefined) return <>{children(gathered)}</>
  return (
    <ErrorBoundary
      key={item.id}
      fallbackRender={({ error, resetErrorBoundary }) => (
        <Gather
          items={rest}
          props={props}
          gathered={[...gathered, { rows: [], failures: [{ key: item.id, what: t('runtime.slotFailed'), query: { isError: true, error, refetch: resetErrorBoundary } }], waiting: false, note: null }]}
        >
          {children}
        </Gather>
      )}
    >
      <GatherOne item={item} items={rest} props={props} gathered={gathered}>
        {children}
      </GatherOne>
    </ErrorBoundary>
  )
}

export function AttentionReports({ props, children }: { props: OverviewSlotProps; children: (reports: readonly AttentionReport[]) => ReactNode }) {
  const items = useSlotItems('overview:attention')
  return (
    <Gather items={items} props={props} gathered={[]}>
      {children}
    </Gather>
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
