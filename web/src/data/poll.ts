// Polling, the ban hold and the poll generation.
//
// The scheduler runs one timer and at most one request per query key, and the
// next one is armed only after the last one ended. It sends nothing while the
// page is hidden, the session is not signed in, or a ban holds. A ban (403
// banned, insecure_transport, cross_origin, remote_disabled on an ordinary
// request of the current session) sets `hold`; every read then stays home,
// including retries Query had already queued, until the user retries, a probe
// or a user-started write goes through, or the session changes. `generation`
// counts holds and recoveries so an answer sent before one cannot undo it.

import type { QueryClient, QueryKey } from '@tanstack/react-query'
import { BAN_CODES, failureCode } from './errors'
import { refreshAll } from './refresh'
import { currentEpoch, sessionSnapshot, superseded } from './session'

export interface Hold {
  code: string
  epoch: number
}

let hold: Hold | null = null
let generation = 0
let boundClient: QueryClient | null = null
const holdListeners = new Set<() => void>()

export const bindClient = (client: QueryClient): void => {
  boundClient = client
}
export const pollGeneration = (): number => generation

/** The ban in force. A hold from an older session is gone with that session. */
export function activeHold(): Hold | null {
  if (hold && hold.epoch !== currentEpoch()) {
    hold = null
    notifyHold()
  }
  return hold
}
/** The ban in force, read without any side effect (for rendering). */
export const peekHold = (): Hold | null => (hold && hold.epoch === currentEpoch() ? hold : null)
const recoveredWrites = new WeakSet<object>()
/** True when this write's own answer started the recovery, so every mounted query was read again after the write applied. A recovery started by anything else says nothing about a write still in flight. */
export const recoveredBy = (answer: unknown): boolean => typeof answer === 'object' && answer !== null && recoveredWrites.has(answer)
const notifyHold = (): void => holdListeners.forEach((l) => l())
export const subscribeHold = (l: () => void): (() => void) => {
  holdListeners.add(l)
  return () => holdListeners.delete(l)
}

/** What a request remembers of the world it was sent into. */
export interface Stamp {
  epoch: number
  generation: number
  held: boolean
  /** True when a session was held at send time: only then does a later change of epoch make the answer stale. */
  inSession: boolean
}
export const stamp = (): Stamp => ({ epoch: currentEpoch(), generation, held: activeHold() !== null, inSession: sessionSnapshot().hasSession })
const current = (s: Stamp): boolean => (!s.inSession || s.epoch === currentEpoch()) && s.generation === generation

function enterHold(code: string): void {
  hold = { code, epoch: currentEpoch() }
  generation++
  notifyHold()
}

/** Lift the hold, count the recovery, and let every mounted query read again (cancelled first, then invalidated). */
export function recover(): Promise<void> {
  const had = hold !== null
  hold = null
  generation++
  if (had) notifyHold()
  return boundClient ? refreshAll(boundClient) : Promise.resolve()
}

/** The user's retry in a block or on the banner. */
export const retryHold = recover

const isBan = (e: unknown): boolean => BAN_CODES.has(failureCode(e))
const isUnauthorized = (e: unknown): boolean => failureCode(e) === 'unauthorized'

/** A read's outcome: an answer from before a hold or a recovery is dropped, a ban in the current world starts a hold. */
export async function settleRead<T>(s: Stamp, read: Promise<T>): Promise<T> {
  let value: T
  try {
    value = await read
  } catch (error) {
    const live = current(s)
    if (isBan(error) && live && !hold) enterHold(failureCode(error))
    if (!live && !isUnauthorized(error)) throw superseded()
    throw error
  }
  if (!current(s)) throw superseded()
  return value
}

/** A write's answer is always the caller's. A ban still holds; a success sent during a hold lifts it. */
export async function settleWrite<T>(s: Stamp, write: Promise<T>): Promise<T> {
  let value: T
  try {
    value = await write
  } catch (error) {
    if (isBan(error) && current(s) && !hold) enterHold(failureCode(error))
    throw error
  }
  if (s.held && current(s) && hold) {
    if (typeof value === 'object' && value !== null) recoveredWrites.add(value)
    void recover()
  }
  return value
}

/** A probe that really went out and succeeded lifts the hold it was not sent under. */
export async function settleProbe<T>(s: Stamp, probe: Promise<T>): Promise<T> {
  const value = await probe
  if (hold && current(s)) void recover()
  return value
}

export type Run = (key: QueryKey) => Promise<unknown>

export interface Poller {
  /** Poll `key` every `ms` (the shortest of those asked for) until the returned stop is called. */
  start(key: QueryKey, ms: number): () => void
}

const keyId = (key: QueryKey): string => JSON.stringify(key)

/** A scheduler over a `run(key)` that reads one query. */
export function createPoller(run: Run): Poller {
  interface Entry {
    key: QueryKey
    asks: Map<symbol, number>
    timer: ReturnType<typeof setTimeout> | null
    running: boolean
  }
  const entries = new Map<string, Entry>()
  const arm = (id: string): void => {
    const entry = entries.get(id)
    if (!entry || entry.timer !== null || entry.running) return
    const ms = Math.min(...entry.asks.values())
    entry.timer = setTimeout(() => {
      entry.timer = null
      void tick(id)
    }, ms)
  }
  const tick = async (id: string): Promise<void> => {
    const entry = entries.get(id)
    if (!entry) return
    if (document.visibilityState === 'visible' && sessionSnapshot().phase === 'in' && !activeHold()) {
      entry.running = true
      try {
        await run(entry.key)
      } catch {
        // A failed read is the query's own state; the next tick reads again.
      } finally {
        entry.running = false
      }
    }
    arm(id)
  }
  return {
    start(key, ms) {
      const id = keyId(key)
      const me = Symbol(id)
      let entry = entries.get(id)
      if (!entry) {
        entry = { key, asks: new Map(), timer: null, running: false }
        entries.set(id, entry)
      }
      const had = entry.asks.size > 0
      const before = had ? Math.min(...entry.asks.values()) : Infinity
      entry.asks.set(me, ms)
      if (entry.timer !== null && ms < before) {
        clearTimeout(entry.timer)
        entry.timer = null
      }
      arm(id)
      return () => {
        const e = entries.get(id)
        if (!e) return
        e.asks.delete(me)
        if (e.asks.size === 0) {
          if (e.timer !== null) clearTimeout(e.timer)
          entries.delete(id)
        } else if (e.timer !== null) {
          clearTimeout(e.timer)
          e.timer = null
          arm(id)
        }
      }
    },
  }
}

const pollers = new WeakMap<QueryClient, Poller>()

/** The production poller of a client: it reads exactly the registered key's active query, nothing that merely shares its prefix. */
export function pollerFor(client: QueryClient): Poller {
  let poller = pollers.get(client)
  if (!poller) {
    poller = createPoller((key) => client.refetchQueries({ queryKey: key, exact: true, type: 'active' }))
    pollers.set(client, poller)
  }
  return poller
}
