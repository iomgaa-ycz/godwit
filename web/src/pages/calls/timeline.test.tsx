import '../../i18n'
import { fireEvent, screen, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallDetail } from '../../data/api'
import { liveNow } from '../../data/clock'
import type { CallAttemptRecord, CallPathItem } from '../../data/contract'
import { callAnswer } from '../../mock/contract/calls'
import { leaveApp, main, mountApp, settled } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const at = '2026-12-16T01:00:00.000000000Z'
type Attempt = Extract<CallPathItem, { kind: 'attempt' }>
const att = (over: Partial<Attempt> = {}): Attempt => ({ kind: 'attempt', from: at, to: at, account: 'acct-1', model: 'glm-5.3', count: 1, status: 504, category: null, marks: [], effect: null, next: null, ...over })
const failed = (over: Partial<Attempt> = {}): Attempt => att({ category: 'transient', next: 'next_candidate', ...over })
const wait: CallPathItem = { kind: 'wait', stage: 'admission', account: null, start: at, duration_ms: 40 }
const skip: CallPathItem = { kind: 'skip', round: 1, reason: 'cooling', cause: null, until: null, count: 2, accounts: ['acct-2', 'acct-3'] }

const open = async (over: Partial<CallDetail>) => {
  const length = over.started_at && over.ended_at ? { duration_ms: Date.parse(over.ended_at) - Date.parse(over.started_at) } : {}
  await mountApp('/calls/100007', { call: async () => ({ ...callAnswer('100007'), detail_available: true, ...length, ...over }) })
  await settled()
}
const rows = () => [...main().querySelectorAll('.calls-tl > li')]
/** The kind of dot a row has on the rail, by the name of its look. */
const node = (row: Element) => row.querySelector('.calls-tl__node')?.className.split('--').at(-1)
const failures = () => rows().filter((r) => ['failed', 'final'].includes(node(r) ?? ''))

test('a call that was not recovered marks its last failed attempt red with the word, the earlier ones amber with the word, and the hand-back row red', async () => {
  await open({ segment: 'not_recovered', outcome: 'internal_error', attempt_path: [failed(), wait, failed(), skip], omitted_attempts: 0 })
  const failedRows = failures()
  expect(failedRows).toHaveLength(2)
  expect(failedRows.map((r) => r.querySelector('.badge')?.className)).toEqual(['badge badge--amber', 'badge badge--red'])
  expect(failedRows.map((r) => r.querySelector('.badge')?.textContent)).toEqual(['504临时错误', '504临时错误'])
  expect(failedRows.map((r) => r.querySelector('.calls-tl__last')?.textContent)).toEqual([undefined, '最后一次失败'])
  expect(failedRows.map(node)).toEqual(['failed', 'final'])
  expect(failedRows[0].querySelector('.calls-tl__rail')?.getAttribute('aria-hidden')).toBe('true')
  const end = main().querySelector('.calls-tl__end')
  expect(end?.classList.contains('calls-tl__end--bad')).toBe(true)
  expect(end?.textContent).toContain('交回调用方')
  expect(rows().at(-1)).toBe(end)
})

test('a call that was recovered has amber failures only, and its hand-back row is not red', async () => {
  await open({ segment: 'recovered', outcome: 'success', attempt_path: [failed(), att({ status: 200, next: 'answered' })], omitted_attempts: 0 })
  expect(failures()).toHaveLength(1)
  expect(main().querySelector('.calls-tl__last')).toBeNull()
  expect(rows().map(node)).toEqual(['failed', 'answered', 'good'])
  expect(main().querySelector('.calls-tl .badge--red')).toBeNull()
  expect(main().querySelector('.calls-tl__end')?.classList.contains('calls-tl__end--bad')).toBe(false)
})

test('waits, skips and attempts that did not fail carry no failure colour or word', async () => {
  await open({ segment: 'first_try', outcome: 'success', attempt_path: [wait, skip, att({ status: 200, next: 'answered' })], omitted_attempts: 0 })
  expect(main().querySelector('.calls-tl__last, .calls-tl .badge--amber, .calls-tl .badge--red')).toBeNull()
  expect(rows().map(node)).toEqual(['queue', 'skip', 'answered', 'good'])
})

test('a call that is still running has no hand-back row', async () => {
  await open({ segment: null, outcome: null, ended_at: null, attempt_path: [failed(), att()], omitted_attempts: 0 })
  expect(main().querySelector('.calls-tl__end')).toBeNull()
  expect(main().querySelector('.calls-tl__last')).toBeNull()
  expect(rows().map(node)).toEqual(['failed', 'live'])
  expect(rows()[1].querySelector('.badge')?.textContent).toBe('在等它回答')
})

