// The project ledger export: four reads in a fixed order, one object from
// them, and two files made from that one object (JSON and Markdown). Nothing
// is exported unless every part came back, and nothing is delivered if the
// text looks like a credential or a count cannot be held exactly.

import type { StatsQuery } from '../api'
import { rebuildStats, toStatsQuery, type CallsStatsView, type Status } from '../contract'
import { asFailure, BAN_CODES } from '../errors'
import { isSuperseded } from '../session'
import { requestWindow, sameWindow, emptyWindow, type WindowKeys } from './window'

export const FORMAT = 'godwit.project-ledger.v1'

export interface ExportDeps {
  stats(query: StatsQuery, signal: AbortSignal): Promise<CallsStatsView>
  status(signal: AbortSignal): Promise<Status>
}

type Obj = Record<string, unknown>
export interface Gateway {
  version: string
  process_start: string
  snapshot_at: string
}

export interface LedgerFile {
  format: typeof FORMAT
  generated_at: string
  gateway: Gateway | null
  project: string
  window: { from: string; to: string; clipped: boolean }
  consistent: boolean
  parts: { name: string; snapshot_at: string; window: Obj }[]
  report: { calls: number; outcomes: { exhausted: number; stalled: number; deadline_exceeded: number }; call_hours: number; waits: Obj; waits_partial: boolean; switches: number; blocked_failures: number }
  answers: { summary: Obj; by_outcome: Obj; by_code: Obj }
}

export type ExportResult =
  | { kind: 'ok'; file: LedgerFile; json: string; markdown: string; filename: string; gatewayMissing: boolean }
  | { kind: 'empty' }
  | { kind: 'failed'; error: unknown }
  | { kind: 'aborted' }
  | { kind: 'credential' }
  | { kind: 'unsafe_number' }

/** Every code point outside [A-Za-z0-9_-] becomes one underscore; 80 code points at most; an empty name or `none` is `no-project`. */
export function safeName(name: string): string {
  if (name === 'none') return 'no-project'
  const out = Array.from(name, (ch) => (/^[A-Za-z0-9_-]$/.test(ch) ? ch : '_')).slice(0, 80).join('')
  return out === '' ? 'no-project' : out
}

const day = (instant: string): string => (/^[0-9]{4}-[0-9]{2}-[0-9]{2}/.test(instant) ? instant.slice(0, 10) : 'unknown')

export const ledgerFilename = (project: string, from: string, to: string): string => `godwit-ledger-${safeName(project)}-${day(from)}_${day(to)}.json`

