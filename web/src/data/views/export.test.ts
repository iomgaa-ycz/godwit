import { expect, test } from 'vitest'
import type { StatsQuery } from '../api'
import type { CallsStatsView, Status } from '../contract'
import { createWorld } from '../../mock/contract/world'
import { statsAnswer } from '../../mock/contract/calls'
import { exportLedger, ledgerFilename, looksLikeCredential, reportMarkdown, safeName, type ExportDeps, type ExportResult } from './export'

const NOW = Date.parse('2026-12-16T12:00:00Z')
const TAIL = '2026-12-10T12:00:00.123456789Z'
const world = createWorld()
const status = await world.status()

type Obj = Record<string, unknown>
const gateway: Status = { ...status, version: '1.2.3', process_start: '2026-12-15T00:00:00.000000001Z', snapshot_at: '2026-12-16T11:59:00.000000001Z' }

interface Setup {
  asked: StatsQuery[]
  deps: ExportDeps
}
const setup = (answer: (q: StatsQuery, n: number) => CallsStatsView | Promise<CallsStatsView>, state: () => Promise<Status> = async () => gateway): Setup => {
  const asked: StatsQuery[] = []
  return { asked, deps: { stats: async (q) => (asked.push(q), answer(q, asked.length)), status: state } }
}
const run = (s: Setup, over: { project?: string; lang?: 'zh' | 'en'; address?: Obj; signal?: AbortSignal } = {}): Promise<ExportResult> =>
  exportLedger({ project: over.project ?? 'alpha', address: over.address ?? {}, now: NOW, lang: over.lang ?? 'zh', deps: s.deps, signal: over.signal ?? new AbortController().signal, clock: () => new Date('2026-12-16T12:00:00Z') })
const ok = (r: ExportResult) => {
  if (r.kind !== 'ok') throw new Error(`expected an export, got ${r.kind}`)
  return r
}
const withWindow = (v: CallsStatsView, from: string, to: string): CallsStatsView => ({ ...v, window: { ...v.window, from, to } })

test('the export reads the summary, then the endings, then the codes, then the gateway, in that order', async () => {
  const s = setup((q) => statsAnswer(q))
  const r = ok(await run(s))
  expect(s.asked.map((q) => q.dimension ?? 'summary')).toEqual(['summary', 'outcome', 'code'])
  expect(s.asked[0]).toMatchObject({ project: 'alpha', period: '7d' })
  expect(r.file.format).toBe('godwit.project-ledger.v1')
  expect(r.file.gateway).toEqual({ version: '1.2.3', process_start: gateway.process_start, snapshot_at: gateway.snapshot_at })
  expect(r.file.consistent).toBe(true)
})

test('the later reads carry the window of the first answer character for character, six trailing digits included', async () => {
  const s = setup((q, n) => (n === 1 ? withWindow(statsAnswer(q), TAIL, '2026-12-16T11:00:00.987654321Z') : statsAnswer(q)))
  ok(await run(s))
  for (const q of s.asked.slice(1)) expect(q).toMatchObject({ start_time: TAIL, end_time: '2026-12-16T11:00:00.987654321Z' })
  for (const q of s.asked.slice(1)) expect(q).not.toHaveProperty('period')
})

test('a window that covers nothing makes an empty export and no further read', async () => {
  const s = setup((q) => withWindow(statsAnswer(q), '2026-12-16T11:00:00.000000000Z', '2026-12-16T11:00:00.000000000Z'))
  expect((await run(s)).kind).toBe('empty')
  expect(s.asked).toHaveLength(1)
  const earlier = setup((q) => withWindow(statsAnswer(q), '2026-12-16T11:00:00.000000000Z', '2026-12-10T11:00:00.000000000Z'))
  expect((await run(earlier)).kind).toBe('empty')
  expect(earlier.asked).toHaveLength(1)
})

test('the report is the summary answer\'s own numbers, whatever the rows would add up to', async () => {
  const s = setup((q) => {
    const a = statsAnswer(q)
    return q.dimension === undefined ? { ...a, total: { ...a.total, calls: 77, outcomes: { exhausted: 3, stalled: 2, deadline_exceeded: 5 }, call_hours: 4.5, switches: 9, blocked_failures: 6 } } : a
  })
  const r = ok(await run(s))
  expect(r.file.report).toMatchObject({ calls: 77, outcomes: { exhausted: 3, stalled: 2, deadline_exceeded: 5 }, call_hours: 4.5, switches: 9, blocked_failures: 6 })
  expect(s.asked.every((q) => !('limit' in q))).toBe(true)
})

