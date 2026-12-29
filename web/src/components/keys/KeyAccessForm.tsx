import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { liveNow, type KeyAccessFields } from '../../data'
import { fmtWhole } from '../../lib/format'
import { BrowserOnly } from '../account/BrowserOnly'
import { ProjectName } from '../data/names'
import { Button } from '../ui/button'
import { Field, Input, Select, Textarea, useFieldId } from '../ui/field'
import { Note } from '../ui/note'
import { Segmented } from '../ui/segmented'
import { NS_KEYS } from './i18n'
import { PickList } from './PickList'
import { keyProblem, type KeyWriteState } from './problem'
import { boundsOf, draftOf, endOf, fieldsOf, LIFETIMES, problemsOf, type KeyChoices, type KeyDraft, type KeyItem, type KeyProblem, type Lifetime, type NoProject } from './scope'

/** An administrator may adjust a key either way; its owner may only narrow it. */
export type KeyFormTarget =
  | { mode: 'create'; scope: 'admin' | 'member'; base?: null; parent?: null }
  /** `base` is the key above the new one. */
  | { mode: 'derive'; scope: 'admin' | 'member'; base: KeyItem; parent?: null }
  /** `base` is the key itself, `parent` the one above it if there is one. */
  | { mode: 'adjust'; scope: 'admin'; base: KeyItem; parent?: KeyItem | null }
  | { mode: 'narrow'; scope: 'member'; base: KeyItem; parent?: KeyItem | null }

export type KeyAccessFormProps = KeyFormTarget & {
  /** What the owner of the key may use at all, read before the form is drawn: a new key starts from it. */
  choices: KeyChoices
  /** The write this form feeds; its failure is told here. */
  state: KeyWriteState
  /**
   * `access` holds what was set, or for a key that is there what changed; an
   * absent field stays as it is and null removes the limit. The caller adds the
   * `owner_id`, `parent_id` or `id` its route wants.
   */
  onSubmit: (access: KeyAccessFields, name: string) => void
  onCancel: () => void
  /** The project a new key starts with. */
  project?: string
  /** Whose reach `choices` tells. When it changes, what was chosen from the former choices goes; the name, the term and the addresses stay. */
  scopeKey?: string
  /** Fields of the page's own, under the name: whose key it is. */
  children?: ReactNode
  /** False while a field of `children` still misses its value. */
  complete?: boolean
}

/** Create, derive, adjust and narrow a key. Another mode or key is another form: what was typed does not carry over. */
export function KeyAccessForm(props: KeyAccessFormProps) {
  return <AccessForm key={`${props.mode} ${props.base?.id ?? ''}`} {...props} />
}

function Limit({ legend, limited, stays, inherits, onChange, children }: { legend: string; limited: boolean; stays: boolean; inherits: boolean; onChange: (limited: boolean) => void; children: ReactNode }) {
  const { t } = useTranslation(NS_KEYS)
  return (
    <section className="keyform__part">
      <div className="keyform__head">
        <h3 className="keyform__title">{legend}</h3>
        {stays ? null : (
          <Segmented
            label={t('form.limitOf', { what: legend })}
            value={limited ? 'some' : 'any'}
            onChange={(v) => onChange(v === 'some')}
            options={[
              { value: 'any', label: t(inherits ? 'form.same' : 'form.any') },
              { value: 'some', label: t('form.some') },
            ]}
          />
        )}
      </div>
      {limited ? children : null}
    </section>
  )
}

