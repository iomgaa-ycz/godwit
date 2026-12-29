import type { RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { When } from '../../components/data/names'
import { PickList } from '../../components/keys/PickList'
import { AppLinkTo } from '../../components/ui/app-link'
import { Button } from '../../components/ui/button'
import { Chip } from '../../components/ui/badge'
import { Note } from '../../components/ui/note'
import { DescList, Na } from '../../components/ui/page'
import { Segmented } from '../../components/ui/segmented'
import { Sheet, SheetSection } from '../../components/ui/sheet'
import { changeUserAccess, useAccounts, useTeamWrite, type ModelAccess, type SourceAccess, type TeamUser } from '../../data'
import { poolModels, type PoolAccount } from '../../data/views/rules'
import { projectLink, teamLink, type AppLink } from '../../lib/links'
import { isEmpty, modelPick, sourcePick, userPatch, type UserEdits } from './access'
import { actsOf, RoleBadge, UserStatus, type UserAct } from './bits'
import { NS } from './i18n'
import { teamProblem } from './problem'
import '../../components/keys/keys.css'

const join = (a: readonly string[], b: readonly string[]): string[] => [...new Set([...a, ...b])].sort()
const NO_POOL: readonly PoolAccount[] = []

/** One user beside the list: what they belong to, what is granted or withheld from them alone, and what may be done to the account. */
export function UserSheet({ panel, user, self, edits, onEdit, onSaved, onAct, onClose, returnFocus }: { panel: RefObject<HTMLDivElement | null>; user: TeamUser; self: boolean; edits: UserEdits; onEdit: (e: UserEdits | null) => void; onSaved: (u: TeamUser) => void; onAct: (act: UserAct, from: HTMLElement) => void; onClose: () => void; returnFocus: () => HTMLElement | null }) {
  const { t } = useTranslation(NS)
  const pool = useAccounts().data?.accounts ?? NO_POOL
  const [run, state, reset] = useTeamWrite('team_user', changeUserAccess)
  const patch = userPatch(user, edits)
  const dirty = !isEmpty(patch)
  const problem = teamProblem(t, state)
  const acts = actsOf(user, self)
  const change = (e: UserEdits) => {
    if (state.error !== null) reset()
    onEdit(e)
  }
  /** Both buttons of the footer go dead under the press, and a dead button holds no focus. */
  const settle = () => panel.current?.focus({ preventScroll: true })
  const save = async () => {
    settle()
    const saved = await run({ id: user.id, ...patch })
    if (saved === null) return
    onSaved(saved)
    onEdit(null)
  }
  const kinds = user.role === 'admin' ? (['restrict'] as const) : (['extra', 'restrict'] as const)
  return (
    <Sheet
      ref={panel}
      open
      onOpenChange={(o) => {
        if (!o) onClose()
      }}
      // The list behind picks another user; what was ticked is given up by Esc or the close button alone.
      keepOpenOn={() => true}
      returnFocus={returnFocus}
      className="sheet sheet--floating acct-sheet team-sheet"
      title={user.username}
      footer={
        <>
          <Button variant="tertiary" size="sm" disabled={!dirty || state.pending} onClick={() => (settle(), reset(), onEdit(null))}>
            {t('reset')}
          </Button>
          <Button variant="primary" size="sm" disabled={!dirty || state.pending} aria-busy={state.pending} onClick={() => void save()}>
            {t('user.save')}
          </Button>
        </>
      }
    >
      <DescList
        items={[
          { label: t('role.label'), value: <RoleBadge role={user.role} /> },
          { label: t('members.col.status'), value: <UserStatus user={user} /> },
          {
            label: t('user.groups'),
            value: <Names names={user.groups} linkOf={(g) => teamLink('groups', { group: g })} />,
          },
          { label: t('user.created'), value: <When t={Date.parse(user.created_at)} /> },
          {
            label: t('user.projects'),
            wide: true,
            value: <Names names={user.projects} linkOf={(p) => projectLink(p)} mono={false} />,
          },
        ]}
      />
      {kinds.map((kind) => {
        const sources = `${kind}_sources` as const
        const models = `${kind}_models` as const
        return (
          <SheetSection key={kind} title={t(`user.${kind}`)}>
            <SourceField kind={kind} value={edits[sources] === undefined ? user[sources] : edits[sources]} had={user[sources]?.all === true} pool={pool} onChange={(v) => change({ [sources]: v })} />
            <ModelField kind={kind} value={edits[models] === undefined ? user[models] : edits[models]} had={user[models]?.all === true} pool={pool} onChange={(v) => change({ [models]: v })} />
          </SheetSection>
        )
      })}
      {problem ? <Note tone="error">{problem}</Note> : null}
      <SheetSection title={t('user.acts')}>
        {acts.some((a) => a !== 'disable') ? (
          <div className="team-acts-row">
            {acts
              .filter((a) => a !== 'disable')
              .map((a) => (
                <Button key={a} variant="secondary" size="sm" onClick={(e) => onAct(a, e.currentTarget)}>
                  {t(`user.${a}`)}
                </Button>
              ))}
            <BrowserOnly>{t('browserOnly')}</BrowserOnly>
          </div>
        ) : null}
        {acts.includes('disable') ? (
          <Button variant="tertiary" size="sm" className="team-disable" onClick={(e) => onAct('disable', e.currentTarget)}>
            {t('user.disable')}
          </Button>
        ) : null}
      </SheetSection>
    </Sheet>
  )
}

/** Names that lead somewhere, each whole in its own chip. A group's is an ASCII identifier; a project's may be in any letters and is set in Sans everywhere. */
function Names({ names, linkOf, mono = true }: { names: readonly string[]; linkOf: (name: string) => AppLink; mono?: boolean }) {
  if (names.length === 0) return <Na />
  return (
    <ul className="team-names">
      {names.map((n) => (
        <li key={n}>
          <Chip mono={mono}>
            <AppLinkTo link={linkOf(n)} className="id-link">
              {n}
            </AppLinkTo>
          </Chip>
        </li>
      ))}
    </ul>
  )
}

type Kind = 'extra' | 'restrict'
type State = 'unset' | 'all' | 'some'
const stateOf = (v: { all?: boolean } | null): State => (v === null ? 'unset' : v.all === true ? 'all' : 'some')

/** Not set, everything, or a list. A limit to everything limits nothing, so it is offered only where one is written. */
function Mode({ of, kind, value, had, onChange }: { of: 'sources' | 'models'; kind: Kind; value: State; had: boolean; onChange: (s: State) => void }) {
  const { t } = useTranslation(NS)
  const states: State[] = kind === 'extra' || had ? ['unset', 'all', 'some'] : ['unset', 'some']
  return (
    <div className="team-mode">
      <span>{t(`user.${of}`)}</span>
      <Segmented<State> label={`${t(`user.${kind}`)} ${t(`user.${of}`)}`} value={value} onChange={onChange} options={states.map((s) => ({ value: s, label: t(`user.${s}`) }))} />
    </div>
  )
}

const mono = (o: string) => <span className="mono">{o}</span>

function SourceField({ kind, value, had, pool, onChange }: { kind: Kind; value: SourceAccess | null; had: boolean; pool: readonly PoolAccount[]; onChange: (v: SourceAccess | null) => void }) {
  const { t } = useTranslation(NS)
  const pick = sourcePick(value)
  const tags = [...new Set(pool.flatMap((a) => a.source_tags))]
  const ids = pool.map((a) => a.id)
  const set = (p: Partial<typeof pick>) => onChange({ source_tags: pick.source_tags, accounts: pick.accounts, ...p })
  return (
    <div className="team-field">
      <Mode of="sources" kind={kind} value={stateOf(value)} had={had} onChange={(s) => onChange(s === 'unset' ? null : s === 'all' ? { all: true } : { source_tags: [], accounts: [] })} />
      {stateOf(value) === 'some' ? (
        <>
          <PickList legend={t('user.tags')} options={join(tags, pick.source_tags)} picked={pick.source_tags} onChange={(source_tags) => set({ source_tags })} label={mono} aside={(o) => (tags.includes(o) ? null : t('exact.lost'))} />
          <PickList legend={t('user.accounts')} options={join(ids, pick.accounts)} picked={pick.accounts} onChange={(accounts) => set({ accounts })} label={mono} aside={(o) => (ids.includes(o) ? null : t('exact.lost'))} />
          {pick.source_tags.length + pick.accounts.length === 0 ? <Empty kind={kind} /> : null}
        </>
      ) : null}
    </div>
  )
}

function ModelField({ kind, value, had, pool, onChange }: { kind: Kind; value: ModelAccess | null; had: boolean; pool: readonly PoolAccount[]; onChange: (v: ModelAccess | null) => void }) {
  const { t } = useTranslation(NS)
  const pick = modelPick(value)
  const live = poolModels(pool)
  return (
    <div className="team-field">
      <Mode of="models" kind={kind} value={stateOf(value)} had={had} onChange={(s) => onChange(s === 'unset' ? null : s === 'all' ? { all: true } : { models: [] })} />
      {stateOf(value) === 'some' ? (
        <>
          <PickList titled legend={t('user.models')} options={join(live, pick.models)} picked={pick.models} onChange={(models) => onChange({ models })} label={mono} aside={(o) => (live.includes(o) ? null : t('exact.lost'))} />
          {pick.models.length === 0 ? <Empty kind={kind} /> : null}
        </>
      ) : null}
    </div>
  )
}

function Empty({ kind }: { kind: Kind }) {
  const { t } = useTranslation(NS)
  return <p className={kind === 'restrict' ? 'team-warn' : 'team-quiet'}>{t(kind === 'extra' ? 'user.emptyExtra' : 'user.emptyRestrict')}</p>
}
