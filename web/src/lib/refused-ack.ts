import { createStore, readLocal, useStore, writeLocal } from './store'

const KEY = 'godwit.refusedAck'

/** The refused calls of one key, as the statistics of a window count them; `key` is null for calls no key could be identified for. */
export interface RefusedGroup {
  key: string | null
  calls: number
  /** When the latest of them ended. */
  last_call_at: string | null
  /** The period they were counted over, as the answer names it; null for a hand-made span. */
  period: string | null
}

/** How far the refused calls of one key were seen: the latest of them, the most there were, and how many each period counted. An older mark has no `windows`. */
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

/** The marks this browser keeps; anything else under the key reads as none. */
function read(): RefusedAcks {
  try {
    return Object.fromEntries(Object.entries(JSON.parse(readLocal(KEY) ?? '{}') ?? {}).filter((e): e is [string, Mark] => isMark(e[1])))
  } catch {
    return {}
  }
}

const store = createStore<RefusedAcks>(read())
/** Another tab marked some, or cleared the storage. */
window.addEventListener('storage', (e) => {
  if (e.key === KEY || e.key === null) store.set(read())
})

export const useRefusedAcks = (): RefusedAcks => useStore(store)

/** A moment in milliseconds. A missing one is not a number: neither before nor after any other. */
const ms = (at: string | null): number => Date.parse(at ?? '')

/**
 * Whether every refused call of a key was seen: none ended after the mark, and
 * at the very moment of the mark there are no more of them than the same period
 * had. Two periods count different calls up to one moment, so for a period the
 * mark does not name the moment alone says it. Where either moment is missing
 * the count does.
 */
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

/** Both records; `settle` makes one value of the two for a name that is in both. */
const join = <T>(a: Readonly<Record<string, T>>, b: Readonly<Record<string, T>>, settle: (x: T, y: T) => T): Record<string, T> => ({
  ...a,
  ...Object.fromEntries(Object.entries(b).map(([name, v]) => [name, Object.hasOwn(a, name) ? settle(a[name], v) : v])),
})

/** Of two marks for one key the later one. At the same moment, or where a moment is missing, both in one: the moment there is and the higher counts. So no mark is ever lowered. */
function further(a: Mark, b: Mark): Mark {
  if (ms(a.at) > ms(b.at)) return a
  if (ms(a.at) < ms(b.at)) return b
  return { at: Number.isNaN(ms(a.at)) ? b.at : a.at, calls: Math.max(a.calls, b.calls), windows: join(a.windows ?? {}, b.windows ?? {}, Math.max) }
}

const merge = (a: RefusedAcks, b: RefusedAcks): RefusedAcks => join(a, b, further)

/**
 * Marks the refused calls of these keys as seen in this browser; a later one
 * brings its key back. A mark that reaches further stays: a shorter window
 * counts fewer calls up to the same moment, and a storage that is full still
 * gives the marks it had before.
 */
export function ackRefused(groups: readonly RefusedGroup[]): void {
  const seen = Object.fromEntries(groups.map((g) => [idOf(g), { at: g.last_call_at, calls: g.calls, windows: g.period === null ? {} : { [g.period]: g.calls } }]))
  const next = merge(merge(store.get(), read()), seen)
  writeLocal(KEY, JSON.stringify(next))
  store.set(next)
}
