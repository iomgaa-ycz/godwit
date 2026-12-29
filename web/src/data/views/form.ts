// The add and edit account form as plain values: what a person typed, what the
// request body is made of it, and what is wrong with it before it is sent.
// The bodies follow the contract: a create sends the account file as a
// definition; an update sends a Merge Patch against the file the form was
// filled from, so only what was changed travels and `null` clears a key.

import type { AccountDetailView, AccountFileView, CodexStartBody, CreateAccountBody, OpenObject, PresetView, UpdateAccountBody } from '../contract'

export const ID_RULE = /^[a-zA-Z0-9_-][a-zA-Z0-9._-]*$/

export type CustomAdapter = 'openai-compat' | 'anthropic'
/** What the first step picked: a preset of the gateway, or one of the two fixed custom endpoints. */
export type Entry = { kind: 'preset'; preset: PresetView } | { kind: 'custom'; adapter: CustomAdapter }

export const CUSTOM_ENTRIES: readonly { id: string; adapter: CustomAdapter }[] = [
  { id: 'custom-openai', adapter: 'openai-compat' },
  { id: 'custom-anthropic', adapter: 'anthropic' },
]

/** The entry a `?preset=` value names; `undefined` when it names none. */
export function entryOf(id: string, presets: readonly PresetView[]): Entry | undefined {
  const custom = CUSTOM_ENTRIES.find((c) => c.id === id)
  if (custom) return { kind: 'custom', adapter: custom.adapter }
  const preset = presets.find((p) => p.id === id)
  return preset ? { kind: 'preset', preset } : undefined
}

export const isLogin = (e: Entry): boolean => e.kind === 'preset' && e.preset.auth === 'device_code'

export function presetBase(e: Entry | null): string {
  const v = e?.kind === 'preset' ? e.preset.settings.base_url : undefined
  return typeof v === 'string' ? v : ''
}

type NumberKey = 'max_concurrency' | 'queue_limit' | 'queue_wait' | 'max_rpm' | 'weight' | 'priority' | 'first_event_wait' | 'event_gap_wait'
export type NumberField = 'maxConcurrency' | 'queueLimit' | 'queueWait' | 'maxRpm' | 'weight' | 'priority' | 'firstEventWait' | 'eventGapWait'

interface NumberSpec {
  field: NumberField
  key: NumberKey
  /** The words of a value outside the range; a missing one means any whole number is fine. */
  range?: 'weight' | 'watchdog'
  lo: number
  hi: number
}

const MAX = Number.MAX_SAFE_INTEGER
export const NUMBER_FIELDS: readonly NumberSpec[] = [
  { field: 'maxConcurrency', key: 'max_concurrency', lo: 0, hi: MAX },
  { field: 'queueLimit', key: 'queue_limit', lo: 0, hi: MAX },
  { field: 'queueWait', key: 'queue_wait', lo: 0, hi: MAX },
  { field: 'maxRpm', key: 'max_rpm', lo: 0, hi: MAX },
  { field: 'weight', key: 'weight', range: 'weight', lo: 0, hi: 1000 },
  { field: 'priority', key: 'priority', lo: -MAX, hi: MAX },
  { field: 'firstEventWait', key: 'first_event_wait', range: 'watchdog', lo: 1, hi: 3600 },
  { field: 'eventGapWait', key: 'event_gap_wait', range: 'watchdog', lo: 1, hi: 3600 },
]

export type FieldName = 'id' | 'adapter' | 'baseUrl' | 'credential' | 'models' | 'sourceTags' | 'exclude' | 'proxy' | 'settings' | 'advanced' | 'form' | NumberField

export type FormText = { id: string; baseUrl: string; models: string; excludeModels: string; autoModels: '' | 'true' | 'false'; /** The source tags, as `formatTags` writes them. */ sourceTags: string } & Record<NumberField, string>

export interface Secrets {
  credential: string
  proxy: string
  /** An edited proxy box is sent, even when emptied; an untouched one leaves the saved proxy alone. */
  proxyTouched: boolean
}

const NO_NUMBERS: Record<NumberField, string> = { maxConcurrency: '', queueLimit: '', queueWait: '', maxRpm: '', weight: '', priority: '', firstEventWait: '', eventGapWait: '' }

