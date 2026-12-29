import type { Discovery, RefreshModels, Reload } from '../contract'
import { BAN_CODES, type Failure } from '../errors'
import type { FieldName } from './form'
import { reloadView, type ReloadItem } from './reload'
import { planWrite, type WriteClass } from './writes'

interface Located {
  key: string
  field: FieldName
}

export const INVALID_PHRASES: Readonly<Record<string, Located>> = {
  'account: invalid': { key: 'accountInvalid', field: 'id' },
  'adapter: required': { key: 'adapterRequired', field: 'adapter' },
  'models: required': { key: 'modelsRequired', field: 'models' },
  'auto_models: unsupported by adapter': { key: 'autoUnsupported', field: 'models' },
  'exclude_models: requires auto_models': { key: 'excludeNeedsAuto', field: 'exclude' },
  'exclude_models: invalid': { key: 'excludeInvalid', field: 'exclude' },
  'credential: forbidden for template': { key: 'credentialForbidden', field: 'credential' },
  'credential: invalid seed': { key: 'credentialSeed', field: 'credential' },
  'auto_models: forbidden for template': { key: 'templateAuto', field: 'advanced' },
  'exclude_models: forbidden for template': { key: 'templateExclude', field: 'advanced' },
  'first_event_wait: invalid': { key: 'firstEventInvalid', field: 'firstEventWait' },
  'event_gap_wait: invalid': { key: 'eventGapInvalid', field: 'eventGapWait' },
  'source_tags: invalid': { key: 'tagsInvalid', field: 'sourceTags' },
  'source_tags: forbidden for template': { key: 'templateTags', field: 'sourceTags' },
  'proxy: invalid': { key: 'proxyInvalid', field: 'proxy' },
  'settings: invalid': { key: 'settingsInvalid', field: 'settings' },
  'settings: rejected by adapter': { key: 'settingsRejected', field: 'settings' },
  'definition: invalid': { key: 'definitionInvalid', field: 'form' },
}

export function locateInvalid(message: string | undefined): Located {
  const hit = message === undefined || !Object.hasOwn(INVALID_PHRASES, message) ? undefined : INVALID_PHRASES[message]
  return hit ?? { key: 'invalidOther', field: 'form' }
}

export interface Problem {
  words: string
  field: FieldName | null
  cls: WriteClass
  check: boolean
  reload: boolean
  gone: boolean
}

export function saveProblem(kind: 'create' | 'update', f: Failure): Problem {
  const cls = planWrite(kind, '', f).cls
  const at = (words: string, extra: Partial<Problem> = {}): Problem => ({ words, field: null, cls, check: false, reload: false, gone: false, ...extra })
  switch (f.code) {
    case 'invalid_account': {
      const { key, field } = locateInvalid(f.message)
      return at(key, { field })
    }
    case 'unknown_preset':
      return at('unknownPreset')
    case 'adapter_unavailable':
      return at('adapterUnavailable')
    case 'bad_request':
      return at('badRequest')
    case 'account_exists':
      return at('exists', { field: 'id' })
    case 'account_changed':
      return kind === 'create' ? at('changedCreate', { field: 'id', check: true }) : at('changedUpdate', { reload: true })
    case 'account_not_found':
      return at('gone', { gone: true })
  }
  if (cls === 'V') return at('unconfirmed', { check: true })
  if (cls === 'U') return at(f.status === 0 || f.code === 'bad_answer' ? 'noAnswer' : 'unknown', { check: true })
  return at('generic')
}

export interface DeleteProblem {
  words: string
  check: boolean
  gone: boolean
}

export function deleteProblem(f: Failure): DeleteProblem {
  if (f.code === 'account_not_found') return { words: 'gone', check: false, gone: true }
  const cls = planWrite('delete', '', f).cls
  return cls === 'V' || cls === 'U' || f.code === 'account_changed' ? { words: 'deleteCheck', check: true, gone: false } : { words: 'generic', check: false, gone: false }
}

export interface ReloadReport {
  items: ReloadItem[]
  watchErrors: string[]
}

export function reloadReport(r: Reload): ReloadReport {
  const view = reloadView(r)
  return { items: view.items.filter((i) => i.result !== 'applied'), watchErrors: view.watchErrors }
}

export const DISCOVERY_WHY: readonly NonNullable<Discovery['last_error']>[] = ['timeout', 'internal', 'connection', 'redirect', 'http_status', 'invalid_response', 'empty', 'no_valid_names']

export type TestView =
  | { k: 'ok'; count: number }
  | { k: 'failed'; why: string; status: number | null; kept: number | null }
  | { k: 'refused'; words: string }
  | { k: 'unknown' }
  | { k: 'skipped' }

export const discoveryWhy = (e: Discovery['last_error'] | undefined): string => (e && DISCOVERY_WHY.includes(e) ? e : 'other')

export function testView(answer: RefreshModels): TestView {
  const d = answer.discovery
  if (answer.result === 'succeeded') return { k: 'ok', count: d.models?.length ?? 0 }
  return { k: 'failed', why: discoveryWhy(d.last_error), status: d.last_error_status, kept: d.models === null ? null : d.models.length }
}

const REFUSED: Readonly<Record<string, string>> = {
  template_account: 'template',
  discovery_unsupported: 'unsupported',
  discovery_in_progress: 'inProgress',
  generation_changed: 'generationChanged',
  discovery_unavailable: 'unavailable',
}

export function testProblem(f: Failure): TestView {
  if (f.held === true || BAN_CODES.has(f.code)) return { k: 'refused', words: 'unavailable' }
  return Object.hasOwn(REFUSED, f.code) ? { k: 'refused', words: REFUSED[f.code] ?? 'unavailable' } : { k: 'unknown' }
}
