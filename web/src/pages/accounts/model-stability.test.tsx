import '../../i18n'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { TooltipProvider } from '../../components/ui/tooltip'
import type { PoolEvent, WireAccount, WireCallsStats } from '../../data'
import { buildModelCoverages, computeModelHours, ModelStabilityStrip } from './ModelStabilityStrip'

afterEach(cleanup)

const FROM = '2026-12-26T00:00:00.000000Z'
const TO = '2026-12-27T00:00:00.000000Z'
const WIN = { from: FROM, to: TO, requested_from: null }
const HOUR_MS = 3_600_000

const acct = (id: string, models: string[], over: Partial<WireAccount> = {}): WireAccount =>
  ({
    id,
    preset: 'glm-coding',
    adapter: 'openai-compat',
    models,
    configured_models: models,
    auto_models: false,
    discovery: null,
    state: 'normal',
    state_reason: null,
    recovers_at: null,
    cooldown_until: null,
    needs_person: false,
    credential_locked: false,
    callable: true,
    can_restore_quota: false,
    admission: { active: 0, queued: 0 },
    limits: { max_concurrency: 4, max_rpm: 60 },
    weight: 10,
    priority: 1,
    proxy_set: false,
    quota: null,
    ...over,
  }) as WireAccount

test('buildModelCoverages includes secondary-only models and aggregates ALL accounts serving each model (not just primary group)', () => {
  const accounts = [
    acct('a1', ['m2'], { state: 'cooling', callable: false }),
    acct('b1', ['m1', 'm2'], { state: 'normal', callable: true }),
  ]
  const cov = buildModelCoverages(accounts, ['m1', 'm2'])
  expect(cov.map((c) => [c.display, c.callable, c.accounts.map((a) => a.id)])).toEqual([
    ['m1', 1, ['b1']],
    ['m2', 1, ['a1', 'b1']],
  ])
})

test('multi-model healthy account prevents false full-model cooldown/breaker outage on secondary model', () => {
  const accounts = [
    acct('a1', ['m2'], { state: 'cooling', callable: false }),
    acct('b1', ['m1', 'm2'], { state: 'normal', callable: true }),
  ]
  const events: PoolEvent[] = [
    {
      id: 'ev-rate_limited-1700000000000-00000000000000000000000000000001',
      kind: 'rate_limited',
      started_at: FROM,
      ended_at: TO,
      recovers_at: null,
      accounts: ['a1'],
      models: ['m2'],
      policies: ['standard'],
      account_spans: [{ account: 'a1', channel: 'cooldown', started_at: FROM, ended_at: TO }],
      affected_calls: 2,
      projects: [],
      recovery: 'over',
    },
  ]
  const stats = {
    window: { ...WIN, period: 'last:24h', clipped: false },
    bucket_ms: HOUR_MS,
    groups: [
      {
        key: 'M2',
        buckets: [{ from: FROM, to: '2026-12-26T01:00:00.000000Z', calls: 5, segments: { first_try: 5, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 } }],
      },
    ],
  } as unknown as Pick<WireCallsStats, 'window' | 'bucket_ms' | 'groups'>

  const hours = computeModelHours(accounts, events, WIN, stats, undefined, 'm2')
  expect(hours.some((h) => h.state === 'cooldown' || h.state === 'breaker')).toBe(false)
  expect(hours[0].state).toBe('active')
  expect(hours[0].shade).toBeGreaterThan(0)
})

test('refused-only hours are subtracted and stay idle instead of green, and case-insensitive model keys match', () => {
  const accounts = [acct('a1', ['GLM-5.3'])]
  const stats = {
    window: { ...WIN, period: 'last:24h', clipped: false },
    bucket_ms: HOUR_MS,
    groups: [
      {
        key: 'glm-5.3',
        buckets: [{ from: FROM, to: '2026-12-26T01:00:00.000000Z', calls: 12, segments: { first_try: 0, recovered: 0, not_recovered: 0, other: 12, undetermined: 0 } }],
      },
    ],
  } as unknown as Pick<WireCallsStats, 'window' | 'bucket_ms' | 'groups'>
  const refused = {
    groups: [
      {
        key: 'GLM-5.3',
        buckets: [{ from: FROM, to: '2026-12-26T01:00:00.000000Z', calls: 12, segments: { first_try: 0, recovered: 0, not_recovered: 0, other: 12, undetermined: 0 } }],
      },
    ],
  } as unknown as Pick<WireCallsStats, 'groups'>

  const hours = computeModelHours(accounts, [], WIN, stats, refused, 'glm-5.3')
  expect(hours[0].state).toBe('idle')
  expect(hours[0].shade).toBe(0)
})

test('missing modelStats renders quiet cells rather than falsely claiming zero-call idle', () => {
  const accounts = [acct('a1', ['glm-5.3'])]
  const hours = computeModelHours(accounts, [], WIN, undefined, undefined, 'glm-5.3')
  expect(hours.every((h) => h.state === 'quiet')).toBe(true)

  render(
    <TooltipProvider>
      <ModelStabilityStrip accounts={accounts} order={['glm-5.3']} down={new Set()} events={[]} window={WIN} modelStats={undefined} onSelectModel={vi.fn()} />
    </TooltipProvider>,
  )
  expect(screen.getByText('glm-5.3')).toBeTruthy()
  expect(document.querySelectorAll('.band__hour--quiet')).toHaveLength(24)
})

test('when events are expected but unread/failed, hours render quiet rather than falsely normal/active', () => {
  const accounts = [acct('a1', ['glm-5.3'])]
  const stats = {
    window: { ...WIN, period: 'last:24h', clipped: false },
    bucket_ms: HOUR_MS,
    groups: [
      {
        key: 'glm-5.3',
        buckets: [{ from: FROM, to: '2026-12-26T01:00:00.000000Z', calls: 15, segments: { first_try: 15, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 } }],
      },
    ],
  } as unknown as Pick<WireCallsStats, 'window' | 'bucket_ms' | 'groups'>

  const hours = computeModelHours(accounts, undefined, WIN, stats, undefined, 'glm-5.3', true)
  expect(hours.every((h) => h.state === 'quiet')).toBe(true)
})
