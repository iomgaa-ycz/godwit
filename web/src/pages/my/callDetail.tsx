import { useParams, useSearch } from '@tanstack/react-router'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { PageTabs, useRewriteSearch, useTabParam } from '../../components/blocks/PageTabs'
import { SummaryRow } from '../../components/blocks/SummaryRow'
import { ProjectName, When } from '../../components/data/names'
import { OutcomeWord } from '../../components/data/Outcome'
import { UsageDetail } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { CopyButton } from '../../components/ui/copy-button'
import { DescList, Na, PageHeader } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { useMyCall, useMyProjects, type MyCallDetail } from '../../data'
import { CALL_ID, PROCESS_NINE } from '../../data/views/call'
import { formatInstant } from '../../data/views/settings'
import { fmtInt, fmtWaitParts } from '../../lib/format'
import { myCallLink, myCallsLink, myKeysLink, myProjectLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useGate, useHasFeature } from '../../runtime'
import { NS } from './i18n'
import { Account, Model } from './parts'
import { Timeline } from './timeline'
import './my.css'

type Tab = 'timeline' | 'received' | 'raw'
const TABS = ['timeline', 'received', 'raw'] as const

/** `/my/calls/$id`: one of the user's own calls by its identity, as much of it as is told to them. */
export default function MyCallDetailPage() {
  const { t } = useTranslation(NS)
  const allowed = useGate({ permission: 'calls.read_own' })
  const ledger = useHasFeature('ledger')
  return allowed && ledger ? (
    <Detail />
  ) : (
    <div className="page">
      <PageHeader title={t('nav.myCalls')} />
      <EmptyLine framed>{t(allowed ? 'ledgerOff' : 'gate.forbidden')}</EmptyLine>
    </div>
  )
}

function Detail() {
  const { t } = useTranslation(NS)
  const { id } = useParams({ from: '/my/calls/$id' })
  const { process } = useSearch({ from: '/my/calls/$id' })
  const rewrite = useRewriteSearch()
  const [tab, setTab] = useTabParam<Tab>(TABS)
  const idOk = CALL_ID.test(id)
  const processOk = process === undefined || PROCESS_NINE.test(process)
  const query = useMyCall(id, process, { enabled: idOk && processOk })
  const call = query.data
  const crumbs = [{ label: t('call.crumb'), link: myCallsLink() }, { label: id, mono: true }]

  useEffect(() => {
    if (call && process === undefined && call.id === id) rewrite((prev) => ({ ...prev, process: call.process_start }))
  }, [call, process, id, rewrite])

  if (!idOk || !processOk || !call) {
    return (
      <div className="page">
        <DetailHeader crumbs={crumbs} title={id} />
        {!idOk ? (
          <EmptyLine framed>{t('calls.blocked.callId')}</EmptyLine>
        ) : !processOk ? (
          <EmptyLine framed action={<AppLinkTo link={myCallLink(id)} className={buttonClass('secondary', 'sm')}>{t('calls.blocked.latest')}</AppLinkTo>}>
            {t('calls.blocked.process')}
          </EmptyLine>
        ) : (
          <DataState query={query} framed />
        )}
      </div>
    )
  }
  const whole = `${call.id}@${call.process_start}`
  // A refusal is told by its code; one the console has no words for only says that the gateway refused the call.
  const why = call.stop === null || call.stop === 'answered' ? null : call.stop === 'refused' ? t(`call.refusal.${call.code}`, { defaultValue: t('call.stop.refused') }) : t(`call.stop.${call.stop}`)
  return (
    <div className="page my-calldetail">
      <DetailHeader
        crumbs={crumbs}
        title={call.id}
        state={<OutcomeWord call={call} />}
        meta={
          <>
            <span className="my-id">
              <span className="mono">{whole}</span>
              <CopyButton text={whole} label={t('call.copyId')} />
            </span>
            {why ? <span>{why}</span> : null}
          </>
        }
      />
      <StaleNote query={query} />
      <Facts call={call} />
      <PageTabs<Tab> label={t('call.tabs.label')} value={tab} onChange={setTab} items={TABS.map((v) => ({ value: v, label: t(`call.tabs.${v}`) }))} />
      {tab === 'timeline' ? <Timeline call={call} /> : tab === 'received' ? <Received call={call} /> : <Raw call={call} />}
    </div>
  )
}

