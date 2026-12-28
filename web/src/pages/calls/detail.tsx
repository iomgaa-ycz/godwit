import { useParams, useSearch } from '@tanstack/react-router'
import { useEffect, useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { PageTabs, useRewriteSearch, useTabParam } from '../../components/blocks/PageTabs'
import { SummaryRow } from '../../components/blocks/SummaryRow'
import { AccountName, ProjectName } from '../../components/data/names'
import { whyOf } from '../../components/data/Outcome'
import { UsageDetail } from '../../components/data/Usage'
import { CallEvents } from '../../components/events/CallEvents'
import { Phrases } from '../../components/events/parts'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { CopyButton } from '../../components/ui/copy-button'
import { FoldButton } from '../../components/ui/fold'
import { Hint } from '../../components/ui/hint'
import { DescList, Na } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { Tooltip } from '../../components/ui/tooltip'
import { fmtDate, fmtInt, fmtWaitParts } from '../../lib/format'
import { plainLink, settingsLink, withHash } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useCallDetail, type CallDetail } from '../../data'
import { briefOf, CALL_ID, deadlineOf, lastUpstreamError, omittedOf, PROCESS_NINE } from '../../data/views/call'
import { useHasFeature, useHasPermission } from '../../runtime'
import './calls.css'
import { NS } from './i18n'
import { lastListLink } from './memory'
import { timeOf } from './steps'
import { Timeline } from './Timeline'
import { Verdict } from './Verdict'
import { clockOf, spanText, tight } from './words'

type Tab = 'timeline' | 'received' | 'raw'
const TABS = ['timeline', 'received', 'raw'] as const

/** A record time to the millisecond in the browser's zone: a fixed precision, never read back for anything. */
const stamp = (iso: string | null, lang: string): string => {
  if (iso === null) return ''
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? iso : new Intl.DateTimeFormat(lang, { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3, hour12: false }).format(at)
}

/**
 * `/calls/$id` 调用详情: one call by its identity (`id` in the path, the
 * process start in `?process=`). The head says how it ended, when, and why it
 * stopped; below it the facts and what it used, then three tabs: the process
 * step by step, what the caller received, and the raw record.
 */
export default function CallDetailPage() {
  const { t } = useTranslation(NS)
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const { id } = useParams({ from: '/calls/$id' })
  const search = useSearch({ from: '/calls/$id' })
  const rewrite = useRewriteSearch()
  const [tab, setTab] = useTabParam<Tab>(TABS)
  const process = search.process
  const idOk = CALL_ID.test(id)
  const processOk = process === undefined || PROCESS_NINE.test(process)
  const query = useCallDetail(id, process, { enabled: idOk && processOk })
  const call = query.data
  const crumbs = [{ label: t('crumb'), link: lastListLink() }, { label: id, mono: true }]

  useEffect(() => {
    if (call && process === undefined && call.id === id) rewrite((prev) => ({ ...prev, process: call.process_start }))
  }, [call, process, id, rewrite])

  if (!ledgerOn) {
    return (
      <div className="page">
        <DetailHeader crumbs={[{ label: t('nav.calls'), link: plainLink('/calls') }, { label: id, mono: true }]} title={id} />
        <EmptyLine framed>{t(!hasLedger ? 'ledgerDisabled' : 'noPermissionDetail')}</EmptyLine>
      </div>
    )
  }

  if (!idOk) {
    return (
      <div className="page">
        <DetailHeader crumbs={crumbs} title={id} />
        <EmptyLine framed>{t('blocked.callId')}</EmptyLine>
      </div>
    )
  }
  if (!processOk) {
    return (
      <div className="page">
        <DetailHeader crumbs={crumbs} title={id} />
        <EmptyLine framed action={<AppLinkTo link={plainLink('/calls/$id', {}, { id })} className={buttonClass('secondary', 'sm')}>{t('blocked.latest')}</AppLinkTo>}>{t('blocked.process')}</EmptyLine>
      </div>
    )
  }
  if (!call) {
    return (
      <div className="page">
        <DetailHeader crumbs={crumbs} title={id} />
        <DataState query={query} framed />
      </div>
    )
  }
  return (
    <div className="page calls-detail">
      <DetailHeader crumbs={crumbs} title={<Verdict call={call} />} meta={<Identity call={call} />} />
      <StaleNote query={query} />
      <CallEvents events={call.events} />
      <Facts call={call} />
      <PageTabs<Tab> label={t('tabs.label')} value={tab} onChange={setTab} items={TABS.map((v) => ({ value: v, label: t(`tabs.${v}`) }))} />
      {tab === 'timeline' ? (
        <>
          <Timeline key={`${call.id}@${call.process_start}`} call={call} />
          <Tallies key={`of ${call.id}@${call.process_start}`} call={call} />
        </>
      ) : tab === 'received' ? <Received call={call} /> : <Raw call={call} />}
    </div>
  )
}

