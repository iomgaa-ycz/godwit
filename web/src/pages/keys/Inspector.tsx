import { ArrowUpRight, Ban, Pencil, Plus, RotateCw } from 'lucide-react'
import { useId, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { openRescueDrawer } from '../../components/blocks/rescueHost'
import { accountsInScope, effectiveAccounts, KeyFact, KeyScopeSummary, KeyStatus, type useGrants } from '../../components/keys'
import { NS_KEYS } from '../../components/keys/i18n'
import { AreaCurve } from '../../components/data/AreaCurve'
import { When } from '../../components/data/names'
import { OutcomeWord } from '../../components/data/Outcome'
import { UsageTotal } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { Chip } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { CopyButton } from '../../components/ui/copy-button'
import { Tooltip } from '../../components/ui/tooltip'
import { useCallList, useCallsStats, type useTeamKey, type CallRow, type TeamKey, type WireAccount } from '../../data'
import { deliveryOf, fillBuckets } from '../../data/views/stats'
import { fmtInt, fmtShare, fmtWaitParts, fmtWhole } from '../../lib/format'
import { callLink, callsLink, keysLink, projectLink, teamLink, type Search } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { SlotOutlet } from '../../runtime'
import { NS } from './i18n'

export const MAX_ACTIVE_CHILDREN = 16

export type KeyAct = 'derive' | 'rotate' | 'adjust' | 'disable'

function Acts({ item, activeChildren, onAct }: { item: TeamKey; activeChildren: number | null; onAct: (act: KeyAct, opener: HTMLElement) => void }) {
  const { t } = useTranslation(NS)
  const { t: k } = useTranslation(NS_KEYS)
  const hintId = useId()
  if (item.status === 'disabled') return <p className="keys-note">{t('acts.archived')}</p>
  const active = item.status === 'active'
  const child = item.parent_id !== null
  const hint = !active ? t('acts.expired') : child ? t('acts.onlyRoot') : (activeChildren ?? 0) >= MAX_ACTIVE_CHILDREN ? t('acts.full', { max: MAX_ACTIVE_CHILDREN }) : null
  const button = (act: KeyAct, word: string, icon: ReactNode, enabled = true) => (
    <Button variant="secondary" size="sm" disabled={!enabled} aria-describedby={enabled || hint === null ? undefined : hintId} onClick={(e) => onAct(act, e.currentTarget)}>
      {icon}
      {word}
    </Button>
  )
  return (
    <div className="keys-acts" role="group" aria-label={t('acts.label')}>
      <div className="keys-acts__row">
        <div className="keys-acts__session" role="group" aria-label={t('acts.session')}>
          {button('derive', k('form.title.derive'), <Plus size={14} strokeWidth={2} aria-hidden="true" />, hint === null)}
          {button('rotate', k('rotate.confirm'), <RotateCw size={14} strokeWidth={2} aria-hidden="true" />, active)}
          {button('adjust', k('form.title.adjust'), <Pencil size={14} strokeWidth={2} aria-hidden="true" />)}
          <BrowserOnly>{t('browserOnly')}</BrowserOnly>
        </div>
        <Button variant="tertiary" size="sm" className="keys-acts__stop" onClick={(e) => onAct('disable', e.currentTarget)}>
          <Ban size={14} strokeWidth={2} aria-hidden="true" />
          {k('disable.confirm')}
        </Button>
      </div>
      {hint ? (
        <p id={hintId} className="keys-note">
          {hint}
        </p>
      ) : null}
    </div>
  )
}

function OutOfScope({ item, parent, accounts, ownerAccounts }: { item: TeamKey; parent: TeamKey | null; accounts: readonly WireAccount[]; ownerAccounts: ReadonlySet<string> }) {
  const { t } = useTranslation(NS)
  const inside = new Set(accountsInScope(accounts, item, parent, ownerAccounts).map((a) => a.id))
  const above = new Set(parent === null ? [] : accountsInScope(accounts, parent, null, ownerAccounts).map((a) => a.id))
  const out = accounts.filter((a) => !inside.has(a.id)).sort((a, b) => Number(above.has(b.id)) - Number(above.has(a.id)) || a.id.localeCompare(b.id))
  if (out.length === 0) return null
  return (
    <div className="keys-out">
      <span className="keys-note">{t('out.label')}</span>
      <div className="capsules">
        {out.map((a) => {
          const words = t(above.has(a.id) ? 'out.narrowed' : 'out.beyond', { id: a.id })
          return (
            <Tooltip key={a.id} delay={0} content={words}>
              <span className="capsule keys-out__capsule" tabIndex={0} role="img" aria-label={words} />
            </Tooltip>
          )
        })}
      </div>
    </div>
  )
}

function RecentCall({ call }: { call: CallRow }) {
  const { t, i18n } = useTranslation(NS)
  const open = t('recent.open', { id: call.id })
  return (
    <li className="keys-call">
      <button
        type="button"
        className="keys-call__row"
        onClick={(e) => openRescueDrawer({ id: call.id, processStart: call.process_start, model: call.model ?? undefined, project: call.project, sourceEl: e.currentTarget })}
      >
        <span className="keys-call__when">
          <When t={Date.parse(call.started_at)} />
        </span>
        <span className={['keys-call__model', call.model ? monoClass(call.model) : undefined].filter(Boolean).join(' ')}>{call.model ?? '—'}</span>
        <span className="keys-call__outcome">
          <OutcomeWord call={call} />
        </span>
        <span className="keys-call__dur tnum">{call.duration_ms === null ? '—' : fmtWaitParts(call.duration_ms, i18n.language)}</span>
      </button>
      <Tooltip content={open}>
        <AppLinkTo link={callLink(call.id, call.process_start)} className="keys-call__go" aria-label={open}>
          <ArrowUpRight size={14} strokeWidth={2} aria-hidden="true" />
        </AppLinkTo>
      </Tooltip>
    </li>
  )
}

function Traffic({ id }: { id: string }) {
  const { t, i18n } = useTranslation(NS)
  const stats = useCallsStats({ period: '7d', key_id: id })
  const recent = useCallList({ period: '7d', key_id: id, sort_by: 'start', order: 'desc', limit: 8 })
  const answer = stats.data
  const buckets = useMemo(() => (answer ? fillBuckets(answer.window, answer.bucket_ms, answer.buckets) : []), [answer])
  const delivery = answer ? deliveryOf(answer.total) : null
  return (
    <>
      <section className="keys-part" aria-label={t('use.title')}>
        <h3 className="keys-part__title">{t('use.title')}</h3>
        {answer === undefined || delivery === null ? (
          <DataState query={stats} />
        ) : answer.total.calls === 0 ? (
          <p className="keys-note">{t('use.noCalls')}</p>
        ) : (
          <>
            <dl className="keys-sums">
              <div>
                <dt>{t('editorial.requests')}</dt>
                <dd className="tnum">{fmtInt(answer.total.calls, i18n.language)}</dd>
              </div>
              <div>
                <dt>{t('editorial.deliveryRate')}</dt>
                <dd className="tnum">{delivery.rate === null ? '—' : fmtShare(delivery.rate)}</dd>
              </div>
              <div>
                <dt>{t('editorial.usageToken')}</dt>
                <dd className="tnum">
                  <UsageTotal usage={answer.total.usage} />
                </dd>
              </div>
            </dl>
            <AreaCurve buckets={buckets} height={136} label={t('use.curve')} />
          </>
        )}
        <StaleNote query={stats} />
      </section>
      <section className="keys-part" aria-label={t('recent.title')}>
        <div className="keys-part__head">
          <h3 className="keys-part__title">{t('recent.title')}</h3>
          <AppLinkTo link={callsLink({ key_id: id })} className="link">
            {t('recent.all')}
          </AppLinkTo>
        </div>
        {recent.data === undefined ? (
          <DataState query={recent} />
        ) : recent.data.rows.length === 0 ? (
          <p className="keys-note">{t('use.noCalls')}</p>
        ) : (
          <ul className="keys-calls">
            {recent.data.rows.map((call) => (
              <RecentCall key={`${call.id}@${call.process_start}`} call={call} />
            ))}
          </ul>
        )}
        <StaleNote query={recent} />
      </section>
    </>
  )
}

export function Inspector({ item, parent, parentQuery, activeChildren, grants, ledger, search, onAct }: { item: TeamKey; parent: TeamKey | null; parentQuery: ReturnType<typeof useTeamKey>; activeChildren: number | null; grants: ReturnType<typeof useGrants>; ledger: boolean; search: Search; onAct: (act: KeyAct, opener: HTMLElement) => void }) {
  const { t } = useTranslation(NS)
  const { users, pool, waiting } = grants
  const ownerAccounts = useMemo(() => {
    if (pool === null || users === undefined) return null
    const owner = users.find((u) => u.id === item.owner_id)
    return owner ? effectiveAccounts(owner, pool.groups, pool.accounts) : new Set<string>()
  }, [pool, users, item.owner_id])
  const limitsRead = item.parent_id === null || parent !== null
  return (
    <>
      <header className="keys-insp__head">
        <div className="keys-insp__title">
          <h2 className="keys-insp__name">{item.name}</h2>
          <KeyStatus status={item.status} />
          <Chip mono={false}>{t(`origin.${item.origin}`)}</Chip>
        </div>
        <p className="keys-insp__ids">
          <span className="keys-insp__id mono">{item.id}</span>
          <CopyButton text={item.id} label={t('detail.copyId')} />
          <span className="keys-insp__prefix mono">{item.prefix}…</span>
        </p>
      </header>
      <Acts item={item} activeChildren={activeChildren} onAct={onAct} />
      <dl className="keys-facts">
        <KeyFact label={t('detail.owner')}>
          <AppLinkTo link={teamLink('members', { user: item.owner_id })} className="link">
            {item.owner_username || item.owner_id}
          </AppLinkTo>
        </KeyFact>
        {item.parent_id === null ? (
          <KeyFact label={t('detail.children')}>
            <span className="tnum">{`${activeChildren ?? '—'} / ${MAX_ACTIVE_CHILDREN}`}</span>
          </KeyFact>
        ) : (
          <KeyFact label={t('detail.parent')}>
            <AppLinkTo link={keysLink(item.parent_id, search)} className="link" resetScroll={false}>
              {parent?.name ?? item.parent_id}
            </AppLinkTo>
          </KeyFact>
        )}
        <KeyFact label={t('detail.created')}>
          <span className="tnum">{fmtWhole(item.created_at)}</span>
        </KeyFact>
        {item.archived_at === null ? null : (
          <KeyFact label={t('detail.archived')}>
            <span className="tnum">{fmtWhole(item.archived_at)}</span>
          </KeyFact>
        )}
      </dl>
      <section className="keys-part">
        {!limitsRead || pool === null || ownerAccounts === null ? (
          <>
            <KeyScopeSummary item={item} parent={parent} projectLink={projectLink} />
            <DataState query={limitsRead ? waiting : parentQuery} />
          </>
        ) : (
          <>
            <KeyScopeSummary item={item} parent={parent} accounts={pool.accounts} ownerAccounts={ownerAccounts} projectLink={projectLink} />
            <OutOfScope item={item} parent={parent} accounts={pool.accounts} ownerAccounts={ownerAccounts} />
          </>
        )}
      </section>
      <SlotOutlet key={`sections ${item.id}`} name="key:sections" props={{ item }} />
      {ledger ? <Traffic key={item.id} id={item.id} /> : <p className="keys-note">{t('use.ledgerOff')}</p>}
    </>
  )
}