/** A new account: the preset's own address and suggested models in the boxes. */
export const blankText = (entry: Entry, id: string): FormText => ({
  id,
  baseUrl: presetBase(entry),
  models: entry.kind === 'preset' ? entry.preset.suggested_models.join(', ') : '',
  excludeModels: '',
  autoModels: '',
  sourceTags: '',
  ...NO_NUMBERS,
})

// ---------------------------------------------------------------------------
// Models: `name` or `name=alias` (the upstream's name, then the name callers ask for).
// A name or alias that holds a space, a comma or (in a name) an `=` is written
// as a JSON string, so a file's items round-trip through the box unchanged.

export type ModelItem = string | { name: string; alias: string }

const SEP = /[\s,，]/
const QUOTED = /"(?:[^"\\]|\\.)*"/y

function unquote(raw: string): string | null {
  try {
    const v: unknown = JSON.parse(raw)
    return typeof v === 'string' ? v : null
  } catch {
    return null
  }
}

/** One name from `from` on: a JSON string that is followed by a separator (or an `=` after a name), else the characters up to the next one. */
function readPart(text: string, from: number, alias: boolean): { value: string; end: number } {
  const n = text.length
  QUOTED.lastIndex = from
  const q = QUOTED.exec(text)
  const after = q ? from + q[0].length : -1
  const quoted = q && (after >= n || SEP.test(text.charAt(after)) || (!alias && text.charAt(after) === '=')) ? unquote(q[0]) : null
  if (quoted !== null) return { value: quoted, end: after }
  let i = from
  while (i < n && !SEP.test(text.charAt(i)) && (alias || text.charAt(i) !== '=')) i++
  return { value: text.slice(from, i), end: i }
}

export function parseModels(text: string): ModelItem[] {
  const out: ModelItem[] = []
  const seen = new Set<string>()
  const n = text.length
  let i = 0
  while (i < n) {
    if (SEP.test(text.charAt(i))) {
      i++
      continue
    }
    const first = readPart(text, i, false)
    i = first.end
    let item: ModelItem = first.value
    if (text.charAt(i) === '=') {
      const second = readPart(text, i + 1, true)
      i = second.end
      item = { name: first.value, alias: second.value }
    }
    const key = JSON.stringify(item)
    if (!seen.has(key)) {
      seen.add(key)
      out.push(item)
    }
  }
  return out
}

/** The excluded names: patterns may hold a space, a comma or `re:` regex text, so one is written as a JSON string like a model's name. */
export function parseNames(text: string): string[] {
  const out = new Set<string>()
  let i = 0
  while (i < text.length) {
    if (SEP.test(text.charAt(i))) {
      i++
      continue
    }
    const part = readPart(text, i, true)
    i = part.end
    out.add(part.value)
  }
  return [...out]
}

// ---------------------------------------------------------------------------
// Source tags: a tag holds no separator, so the list travels as its words.

/** What the gateway accepts as a source tag (`internal/config/accounts.go`). */
export const TAG_RULE = /^[a-z0-9][a-z0-9_-]{0,63}$/

export const parseTags = (text: string): string[] => [...new Set(text.split(SEP).filter((t) => t !== ''))]
export const formatTags = (tags: readonly string[]): string => tags.join(' ')

/** Why one more tag cannot join the list; null when it can. */
export function tagProblem(tag: string, tags: readonly string[]): 'tagBad' | 'tagTaken' | null {
  if (!TAG_RULE.test(tag)) return 'tagBad'
  return tags.includes(tag) ? 'tagTaken' : null
}

/** The order of the tags says nothing, so only another set of them is a change. */
const sameTags = (a: readonly string[], b: readonly string[]): boolean => sameJson([...a].sort(), [...b].sort())

const isPair = (m: ModelItem): boolean => typeof m === 'string' || (m.name !== '' && m.alias !== '')

const sameJson = (a: unknown, b: unknown): boolean => JSON.stringify(a) === JSON.stringify(b)

const word = (s: string, alias: boolean): string => (s !== '' && !s.startsWith('"') && !(alias ? SEP : /[\s,，=]/).test(s) ? s : JSON.stringify(s))

