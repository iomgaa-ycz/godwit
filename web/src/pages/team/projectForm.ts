// The settings of a stored project as a form holds them, and the body they come
// to: a setting left as it is stays out, one that is cleared is null.

import type { CreateProjectBody, TeamProject, UpdateProjectBody } from '../../data'
import { configDuration } from '../../data/views/rules'
import { parseGoDuration } from '../../data/views/settings'

export const CAPS = { max_concurrency: 1000, queue_limit: 10_000, queue_wait_s: 3600 } as const
export type Cap = keyof typeof CAPS
export const CAP_NAMES = Object.keys(CAPS) as Cap[]

export interface ProjectDraft {
  name: string
  /** '' while none is written. */
  policy: string
  deadline: 'unset' | 'none' | 'some'
  deadlineText: string
  /** null: every one. */
  models: string[] | null
  accounts: string[] | null
  /** As typed; '' while none is written. */
  caps: Record<Cap, string>
}

const text = (n: number | null): string => (n === null ? '' : String(n))

export function projectDraft(p: TeamProject | null): ProjectDraft {
  const deadline = p?.deadline ?? null
  return {
    name: p?.name ?? '',
    policy: p?.policy ?? '',
    deadline: deadline === null ? 'unset' : deadline === 'none' ? 'none' : 'some',
    deadlineText: deadline === null || deadline === 'none' ? '' : configDuration(deadline),
    models: p?.models ? [...p.models] : null,
    accounts: p?.accounts ? [...p.accounts] : null,
    caps: { max_concurrency: text(p?.max_concurrency ?? null), queue_limit: text(p?.queue_limit ?? null), queue_wait_s: text(p?.queue_wait_s ?? null) },
  }
}

export type ProjectProblem = 'nameMissing' | 'nameTilde' | 'nameNone' | 'nameTaken' | 'deadlineMissing' | 'deadlineBad' | 'pickOne' | 'range'
export type ProjectField = 'name' | 'deadline' | 'models' | 'accounts' | Cap

/** What is wrong with each field; `taken` are the names in use when the project is new, null when it is not. */
export function projectProblems(d: ProjectDraft, taken: readonly string[] | null): Partial<Record<ProjectField, ProjectProblem>> {
  const out: Partial<Record<ProjectField, ProjectProblem>> = {}
  const name = d.name.trim()
  if (taken !== null) {
    if (name === '') out.name = 'nameMissing'
    else if (name.startsWith('~')) out.name = 'nameTilde'
    else if (name === 'none') out.name = 'nameNone'
    else if (taken.includes(name)) out.name = 'nameTaken'
  }
  if (d.deadline === 'some') {
    const typed = d.deadlineText.trim()
    if (typed === '') out.deadline = 'deadlineMissing'
    else if (!parseGoDuration(typed)) out.deadline = 'deadlineBad'
  }
  if (d.models?.length === 0) out.models = 'pickOne'
  if (d.accounts?.length === 0) out.accounts = 'pickOne'
  for (const c of CAP_NAMES) {
    const typed = d.caps[c].trim()
    if (typed !== '' && !(/^\d{1,9}$/.test(typed) && Number(typed) <= CAPS[c])) out[c] = 'range'
  }
  return out
}

type Settings = Omit<UpdateProjectBody, 'name'>

const settingsOf = (d: ProjectDraft): Required<Settings> => ({
  policy: d.policy === '' ? null : d.policy,
  deadline: d.deadline === 'unset' ? null : d.deadline === 'none' ? 'none' : d.deadlineText.trim(),
  models: d.models && [...d.models].sort(),
  accounts: d.accounts && [...d.accounts].sort(),
  max_concurrency: d.caps.max_concurrency.trim() === '' ? null : Number(d.caps.max_concurrency),
  queue_limit: d.caps.queue_limit.trim() === '' ? null : Number(d.caps.queue_limit),
  queue_wait_s: d.caps.queue_wait_s.trim() === '' ? null : Number(d.caps.queue_wait_s),
})
const sameDeadline = (a: string | null, b: string | null): boolean => a === b || (a !== null && b !== null && a !== 'none' && b !== 'none' && parseGoDuration(a) === parseGoDuration(b))

/** The settings that differ from the project's own; null takes one away. */
export function projectPatch(p: TeamProject, d: ProjectDraft): Settings {
  const next = settingsOf(d)
  const now: Required<Settings> = { ...settingsOf(projectDraft(p)), deadline: p.deadline }
  const changed = Object.entries(next).filter(([k, v]) => {
    const old = now[k as keyof Settings]
    return k === 'deadline' ? !sameDeadline(old as string | null, v as string | null) : JSON.stringify(old) !== JSON.stringify(v)
  })
  return Object.fromEntries(changed) as Settings
}

/** A new project names only what is set. */
export const projectBody = (d: ProjectDraft): CreateProjectBody => ({ name: d.name.trim(), ...(Object.fromEntries(Object.entries(settingsOf(d)).filter(([, v]) => v !== null)) as Settings) })