const CREDENTIAL = [/(?<![A-Za-z0-9])sk-[A-Za-z0-9_-]{16,}/, /Bearer\s+[A-Za-z0-9._~+/=-]{16,}/i, /api[_-]?key["']?\s*[:=]\s*["']?[A-Za-z0-9._-]{12,}/i]
export const looksLikeCredential = (text: string): boolean => CREDENTIAL.some((re) => re.test(text))

/** Every key and string value of an object, unescaped, each apart from the next: the text a person would read in the file. */
function plainText(v: unknown, out: string[] = []): string {
  if (typeof v === 'string') out.push(v)
  else if (Array.isArray(v)) for (const x of v) plainText(x, out)
  else if (typeof v === 'object' && v !== null)
    for (const [k, x] of Object.entries(v)) {
      out.push(k)
      plainText(x, out)
    }
  return out.join('\u0001')
}

const tooBig = (v: unknown): boolean => (typeof v === 'number' ? !Number.isFinite(v) || (Number.isInteger(v) && !Number.isSafeInteger(v)) : Array.isArray(v) ? v.some(tooBig) : typeof v === 'object' && v !== null ? Object.values(v).some(tooBig) : false)

/** A failure that ends the whole export: the session is over or banned, the user left, or the read was taken over. */
const fatal = (e: unknown, signal: AbortSignal): boolean => signal.aborted || isSuperseded(e) || asFailure(e)?.status === 401 || BAN_CODES.has(asFailure(e)?.code ?? '')

const num = (v: unknown): number => (typeof v === 'number' ? v : 0)

function reportOf(total: Obj): LedgerFile['report'] {
  const outcomes = (total.outcomes ?? {}) as Obj
  return {
    calls: num(total.calls),
    outcomes: { exhausted: num(outcomes.exhausted), stalled: num(outcomes.stalled), deadline_exceeded: num(outcomes.deadline_exceeded) },
    call_hours: num(total.call_hours),
    waits: (total.waits ?? {}) as Obj,
    waits_partial: total.waits_partial === true,
    switches: num(total.switches),
    blocked_failures: num(total.blocked_failures),
  }
}

const groupSum = (a: Obj): number => ((a.groups ?? []) as Obj[]).reduce((n, g) => n + num(g.calls), 0)

export interface ExportInput {
  project: string
  address: WindowKeys
  now: number
  lang: 'zh' | 'en'
  deps: ExportDeps
  signal: AbortSignal
  clock?: () => Date
}

export async function exportLedger(input: ExportInput): Promise<ExportResult> {
  try {
    return await buildExport(input)
  } catch (error) {
    return input.signal.aborted ? { kind: 'aborted' } : { kind: 'failed', error }
  }
}

async function buildExport(input: ExportInput): Promise<ExportResult> {
  const { project, deps, signal } = input
  const plan = requestWindow(input.address, input.now)
  if (!plan.ok) return { kind: 'empty' }
  const read = async (query: StatsQuery): Promise<CallsStatsView | ExportResult> => {
    try {
      const answer = await deps.stats(query, signal)
      return signal.aborted ? { kind: 'aborted' } : answer
    } catch (error) {
      return fatal(error, signal) ? { kind: 'aborted' } : { kind: 'failed', error }
    }
  }
  const isResult = (v: CallsStatsView | ExportResult): v is ExportResult => 'kind' in v
  const summary = await read(toStatsQuery({ project, ...plan.params }))
  if (isResult(summary)) return summary
  if (emptyWindow(summary.window)) return { kind: 'empty' }
  const win = sameWindow(summary.window)
  if (win === null) return { kind: 'empty' }
  const byOutcome = await read(toStatsQuery({ project, dimension: 'outcome', ...win }))
  if (isResult(byOutcome)) return byOutcome
  const byCode = await read(toStatsQuery({ project, dimension: 'code', ...win }))
  if (isResult(byCode)) return byCode
  let gateway: Gateway | null = null
  try {
    const s = await deps.status(signal)
    if (s.version && s.process_start && s.snapshot_at) gateway = { version: s.version, process_start: s.process_start, snapshot_at: s.snapshot_at }
  } catch (error) {
    if (fatal(error, signal)) return { kind: 'aborted' }
  }
  if (signal.aborted) return { kind: 'aborted' }
  const answers = { summary: rebuildStats(summary), by_outcome: rebuildStats(byOutcome), by_code: rebuildStats(byCode) }
  if (tooBig(answers)) return { kind: 'unsafe_number' }
  const parts = (['summary', 'by_outcome', 'by_code'] as const).map((name) => ({ name, snapshot_at: String(answers[name].snapshot_at), window: answers[name].window as Obj }))
  const calls = [summary, byOutcome, byCode].map((a) => a.total.calls)
  const consistent = parts.every((p) => p.window.from === summary.window.from && p.window.to === summary.window.to) && calls.every((n) => n === calls[0]) && groupSum(answers.by_outcome) === calls[0]
  const file: LedgerFile = {
    format: FORMAT,
    generated_at: (input.clock?.() ?? new Date()).toISOString(),
    gateway,
    project,
    window: { from: summary.window.from, to: summary.window.to, clipped: summary.window.clipped },
    consistent,
    parts,
    report: reportOf(answers.summary.total as Obj),
    answers,
  }
  if (tooBig(file.report)) return { kind: 'unsafe_number' }
  const json = `${JSON.stringify(file, null, 2)}\n`
  const markdown = reportMarkdown(file, input.lang)
  if (looksLikeCredential(json) || looksLikeCredential(markdown) || looksLikeCredential(plainText(file))) return { kind: 'credential' }
  return { kind: 'ok', file, json, markdown, filename: ledgerFilename(project, file.window.from, file.window.to), gatewayMissing: gateway === null }
}

// ---------------------------------------------------------------------------
// The report's lower half, in the interface language.

const WORDS = {
  zh: { title: '跑完的活', project: '项目', window: '时间窗', gateway: '网关版本', missing: '未取得', calls: '调用数', outcomes: '按结局', exhausted: '重试用尽', stalled: '卡住', deadline: '耐心到点', hours: '在途调用·小时', waits: '等待时长', never: '没有等过', total: '合计', median: '中位数', p95: 'p95', unknown: '不详', partial: '中位数与 p95 按保留的样本算', switches: '换账号次数', blocked: 'godwit 挡下的失败' },
  en: { title: 'Work done', project: 'Project', window: 'Window', gateway: 'Gateway version', missing: 'not available', calls: 'Calls', outcomes: 'By outcome', exhausted: 'Retries used up', stalled: 'Stalled', deadline: 'Out of patience', hours: 'Calls in flight, hours', waits: 'Waiting', never: 'never waited', total: 'total', median: 'median', p95: 'p95', unknown: 'unknown', partial: 'median and p95 from the kept samples', switches: 'Account switches', blocked: 'Failures caught' },
} as const

// oxlint-disable-next-line no-control-regex -- control characters are exactly what is stripped
const escapeMd = (s: string): string => s.replace(/[\u0000-\u001f\u007f]+/g, ' ').replace(/[\\`*_<>[\]|]/g, (c) => `\\${c}`)
const local = (iso: string): string => new Date(iso.slice(0, 23) + 'Z').toLocaleString()

const secs = (ms: number): string => `${(ms / 1000).toFixed(1)}s`

export function reportMarkdown(f: LedgerFile, lang: 'zh' | 'en'): string {
  const w = WORDS[lang]
  const r = f.report
  const lines: string[] = [`## ${w.title}`, '']
  lines.push(`- ${w.project}: ${escapeMd(f.project)}`)
  lines.push(`- ${w.window}: ${local(f.window.from)} – ${local(f.window.to)} (${escapeMd(f.window.from)} – ${escapeMd(f.window.to)})`)
  lines.push(`- ${w.gateway}: ${f.gateway ? escapeMd(f.gateway.version) : w.missing}`)
  lines.push(`- ${w.calls}: ${r.calls}`)
  lines.push(`- ${w.outcomes}: ${w.exhausted} ${r.outcomes.exhausted}, ${w.stalled} ${r.outcomes.stalled}, ${w.deadline} ${r.outcomes.deadline_exceeded}`)
  lines.push(`- ${w.hours}: ${r.call_hours}`)
  const stages = Object.entries(r.waits)
  lines.push(`- ${w.waits}${r.waits_partial ? ` (${w.partial})` : ''}: ${stages.length === 0 ? w.never : ''}`)
  for (const [stage, v] of stages) {
    const s = v as { total_ms: number; median_ms: number | null; p95_ms: number | null }
    lines.push(`  - ${escapeMd(stage)}: ${w.total} ${secs(s.total_ms)}, ${w.median} ${s.median_ms === null ? w.unknown : secs(s.median_ms)}, ${w.p95} ${s.p95_ms === null ? w.unknown : secs(s.p95_ms)}`)
  }
  lines.push(`- ${w.switches}: ${r.switches}`)
  lines.push(`- ${w.blocked}: ${r.blocked_failures}`)
  return `${lines.join('\n')}\n`
}