function Facts({ call }: { call: MyCallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const projects = useMyProjects()
  const { project, declared_project: declared } = call
  // A project the user has left has no page of theirs, but its calls are still in their list.
  const mine = project !== null && projects.data?.projects.some((p) => p.name === project)
  const protocol = call.ingress ?? call.protocol
  const caught = [...(call.blocked_failures ? [t('call.facts.blocked', { n: fmtInt(call.blocked_failures, lang) })] : []), ...(call.switches > 0 ? [t('call.facts.switches', { n: fmtInt(call.switches, lang) })] : [])]
  return (
    <SummaryRow
      columns={4}
      items={[
        {
          label: t('call.facts.project'),
          value: (
            <AppLinkTo link={mine ? myProjectLink(project) : myCallsLink({ project: project ?? 'none' })} className="id-link">
              <ProjectName project={project} link={false} />
            </AppLinkTo>
          ),
          sub: declared !== null && declared !== project ? `${t('call.facts.declared')} ${declared}` : null,
        },
        { label: t('call.facts.model'), value: <Model name={call.model} />, sub: call.served_model !== null && call.served_model !== call.model ? <span className={monoClass(call.served_model)}>→ {call.served_model}</span> : null },
        { label: t('call.facts.account'), value: <Account id={call.account} /> },
        {
          label: t('call.facts.key'),
          value:
            call.key_id === null ? (
              <Na />
            ) : (
              <AppLinkTo link={myKeysLink(call.key_id)} className="id-link mono">
                {call.key_id}
              </AppLinkTo>
            ),
        },
        { label: t('call.facts.policy'), value: call.policy ?? <span className="muted">{t('call.facts.unrecorded')}</span>, mono: call.policy !== null, sub: call.policy_source === null ? null : t(`call.policySource.${call.policy_source}`) },
        { label: t('call.facts.kind'), value: call.call_kind ?? <Na />, mono: call.call_kind !== null },
        { label: t('call.facts.protocol'), value: protocol === null ? <Na /> : t(`ingress.${protocol}`, { defaultValue: protocol }), sub: t(call.stream ? 'call.facts.streaming' : 'call.facts.whole') },
        { label: t('call.facts.start'), value: <When t={Date.parse(call.started_at)} seconds /> },
        { label: t('call.facts.duration'), value: fmtWaitParts(call.duration_ms, lang, { tenths: true }), sub: call.ended_at === null ? t('call.facts.soFar') : null },
        { label: t('call.facts.attempts'), value: fmtInt(call.attempts, lang), sub: caught.length > 0 ? caught.join(' · ') : null },
        { label: t('col.usage'), wide: true, value: <UsageDetail usage={call.usage} /> },
      ]}
    />
  )
}

/** What the caller was given. The header that names an account goes with the account. */
function Received({ call }: { call: MyCallDetail }) {
  const { t, i18n } = useTranslation(NS)
  if (call.ended_at === null && call.sent_headers === null) return <EmptyLine framed>{t('received.pending')}</EmptyLine>
  const code = (v: string | number | null) => ({ value: v ?? <Na />, mono: v !== null })
  const headers = Object.entries(call.sent_headers ?? {}).filter(([name]) => call.account !== null || name.toLowerCase() !== 'x-godwit-account')
  return (
    <Panel title={t('call.tabs.received')}>
      <DescList
        columns={4}
        items={[
          { label: t('received.status'), ...code(call.status) },
          { label: t('received.code'), ...code(call.code) },
          { label: t('received.outcome'), ...code(call.outcome) },
          { label: t('received.reason'), ...code(call.reason) },
          { label: t('received.stop'), ...code(call.stop) },
          { label: t('received.stream'), value: t(call.stream ? 'common.yes' : 'common.no') },
          { label: t('received.released'), value: call.released_at === null ? <Na /> : <span className="tnum">{formatInstant(call.released_at, i18n.language)}</span> },
          { label: t('received.retry'), value: call.retry_after_s === null ? <Na /> : t('received.retryIn', { n: call.retry_after_s }) },
          { label: t('received.keepalives'), value: call.keepalives === null ? <Na /> : fmtInt(call.keepalives, i18n.language) },
        ]}
      />
      <div className="my-hdrs">
        <h3 className="my-head__title">{t('received.headers')}</h3>
        {headers.length === 0 ? (
          <span className="my-note">{t('received.noHeaders')}</span>
        ) : (
          <dl className="my-hdrs__list mono">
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

function Raw({ call }: { call: MyCallDetail }) {
  const { t } = useTranslation(NS)
  const text = JSON.stringify(call, null, 2)
  return (
    <Panel flush title={t('raw.title')} actions={<CopyButton text={text} showLabel variant="secondary" />}>
      <pre className="my-raw" tabIndex={0} aria-label={t('raw.title')}>
        {text}
      </pre>
    </Panel>
  )
}