/** The stops that are the reason in other words. */
const STOP_OF_REASON: Record<string, string> = { deadline_exceeded: 'deadline', stalled: 'stalled', internal_error: 'internal_error' }

/** Under the verdict: the ID to copy, when it ran, why it stopped (from the record's own fields only, and only what the verdict has not said), and the last error the upstream gave. */
function Identity({ call }: { call: CallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const started = timeOf(call.started_at)
  const ended = timeOf(call.ended_at)
  const deadline = deadlineOf(call)
  const source = deadline.kind === 'seconds' ? (deadline.source === null ? t('facts.unknown') : t(`deadlineSource.${deadline.source}`)) : ''
  const error = lastUpstreamError(call)
  const from = started === null ? '' : `${fmtDate(started, lang, 'date')} ${clockOf(started, started, lang)}`
  // A refusal is told by its code; one without a known code only says that the gateway refused the call.
  const said = call.segment === 'not_recovered' && call.stop !== null && call.stop === STOP_OF_REASON[whyOf(call) ?? '']
  const why = call.stop === null || said ? null : call.stop === 'refused' ? t(`refusal.${call.code}`, { defaultValue: t('stop.refused') }) : t(`stop.${call.stop}`)
  return (
    <>
      <span className="calls-id">
        <span className="mono">{call.id}</span>
        <CopyButton text={`${call.id}@${call.process_start}`} label={t('copyId')} />
      </span>
      {started === null ? null : (
        <Tooltip
          content={
            <>
              <div>{t('span.from', { at: stamp(call.started_at, lang) })}</div>
              {ended === null ? null : <div>{t('span.to', { at: stamp(call.ended_at, lang) })}</div>}
            </>
          }
        >
          <span tabIndex={0}>
            {ended === null ? <Trans t={t} i18nKey="span.since" values={{ at: from }} components={{ c: <span className="mono" /> }} /> : <span className="mono">{`${from} – ${clockOf(ended, started, lang)}`}</span>}
          </span>
        </Tooltip>
      )}
      <ul className="calls-why">
        {why ? <li>{why}</li> : null}
        <li>{deadline.kind === 'seconds' ? <Hint text={t('deadlineText.from', { source })}>{t('deadlineText.seconds', { d: tight(fmtWaitParts(deadline.seconds * 1000, lang, { seconds: true }), lang) })}</Hint> : t(`deadlineText.${deadline.kind}`)}</li>
      </ul>
      {error ? (
        <div className="calls-uperr">
          <span>{t('upstreamError')}</span>
          <span className={['calls-code', monoClass(error)].filter(Boolean).join(' ')}>{error}</span>
        </div>
      ) : null}
    </>
  )
}

/** What was asked for, who served it, by which rules, how long it took and what it used. */
function Facts({ call }: { call: CallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const running = call.ended_at === null
  const counts = [
    [t('facts.blocked'), call.blocked_failures],
    [t('facts.switches'), call.switches],
  ] as const
  // An entry with no name of its own here shows its identifier.
  const entry = t(`ingress.${call.ingress}`, { defaultValue: '' }) || null
  return (
    <SummaryRow
      columns={4}
      items={[
        {
          label: t('facts.project'),
          value: call.project === null && call.declared_project !== null ? <Na /> : <ProjectName project={call.project} />,
          sub: call.declared_project !== null && call.declared_project !== call.project ? (
            <>
              {t('facts.declared')} <span className={monoClass(call.declared_project)}>{call.declared_project}</span>
            </>
          ) : null,
        },
        {
          label: t('facts.model'),
          value: call.model ?? <Na />,
          mono: call.model !== null,
          sub: call.served_model !== null && call.served_model !== call.model ? <span className={monoClass(call.served_model)}>→ {call.served_model}</span> : null,
        },
        { label: t('facts.account'), value: call.account === null ? <Na /> : <AccountName id={call.account} /> },
        { label: t('facts.key'), value: call.key_id ?? <Na />, mono: call.key_id !== null },
        {
          label: t('facts.policy'),
          value: call.policy === null ? <span className="muted">{t('facts.unrecorded')}</span> : <AppLinkTo link={withHash(settingsLink('policies'), `policy-${call.policy}`)} className="id-link">{call.policy}</AppLinkTo>,
          sub: call.policy_source === null ? null : t(`policySource.${call.policy_source}`),
        },
        {
          label: t('facts.ingress'),
          value: call.ingress === null ? <Na /> : (entry ?? call.ingress),
          mono: call.ingress !== null && entry === null,
          sub: t(call.stream ? 'facts.streaming' : 'facts.whole'),
        },
        { label: t('facts.duration'), value: spanText(call.duration_ms, lang), sub: running ? t('facts.soFar') : null },
        {
          label: t('facts.attempts'),
          value: fmtInt(call.attempts, lang),
          sub: counts.some(([, n]) => n !== 0) ? <Phrases parts={counts.map(([label, n]) => `${label} ${n === null ? t('facts.unknown') : fmtInt(n, lang)}`)} /> : null,
        },
        { label: t('col.usage'), wide: true, value: <UsageDetail usage={call.usage} /> },
      ]}
    />
  )
}

/**
 * What the record counted of its own call: the five exact tallies, and what it
 * left out, when it has such a brief. The facts and the bar of the time say
 * most of these figures already, so they are folded to their titles, except
 * where the path misses steps and only they count every one.
 */
function Tallies({ call }: { call: CallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const s = call.stats
  const b = call.summaries === null ? null : briefOf(call.summaries)
  const needed = b !== null || omittedOf(call) !== null || !call.detail_available
  return (
    <div className="calls-tally">
      {s === null ? (
        <Panel className="is-collapsed" title={t('stats.title')} sub={t('stats.none')}>
          {null}
        </Panel>
      ) : (
        <Tally title={t('stats.title')} start={needed}>
          <DescList
            columns={3}
            items={[
              { label: t('stats.failed'), value: fmtInt(s.failed_attempts, lang) },
              { label: t('stats.blocked'), value: s.blocked_failures === null ? <span className="muted">{t('facts.unknown')}</span> : fmtInt(s.blocked_failures, lang) },
              { label: t('stats.switches'), value: fmtInt(s.switches, lang) },
              { label: t('stats.queued'), value: spanText(s.queued_ms, lang) },
              { label: t('stats.waited'), value: spanText(s.waited_ms, lang) },
            ]}
          />
        </Tally>
      )}
      {b === null ? null : (
        <Tally title={t('brief.title')} start={needed}>
          <DescList
            columns={3}
            items={[
              { label: t('brief.attempts'), value: t('brief.attemptsOf', { n: fmtInt(b.attempts, lang), g: fmtInt(b.groups, lang) }) },
              { label: t('brief.waits'), value: t('brief.waitsOf', { n: fmtInt(b.waits, lang), dur: spanText(b.waitMs, lang) }) },
              { label: t('brief.skips'), value: fmtInt(b.skips, lang) },
              { label: t('brief.watchdog'), value: fmtInt(b.watchdog, lang) },
            ]}
          />
        </Tally>
      )}
    </div>
  )
}

/** A block of figures that folds to its title; `start` = open from the first. */
function Tally({ title, start, children }: { title: string; start: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(start)
  return (
    <Panel className={open ? undefined : 'is-collapsed'} title={title} actions={<FoldButton open={open} onToggle={() => setOpen(!open)} />}>
      {open ? children : null}
    </Panel>
  )
}

/** What the caller was given; the reason codes live here and nowhere else in the console. */
function Received({ call }: { call: CallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const code = (v: string | number | null) => ({ value: v ?? <Na />, mono: v !== null })
  const headers = call.sent_headers === null ? null : Object.entries(call.sent_headers)
  const notes = [
    call.retry_after_s === null ? null : t('received.retry', { n: call.retry_after_s }),
    call.keepalives === null || call.keepalives === 0 ? null : t('received.keepalives', { n: call.keepalives }),
  ].filter((n) => n !== null)
  return (
    <Panel title={t('tabs.received')} className="calls-rx">
      <DescList
        columns={4}
        items={[
          { label: t('received.status'), ...code(call.status) },
          { label: t('received.code'), ...code(call.code) },
          { label: t('received.outcome'), ...code(call.outcome) },
          { label: t('received.reason'), ...code(call.reason) },
          { label: t('received.stop'), ...code(call.stop) },
          { label: t('received.released'), value: call.released_at === null ? <Na /> : stamp(call.released_at, lang), mono: call.released_at !== null },
          { label: t('received.stream'), value: t(call.stream ? 'received.yes' : 'received.no') },
          { label: t('received.upstreamBody'), value: call.upstream_error_body === null ? <Na /> : t(call.upstream_error_body ? 'received.yes' : 'received.no') },
          { label: t('received.message'), value: call.message ?? <Na />, wide: true },
        ]}
      />
      {notes.length > 0 ? <p className="calls-note">{notes.join(' · ')}</p> : null}
      <div className="calls-rx__headers">
        <h3 className="group-label">{t('received.headers')}</h3>
        {headers === null ? (
          <Na />
        ) : headers.length === 0 ? (
          <span>{t('facts.none')}</span>
        ) : (
          <dl className="calls-hdrs mono">
            {headers.map(([name, value]) => (
              <div key={name}>
                <dt>{name}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
        )}
      </div>
    </Panel>
  )
}

function Raw({ call }: { call: CallDetail }) {
  const { t } = useTranslation(NS)
  const text = JSON.stringify(call, null, 2)
  return (
    <Panel flush title={t('raw.title')} actions={<CopyButton text={text} showLabel variant="secondary" />}>
      <pre className="calls-raw">{text}</pre>
    </Panel>
  )
}
