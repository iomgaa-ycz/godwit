import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from 'vitest'
import type { Reload } from '../contract'
import { PROBLEM_RESULTS, REASON_KEYS, reasonWords, reloadFailure, reloadProblem, reloadView } from './reload'

const source = (result: Reload['results'][number]['result'], reason: string | null = null, name = 'godwit.yaml') => ({ source: name, result, reason })

test('every closed phrase has words, with and without a line', () => {
  for (const [phrase, key] of Object.entries(REASON_KEYS)) {
    expect(reasonWords(phrase)).toEqual({ key, phrase, line: null })
    expect(reasonWords(`${phrase} (line 12)`)).toEqual({ key, phrase, line: 12 })
  }
  expect(Object.keys(REASON_KEYS)).toContain('events is invalid')
  expect(Object.keys(REASON_KEYS)).toContain('projects is invalid')
  expect(Object.keys(REASON_KEYS)).toHaveLength(24)
})

/** The closed phrases the contract's `ReloadSource.reason` description names, read from the contract file itself. */
function contractPhrases(): string[] {
  const yaml = readFileSync(join(process.cwd(), '..', 'api/admin/openapi.yaml'), 'utf8')
  const start = yaml.indexOf('\n    ReloadSource:')
  const head = yaml.indexOf('        reason:\n          description: >-\n', start)
  expect(start).toBeGreaterThan(-1)
  expect(head).toBeGreaterThan(start)
  const body = yaml.slice(head).split('\n').slice(2)
  const end = body.findIndex((line) => /^ {10}\S/.test(line))
  expect(end).toBeGreaterThan(0)
  const text = body.slice(0, end).join(' ').replace(/\s+/g, ' ')
  const prose = new Set([' (line N)', 'listen', 'data_dir', 'admin'])
  return [...text.matchAll(/`([^`]+)`/g)].map((m) => m[1] ?? '').filter((phrase) => !prose.has(phrase))
}

test('the closed phrases of the table are the ones the contract names, both ways', () => {
  const named = contractPhrases()
  expect(new Set(named).size).toBe(named.length)
  expect(new Set(named)).toEqual(new Set(Object.keys(REASON_KEYS)))
  expect(named).toContain('events is invalid')
  expect(named).toContain('account file is invalid')
})

test('a phrase outside the table stays verbatim and unknown, a null reason has no words', () => {
  expect(reasonWords('something new (line 3)')).toEqual({ key: null, phrase: 'something new', line: 3 })
  expect(reasonWords('toString')).toEqual({ key: null, phrase: 'toString', line: null })
  expect(reasonWords(null)).toBeNull()
})

test('nothing changed is said only for no results and no watcher errors', () => {
  expect(reloadView({ results: [], watch_errors: [] }).verdict).toBe('unchanged')
  expect(reloadView({ results: [], watch_errors: ['watch failed'] }).verdict).toBe('attention')
  expect(reloadView({ results: [source('applied')], watch_errors: ['watch failed'] }).verdict).toBe('attention')
  expect(reloadView({ results: [source('applied')], watch_errors: [] }).verdict).toBe('applied')
})

test('a source that was not applied is never shown as success, skipped included', () => {
  for (const result of ['invalid', 'refused', 'skipped', 'failed'] as const) {
    expect(reloadView({ results: [source('applied', null, 'a.yaml'), source(result, 'unknown field (line 4)')], watch_errors: [] }).verdict).toBe('attention')
  }
  const view = reloadView({ results: [source('applied', null, 'ok.yaml'), source('skipped', null, 'skip.yaml'), source('invalid', 'proxy is invalid', 'bad.yaml')], watch_errors: [] })
  expect(view.items.map((i) => i.source)).toEqual(['bad.yaml', 'skip.yaml', 'ok.yaml'])
  expect(view.items.map((i) => i.problem)).toEqual([true, false, false])
  expect(view.counts).toEqual({ applied: 1, invalid: 1, refused: 0, skipped: 1, failed: 0 })
})

test('the nav dot follows invalid, refused, failed and watcher errors, not skipped or a quiet reload', () => {
  const at = '2026-12-17T08:00:00.123Z'
  expect(reloadProblem(null)).toBe(false)
  expect(reloadProblem({ results: [], watch_errors: [], at })).toBe(false)
  expect(reloadProblem({ results: [source('applied'), source('skipped')], watch_errors: [], at })).toBe(false)
  expect(reloadProblem({ results: [], watch_errors: ['x'], at })).toBe(true)
  for (const result of PROBLEM_RESULTS) expect(reloadProblem({ results: [source(result, 'proxy is invalid')], watch_errors: [], at })).toBe(true)
})

test('a reload with no answer: 503, 504 and a broken answer leave the outcome unknown, a refusal does not', () => {
  expect(reloadFailure({ code: 'reload_unavailable', status: 503 })).toEqual({ kind: 'unknown', cause: 'unavailable' })
  expect(reloadFailure({ code: 'reload_timeout', status: 504 })).toEqual({ kind: 'unknown', cause: 'timeout' })
  expect(reloadFailure({ code: 'network_error', status: 0 })).toEqual({ kind: 'unknown', cause: 'network' })
  expect(reloadFailure({ code: 'bad_answer', status: 200 })).toEqual({ kind: 'unknown', cause: 'network' })
  expect(reloadFailure(null)).toEqual({ kind: 'unknown', cause: 'network' })
  expect(reloadFailure({ code: 'method_not_allowed', status: 405 })).toEqual({ kind: 'refused' })
})

test('a result outside the closed list is a failure: never counted as applied, never an unsorted NaN', () => {
  const view = reloadView({ results: [source('applied'), { source: 'x.json', result: 'weird' as never, reason: null }], watch_errors: [] })
  expect(view.verdict).toBe('attention')
  expect(view.counts).toEqual({ applied: 1, invalid: 0, refused: 0, skipped: 0, failed: 1 })
  expect(view.items.map((i) => [i.source, i.result, i.problem])).toEqual([['x.json', 'failed', true], ['godwit.yaml', 'applied', false]])
})
