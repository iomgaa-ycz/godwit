import { setLang } from '../../i18n'
import { act, fireEvent, screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallDetail } from '../../data/api'
import type { CallAttemptRecord, CallPathItem } from '../../data/contract'
import { fmtClock } from '../../lib/format'
import { callAnswer } from '../../mock/contract/calls'
import { leaveApp, main, mountApp, settled } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  setLang('zh-CN')
})

const T0 = Date.parse('2026-12-16T01:00:00.000Z')
const iso = (ms: number): string => new Date(T0 + ms).toISOString()
const clock = (ms: number): string => fmtClock(T0 + ms, true)

type Attempt = Extract<CallPathItem, { kind: 'attempt' }>
type Wait = Extract<CallPathItem, { kind: 'wait' }>
const failed = (ms: number, over: Partial<Attempt> = {}): Attempt => ({ kind: 'attempt', from: iso(ms), to: iso(ms), account: 'acct-1', model: 'glm-5.3', count: 1, status: 502, category: 'transient', marks: [], effect: null, next: 'new_round', ...over })
const answered = (ms: number, over: Partial<Attempt> = {}): Attempt => failed(ms, { status: null, category: null, next: 'answered', ...over })
const waited = (ms: number, duration_ms: number | null, over: Partial<Wait> = {}): Wait => ({ kind: 'wait', stage: 'round', account: null, start: iso(ms), duration_ms, ...over })
const sample = callAnswer('100007').attempt_records?.[0] as CallAttemptRecord
const record = (seq: number, ms: number, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => ({ ...sample, seq, round: seq, account: 'acct-1', model: 'glm-5.3', status: 502, category: 'transient', marks: [], start: iso(ms), end: 'failure', next: 'new_round', stop_reason: null, admission_wait_ms: 0, first_event_ms: 900, generation_ms: 0, error: null, ...over })
const answer = (seq: number, ms: number, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => record(seq, ms, { status: null, category: null, end: 'success', next: 'answered', stop_reason: 'stop', ...over })

const open = async (length: number, over: Partial<CallDetail>) => {
  await mountApp('/calls/100007', { call: async () => ({ ...callAnswer('100007'), detail_available: true, omitted_attempts: 0, started_at: iso(0), ended_at: iso(length), duration_ms: length, ...over }) })
  await settled()
}
const rows = () => [...main().querySelectorAll('.calls-tl > li')]
const cell = (row: Element, name: string) => row.querySelector(`.calls-tl__${name}`)?.textContent
/** The rows as a reader takes them in: the step, what is written on its lane, its length, what came of it. */
const told = () => rows().map((r) => ['what', 'track', 'dur', 'result'].map((name) => cell(r, name)))
const parts = () => [...main().querySelectorAll('.calls-cost__parts li')].map((li) => li.textContent)
const box = (el: Element) => [(el as HTMLElement).style.left, (el as HTMLElement).style.width].map(Number.parseFloat)

/** Two accounts limited at once, a wait of minutes, an answer that broke off, another wait, a place in line, then the answer. */
const limited = { status: 429, marks: ['pushback'] as Attempt['marks'], effect: { breaker: null, cooldown: { scope: 'account', model: null, until: iso(747_000), reason: 'rate_limit' } } as Attempt['effect'] }
const rescued: Partial<CallDetail> = {
  segment: 'recovered', outcome: 'success', status: 200, stop: 'answered', stream: true,
  attempt_path: [
    { kind: 'skip', round: 1, reason: 'cooling', cause: null, until: iso(340_000), count: 2, accounts: ['acct-3', 'acct-4'] },
    failed(0, { ...limited, next: 'next_candidate' }), failed(150, { ...limited, account: 'acct-2' }), waited(300, 747_000),
    failed(747_300), waited(778_500, 227_300), waited(1_005_800, 4_200, { stage: 'admission', account: 'acct-2' }), answered(1_010_000, { account: 'acct-2' }),
  ],
  attempt_records: [
    record(1, 0, { round: 1, status: 429, next: 'next_candidate', first_event_ms: 142 }), record(2, 150, { round: 1, account: 'acct-2', status: 429, first_event_ms: 142 }),
    record(3, 747_300, { round: 2, first_event_ms: 31_200 }), answer(4, 1_010_000, { round: 3, account: 'acct-2', admission_wait_ms: 4_200, first_event_ms: 2_100, generation_ms: 47_900 }),
  ],
}
const LENGTH = 1_060_000

test('a rescued call reads from top to bottom: what happened in every step, and after the arrow what the gateway did next', async () => {
  await open(LENGTH, rescued)
  expect(told()).toEqual([
    ['跳过 2 个账号', '', '', `冷却中到 ${clock(340_000)}`],
    ['第 1–2 次·acct-1等 2 个账号', '292 ms', '292 ms', `429被限流→冷却至 ${clock(747_000)}·进下一轮`],
    ['等待冷却', '12 分 27 秒（轴已折叠）', '12 分 27 秒', '→开始第 2 轮'],
    ['第 3 次·acct-1', '31.2 秒', '31.2 秒', '502临时错误→进下一轮'],
    ['等待冷却', '3 分 47 秒', '3 分 47 秒', '→开始第 3 轮'],
    ['排队等位', '4.2 秒', '4.2 秒', '等账号空位acct-2'],
    ['第 4 次·acct-2', '首字 2.1 秒 · 生成 47.9 秒', '50 秒', '得到回答stop→返回 200'],
    ['交回调用方', '200救回', '17 分 40 秒', ''],
  ])
  expect(rows().map((r) => r.querySelector('.badge')?.className)).toEqual(['badge badge--gray', 'badge badge--amber', undefined, 'badge badge--amber', undefined, 'badge badge--blue', 'badge badge--green', 'badge badge--green badge--md'])
})

test('a wait says on its row what comes after it, and why the call waited behind its name', async () => {
  await open(9_000, {
    segment: 'recovered', outcome: 'success', status: 200, stop: 'answered',
    attempt_path: [waited(0, 1_000, { stage: 'quota_restore', account: 'acct-2' }), failed(1_000, { next: 'continued' }), waited(3_000, 1_000, { stage: 'continuation', account: 'acct-1' }), answered(4_000)],
    attempt_records: [record(1, 1_000, { round: 1 }), answer(2, 4_000, { round: 1 })],
  })
  expect(rows().map((r) => [cell(r, 'what'), cell(r, 'result')])).toEqual([['等额度恢复', 'acct-2'], ['第 1 次·acct-1', '502临时错误→接着上一段写'], ['续写前停顿', '→接着上一段写'], ['第 2 次·acct-1', '得到回答stop→返回 200'], ['交回调用方', '']])
  const said = rows().flatMap((r) => [...r.querySelectorAll<HTMLElement>('.calls-tl__what .term')]).map((el) => {
    fireEvent.click(el)
    const text = screen.getByRole('dialog').textContent
    fireEvent.click(el)
    return text
  })
  expect(said).toEqual(['没有账号能用，问上游这个账号的额度恢复了没有', '回答写到一半断了，停一下再让同一个账号接着写'])
})

test('the same call in English says the same, with its units set close', async () => {
  act(() => setLang('en'))
  await open(LENGTH, rescued)
  expect(told()).toEqual([
    ['Skipped 2 accounts', '', '', `Coolinguntil ${clock(340_000)}`],
    ['Attempts 1–2·acct-1+ 1 account', '292ms', '292ms', `429Rate-limited→cooling until ${clock(747_000)}·next round`],
    ['Cooldown wait', '12m 27s (collapsed)', '12m 27s', '→start round 2'],
    ['Attempt 3·acct-1', '31.2s', '31.2s', '502Transient error→next round'],
    ['Cooldown wait', '3m 47s (collapsed)', '3m 47s', '→start round 3'],
    ['Queued', '4.2s', '4.2s', 'Account seatacct-2'],
    ['Attempt 4·acct-2', 'TTFT 2.1s · Gen 47.9s', '50s', 'Answeredstop→return 200'],
    ['Handed back to the caller', '200Recovered', '17m 40s', ''],
  ])
  expect(parts()).toEqual(['Waiting16m 14s(92%)', 'Failed31.5s(3%)', 'Queued4.2s(<1%)', 'TTFT2.1s(<1%)', 'Generation47.9s(5%)'])
})

test('the bar over the path says what the time of the call went into, each part with its length and its share, and these names are the one key to the looks of the path', async () => {
  await open(LENGTH, rescued)
  const cost = main().querySelector('.calls-cost') as HTMLElement
  expect(cost.getAttribute('aria-labelledby')).toBe(cost.querySelector('h2')?.id)
  expect(cost.querySelector('.calls-cost__head')?.textContent).toBe('耗时构成共 17 分 40 秒')
  expect(parts()).toEqual(['等待冷却16 分 14 秒(92%)', '失败尝试31.5 秒(3%)', '排队等位4.2 秒(<1%)', '首字等待2.1 秒(<1%)', '流式生成47.9 秒(5%)'])
  const drawn = [...cost.querySelectorAll('.calls-cost__bar > span')]
  expect(drawn.map((el) => el.className.split('--')[1])).toEqual(['wait', 'failed', 'queue', 'first', 'stream'])
  expect(drawn.map((el) => Number((el as HTMLElement).style.flexGrow))).toEqual([974_300, 31_484, 4_200, 2_100, 47_900])
  const looks = new Set([...main().querySelectorAll('.calls-tl .tseg')].map((el) => el.className))
  for (const el of drawn.slice(1)) expect(looks, el.className).toContain(el.className)
  const named = [...cost.querySelectorAll('.calls-sw')].map((el) => el.className.replace('calls-sw ', ''))
  expect(named).toEqual(drawn.map((el) => el.className))
  for (const look of looks) expect(named, look).toContain(look)
  expect(main().querySelectorAll('.legend')).toHaveLength(0)
  expect(cost.querySelector('.calls-cost__key .btn')?.textContent).toBe('按真实比例展开')
})

test('no step is a sliver: every bar has eight pixels at least, stands inside the lane and after the one before it', async () => {
  await open(LENGTH, rescued)
  const bars = [...main().querySelectorAll('.calls-tl .tbar')].map(box)
  expect(bars).toHaveLength(5)
  bars.forEach(([left, width], i) => {
    expect(width, `bar ${i}`).toBeGreaterThanOrEqual(8)
    expect(left + width, `bar ${i}`).toBeLessThanOrEqual(560.001)
    if (i > 0) expect(left, `bar ${i}`).toBeGreaterThan(bars[i - 1][0])
  })
  const [first, writing] = [...rows()[6].querySelectorAll('.tbar > .tseg')] as HTMLElement[]
  expect([first.className, writing.className]).toEqual(['tseg tseg--first', 'tseg tseg--stream'])
  expect([first.style.flexGrow, writing.style.flexGrow]).toEqual(['2100', '47900'])
})

test('an answer that came whole, or is still to come, is waited for as one: nothing is called a first token', async () => {
  await open(900, { segment: 'first_try', outcome: 'success', status: 200, stop: 'answered', stream: false, attempt_path: [answered(0)], attempt_records: [answer(1, 0)] })
  expect(parts()).toEqual(['等待回答900 ms(100%)'])
  expect(rows()[0].querySelectorAll('.tseg')).toHaveLength(1)
  expect(main().querySelector('.tunder')).toBeNull()
  expect(main().querySelector('.calls-cost .btn')).toBeNull()
  await leaveApp()
  await open(8_000, { segment: null, outcome: null, status: null, stop: null, stream: true, ended_at: null, snapshot_at: iso(8_000), phase: 'attempting', attempts: 1, attempt_path: [answered(0, { next: null })], attempt_records: [answer(1, 0, { end: null, next: null, first_event_ms: null })] })
  expect(main().querySelector('.calls-cost__head')?.textContent).toBe('耗时构成到现在 8 秒')
  expect(parts()).toEqual(['等待回答8 秒(100%)'])
  expect(cell(rows()[0], 'result')).toBe('在等它回答')
  expect(rows()[0].querySelector('.tbar')?.className).toBe('tbar is-open-ended')
})

test('time the record cannot place is named and explained, and a part it can only bound says "at most"', async () => {
  await open(10_000, { segment: 'recovered', outcome: 'success', attempt_path: [failed(1_000), answered(3_000)], attempt_records: [record(1, 1_000, { first_event_ms: null }), answer(2, 3_000, { first_event_ms: 2_000, generation_ms: 5_000 })] })
  expect(parts()).toEqual(['失败尝试≤ 2 秒(20%)', '首字等待2 秒(20%)', '流式生成5 秒(50%)', '其他1 秒(10%)'])
  expect(main().querySelector('.calls-cost__parts [title]')?.getAttribute('title')).toBe('最晚在下一步开始时结束')
})

test('a call with nothing on the axis has no bar of its time', async () => {
  await open(1, { segment: 'other', outcome: 'refused', status: 404, stop: 'refused', attempt_path: [], attempt_records: [] })
  expect(main().querySelector('.calls-cost')).toBeNull()
  expect(told()).toEqual([['交回调用方', '', '1 ms', '404被拒']])
})

test('what the gateway did next is told as it went: another account, another candidate, a further round, a lock, an open breaker', async () => {
  const locked = { breaker: null, cooldown: { scope: 'until_credential_change', model: null, until: null, reason: 'source_dead' } } as Attempt['effect']
  const tripped = { breaker: 'opened', cooldown: null } as Attempt['effect']
  await open(9_000, {
    segment: 'not_recovered', outcome: 'exhausted', status: 503, stop: 'round_limit', reason: null,
    attempt_path: [failed(0, { next: 'next_candidate' }), failed(1_000, { account: 'acct-2', status: 401, category: 'source_dead', effect: locked, next: 'next_candidate' }), failed(2_000, { account: 'acct-2', status: 503, effect: tripped, next: 'ended' }), waited(3_000, 1_000), failed(4_000, { status: 500, next: 'ended' })],
    attempt_records: [record(1, 0, { round: 1 }), record(2, 1_000, { round: 1, account: 'acct-2' }), record(3, 2_000, { round: 1, account: 'acct-2' }), record(4, 4_000, { round: 2 })],
  })
  expect([...main().querySelectorAll('.calls-tl__next')].map((el) => el.textContent)).toEqual(['→换号', '→锁定账号，换凭据后恢复·换下一个候选', '→账号熔断·进下一轮', '→开始第 2 轮', '→不再重试'])
})

test.each([
  ['a deadline', { segment: 'not_recovered', outcome: 'deadline_exceeded', status: 504, stop: 'deadline', reason: null }, '504截止时间到', 'red', '没救回来'],
  ['the caller leaving', { segment: 'other', outcome: 'canceled', status: 499, stop: 'caller_gone' }, '499调用方取消', 'gray', '调用方先断开了'],
  ['an answer at the first try', { segment: 'first_try', outcome: 'success', status: 200, stop: 'answered' }, '200首次即成功', 'green', ''],
] as const)('the hand-back after %s stands at the end of the axis with the status the caller got', async (_, over, badge, tone, result) => {
  await open(2_000, { ...over, attempt_path: [answered(0)], attempt_records: [answer(1, 0, { first_event_ms: 500, generation_ms: 1_000 })] })
  const end = rows().at(-1) as Element
  expect(end.querySelector('.calls-tl__track > .calls-tl__out > .badge')?.textContent).toBe(badge)
  expect(end.querySelector('.badge')?.className).toBe(`badge badge--${tone} badge--md`)
  expect(cell(end, 'result')).toBe(result)
})
