// The browser session as the console sees it: one small state machine.
// `phase` is what the last answer said (unknown until the first probe), `H`
// whether this tab holds a confirmed session, `e` the session epoch that
// voids late answers, `g` the sign-in generation that voids a late sign-out.
// Nothing here is persisted and nothing reads a cookie: the browser sends it.

import { CancelledError } from '@tanstack/react-query'
import { useSyncExternalStore } from 'react'
import { loadBackend } from './backend'
import type { Capabilities } from './contract'

export type Phase = 'unknown' | 'in' | 'out' | 'faulted'
export type Fault = 'network_error' | 'gateway' | 'banned' | 'insecure_transport' | 'cross_origin' | 'remote_disabled'
export interface Failure {
  code: string
  status: number
}
export interface SessionView {
  phase: Phase
  hasSession: boolean
  epoch: number
  generation: number
  fault: Fault | null
  expired: boolean
  signingOut: boolean
  signOutFailed: boolean
  capabilities: Capabilities | null
}
export type Verdict = { kind: 'pass' } | { kind: 'signin'; next: string | null }
/** A failed check reports `login_not_effective` (401), a refusal's own code (403), or `login_incomplete`. */
export type Confirm = { kind: 'ok' } | { kind: 'stale' } | { kind: 'failed'; code: string }

/** Not a session lifetime: how long a successful answer stands in for a fresh check. */
export const SESSION_RECHECK_MS = 30_000
/** How long a capabilities snapshot stands before navigation or focus refreshes it. */
export const CAPABILITIES_RECHECK_MS = 60_000

const FORBIDDEN = new Set(['banned', 'insecure_transport', 'cross_origin', 'remote_disabled'])

export interface Effects {
  reset(): void
  navigate(here: boolean): void
  capabilities?(answer: Capabilities): void
}

let phase: Phase = 'unknown'
let held = false
let epoch = 0
let generation = 0
let fault: Fault | null = null
let expired = false
let lastOk = 0
let lastCapsAt = 0
let pending: { click: number } | null = null
let signOutFailed = false
let capabilities: Capabilities | null = null
let capsSeq = 0
let appliedCapsSeq = 0
let out: { next: string | null; committed: boolean } | null = null
let inflight: Promise<void> | null = null
let capsInflight: { epoch: number; promise: Promise<void> } | null = null
let effects: Effects = { reset: () => {}, navigate: () => {} }
let view: SessionView | null = null
const listeners = new Set<() => void>()

export const setSessionEffects = (next: Effects): void => {
  effects = next
}

export function sessionSnapshot(): SessionView {
  view ??= { phase, hasSession: held, epoch, generation, fault, expired, signingOut: pending !== null, signOutFailed, capabilities }
  return view
}
const changed = (): void => {
  view = null
  listeners.forEach((l) => l())
}
const subscribe = (l: () => void): (() => void) => {
  listeners.add(l)
  return () => listeners.delete(l)
}
export const useSession = (): SessionView => useSyncExternalStore(subscribe, sessionSnapshot)

function sameCaps(a: Capabilities | null, b: Capabilities | null): boolean {
  if (a === b) return true
  if (!a || !b) return false
  return JSON.stringify(a) === JSON.stringify(b)
}

/** Updates session capabilities from a fresh capabilities answer while signed in. */
export function syncCapabilities(next: Capabilities, seq?: number): void {
  if (!held || phase === 'out') return
  const effectiveSeq = seq ?? ++capsSeq
  if (effectiveSeq < appliedCapsSeq) return
  appliedCapsSeq = effectiveSeq
  if (!next.initialized || !next.authenticated) {
    ended(null)
    effects.navigate(true)
    return
  }
  lastCapsAt = Date.now()
  if (sameCaps(capabilities, next)) return
  capabilities = next
  effects.capabilities?.(next)
  changed()
}

/** Forces an out-of-band refresh of capabilities (e.g. after reload or ledger_unavailable). */
export async function refreshCapabilities(): Promise<void> {
  if (!held || phase === 'out' || pending) return
  if (capsInflight && capsInflight.epoch === epoch) return capsInflight.promise
  const mine = epoch
  const seq = ++capsSeq
  const promise = loadBackend()
    .then((b) => b.capabilities())
    .then(
      (caps) => {
        if (epoch !== mine || seq < appliedCapsSeq) return
        syncCapabilities(caps, seq)
      },
      (error: unknown) => {
        if (epoch !== mine) return
        if (unauthorized(error) && held) {
          ended(null)
          effects.navigate(true)
        } else {
          lastCapsAt = 0
        }
      },
    )
    .finally(() => {
      if (capsInflight?.promise === promise) capsInflight = null
    })
  capsInflight = { epoch: mine, promise }
  return promise
}

const isFailure = (e: unknown): e is Failure =>
  typeof e === 'object' && e !== null && typeof (e as Failure).code === 'string' && typeof (e as Failure).status === 'number'
const unauthorized = (e: unknown): boolean => isFailure(e) && e.status === 401 && e.code === 'unauthorized'
function faultOf(e: unknown): Fault {
  if (!isFailure(e)) return 'network_error'
  if (FORBIDDEN.has(e.code)) return e.code as Fault
  return e.code === 'network_error' ? 'network_error' : 'gateway'
}
/** The reason a sign-in check failed, as the sign-in page words it. */
function loginFailure(e: unknown): string {
  if (unauthorized(e)) return 'login_not_effective'
  return isFailure(e) && FORBIDDEN.has(e.code) ? e.code : 'login_incomplete'
}