test('when attempts were left out and the last kept one did not fail, no attempt is called the last failure', async () => {
  await open({ segment: 'not_recovered', outcome: 'internal_error', attempt_path: [failed(), att()], omitted_attempts: 4 })
  expect(failures().map(node)).toEqual(['failed'])
  expect(failures()[0].querySelector('.calls-tl__last')).toBeNull()
  expect(main().querySelector('.calls-tl__end--bad')).not.toBeNull()
})

test('a call with no detail still shows when it was handed back, and says the path is not kept', async () => {
  await open({ segment: 'not_recovered', outcome: 'internal_error', detail_available: false, attempt_path: null })
  expect(main().querySelectorAll('.calls-tl > li')).toHaveLength(1)
  expect(main().querySelector('.calls-tl__end--bad')?.textContent).toContain('交回调用方')
  expect(main().textContent).toContain('过程明细不可得')
})

test('the call of the development ledger that was not recovered ends on its failed attempt, and that attempt is the last failure', async () => {
  await mountApp('/calls/100007')
  await settled()
  const failedRows = failures()
  expect(failedRows.length).toBeGreaterThan(1)
  expect(failedRows.at(-1)?.querySelector('.calls-tl__last')?.textContent).toBe('最后一次失败')
  expect(failedRows.filter((r) => r.querySelector('.calls-tl__last'))).toHaveLength(1)
  expect(rows().at(-2)).toBe(failedRows.at(-1))
})

