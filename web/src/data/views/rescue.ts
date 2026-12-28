import type { CallAttemptRecord, CallDetail, CallRow } from '../types'

export type RescueOutcome = 'first_try' | 'recovered' | 'undetermined' | 'not_recovered' | 'refused' | 'other' | 'running'
export type RescueTone = 'ok' | 'warn' | 'bad' | 'neutral'
export type RescuePhase = 'queued' | 'waiting' | 'attempting'

/** A call's outcome as one key: the five segments, `refused` for the one ending that has a count of its own, `running` while it runs. */
export function callOutcomeKey(c: Pick<CallRow, 'segment' | 'outcome'>): RescueOutcome {
  if (c.segment === null) return 'running'
  if (c.segment === 'other' && c.outcome === 'refused') return 'refused'
  return c.segment
}

const WHY_OF_OUTCOME = new Set(['request_rejected', 'result_invalid', 'deadline_exceeded', 'stalled', 'internal_error', 'canceled'])
const WHY_OF_STOP: Record<string, string> = {
  failure_limit: 'retry_exhausted',
  retry_budget: 'retry_exhausted',
  round_limit: 'retry_exhausted',
  admission_full: 'no_sources',
  adapter_full: 'no_sources',
  no_candidates: 'no_sources',
  wait_too_long: 'no_sources',
  deadline: 'deadline_exceeded',
  stalled: 'stalled',
}

/** Why a call was not recovered, from the record's own words: its reason first, then its outcome, then the stop it names. */
export function callWhyKey(c: Pick<CallRow, 'outcome' | 'reason' | 'stop'>): string | null {
  if (c.reason) return c.reason
  if (c.outcome && WHY_OF_OUTCOME.has(c.outcome)) return c.outcome
  return (c.stop && WHY_OF_STOP[c.stop]) || null
}

export type RescueStep1 =
  | {
      kind: 'attempted'
      account: string | null
      model: string | null
      detail:
        | { kind: 'blocked'; category: string | null; status: number | null; awaitingNext: boolean }
        | { kind: 'delivered' }
        | { kind: 'awaitingResponse' }
        | { kind: 'notCompleted'; why: string | null; category: string | null; outcome: RescueOutcome }
      tone: RescueTone
    }
  | {
      kind: 'sentNoDetail'
      model: string | null
      tone: RescueTone
    }
  | {
      kind: 'intake'
      model: string | null
      running: boolean
      why: string | null
      outcome: RescueOutcome
      tone: RescueTone
    }

export type RescueStep2 = {
  body:
    | { kind: 'none' }
    | { kind: 'counts'; attempts: number; switches: number; waits: number }
    | { kind: 'runningQueued' }
    | { kind: 'runningWaiting' }
    | { kind: 'endedWaited'; waitMs: number }
  detail:
    | { kind: 'chain'; accounts: readonly (string | null)[]; omitted: number; gapIndex: number | null }
    | { kind: 'noDetail' }
    | { kind: 'waitingInQueue' }
    | { kind: 'waitingForAccount' }
    | { kind: 'endedWhileWaiting' }
    | { kind: 'notRouted'; running: boolean }
    | { kind: 'singlePath' }
  tone: RescueTone
}

export type RescueStep3 = {
  outcome: RescueOutcome
  running: boolean
  phase: RescuePhase | null
  deliveredAccount: string | null
  why: string | null
  durationMs: number
  status: number | null
  tone: RescueTone
}

export interface RescuePlan {
  step1: RescueStep1
  step2: RescueStep2
  step3: RescueStep3
}

const KNOWN_PHASES: ReadonlySet<string> = new Set<RescuePhase>(['queued', 'waiting', 'attempting'])

function asPhase(phase: string | null | undefined): RescuePhase | null {
  return phase && KNOWN_PHASES.has(phase) ? (phase as RescuePhase) : null
}

function isDelivered(outcome: RescueOutcome): boolean {
  return outcome === 'first_try' || outcome === 'recovered'
}

/**
 * Pure 3-step lifecycle projection for a call record (first route/intake,
 * automatic gateway handling, final/current state). Keeps every running,
 * ended, queued, refused, and `detail_available: false` case exhaustively
 * typed and free of presentation concerns.
 */
