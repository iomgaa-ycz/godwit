import { ListChecks } from 'lucide-react'
import { useState, type CSSProperties, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { STATE_META, UNKNOWN_STATE_META } from '../../components/data/meta'
import { MidName, truncateMiddle } from '../../components/data/names'
import { AppLinkTo } from '../../components/ui/app-link'
import { FoldButton, FoldRow } from '../../components/ui/fold'
import { NumLink } from '../../components/ui/num-link'
import { Na } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { Peek } from '../../components/ui/peek'
import { Term } from '../../components/ui/term'
import { Tooltip } from '../../components/ui/tooltip'
import { useLiveNow, type WireAccount, type WireState } from '../../data'
import { bucketOf, downGroups, foldAccounts, foldModels, KNOWN_STATES, otherModelNames, poolOf, type AccountGroup } from '../../data/views/accounts'
import { fmtClock, fmtCountdown, fmtInt } from '../../lib/format'
import { accountLink, callsLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useNarrow } from '../../lib/narrow'
import { readLocal, writeLocal } from '../../lib/store'
import { Joined } from '../settings/parts'
import { ListsNote, useStateTime } from './bits'
import { NS } from './i18n'
import './i18n-view'

const OPEN = 'godwit.chart.pool'
const COUNTDOWN = new Set(['cooling', 'half_open', 'breaker_open'])
/** The tooltip names this many of an account's other models, then counts them. */
const NAMED = 6

/** What the pool reads from the gateway's status; the accounts and their load come with the groups. */
export interface PoolStatus {
  in_flight: number
  queued: number
  models_without_callable: string[]
}

/**
 * The pool now: which models can take a call, and who carries the load. The
 * head counts calls (in flight, queued) and what can be called; under it one
 * row per model with its accounts as chips of one size, "in flight / cap". A
 * chip whose account cannot take calls says why and for how long instead. The
 * models in trouble stand first; the numbers are read every 3 s and change in
 * place, and no order follows the load. The queue is counted once, in the head:
 * under a shared wait one call stands in the queue of several accounts, so no
 * row adds them up.
 */
export function PoolPicture({ groups, status, presetOf, listsOf, onGroup }: { groups: AccountGroup[]; status: PoolStatus | undefined; presetOf: (a: WireAccount) => string; listsOf: (id: string) => string[]; onGroup: (id: string) => void }) {
  const { t } = useTranslation(NS)
  const narrow = useNarrow()
  const [open, setOpen] = useState(() => readLocal(OPEN) !== '0')
  const [all, setAll] = useState(false)
  const down = downGroups(groups, status?.models_without_callable)
  const { shown, rest, troubled } = foldModels(groups, down)
  const toggle = () => {
    writeLocal(OPEN, open ? '0' : null)
    setOpen(!open)
  }
  const accounts = groups.flatMap((g) => g.rows)
  return (
    <Panel
      flush
      className={open && groups.length ? 'acct-pool' : 'acct-pool is-collapsed'}
      title={t('pool.title')}
      sub={<Now status={status} callable={accounts.filter((a) => a.callable).length} total={accounts.length} />}
      actions={groups.length ? <FoldButton open={open} onToggle={toggle} /> : null}
    >
      {open && groups.length ? (
        <>
          <div className="acct-pcols" aria-hidden="true">
            {narrow ? null : (
              <>
                <span>{t('pool.model')}</span>
                <span>{t('pool.ok')}</span>
              </>
            )}
            <span className="acct-pcols__load">
              <span>{t('pool.load')}</span>
              {accounts.some((a) => listsOf(a.id).length) ? (
                <span className="acct-pcols__key">
                  <ListChecks size={14} strokeWidth={2} />
                  {t('pool.listed')}
                </span>
              ) : null}
            </span>
          </div>
          <ul className="acct-prows" aria-label={t('pool.label')}>
            {(all ? [...shown, ...rest] : shown).map((g) => (
              <ModelRow key={g.id} group={g} down={down.has(g.id)} said={status !== undefined} narrow={narrow} presetOf={presetOf} listsOf={listsOf} onGroup={onGroup} />
            ))}
          </ul>
          {rest.length ? (
            <FoldRow open={all} onToggle={() => setAll(!all)}>
              {all ? t('pool.lessModels') : t(troubled ? 'pool.moreModelsTroubled' : 'pool.moreModels', { n: rest.length, m: troubled })}
            </FoldRow>
          ) : null}
        </>
      ) : null}
    </Panel>
  )
}

/** The clock and the four counts of now. In flight and queued open their calls; they count calls by stage, never the sum of the accounts below. */
function Now({ status, callable, total }: { status: PoolStatus | undefined; callable: number; total: number }) {
  const { t, i18n } = useTranslation(NS)
  const now = useLiveNow()
  const lang = i18n.language
  const without = status?.models_without_callable ?? []
  return (
    <span className="acct-now">
      <span className="mono">{fmtClock(now, true)}</span>
      <Count label={<Term k="inFlight">{t('pool.inFlight')}</Term>}>
        {status ? (
          <NumLink to={callsLink({ result: 'running' })} emph tip={t('pool.inFlightTip', { n: fmtInt(status.in_flight, lang) })}>
            {fmtInt(status.in_flight, lang)}
          </NumLink>
        ) : (
          <Na />
        )}
      </Count>
      <Count label={t('pool.queued')}>
        {status ? (
          <NumLink to={callsLink({ result: 'running', phase: 'queued' })} emph tip={t('pool.queuedTip', { n: fmtInt(status.queued, lang) })}>
            {fmtInt(status.queued, lang)}
          </NumLink>
        ) : (
          <Na />
        )}
      </Count>
      <Count label={t('pool.callable')}>
        <span className="emph tnum">
          {callable}/{total}
        </span>
      </Count>
      <Count label={t('pool.without')}>
        {status === undefined ? (
          <Na />
        ) : without.length ? (
          <Peek content={<Trans t={t} i18nKey="pool.withoutTip" components={{ m: <Models names={without} /> }} />}>
            <button type="button" className="peek acct-now__bad tnum" aria-label={`${t('pool.without')} ${without.length}`}>
              {without.length}
            </button>
          </Peek>
        ) : (
          <span className="tnum">0</span>
        )}
      </Count>
    </span>
  )
}

/** One count of the head. */
function Count({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <span className="acct-now__count">
      <span>{label}</span>
      {children}
    </span>
  )
}

const Models = ({ names }: { names: readonly string[] }) => <Joined items={names.map((m) => <span key={m} className={monoClass(m)}>{m}</span>)} />

/**
 * One model and the accounts grouped under it. Red says that no account takes
 * its calls now; when only the ones grouped here are out, the accounts of other
 * groups still do, and the row is amber. `said` = the gateway's status was read;
 * without it the row speaks for its own accounts alone.
 */
function ModelRow({ group, down, said, narrow, presetOf, listsOf, onGroup }: { group: AccountGroup; down: boolean; said: boolean; narrow: boolean; presetOf: (a: WireAccount) => string; listsOf: (id: string) => string[]; onGroup: (id: string) => void }) {
  const { t } = useTranslation(NS)
  const model = group.kind === 'model'
  const { shown, hidden, idle } = foldAccounts(group.rows)
  const tone = down ? 'tone-bad' : group.callable < group.rows.length ? 'tone-warn' : ''
  return (
    <li className="acct-prow">
      <h3 className={['acct-prow__name', model ? monoClass(group.key) : undefined].filter(Boolean).join(' ')}>{model ? group.key : t(`list.${group.kind}`)}</h3>
      <span className={['acct-prow__ok', tone].filter(Boolean).join(' ')}>
        <span className={narrow ? undefined : 'sr-only'}>{t('pool.ok')} </span>
        {group.callable}/{group.rows.length}
      </span>
      <ul className="acct-prow__cells">
        {shown.map((a) => (
          <li key={a.id}>
            <Cell account={a} model={group.key} preset={presetOf(a)} lists={listsOf(a.id)} />
          </li>
        ))}
        {hidden ? (
          <li>
            <Tooltip content={t('pool.restTip')} delay={200}>
              <button type="button" className="acct-cell acct-cell--rest" onClick={() => onGroup(group.id)}>
                {t(idle ? 'pool.idle' : 'pool.rest', { n: hidden })}
              </button>
            </Tooltip>
          </li>
        ) : null}
        {model && (down || group.callable === 0) ? <li className={`acct-prow__down ${tone}`}>{t(!said ? 'pool.noneHere' : down ? 'pool.noneCallable' : 'pool.noneHereElse')}</li> : null}
      </ul>
    </li>
  )
}

/**
 * One account as a chip that opens it: its load while it can take calls, else
 * its state with the time left. An account with a cap has a line for how much
 * of it is taken; one without a cap says so and has no line, since there is
 * nothing to take a share of.
 */
function Cell({ account, model, preset, lists }: { account: WireAccount; model: string; preset: string; lists: string[] }) {
  const { t } = useTranslation(NS)
  const now = useLiveNow()
  const sentence = useStateTime(account)
  const bucket = bucketOf(account)
  const known = KNOWN_STATES.has(account.state)
  const flagged = bucket !== 'normal' || !known
  const Icon = known ? STATE_META[account.state as WireState].icon : UNKNOWN_STATE_META.icon
  const word = known ? t(`state.${account.state}`) : t('state.unknown', { value: account.state })
  const { active, capacity, free } = poolOf(account)
  const queued = account.admission.queued
  const recovers = account.recovers_at ? Date.parse(account.recovers_at) : NaN
  const left = !Number.isFinite(recovers) ? null : COUNTDOWN.has(account.state) ? fmtCountdown(recovers - now) : account.state === 'quota_exhausted' ? fmtClock(recovers) : null
  const others = otherModelNames(account, model)
  const project = lists.length ? truncateMiddle(lists[0], 20) : ''
  const tip = (
    <span className="acct-cell__tip">
      <span>
        <span className="mono">{account.id}</span> · {preset}
      </span>
      <span>
        {word}
        {sentence ? ` · ${sentence}` : null}
      </span>
      <span>{free === null ? t('pool.tipNoCap', { n: active }) : t('pool.tipCap', { n: active, cap: capacity, free })}</span>
      {queued > 0 ? <span>{t('pool.tipWaiting', { n: queued })}</span> : null}
      {others.length ? (
        <span>
          <Trans t={t} i18nKey={others.length > NAMED ? 'pool.tipAlsoMore' : 'pool.tipAlso'} values={{ n: others.length }} components={{ m: <Models names={others.slice(0, NAMED)} /> }} />
        </span>
      ) : null}
      {lists.length ? (
        <span>
          <ListsNote lists={lists} />
        </span>
      ) : null}
    </span>
  )
  return (
    <Tooltip content={tip} delay={200}>
      <AppLinkTo
        link={accountLink(account.id)}
        className="acct-cell"
        data-bucket={bucket}
        data-state={account.state}
        data-out={account.callable ? undefined : ''}
        data-on={active > 0 ? '' : undefined}
        data-full={capacity > 0 && active >= capacity ? '' : undefined}
        style={{ '--load': capacity > 0 ? Math.min(1, active / capacity) : 0 } as CSSProperties}
      >
        {flagged && !account.callable ? <Icon size={14} strokeWidth={2} aria-hidden="true" /> : null}
        <MidName name={account.id} className="acct-cell__id" />
        {lists.length ? <ListChecks className="acct-cell__listed" size={14} strokeWidth={2} aria-hidden="true" /> : null}
        <span className="acct-cell__now">
          {flagged ? (
            <span className={`acct-cell__state tone-${bucket === 'attention' ? 'bad' : bucket === 'resting' ? 'warn' : 'muted'}`}>
              {known ? t(`pool.state.${account.state}`) : word}
              {left ? <span className="acct-cell__left"> {left}</span> : null}
            </span>
          ) : null}
          {account.callable || !flagged ? (
            <span className="acct-cell__n">
              {active} / {capacity > 0 ? capacity : t('pool.noCap')}
              {queued > 0 ? ` · ${t('pool.waiting', { n: queued })}` : null}
            </span>
          ) : active > 0 ? (
            <span className="acct-cell__n">{t('pool.stillOn', { n: active })}</span>
          ) : null}
        </span>
        {lists.length ? <span className="acct-cell__tag sr-only">{t(lists.length === 1 ? 'pool.list' : 'pool.lists', { p: project, n: lists.length, more: lists.length - 1 })}</span> : null}
      </AppLinkTo>
    </Tooltip>
  )
}
