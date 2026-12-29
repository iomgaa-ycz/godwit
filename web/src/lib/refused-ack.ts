import { createStore, readLocal, useStore, writeLocal } from './store'

const KEY = 'godwit.refusedAck'

export interface RefusedGroup {
  key: string | null
  calls: number
  last_call_at: string | null
  period: string | null
}

interface Mark {
  at: string | null
  calls: number
  windows?: Readonly<Record<string, number>>
}

export type RefusedAcks = Readonly<Record<string, Mark>>

const idOf = (g: Pick<RefusedGroup, 'key'>): string => g.key ?? '__unknown__'

function isMark(v: unknown): v is Mark {
  if (typeof v !== 'object' || v === null) return false
  const { at, calls, windows = {} } = v as Partial<Record<keyof Mark, unknown>>
  return (at === null || typeof at === 'string') && Number.isFinite(calls) && typeof windows === 'object' && windows !== null && Object.values(windows).every(Number.isFinite)
}

function read(): RefusedAcks {
  try {
    return Object.fromEntries(Object.entries(JSON.parse(readLocal(KEY) ?? '{}') ?? {}).filter((e): e is [string, Mark] => isMark(e[1])))
  } catch {
    return {}
  }
}

const store = createStore<RefusedAcks>(read())
window.addEventListener('storage', (e) => {
  if (e.key === KEY || e.key === null) store.set(read())
})

export const useRefusedAcks = (): RefusedAcks => useStore(store)

const ms = (at: string | null): number => Date.parse(at ?? '')

export function isRefusedAcked(g: RefusedGroup, acks: RefusedAcks): boolean {
  if (!Object.hasOwn(acks, idOf(g))) return false
  const { at, calls, windows = {} } = acks[idOf(g)]
  const last = ms(g.last_call_at)
  const seen = ms(at)
  if (last > seen) return false
  if (last < seen) return true
  if (g.period !== null && Object.hasOwn(windows, g.period)) return g.calls <= windows[g.period]
  return last === seen || g.calls <= calls
}

const join = <T>(a: Readonly<Record<string, T>>, b: Readonly<Record<string, T>>, settle: (x: T, y: T) => T): Record<string, T> => ({
  ...a,
  ...Object.fromEntries(Object.entries(b).map(([name, v]) => [name, Object.hasOwn(a, name) ? settle(a[name], v) : v])),
})

function further(a: Mark, b: Mark): Mark {
  if (ms(a.at) > ms(b.at)) return a
  if (ms(a.at) < ms(b.at)) return b
  return { at: Number.isNaN(ms(a.at)) ? b.at : a.at, calls: Math.max(a.calls, b.calls), windows: join(a.windows ?? {}, b.windows ?? {}, Math.max) }
}

const merge = (a: RefusedAcks, b: RefusedAcks): RefusedAcks => join(a, b, further)

export function ackRefused(groups: readonly RefusedGroup[]): void {
  const seen = Object.fromEntries(groups.map((g) => [idOf(g), { at: g.last_call_at, calls: g.calls, windows: g.period === null ? {} : { [g.period]: g.calls } }]))
  const next = merge(merge(store.get(), read()), seen)
  writeLocal(KEY, JSON.stringify(next))
  store.set(next)
}