function formatModels(items: unknown): string {
  if (!Array.isArray(items)) return ''
  const list: unknown[] = items
  const out: string[] = []
  for (const m of list) {
    if (typeof m === 'string') out.push(word(m, false))
    else if (typeof m === 'object' && m !== null) {
      const name: unknown = Reflect.get(m, 'name')
      const alias: unknown = Reflect.get(m, 'alias')
      if (typeof name === 'string' && typeof alias === 'string') out.push(`${word(name, false)}=${word(alias, true)}`)
    }
  }
  return out.join(', ')
}

// ---------------------------------------------------------------------------
// Editing: filled from the account file, never from the runtime figures of a row.

export type EditState = { editable: false; reason: 'missing' | 'invalid' | 'unreadable' } | { editable: true; changed: boolean; text: FormText }

const wholeNumber = (v: unknown): string => (typeof v === 'number' && Number.isInteger(v) ? String(v) : '')

export function prefill(id: string, file: AccountFileView): FormText {
  const base = file.settings?.base_url
  const names = file.exclude_models
  const tags = file.source_tags
  return {
    id,
    baseUrl: typeof base === 'string' ? base : '',
    models: formatModels(file.models),
    excludeModels: Array.isArray(names) ? names.filter((n): n is string => typeof n === 'string').map((n) => word(n, true)).join(', ') : '',
    autoModels: typeof file.auto_models === 'boolean' ? (file.auto_models ? 'true' : 'false') : '',
    sourceTags: Array.isArray(tags) ? formatTags(tags.filter((t): t is string => typeof t === 'string')) : '',
    maxConcurrency: wholeNumber(file.max_concurrency),
    queueLimit: wholeNumber(file.queue_limit),
    queueWait: wholeNumber(file.queue_wait),
    maxRpm: wholeNumber(file.max_rpm),
    weight: wholeNumber(file.weight),
    priority: wholeNumber(file.priority),
    firstEventWait: wholeNumber(file.first_event_wait),
    eventGapWait: wholeNumber(file.event_gap_wait),
  }
}

/** Only a file the gateway reports as current or changed is read; for any other status the form shows no old text at all. */
export function editState(detail: Pick<AccountDetailView, 'id' | 'file' | 'file_status'>): EditState {
  const status = detail.file_status
  if (status === 'missing' || status === 'invalid' || status === 'unreadable') return { editable: false, reason: status }
  if (detail.file === null) return { editable: false, reason: 'unreadable' }
  return { editable: true, changed: status === 'changed', text: prefill(detail.id, detail.file) }
}

// ---------------------------------------------------------------------------
// Checks before anything is sent. Each value is a words key of the form.

export type Problems = Partial<Record<FieldName, string>>

function urlShape(v: string): boolean {
  try {
    const u = new URL(v)
    return (u.protocol === 'https:' || u.protocol === 'http:') && u.hostname !== ''
  } catch {
    return false
  }
}

const norm = (v: string): string => (v.trim() === '' ? '' : String(Number(v.trim())))

export interface CheckArgs {
  create: boolean
  entry: Entry | null
  text: FormText
  /** The text the form was filled from; an address that was set cannot be emptied. */
  base: FormText
  credential: string
  taken: readonly string[]
  /** What stands in the tag box and has not joined the list. */
  tagDraft?: string
}

export function check(a: CheckArgs): Problems {
  const out: Problems = {}
  const { text } = a
  if (a.create) {
    const id = text.id.trim()
    if (!ID_RULE.test(id)) out.id = 'idBad'
    else if (a.taken.includes(id)) out.id = 'idTaken'
    if (a.entry && !isLogin(a.entry) && a.credential.trim() === '') out.credential = 'keyRequired'
  }
  const url = text.baseUrl.trim()
  if (url === '') {
    if (a.create ? a.entry?.kind === 'custom' : a.base.baseUrl.trim() !== '') out.baseUrl = 'urlRequired'
  } else if (!urlShape(url)) out.baseUrl = 'urlBad'
  if (!parseModels(text.models).every(isPair)) out.models = 'pair'
  const draft = a.tagDraft?.trim() ?? ''
  const tags = parseTags(text.sourceTags)
  if (draft !== '') out.sourceTags = tagProblem(draft, tags) ?? 'tagPending'
  else if (!tags.every((t) => TAG_RULE.test(t))) out.sourceTags = 'tagBad'
  for (const n of NUMBER_FIELDS) {
    const v = text[n.field].trim()
    if (v === '') continue
    if (!/^-?\d+$/.test(v) || (n.lo >= 0 && v.startsWith('-'))) out[n.field] = 'int'
    else if (Number(v) < n.lo || Number(v) > n.hi) out[n.field] = n.range ?? 'int'
  }
  return out
}