test('the deadline outcome has its own number in the report and in the text of both languages', async () => {
  const s = setup((q) => {
    const a = statsAnswer(q)
    return { ...a, total: { ...a.total, outcomes: { ...a.total.outcomes, deadline_exceeded: 4 } } }
  })
  const zh = ok(await run(s, { lang: 'zh' }))
  const en = ok(await run(s, { lang: 'en' }))
  expect(zh.file.report.outcomes.deadline_exceeded).toBe(4)
  expect(zh.markdown).toContain('耐心到点 4')
  expect(en.markdown).toContain('Out of patience 4')
})

test('only the contract\'s own keys are kept at every level, and a harmless unknown key is gone', async () => {
  const s = setup((q) => {
    const a = statsAnswer(q) as unknown as Obj
    const total = a.total as Obj
    return { ...a, extra_top: 1, window: { ...(a.window as Obj), extra_window: 1 }, total: { ...total, extra_total: 1, segments: { ...(total.segments as Obj), extra_segment: 1 } }, buckets: ((a.buckets as Obj[]) ?? []).map((b) => ({ ...b, extra_bucket: 1 })), groups: ((a.groups as Obj[]) ?? []).map((g) => ({ ...g, extra_group: 1 })) } as unknown as CallsStatsView
  })
  const r = ok(await run(s))
  expect(r.json).not.toMatch(/extra_/)
  expect(r.markdown).not.toMatch(/extra_/)
})

test('a credential-shaped text in an allowed field stops both the JSON and the Markdown', async () => {
  const secret = `s${'k-'}${'x'.repeat(24)}`
  const named = await run(setup((q) => statsAnswer(q)), { project: secret })
  expect(named.kind).toBe('credential')
  const coded = setup((q) => {
    const a = statsAnswer(q)
    return q.dimension === 'code' ? { ...a, groups: [{ ...(a.groups?.[0] ?? a.total), key: `Bearer ${'y'.repeat(30)}`, buckets: [] }] } : a
  })
  expect((await run(coded)).kind).toBe('credential')
  expect(looksLikeCredential('plain text with sk- only')).toBe(false)
  const inside = ['task', 'placeholder', 'not', 'a', 'secret', 'key'].join('-')
  expect(inside).toHaveLength(33)
  expect(inside.startsWith('ta')).toBe(true)
  expect(looksLikeCredential(inside)).toBe(false)
})

test('a count beyond the safe integers stops the export instead of being rounded', async () => {
  const s = setup((q) => {
    const a = statsAnswer(q)
    return { ...a, total: { ...a.total, calls: 2 ** 60 } }
  })
  expect((await run(s)).kind).toBe('unsafe_number')
})

test('parts that disagree on the total are marked in the file; the report is the summary alone and stays the same', async () => {
  const s = setup((q) => {
    const a = statsAnswer(q)
    return q.dimension === 'code' ? { ...a, total: { ...a.total, calls: a.total.calls + 1 } } : a
  })
  const r = ok(await run(s))
  expect(r.file.consistent).toBe(false)
  expect(r.file.parts).toHaveLength(3)
  expect(r.markdown).toBe(ok(await run(setup((q) => statsAnswer(q)))).markdown)
})

test('the gateway part is optional: a failed status gives null, and a 401 ends the whole export', async () => {
  const failed = ok(await run(setup((q) => statsAnswer(q), async () => Promise.reject({ code: 'internal_error', status: 500 }))))
  expect(failed.file.gateway).toBeNull()
  expect(failed.gatewayMissing).toBe(true)
  expect(failed.markdown).toContain('未取得')
  expect((await run(setup((q) => statsAnswer(q), async () => Promise.reject({ code: 'unauthorized', status: 401 })))).kind).toBe('aborted')
  expect((await run(setup((q, n) => (n === 2 ? Promise.reject({ code: 'banned', status: 403 }) : statsAnswer(q))))).kind).toBe('aborted')
  expect((await run(setup((q, n) => (n === 2 ? Promise.reject({ code: 'ledger_unavailable', status: 503 }) : statsAnswer(q))))).kind).toBe('failed')
})