export function classifyRescue(call: CallDetail): RescuePlan {
  const attempts: readonly CallAttemptRecord[] = call.attempt_records ?? []
  const first = attempts[0]
  const last = attempts.at(-1)
  const waitCount = (call.waits?.length ?? 0) + (call.omitted_waits ?? 0)
  const switchedCount = call.switches ?? Math.max(0, new Set(attempts.map((a) => a.account).filter(Boolean)).size - 1)
  const outcome = callOutcomeKey(call)
  const running = outcome === 'running'
  const delivered = isDelivered(outcome)
  const why = callWhyKey(call)
  const phase = asPhase(call.phase)
  const firstFailed = first !== undefined && (first.category !== null || first.next !== null || (first.status !== null && first.status >= 400))

  let step1: RescueStep1
  if (first) {
    let detail: Extract<RescueStep1, { kind: 'attempted' }>['detail']
    if (attempts.length > 1) {
      detail = { kind: 'blocked', category: first.category, status: first.status, awaitingNext: false }
    } else if (delivered) {
      detail = { kind: 'delivered' }
    } else if (running) {
      detail = firstFailed
        ? { kind: 'blocked', category: first.category, status: first.status, awaitingNext: true }
        : { kind: 'awaitingResponse' }
    } else {
      detail = { kind: 'notCompleted', why, category: first.category, outcome }
    }
    const tone: RescueTone =
      attempts.length > 1 || (running && firstFailed) ? 'warn' : delivered ? 'ok' : outcome === 'not_recovered' ? 'bad' : 'neutral'
    step1 = { kind: 'attempted', account: first.account, model: call.model, detail, tone }
  } else if (call.detail_available === false && call.attempts > 0) {
    step1 = { kind: 'sentNoDetail', model: call.model, tone: delivered ? 'ok' : outcome === 'not_recovered' ? 'bad' : 'neutral' }
  } else {
    step1 = { kind: 'intake', model: call.model, running, why, outcome, tone: outcome === 'not_recovered' ? 'bad' : 'neutral' }
  }

  const waitMs = call.queued_ms + call.waited_ms
  const hadWait = waitCount > 0 || waitMs > 0
  const hadHandling = call.attempts > 1 || switchedCount > 0 || hadWait
  const hasCounts = call.attempts > 0 || switchedCount > 0 || waitCount > 0

  let step2Body: RescueStep2['body']
  if (!hadHandling) {
    step2Body = { kind: 'none' }
  } else if (hasCounts) {
    step2Body = { kind: 'counts', attempts: call.attempts, switches: switchedCount, waits: waitCount }
  } else if (running) {
    step2Body = phase === 'queued' ? { kind: 'runningQueued' } : { kind: 'runningWaiting' }
  } else {
    step2Body = { kind: 'endedWaited', waitMs }
  }

  const omittedAttempts = call.omitted_attempts ?? 0
  let step2Detail: RescueStep2['detail']
  if (attempts.length > 1 || (attempts.length === 1 && omittedAttempts > 0)) {
    let gapIndex: number | null = null
    if (omittedAttempts > 0) {
      for (let i = 1; i < attempts.length; i++) {
        if (attempts[i].seq > attempts[i - 1].seq + 1) {
          gapIndex = i
          break
        }
      }
      if (gapIndex === null) {
        gapIndex = attempts.length > 1 ? Math.ceil(attempts.length / 2) : attempts.length
      }
    }
    step2Detail = { kind: 'chain', accounts: attempts.map((a) => a.account), omitted: omittedAttempts, gapIndex }
  } else if (call.detail_available === false && hadHandling) {
    step2Detail = { kind: 'noDetail' }
  } else if (call.attempts === 0 && hadWait) {
    step2Detail = running ? (phase === 'queued' ? { kind: 'waitingInQueue' } : { kind: 'waitingForAccount' }) : { kind: 'endedWhileWaiting' }
  } else if (call.attempts === 0) {
    step2Detail = { kind: 'notRouted', running }
  } else {
    step2Detail = { kind: 'singlePath' }
  }

  const step2: RescueStep2 = {
    body: step2Body,
    detail: step2Detail,
    tone: (switchedCount > 0 || waitCount > 0) && delivered ? 'ok' : 'neutral',
  }

  const step3: RescueStep3 = {
    outcome,
    running,
    phase,
    deliveredAccount: delivered ? (last?.account ?? null) : null,
    why,
    durationMs: call.duration_ms,
    status: call.status,
    tone: delivered ? 'ok' : outcome === 'not_recovered' ? 'bad' : 'neutral',
  }

  return { step1, step2, step3 }
}