// ---------------------------------------------------------------------------
// The request bodies.

/** The definition of a new account. Only what the person set is written; a preset's own settings are the gateway's to merge. */
export function createBody(entry: Entry, text: FormText, secrets: Pick<Secrets, 'credential' | 'proxy'>): CreateAccountBody {
  const d: OpenObject = {}
  if (entry.kind === 'custom') d.adapter = entry.adapter
  const credential = secrets.credential.trim()
  if (credential !== '' && !isLogin(entry)) d.credential = credential
  const models = parseModels(text.models)
  if (models.length > 0) d.models = models
  if (text.autoModels !== '') d.auto_models = text.autoModels === 'true'
  const exclude = parseNames(text.excludeModels)
  if (exclude.length > 0) d.exclude_models = exclude
  const tags = parseTags(text.sourceTags)
  if (tags.length > 0) d.source_tags = tags
  const url = text.baseUrl.trim()
  if (url !== '' && url !== presetBase(entry)) d.settings = { base_url: url }
  for (const n of NUMBER_FIELDS) if (text[n.field].trim() !== '') d[n.key] = Number(text[n.field])
  const proxy = secrets.proxy.trim()
  if (proxy !== '') d.proxy = proxy
  return { account: text.id.trim(), ...(entry.kind === 'preset' ? { preset: entry.preset.id } : {}), definition: d }
}

/** The Merge Patch from the text the form was filled from to the text now; a cleared box is `null`, a changed one its value, and source tags that are all gone an empty list. */
export function updateBody(id: string, base: FormText, text: FormText, secrets: Secrets, proxySet: boolean): UpdateAccountBody {
  const p: OpenObject = {}
  const models = parseModels(text.models)
  if (!sameJson(models, parseModels(base.models))) p.models = models.length > 0 ? models : null
  if (text.autoModels !== base.autoModels && text.autoModels !== '') p.auto_models = text.autoModels === 'true'
  const exclude = parseNames(text.excludeModels)
  if (!sameJson(exclude, parseNames(base.excludeModels))) p.exclude_models = exclude.length > 0 ? exclude : null
  const tags = parseTags(text.sourceTags)
  if (!sameTags(tags, parseTags(base.sourceTags))) p.source_tags = tags
  if (text.baseUrl.trim() !== base.baseUrl.trim()) p.settings = { base_url: text.baseUrl.trim() }
  for (const n of NUMBER_FIELDS) if (norm(text[n.field]) !== norm(base[n.field])) p[n.key] = text[n.field].trim() === '' ? null : Number(text[n.field])
  const credential = secrets.credential.trim()
  if (credential !== '') p.credential = credential
  if (secrets.proxyTouched) {
    const proxy = secrets.proxy.trim()
    if (proxy !== '') p.proxy = proxy
    else if (proxySet) p.proxy = null
  }
  return { account: id, patch: p }
}

// ---------------------------------------------------------------------------
// A new Codex account is made by the device login, which takes the models and
// the settings but not the limits or the source tags: those wait for the patch that follows it.

/** The body of the login's start. The proxy is typed in the dialog and added there; nothing here is null. */
export function codexStartBody(entry: Entry, text: FormText): CodexStartBody {
  const body: CodexStartBody = { account: text.id.trim() }
  const models = parseModels(text.models)
  if (models.length > 0) body.models = models
  if (text.autoModels !== '') body.auto_models = text.autoModels === 'true'
  const exclude = parseNames(text.excludeModels)
  if (exclude.length > 0) body.exclude_models = exclude
  const url = text.baseUrl.trim()
  if (url !== '' && url !== presetBase(entry)) body.settings = { base_url: url }
  return body
}

/** The limits and the source tags the person set, to write once the login is done; `null` when none was set. */
export function codexPatch(text: FormText): OpenObject | null {
  const p: OpenObject = {}
  for (const n of NUMBER_FIELDS) if (text[n.field].trim() !== '') p[n.key] = Number(text[n.field])
  const tags = parseTags(text.sourceTags)
  if (tags.length > 0) p.source_tags = tags
  return Object.keys(p).length > 0 ? p : null
}