test('an export aborted during a read stops there, reads nothing more and delivers nothing', async () => {
  const controller = new AbortController()
  const s = setup((q) => (controller.abort(), statsAnswer(q)))
  expect((await run(s, { signal: controller.signal })).kind).toBe('aborted')
  expect(s.asked).toHaveLength(1)
})

test('an answer that cannot be rebuilt ends the export as a failure instead of leaving it pending', async () => {
  const broken = setup((q) => ({ ...statsAnswer(q), total: null as never }))
  expect((await run(broken)).kind).toBe('failed')
})

test('a credential quoted inside a field is caught although the file escapes its quotes', async () => {
  const quoted = setup((q) => {
    const a = statsAnswer(q)
    return q.dimension === 'code' ? { ...a, groups: [{ ...(a.groups?.[0] ?? a.total), key: 'api_key="TEST-ONLY-1234567890"', buckets: [] }] } : a
  })
  expect((await run(quoted)).kind).toBe('credential')
})

test('a window end that is not a date never reaches the file name', () => {
  expect(ledgerFilename('alpha', '../../etc/passwd', '..\\..\\zzz')).toBe('godwit-ledger-alpha-unknown_unknown.json')
})

test('a count that is not finite stops the export like one beyond the safe integers', async () => {
  const s = setup((q) => {
    const a = statsAnswer(q)
    return { ...a, total: { ...a.total, call_hours: Number.POSITIVE_INFINITY } }
  })
  expect((await run(s)).kind).toBe('unsafe_number')
})

test('file names carry no path separator, no leading dot and no double dot, and the no-project name is its own word', () => {
  for (const name of ['..', 'a/b', '.hidden', 'a b', '中文', 'a\\b', 'a𝒳b', '']) {
    const f = ledgerFilename(name, '2026-12-01T00:00:00.000000000Z', '2026-12-08T00:00:00.000000000Z')
    expect(f, name).toMatch(/^godwit-ledger-[A-Za-z0-9_-]+-2026-12-01_2026-12-08\.json$/)
  }
  expect(safeName('a𝒳b')).toBe('a_b')
  expect(safeName('..')).toBe('__')
  expect(safeName('none')).toBe('no-project')
  expect(safeName('x'.repeat(200))).toHaveLength(80)
})

test('the report names the stages never waited on, the unknown percentiles and what the percentiles rest on', async () => {
  const waits = { admission: { count: 2, total_ms: 3000, median_ms: null, p95_ms: 2000, max_ms: 2500 } }
  const s = setup((q) => {
    const a = statsAnswer(q)
    return q.dimension === undefined ? { ...a, total: { ...a.total, waits, waits_partial: true } } : a
  })
  const zh = ok(await run(s, { lang: 'zh' }))
  expect(zh.markdown).toContain('- 等待时长 (中位数与 p95 按保留的样本算): ')
  expect(zh.markdown).toContain('中位数 不详')
  const none = ok(await run(setup((q) => statsAnswer(q)), { lang: 'zh' }))
  expect(none.markdown).toContain('没有等过')
  expect(reportMarkdown(none.file, 'en')).toContain('never waited')
})

