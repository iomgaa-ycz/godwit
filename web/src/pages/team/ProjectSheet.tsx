import { X } from 'lucide-react'
import { useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { PickList } from '../../components/keys/PickList'
import { Badge, Chip } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { AlertDialog } from '../../components/ui/dialog'
import { Field, Input, Select, useFieldId } from '../../components/ui/field'
import { Joined } from '../../components/ui/joined'
import { Note } from '../../components/ui/note'
import { DescList, Na } from '../../components/ui/page'
import { Segmented } from '../../components/ui/segmented'
import { Sheet, SheetSection } from '../../components/ui/sheet'
import { createProject, deleteProject, grantProjectMember, revokeProjectMember, updateProject, useAccounts, useConfig, useTeamUsers, useTeamWrite, type TeamProject } from '../../data'
import { poolModels } from '../../data/views/rules'
import { isEmpty } from './access'
import { deadlineWord } from './bits'
import { NS } from './i18n'
import { teamProblem } from './problem'
import { CAP_NAMES, CAPS, projectBody, projectDraft, projectPatch, projectProblems, type ProjectDraft, type ProjectField } from './projectForm'
import '../../components/keys/keys.css'

const join = (a: readonly string[], b: readonly string[]): string[] => [...new Set([...a, ...b])].sort()

/** A project beside the list, or a new one when `project` is null. One of the configuration file shows its settings and takes members alone. */
export function ProjectSheet({ project, taken, manage, onClose, onSaved, onDeleted, returnFocus }: { project: TeamProject | null; taken: readonly string[]; manage: boolean; onClose: () => void; onSaved: (p: TeamProject) => void; onDeleted: (name: string) => void; returnFocus: () => HTMLElement | null }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('project')
  const [draft, setDraft] = useState<ProjectDraft>(() => projectDraft(project))
  const [tried, setTried] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const panel = useRef<HTMLDivElement>(null)
  const [create, created, forgetCreate] = useTeamWrite('team_project', createProject)
  const [update, updated, forgetUpdate] = useTeamWrite('team_project', updateProject)
  const writable = manage && project?.origin !== 'config'
  const state = project ? updated : created
  const problems = projectProblems(draft, project ? null : taken)
  const patch = project ? projectPatch(project, draft) : null
  const clean = Object.keys(problems).length === 0
  const changed = patch === null || !clean || !isEmpty(patch)
  const failed = teamProblem(t, state)

  const set = (next: Partial<ProjectDraft>) => {
    if (state.error !== null) (project ? forgetUpdate : forgetCreate)()
    setDraft((d) => ({ ...d, ...next }))
  }
  /** Save and reset go dead under the press, and a dead button holds no focus. */
  const settle = () => panel.current?.focus({ preventScroll: true })
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (state.pending || !changed) return
    setTried(true)
    if (!clean) return
    // Enter in a field leaves the focus in that field.
    if ((e.nativeEvent as SubmitEvent).submitter === document.activeElement) settle()
    const saved = project ? await update({ name: project.name, ...patch }) : await create(projectBody(draft))
    if (saved === null) return
    setTried(false)
    setDraft(projectDraft(saved))
    onSaved(saved)
  }
  return (
    <Sheet
      ref={panel}
      open
      onOpenChange={(o) => {
        if (!o) onClose()
      }}
      keepOpenOn={() => true}
      returnFocus={returnFocus}
      className="sheet sheet--floating acct-sheet team-sheet"
      title={project?.name ?? t('project.create')}
      footer={
        writable ? (
          <>
            {project && !project.is_personal ? (
              <Button variant="tertiary" size="sm" className="team-disable team-sheet__delete" onClick={() => setDeleting(true)}>
                {t('project.delete')}
              </Button>
            ) : null}
            <Button variant="secondary" size="sm" disabled={project !== null && !changed} onClick={() => (project ? (settle(), set(projectDraft(project))) : onClose())}>
              {t(project ? 'reset' : 'cancel')}
            </Button>
            <Button type="submit" form={id} variant="primary" size="sm" disabled={!changed || state.pending} aria-busy={state.pending}>
              {t(project ? 'project.save' : 'project.createDo')}
            </Button>
          </>
        ) : undefined
      }
    >
      {project ? (
        <p className="team-origin">
          <Chip>{`origin: ${project.origin}`}</Chip>
          {project.is_personal ? <Badge tone="gray">{t('origin.personal')}</Badge> : null}
          {project.origin === 'config' ? <span className="team-quiet">{t('origin.configHint')}</span> : null}
        </p>
      ) : null}
      {writable ? (
        <form id={id} className="team-form team-project" aria-label={t(project ? 'project.settings' : 'project.create')} noValidate onSubmit={(e) => void submit(e)}>
          {failed ? <Note tone="error">{failed}</Note> : null}
          <Settings id={id} project={project} draft={draft} set={set} problems={problems} tried={tried} />
        </form>
      ) : project ? (
        <SheetSection title={t('project.settings')}>
          <ReadOnly project={project} />
        </SheetSection>
      ) : null}
      {project ? <Members project={project} manage={manage} /> : null}
      {deleting && project ? <DeleteProject project={project} onClose={() => setDeleting(false)} onDeleted={() => onDeleted(project.name)} /> : null}
    </Sheet>
  )
}

