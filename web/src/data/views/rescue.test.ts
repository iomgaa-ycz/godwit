import { describe, expect, test } from 'vitest'
import { createWorld } from '../../mock/contract/world'
import type { CallDetail } from '../types'
import { classifyRescue } from './rescue'

const world = createWorld()
const base = await world.call('100007')
const waitEntry = { stage: 'admission' as const, account: null, seq: 1, start: '2026-12-17T08:00:00Z', duration_ms: 1200 }

describe('classifyRescue', () => {
  test('classifies multi-attempt recovered call with blocked primary and account chain', () => {
    const plan = classifyRescue({
      ...base,
      outcome: 'success',
      segment: 'recovered',
      attempts: 2,
      switches: 1,
      waits: [waitEntry],
      attempt_records: [
        { ...(base.attempt_records ?? [])[0], account: 'glm-spare', status: 429, category: 'transient', next: 'next_candidate' },
        { ...(base.attempt_records ?? [])[0], account: 'glm-main', status: 200, category: null, next: 'answered' },
      ],
    })
    expect(plan.step1).toMatchObject({ kind: 'attempted', account: 'glm-spare', tone: 'warn', detail: { kind: 'blocked', awaitingNext: false } })
    expect(plan.step2).toMatchObject({
      body: { kind: 'counts', attempts: 2, switches: 1, waits: 1 },
      detail: { kind: 'chain', accounts: ['glm-spare', 'glm-main'], omitted: 0, gapIndex: null },
      tone: 'ok',
    })
    expect(plan.step3).toMatchObject({ outcome: 'recovered', running: false, deliveredAccount: 'glm-main', tone: 'ok' })
  })

  test('marks omitted attempts at the exact sequence gap in the account chain', () => {
    const first = { ...(base.attempt_records ?? [])[0], seq: 1, account: 'acct-first', status: 429, category: 'transient' as const, next: 'next_candidate' as const }
    const last = { ...(base.attempt_records ?? [])[0], seq: 65, account: 'acct-last', status: 200, category: null, next: 'answered' as const }
    const plan = classifyRescue({
      ...base,
      outcome: 'success',
      segment: 'recovered',
      attempts: 65,
      switches: 64,
      omitted_attempts: 63,
      attempt_records: [first, last],
    })
    expect(plan.step2.detail).toEqual({
      kind: 'chain',
      accounts: ['acct-first', 'acct-last'],
      omitted: 63,
      gapIndex: 1,
    })

    const singleRetained = classifyRescue({
      ...base,
      outcome: 'exhausted',
      segment: 'not_recovered',
      attempts: 6,
      switches: 5,
      omitted_attempts: 5,
      attempt_records: [first],
    })
    expect(singleRetained.step2.detail).toEqual({
      kind: 'chain',
      accounts: ['acct-first'],
      omitted: 5,
      gapIndex: 1,
    })
  })

  test('never marks ended queued calls as currently queuing', () => {
    const endedCases: Partial<CallDetail>[] = [
      { outcome: 'refused', segment: 'other', code: 'project_full', status: 429, attempts: 0, switches: 0, attempt_records: [], waits: [waitEntry], queued_ms: 1200 },
      { outcome: 'canceled', segment: 'other', code: 'client_canceled', status: 499, attempts: 0, switches: 0, attempt_records: [], waits: [waitEntry], queued_ms: 2500 },
      { outcome: 'exhausted', segment: 'not_recovered', stop: 'deadline', status: 504, attempts: 0, switches: 0, attempt_records: [], waits: [waitEntry], queued_ms: 2000 },
    ]
    for (const patch of endedCases) {
      const plan = classifyRescue({ ...base, ...patch })
      expect(plan.step2.detail).toEqual({ kind: 'endedWhileWaiting' })
      expect(plan.step3.running).toBe(false)
    }
  })

  test('distinguishes running queued vs waiting vs detail_available:false with queued_ms > 0', () => {
    const runningQueued = classifyRescue({
      ...base,
      outcome: null,
      segment: null,
      phase: 'queued',
      detail_available: false,
      attempts: 0,
      switches: 0,
      attempt_records: [],
      waits: [],
      queued_ms: 1500,
    })
    expect(runningQueued.step2.body).toEqual({ kind: 'runningQueued' })
    expect(runningQueued.step2.detail).toEqual({ kind: 'noDetail' })

    const endedNoDetail = classifyRescue({
      ...base,
      outcome: 'canceled',
      segment: 'other',
      detail_available: false,
      attempts: 0,
      switches: 0,
      attempt_records: [],
      waits: [],
      queued_ms: 1500,
      waited_ms: 0,
    })
    expect(endedNoDetail.step2.body).toEqual({ kind: 'endedWaited', waitMs: 1500 })
    expect(endedNoDetail.step2.detail).toEqual({ kind: 'noDetail' })

    const runningWait = classifyRescue({
      ...base,
      outcome: null,
      segment: null,
      phase: 'waiting',
      attempts: 0,
      switches: 0,
      attempt_records: [],
      waits: [{ stage: 'round', account: null, seq: 1, start: '2026-12-17T08:00:00Z', duration_ms: 1000 }],
      waited_ms: 1000,
    })
    expect(runningWait.step2.detail).toEqual({ kind: 'waitingForAccount' })
  })
})