function AccessForm({ mode, base = null, parent = null, choices, state, onSubmit, onCancel, project, scopeKey = '', children, complete = true }: KeyAccessFormProps) {
  const { t } = useTranslation(NS_KEYS)
  const id = useFieldId('key')
  const bounds = boundsOf(mode, choices, base, parent)
  const [draft, setDraft] = useState<KeyDraft>(() => draftOf(mode, bounds, base, project))
  const [now, setNow] = useState(liveNow)
  const [scope, setScope] = useState(scopeKey)
  /** The write as it stood when the choices last changed: a failure from before is not one of what stands here now. */
  const [past, setPast] = useState<KeyWriteState | null>(null)
  if (scope !== scopeKey) {
    setScope(scopeKey)
    setPast(state)
    setDraft((d) => ({ ...draftOf(mode, bounds, base, project), kind: bounds.kind ?? d.kind, name: d.name, life: d.life, until: d.until, networks: d.networks }))
  }
  const set = (patch: Partial<KeyDraft>) => {
    setNow(liveNow())
    setDraft((d) => ({ ...d, ...patch }))
  }
  const fresh = mode === 'create' || mode === 'derive'
  const fields = fieldsOf(mode, draft, base, now)
  const problems = problemsOf(mode, draft, bounds, fields, now)
  const ready = complete && Object.keys(problems).length === 0 && (fresh || Object.keys(fields).length > 0) && !state.pending
  /** What is merely missing is said quietly; what was typed and cannot stand is an error. */
  const missing = (p: KeyProblem | undefined) => (p?.endsWith('Missing') ? t(`form.problem.${p}`) : undefined)
  const wrong = (p: KeyProblem | undefined) => (p && !p.endsWith('Missing') ? t(`form.problem.${p}`) : undefined)
  const failed = state === past ? null : keyProblem(t, state, fresh ? 'failed.issueUnknown' : 'failed.saveUnknown')
  const above = mode === 'derive' ? base : parent

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!ready) return
    // The clock may have passed the chosen instant since the last change.
    const at = liveNow()
    const last = fieldsOf(mode, draft, base, at)
    if (Object.keys(problemsOf(mode, draft, bounds, last, at)).length > 0) return setNow(at)
    onSubmit(last, draft.name.trim())
  }

  const lives = LIFETIMES.filter((l) => {
    if (l === 'keep') return !fresh
    if (l === 'never') return fresh || (mode === 'adjust' && base?.expires_at !== null)
    const end = l === 'custom' ? null : endOf({ life: l, until: '' }, now)
    return bounds.latest === null || end == null || end <= Date.parse(bounds.latest)
  })
  const lifeWord = (l: Lifetime) =>
    l === 'keep' ? t('form.life.keep', { at: base?.expires_at ? fmtWhole(base.expires_at) : t('form.never') }) : l === 'never' || l === 'custom' ? t(`form.life.${l}`) : t('form.life.days', { n: l })
  const lost = (offered: readonly string[]) => (o: string) => (offered.includes(o) ? null : t('form.lost'))
  const mono = (o: string) => <span className="mono">{o}</span>
  const accountIds = choices.accounts.map((a) => a.id)
  const sources = draft.sources

  return (
    <form className="keyform" aria-label={t(`form.title.${mode}`)} onSubmit={submit}>
      <div className="keyform__notes">
        <BrowserOnly>{t('browserOnly')}</BrowserOnly>
        {mode === 'narrow' ? <p>{t('form.narrowHint')}</p> : null}
        {above ? (
          <p>
            {t('form.parent')} <span className="keyform__parent">{above.name}</span> · {t('form.parentHint')}
          </p>
        ) : null}
      </div>
      {failed ? <Note tone="error">{failed}</Note> : null}
      {fresh ? (
        <Field label={t('form.name')} htmlFor={`${id}-name`} error={wrong(problems.name)}>
          <Input id={`${id}-name`} size="md" autoFocus autoComplete="off" value={draft.name} invalid={problems.name === 'nameLong'} onChange={(e) => set({ name: e.target.value })} />
        </Field>
      ) : null}
      {children}

      <section className="keyform__part">
        <div className="keyform__head">
          <h3 className="keyform__title">{t('form.project')}</h3>
          {bounds.kind === null ? (
            <Segmented
              label={t('form.kindLabel')}
              value={draft.kind}
              onChange={(kind) => set({ kind })}
              options={[
                { value: 'bound', label: t('form.kind.bound') },
                { value: 'list', label: t('form.kind.list') },
              ]}
            />
          ) : null}
        </div>
        {fresh || bounds.kind === null ? null : <p className="field__hint">{t(`form.kindFixed.${bounds.kind}`)}</p>}
        {draft.kind === 'bound' ? (
          <Select size="md" aria-label={t('form.project')} value={draft.bound} disabled={mode === 'narrow'} onChange={(e) => set({ bound: e.target.value })}>
            {draft.bound === '' ? <option value="">{t(bounds.projects.length === 0 ? 'form.noProjects' : 'form.pickProject')}</option> : null}
            {bounds.projects.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </Select>
        ) : (
          <>
            <PickList titled legend={t('form.project')} options={bounds.projects} picked={draft.projects} onChange={(projects) => set({ projects })} label={(p) => <ProjectName project={p} link={false} />} aside={lost(choices.projects)} />
            <Field label={t('form.noProject')} htmlFor={`${id}-none`}>
              <Select id={`${id}-none`} size="md" value={draft.noProject} onChange={(e) => set({ noProject: e.target.value as NoProject })}>
                {bounds.noProject.map((v) => (
                  <option key={v} value={v}>
                    {t(`form.onNone.${v}`)}
                  </option>
                ))}
              </Select>
            </Field>
          </>
        )}
        {problems.project === 'projectsMissing' ? <p className="field__hint">{missing(problems.project)}</p> : null}
      </section>

      <Limit legend={t('form.models')} limited={draft.models !== null} stays={bounds.modelsStay} inherits={bounds.inherits} onChange={(on) => set({ models: on ? [] : null })}>
        <PickList titled legend={t('form.models')} options={bounds.models} picked={draft.models ?? []} onChange={(models) => set({ models })} label={mono} aside={lost(choices.models)} />
        {problems.models ? <p className="field__hint">{missing(problems.models)}</p> : null}
      </Limit>

      <Limit legend={t('form.sources')} limited={sources !== null} stays={bounds.sourcesStay} inherits={bounds.inherits} onChange={(on) => set({ sources: on ? { source_tags: [], accounts: [] } : null })}>
        {sources ? (
          <>
            <PickList legend={t('form.tags')} options={bounds.source_tags} picked={sources.source_tags} onChange={(source_tags) => set({ sources: { ...sources, source_tags } })} label={mono} aside={lost(choices.source_tags)} />
            <PickList legend={t('form.accounts')} options={bounds.accounts} picked={sources.accounts} onChange={(accounts) => set({ sources: { ...sources, accounts } })} label={mono} aside={lost(accountIds)} />
          </>
        ) : null}
        {problems.sources ? <p className="field__hint">{missing(problems.sources)}</p> : null}
      </Limit>

      <Field label={t('form.expires')} htmlFor={`${id}-life`}>
        <Select id={`${id}-life`} size="md" value={draft.life} onChange={(e) => set({ life: e.target.value as Lifetime })}>
          {lives.map((l) => (
            <option key={l} value={l}>
              {lifeWord(l)}
            </option>
          ))}
        </Select>
      </Field>
      {draft.life === 'custom' ? (
        <Field label={t('form.until')} htmlFor={`${id}-until`} error={wrong(problems.expires)} hint={missing(problems.expires)}>
          <Input id={`${id}-until`} type="datetime-local" size="md" value={draft.until} invalid={wrong(problems.expires) !== undefined} onChange={(e) => set({ until: e.target.value })} />
        </Field>
      ) : null}

      <Field label={t('form.networks')} htmlFor={`${id}-net`} error={wrong(problems.networks)} hint={bounds.networks.length > 0 ? t('form.networksOuter', { list: bounds.networks.join(', ') }) : t('form.networksHint')}>
        <Textarea id={`${id}-net`} className="keyform__networks" rows={3} spellCheck={false} autoComplete="off" value={draft.networks} invalid={problems.networks !== undefined} onChange={(e) => set({ networks: e.target.value })} />
      </Field>

      <div className="keyform__acts">
        <Button variant="secondary" size="sm" disabled={state.pending} onClick={onCancel}>
          {t('cancel')}
        </Button>
        <Button type="submit" variant="primary" size="sm" disabled={!ready} aria-busy={state.pending}>
          {t(`form.submit.${mode}`)}
        </Button>
      </div>
    </form>
  )
}