/** A late answer: its caller gets this, and a query ends idle with no error and no data. */
export const superseded = (): CancelledError => new CancelledError({ revert: true, silent: true })
export const isSuperseded = (e: unknown): boolean => e instanceof CancelledError && e.revert === true
/** The session epoch: it changes whenever a session starts, ends or is voided, so a request stamped with an older one is stale. */
export const currentEpoch = (): number => epoch
/** The failures a retry or a focus refetch cannot cure. */
export const isPermanent = (e: unknown): boolean => unauthorized(e) || (isFailure(e) && FORBIDDEN.has(e.code))

function succeeded(): void {
  const had = held
  phase = 'in'
  held = true
  fault = null
  expired = false
  lastOk = Date.now()
  if (!had) epoch++
  changed()
}
function beginOut(next: string | null): void {
  phase = 'out'
  held = false
  fault = null
  expired = false
  signOutFailed = false
  capabilities = null
  lastCapsAt = 0
  out = { next, committed: false }
}
function ended(next: string | null): void {
  epoch++
  beginOut(next)
  expired = true
  effects.reset()
  changed()
}

/** The expiry notice is for the sign-in page that follows a session end; leaving that page for any other page drops it. */
export function dismissExpired(): void {
  if (!expired) return
  expired = false
  changed()
}

/** Wraps one ordinary request: a late answer is dropped, a 401 on a held session ends it, any success confirms it. */
export async function trackNormal<T>(send: () => Promise<T>): Promise<T> {
  const mine = epoch
  let value: T
  try {
    value = await send()
  } catch (error) {
    if (epoch !== mine) throw superseded()
    if (unauthorized(error) && held) {
      ended(null)
      effects.navigate(true)
    }
    throw error
  }
  if (epoch !== mine) throw superseded()
  succeeded()
  return value
}

const verdict = (): Verdict => (phase === 'out' ? { kind: 'signin', next: out?.next ?? null } : { kind: 'pass' })

/**
 * The one entry for every probe. `at` is where the user is going (a
 * navigation) or already is. Concurrent callers share one request.
 */
export async function ensureSession(at: string): Promise<Verdict> {
  const now = Date.now()
  if (pending || (phase === 'in' && now - lastOk <= SESSION_RECHECK_MS && now - lastCapsAt <= CAPABILITIES_RECHECK_MS)) return verdict()
  if (!inflight) {
    const mine = epoch
    const seq = ++capsSeq
    inflight = loadBackend()
      .then((b) => b.probeSession())
      .then(
        (caps) => {
          if (epoch !== mine || seq < appliedCapsSeq) return
          appliedCapsSeq = seq
          if (!caps || !caps.initialized || !caps.authenticated) {
            if (held) ended(at)
            else beginOut(at)
            changed()
            return
          }
          capabilities = caps
          lastCapsAt = Date.now()
          effects.capabilities?.(caps)
          succeeded()
        },
        (error: unknown) => {
          if (epoch !== mine) return
          if (unauthorized(error)) {
            if (held) ended(at)
            else beginOut(at)
          } else {
            phase = 'faulted'
            fault = faultOf(error)
          }
          changed()
        },
      )
      .finally(() => {
        inflight = null
      })
  }
  await inflight
  return verdict()
}

/** Where this transition sends the user; `first` is true for the one caller that may navigate by hand. */
export function commitSignIn(): { next: string | null; first: boolean } {
  const first = !!out && !out.committed
  if (out) out.committed = true
  return { next: out?.next ?? null, first }
}

export async function confirmLogin(): Promise<Confirm> {
  const mine = epoch
  const seq = ++capsSeq
  let caps: Capabilities
  try {
    caps = await (await loadBackend()).confirmSession()
  } catch (error) {
    if (epoch !== mine) return { kind: 'stale' }
    return { kind: 'failed', code: loginFailure(error) }
  }
  if (epoch !== mine) return { kind: 'stale' }
  if (!caps || !caps.initialized || !caps.authenticated) {
    return { kind: 'failed', code: 'login_not_effective' }
  }
  appliedCapsSeq = Math.max(appliedCapsSeq, seq)
  capabilities = caps
  lastCapsAt = Date.now()
  effects.capabilities?.(caps)
  generation++
  phase = 'in'
  held = true
  fault = null
  expired = false
  signOutFailed = false
  lastOk = Date.now()
  epoch++
  out = null
  changed()
  return { kind: 'ok' }
}

/** Sign out: the click voids everything in flight; only the answer decides whether the session is gone. */
export async function signOut(): Promise<void> {
  if (pending) return
  const click = generation
  pending = { click }
  signOutFailed = false
  epoch++
  changed()
  try {
    await (await loadBackend()).signOut()
  } catch {
    pending = null
    signOutFailed = generation === click
    changed()
    return
  }
  pending = null
  if (generation !== click) return changed()
  const wasOut = phase === 'out'
  if (!wasOut) {
    beginOut(null)
    effects.reset()
  }
  epoch++
  changed()
  if (!wasOut) effects.navigate(false)
}