test('a line break in a name cannot start a new line of the Markdown report', async () => {
  const r = ok(await run(setup((q) => statsAnswer(q)), { project: 'alpha\n## Injected' }))
  expect(r.markdown).not.toMatch(/^## Injected/m)
})

test('two neighbouring fields that only read like a credential together do not stop the export', async () => {
  const neighbours = setup((q) => {
    const a = statsAnswer(q)
    return q.dimension === 'code' ? { ...a, groups: [{ ...(a.groups?.[0] ?? a.total), key: 'Bearer', buckets: [] }, { ...(a.groups?.[0] ?? a.total), key: 'project_not_allowed_by_the_key', buckets: [] }] } : a
  })
  expect((await run(neighbours)).kind).toBe('ok')
  const adjacent = setup((q) => {
    const a = statsAnswer(q)
    return { ...a, total: { ...a.total, codes: { Bearer: 1, project_not_allowed_by_the_key: 2 } } }
  })
  expect((await run(adjacent)).kind).toBe('ok')
})

test('a credential that only the JSON text shows stops the export, the Markdown and the plain strings not showing it', async () => {
  const name = ['api', 'key'].join('_')
  const withCodes = (codes: Record<string, number>) =>
    setup((q) => {
      const a = statsAnswer(q)
      return q.dimension === undefined ? { ...a, total: { ...a.total, codes } } : a
    })
  const fine = ok(await run(withCodes({ plain_code: 123456789012 })))
  expect(fine.json).toContain('"plain_code": 123456789012')
  const sample = structuredClone(fine.file)
  ;(sample.answers.summary.total as unknown as { codes: Record<string, number> }).codes = { [name]: 123456789012 }
  expect(looksLikeCredential(JSON.stringify(sample, null, 2))).toBe(true)
  expect(looksLikeCredential(reportMarkdown(sample, 'zh'))).toBe(false)
  expect(looksLikeCredential([name, 'summary', 'total'].join('\u0001'))).toBe(false)
  expect((await run(withCodes({ [name]: 123456789012 }))).kind).toBe('credential')
})

const waitsOf = { admission: { count: 2, total_ms: 3000, median_ms: null, p95_ms: 2000, max_ms: 2500 }, round: { count: 1, total_ms: 12_500, median_ms: 12_500, p95_ms: 12_500, max_ms: 12_500 } }
const fullStats = (q: StatsQuery) => {
  const a = statsAnswer(q)
  const total = { ...a.total, calls: 77, outcomes: { exhausted: 3, stalled: 2, deadline_exceeded: 5 }, call_hours: 4.5, switches: 9, blocked_failures: 6, waits: waitsOf, waits_partial: true }
  return q.dimension === 'outcome' ? { ...a, total, groups: [{ ...total, key: 'exhausted', buckets: [] }] } : { ...a, total }
}
const masked = (md: string): string => md.replace(/^(- (?:时间窗|Window): ).*$/m, '$1<window>')

test('the report reads as these two texts, one per language, whatever the clock and zone of the machine', async () => {
  const zh = ok(await run(setup(fullStats, async () => Promise.reject({ code: 'network_error', status: 0 })), { lang: 'zh' }))
  expect(masked(zh.markdown)).toBe(
    ['## 跑完的活', '', '- 项目: alpha', '- 时间窗: <window>', '- 网关版本: 未取得', '- 调用数: 77', '- 按结局: 重试用尽 3, 卡住 2, 耐心到点 5', '- 在途调用·小时: 4.5', '- 等待时长 (中位数与 p95 按保留的样本算): ', '  - admission: 合计 3.0s, 中位数 不详, p95 2.0s', '  - round: 合计 12.5s, 中位数 12.5s, p95 12.5s', '- 换账号次数: 9', '- godwit 挡下的失败: 6', ''].join('\n'),
  )
  const en = ok(await run(setup(fullStats), { lang: 'en' }))
  expect(masked(en.markdown)).toBe(
    ['## Work done', '', '- Project: alpha', '- Window: <window>', '- Gateway version: 1.2.3', '- Calls: 77', '- By outcome: Retries used up 3, Stalled 2, Out of patience 5', '- Calls in flight, hours: 4.5', '- Waiting (median and p95 from the kept samples): ', '  - admission: total 3.0s, median unknown, p95 2.0s', '  - round: total 12.5s, median 12.5s, p95 12.5s', '- Account switches: 9', '- Failures caught: 6', ''].join('\n'),
  )
})

test('each part of the report is also asserted by itself, and no label of the old prototype is in it', async () => {
  for (const lang of ['zh', 'en'] as const) {
    const r = ok(await run(setup(fullStats), { lang }))
    const md = masked(r.markdown)
    const labels = lang === 'zh' ? ['调用数: 77', '耐心到点 5', '重试用尽 3', '卡住 2', '按保留的样本算', '中位数 不详', '换账号次数: 9', 'godwit 挡下的失败: 6'] : ['Calls: 77', 'Out of patience 5', 'Retries used up 3', 'Stalled 2', 'from the kept samples', 'median unknown', 'Account switches: 9', 'Failures caught: 6']
    for (const label of labels) expect(md, `${lang} ${label}`).toContain(label)
    expect(md).not.toMatch(/agent\s*[·.]\s*(小时|hours?)/i)
    expect(md).not.toMatch(/(^|[^A-Za-z0-9])[KNT]([^A-Za-z0-9]|$)/)
  }
  const gone = ok(await run(setup(fullStats, async () => Promise.reject({ code: 'network_error', status: 0 })), { lang: 'zh' }))
  expect(gone.markdown).toContain('网关版本: 未取得')
})