const T0 = Date.parse(at)
const clock = (ms: number): string => new Date(T0 + ms).toISOString()
const sample = callAnswer('100007').attempt_records?.[0] as CallAttemptRecord
const record = (seq: number, ms: number, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => ({ ...sample, seq, round: seq, account: 'acct-1', model: 'glm-5.3', status: 504, category: 'transient', marks: [], start: clock(ms), end: 'failure', next: 'new_round', first_event_ms: null, generation_ms: 0, error: null, ...over })
const pause = (ms: number, duration_ms: number): CallPathItem => ({ kind: 'wait', stage: 'round', account: null, start: clock(ms), duration_ms })
const opener = (row: Element): HTMLElement => within(row as HTMLElement).getByRole('button', { name: /^展开第/ })

test('a call with one attempt opens on it; with several each row opens by itself and closes again', async () => {
  await open({ segment: 'first_try', outcome: 'success', started_at: clock(0), ended_at: clock(900), attempt_path: [att({ from: clock(0), status: null, next: 'answered' })], attempt_records: [record(1, 0, { status: null, category: null, end: 'success', next: 'answered', first_event_ms: 300, generation_ms: 500 })] })
  expect(opener(rows()[0]).getAttribute('aria-expanded')).toBe('true')
  await leaveApp()
  await open({ segment: 'recovered', outcome: 'success', started_at: clock(0), ended_at: clock(5_000), attempt_path: [failed({ from: clock(0) }), att({ from: clock(2_000), account: 'acct-2', status: null, next: 'answered' })], attempt_records: [record(1, 0, { round: 1 }), record(2, 2_000, { round: 1, account: 'acct-2', status: null, category: null, end: 'success', next: 'answered', first_event_ms: 300, generation_ms: 500 })] })
  expect(rows().slice(0, 2).map((r) => opener(r).getAttribute('aria-expanded'))).toEqual(['false', 'false'])
  fireEvent.click(opener(rows()[0]))
  expect(rows().slice(0, 2).map((r) => opener(r).getAttribute('aria-expanded'))).toEqual(['true', 'false'])
  expect(document.getElementById(opener(rows()[0]).getAttribute('aria-controls') ?? '')?.closest('li')).toBe(rows()[0])
  fireEvent.click(rows()[0].querySelector('.calls-tl__result') as HTMLElement)
  expect(opener(rows()[0]).getAttribute('aria-expanded')).toBe('false')
})

test('an opened attempt tells where its time went, what it used, who served it, and the error text as plain text', async () => {
  const usage = { input_tokens: { value: 591, unit: 'token', source: 'measured' }, output_tokens: { value: 0, unit: 'token', source: 'measured' } } as CallAttemptRecord['usage']
  const error = '{"error":{"message":"<b>overloaded</b>"}}'
  await open({ segment: 'not_recovered', outcome: 'exhausted', started_at: clock(0), ended_at: clock(2_000), attempt_path: [failed({ from: clock(0), next: 'ended' })], attempt_records: [record(1, 0, { admission_wait_ms: 1_200, first_event_ms: 640, generation_ms: 0, usage, upstream_model: 'glm-5.3-upstream', adapter: 'openai-compat', request_id: 'req-1', marks: [], probe: true, error, next: 'ended' })] })
  const facts = Object.fromEntries([...main().querySelectorAll('.calls-kv > div')].map((el) => [el.querySelector('dt')?.textContent, el.querySelector('dd')?.textContent]))
  expect(facts).toMatchObject({ 各段用时: '排队 1.2 秒 · 回答 640 ms', 这一次的用量: '591 → 0', 上游模型: 'glm-5.3-upstream', 适配器: 'openai-compat', '上游请求 ID': 'req-1', 标记: '熔断后的试探' })
  const text = main().querySelector('.calls-tl .calls-pre')
  expect(JSON.parse(text?.textContent ?? '')).toEqual(JSON.parse(error))
  expect(text?.querySelector('b')).toBeNull()
})

const long: Partial<CallDetail> = {
  segment: 'recovered', outcome: 'success', started_at: clock(0), ended_at: clock(1_205_000),
  attempt_path: [failed({ from: clock(0), next: 'new_round' }), pause(1_000, 1_200_000), att({ from: clock(1_201_000), account: 'acct-2', status: null, next: 'answered' })],
  attempt_records: [record(1, 0), record(2, 1_201_000, { account: 'acct-2', status: null, category: null, end: 'success', next: 'answered', first_event_ms: 1_000, generation_ms: 3_000 })],
}
const px = (el: Element, side: 'left' | 'width') => Number.parseFloat((el as HTMLElement).style[side])
const widths = () => [...main().querySelectorAll('.calls-tl .tbar')].map((el) => px(el, 'width'))

test('a very long wait is folded and says so on the axis, and one button shows the true scale and goes back', async () => {
  await open(long)
  expect([...main().querySelectorAll('.calls-tl .tgap__pill')].map((el) => [el.textContent, el.classList.contains('is-folded')])).toEqual([['20 分钟（轴已折叠）', true]])
  const folded = widths()
  fireEvent.click(screen.getByRole('button', { name: '按真实比例展开' }))
  expect([...main().querySelectorAll('.calls-tl .tgap__pill')].map((el) => [el.textContent, el.classList.contains('is-folded')])).toEqual([['20 分钟', false]])
  expect(widths(), 'at true scale the two attempts are as short as a bar gets').toEqual([8, 8])
  expect(folded[1]).toBeGreaterThan(24)
  fireEvent.click(screen.getByRole('button', { name: '折叠长等待' }))
  expect(widths()).toEqual(folded)
  expect(screen.getByRole('button', { name: '按真实比例展开' })).toBeTruthy()
})

test('a call without a very long wait has a true axis with its marks and no button to change it', async () => {
  await open({ segment: 'recovered', outcome: 'success', started_at: clock(0), ended_at: clock(10_000), attempt_path: [failed({ from: clock(0), next: 'new_round' }), pause(1_000, 5_000), att({ from: clock(6_000), account: 'acct-2', status: null, next: 'answered' })], attempt_records: [record(1, 0), record(2, 6_000, { account: 'acct-2', status: null, category: null, end: 'success', next: 'answered', first_event_ms: 1_000, generation_ms: 3_000 })] })
  expect(screen.queryByRole('button', { name: '按真实比例展开' })).toBeNull()
  expect([...main().querySelectorAll('.calls-tl__tick')].map((el) => el.textContent)).toEqual(['0', '2 秒', '4 秒', '6 秒', '8 秒', '10 秒'])
})

test('attempts that failed alike round after round are one row, which holds each attempt and the wait after it', async () => {
  await open({ segment: 'not_recovered', outcome: 'exhausted', started_at: clock(0), ended_at: clock(33_000), attempt_path: [failed({ from: clock(0), next: 'new_round' }), pause(1_000, 10_000), failed({ from: clock(11_000), next: 'new_round' }), pause(12_000, 20_000), failed({ from: clock(32_000), next: 'ended' })], attempt_records: [record(1, 0), record(2, 11_000), record(3, 32_000, { next: 'ended', error: 'busy' })] })
  expect(rows()).toHaveLength(2)
  expect(rows()[0].textContent).toContain('第 1–3 次')
  expect(rows()[0].querySelector('.calls-tl__last')?.textContent).toBe('最后一次失败')
  expect([...rows()[0].querySelectorAll('.tbar > .tseg')].map((el) => el.className)).toEqual(['tseg tseg--failed', 'tseg tseg--failed', 'tseg tseg--final'])
  expect([...rows()[0].querySelectorAll('.tgap')].map((el) => el.textContent)).toEqual(['10 秒', '20 秒'])
  expect(opener(rows()[0]).getAttribute('aria-expanded')).toBe('true')
  const each = [...rows()[0].querySelectorAll('.calls-each li')].map((el) => el.textContent ?? '')
  expect(each).toHaveLength(3)
  expect(each[0]).toContain('再等 10 秒')
  expect(each[1]).toContain('再等 20 秒')
  expect(each[2]).not.toContain('再等')
  const cells = [...(rows()[0].querySelector('.calls-each li')?.children ?? [])].map((el) => el.textContent)
  expect(cells.slice(3, 5), 'the pause stands right beside the time of the attempt it follows').toEqual(['≤ 1 秒', '再等 10 秒'])
  expect(rows()[0].querySelector('.calls-pre')?.textContent).toBe('busy')
})

test('an attempt whose end the record does not give says its time is at most that', async () => {
  await open({ segment: 'recovered', outcome: 'success', started_at: clock(0), ended_at: clock(5_000), attempt_path: [failed({ from: clock(0) }), att({ from: clock(2_000), account: 'acct-2', status: null, next: 'answered' })], attempt_records: [record(1, 0, { round: 1 }), record(2, 2_000, { round: 1, account: 'acct-2', status: null, category: null, end: 'success', next: 'answered', first_event_ms: 300, generation_ms: 700 })] })
  expect(rows().slice(0, 2).map((r) => r.querySelector('.calls-tl__dur')?.textContent)).toEqual(['≤ 2 秒', '1 秒'])
  expect(rows()[0].querySelector('.tbar')?.classList.contains('is-open-ended')).toBe(true)
  expect(rows()[1].querySelector('.tbar')?.classList.contains('is-open-ended')).toBe(false)
})

test('a bound is never "at most 0": two steps in one millisecond are at most that millisecond apart', async () => {
  await open({ segment: 'recovered', outcome: 'success', started_at: clock(0), ended_at: clock(900), attempt_path: [failed({ from: clock(0) }), att({ from: clock(0), account: 'acct-2', status: null, next: 'answered' })], attempt_records: [record(1, 0, { round: 1 }), record(2, 0, { round: 1, account: 'acct-2', status: null, category: null, end: 'success', next: 'answered', first_event_ms: 300, generation_ms: 500 })] })
  expect(rows()[0].querySelector('.calls-tl__dur')?.textContent).toBe('≤ 1 ms')
})

test('the page gives a call one length, the one the gateway measured, whatever its two cut times say', async () => {
  await open({ segment: 'first_try', outcome: 'success', started_at: clock(0), ended_at: clock(769), duration_ms: 768, attempt_path: [att({ from: clock(0), status: null, next: 'answered' })], attempt_records: [record(1, 0, { status: null, category: null, end: 'success', next: 'answered', first_event_ms: 300, generation_ms: 460 })] })
  expect([main().querySelector('.calls-tl__tick.is-end')?.textContent, main().querySelector('.calls-tl__end .calls-tl__dur')?.textContent]).toEqual(['768 ms', '768 ms'])
  expect(main().textContent).not.toContain('769 ms')
})

test('a running call says where it is now, for how long, when it tries again and what failed last', async () => {
  await open({
    segment: null, outcome: null, ended_at: null, started_at: clock(0), attempt_path: [failed({ from: clock(0), next: 'new_round' })], attempt_records: [record(1, 0)],
    phase: 'waiting', stage: 'round', phase_ms: 41_000, next_attempt_at: new Date(liveNow() + 90_500).toISOString(),
    last_failure: { account: 'acct-1', model: 'glm-5.3', status: 429, category: 'transient', marks: ['pushback'], at: clock(500) },
  })
  const now = main().querySelector('.calls-now')?.textContent ?? ''
  expect(now).toContain('在等·两轮之间的等待·已 41 秒·1:')
  expect(now).toContain('上一次失败acct-1429')
  await leaveApp()
  await open({ segment: 'recovered', outcome: 'success', attempt_path: [failed()] })
  expect(main().querySelector('.calls-now')).toBeNull()
})