function Settings({ id, project, draft, set, problems, tried }: { id: string; project: TeamProject | null; draft: ProjectDraft; set: (d: Partial<ProjectDraft>) => void; problems: ReturnType<typeof projectProblems>; tried: boolean }) {
  const { t } = useTranslation(NS)
  const config = useConfig().data
  const pool = useAccounts().data?.accounts ?? []
  const policies = join(config?.policies.map((p) => p.name) ?? [], draft.policy === '' ? [] : [draft.policy])
  const models = poolModels([...pool, { id: '', source_tags: [], models: config?.models.map((m) => m.model) ?? [] }])
  const accounts = pool.map((a) => a.id)
  /** What is merely missing waits for the first try to save. */
  const say = (f: ProjectField, max?: number): string | undefined => {
    const p = problems[f]
    if (p === undefined || (!tried && (p === 'nameMissing' || p === 'deadlineMissing' || p === 'pickOne'))) return undefined
    return t(`project.problem.${p}`, { max })
  }
  const lists = [
    { of: 'models', offered: models, picked: draft.models },
    { of: 'accounts', offered: accounts, picked: draft.accounts },
  ] as const
  return (
    <>
      {project === null ? (
        <Field label={t('project.name')} htmlFor={`${id}-name`} error={say('name')}>
          <Input id={`${id}-name`} size="md" autoFocus autoComplete="off" autoCapitalize="none" spellCheck={false} value={draft.name} invalid={say('name') !== undefined} onChange={(e) => set({ name: e.target.value })} />
        </Field>
      ) : null}
      <Field label={t('project.policy')} htmlFor={`${id}-policy`}>
        <Select id={`${id}-policy`} size="md" value={draft.policy} onChange={(e) => set({ policy: e.target.value })}>
          <option value="">{t('project.policyUnset')}</option>
          {policies.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </Select>
      </Field>
      <div className="team-field">
        <Choice title={t('project.deadline')}>
          <Segmented
            label={t('project.deadlineKind')}
            value={draft.deadline}
            onChange={(deadline) => set({ deadline })}
            options={[
              { value: 'unset', label: t('project.unset') },
              { value: 'none', label: t('project.noLimit') },
              { value: 'some', label: t('project.some') },
            ]}
          />
        </Choice>
        {draft.deadline === 'some' ? (
          <Field label={<span className="sr-only">{t('project.deadline')}</span>} htmlFor={`${id}-deadline`} hint={t('project.deadlineHint')} error={say('deadline')}>
            <Input id={`${id}-deadline`} size="md" className="mono" autoComplete="off" spellCheck={false} value={draft.deadlineText} invalid={say('deadline') !== undefined} onChange={(e) => set({ deadlineText: e.target.value })} />
          </Field>
        ) : null}
      </div>
      {CAP_NAMES.map((c) => (
        <Field key={c} label={t(`project.cap.${c}`)} htmlFor={`${id}-${c}`} hint={t('project.capHint', { max: CAPS[c] })} error={say(c, CAPS[c])}>
          <Input id={`${id}-${c}`} size="md" inputMode="numeric" autoComplete="off" value={draft.caps[c]} invalid={problems[c] !== undefined} onChange={(e) => set({ caps: { ...draft.caps, [c]: e.target.value } })} />
        </Field>
      ))}
      {lists.map(({ of, offered, picked }) => (
        <div key={of} className="team-field">
          <Choice title={t(`project.${of}`)}>
            <Segmented
              label={t(`project.${of}`)}
              value={picked === null ? 'all' : 'some'}
              onChange={(v) => set({ [of]: v === 'all' ? null : (project?.[of] ?? []) })}
              options={[
                { value: 'all', label: t('project.allModels') },
                { value: 'some', label: t('project.some') },
              ]}
            />
          </Choice>
          {picked === null ? null : (
            <PickList titled legend={t(`project.${of}`)} options={join(offered, picked)} picked={picked} onChange={(next) => set({ [of]: next })} label={(o) => <span className="mono">{o}</span>} aside={(o) => (offered.includes(o) ? null : t('project.lost'))} />
          )}
          {say(of) ? (
            <p className="field__error" role="alert">
              {say(of)}
            </p>
          ) : null}
        </div>
      ))}
    </>
  )
}

function Choice({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="team-mode">
      <span>{title}</span>
      {children}
    </div>
  )
}

function ReadOnly({ project: p }: { project: TeamProject }) {
  const { t } = useTranslation(NS)
  const mono = (v: string) => (
    <span key={v} className="mono">
      {v}
    </span>
  )
  const list = (v: string[] | null) => (v === null ? t('project.allModels') : v.length === 0 ? <Na /> : <Joined items={v.map(mono)} />)
  const cap = (v: number | null) => (v === null ? <Na /> : v === 0 ? t('projects.unlimited') : v)
  return (
    <DescList
      items={[
        { label: t('project.policy'), value: p.policy === null ? <Na /> : mono(p.policy) },
        { label: t('project.deadline'), value: p.deadline === null ? <Na /> : deadlineWord(p.deadline, t) },
        ...CAP_NAMES.map((c) => ({ label: t(`project.cap.${c}`), value: cap(p[c]) })),
        { label: t('project.models'), value: list(p.models), wide: true },
        { label: t('project.accounts'), value: list(p.accounts), wide: true },
      ]}
    />
  )
}

/** Who may report the project. Each grant and removal is a write of its own, in force at once. */
function Members({ project, manage }: { project: TeamProject; manage: boolean }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('seat')
  const users = useTeamUsers().data?.users
  const [picked, setPicked] = useState('')
  const [grant, granted, forgetGrant] = useTeamWrite('team_project', grantProjectMember)
  const [revoke, revoked, forgetRevoke] = useTeamWrite('team_project', revokeProjectMember)
  const list = useRef<HTMLDivElement>(null)
  if (project.is_personal)
    return (
      <SheetSection title={t('project.members')}>
        <p className="team-quiet">{t('project.personal', { name: project.name.slice(1) })}</p>
      </SheetSection>
    )
  const offered = (users ?? []).filter((u) => u.status === 'active' && !project.members.some((m) => m.user_id === u.id))
  const user = offered.some((u) => u.id === picked) ? picked : ''
  const pending = granted.pending || revoked.pending
  const problem = teamProblem(t, granted) ?? teamProblem(t, revoked)
  const add = async () => {
    forgetRevoke()
    if ((await grant({ user_id: user, project: project.name })) === null) return
    setPicked('')
    list.current?.focus({ preventScroll: true })
  }
  const remove = async (user_id: string) => {
    forgetGrant()
    if ((await revoke({ user_id, project: project.name })) !== null) list.current?.focus({ preventScroll: true })
  }
  return (
    <SheetSection title={t('project.members')} aside={<span className="tnum">{project.members.length}</span>}>
      {problem ? <Note tone="error">{problem}</Note> : null}
      <div ref={list} tabIndex={-1} role="group" aria-label={t('project.members')} className="team-seats">
        {project.members.length === 0 ? <p className="team-quiet">{t('project.membersNone')}</p> : null}
        {project.members.map((m) => (
          <div key={m.user_id} className="team-seat">
            <span>{m.username}</span>
            {manage ? (
              <Button variant="ghost" size="xs" icon disabled={pending} aria-label={t('project.revoke', { name: m.username })} onClick={() => void remove(m.user_id)}>
                <X size={14} strokeWidth={2} aria-hidden="true" />
              </Button>
            ) : null}
          </div>
        ))}
      </div>
      {manage && offered.length > 0 ? (
        <div className="team-add">
          <Select id={id} size="md" aria-label={t('project.add')} value={user} onChange={(e) => setPicked(e.target.value)}>
            <option value="">{t('project.pick')}</option>
            {offered.map((u) => (
              <option key={u.id} value={u.id}>
                {u.username}
              </option>
            ))}
          </Select>
          <Button variant="secondary" size="md" disabled={user === '' || pending} onClick={() => void add()}>
            {t('project.grant')}
          </Button>
        </div>
      ) : null}
    </SheetSection>
  )
}

function DeleteProject({ project, onClose, onDeleted }: { project: TeamProject; onClose: () => void; onDeleted: () => void }) {
  const { t } = useTranslation(NS)
  const [run, state] = useTeamWrite('team_project', deleteProject)
  const n = project.members.length
  const problem = teamProblem(t, state)
  return (
    <AlertDialog
      open
      onOpenChange={(o) => {
        if (!o && !state.pending) onClose()
      }}
      title={t('project.deleteTitle', { name: project.name })}
      description={t('project.deleteText', { count: n, n })}
      cancelLabel={t('cancel')}
      confirmLabel={t('project.delete')}
      pending={state.pending}
      onConfirm={() => void run(project.name).then((done) => done && onDeleted())}
    >
      {problem ? <Note tone="error">{problem}</Note> : null}
    </AlertDialog>
  )
}
