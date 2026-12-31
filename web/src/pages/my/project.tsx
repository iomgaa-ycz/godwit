import { useMatch, useSearch } from '@tanstack/react-router'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Pager } from '../../components/blocks/DataTable'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { StatusCounts } from '../../components/blocks/ListHeader'
import { LoneMetrics } from '../../components/blocks/LoneMetrics'
import { LossGroupList } from '../../components/blocks/LossGroupList'
import { PageTabs, useTabParam } from '../../components/blocks/PageTabs'
import { SummaryRow } from '../../components/blocks/SummaryRow'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { AreaCurve } from '../../components/data/AreaCurve'
import { ShareBar } from '../../components/data/ShareBar'
import { UsageFlow, UsageKeyNum } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { Chip } from '../../components/ui/badge'
import { buttonClass } from '../../components/ui/button'
import { NumLink } from '../../components/ui/num-link'
import { PageHeader } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { PeriodSwitch } from '../../components/ui/period'
import { snapshotNow, toMyStatsQuery, useMyCallsStats, useMyProjects, type MyProject } from '../../data'
import type { Address } from '../../data/views/calls'
import { parseGoDuration } from '../../data/views/settings'
import { fillBuckets } from '../../data/views/stats'
import { emptyWindow, requestWindow } from '../../data/views/window'
import { fmtInt, fmtWaitParts } from '../../lib/format'
import { myCallsLink, myProjectLink, myProjectsLink, type Search } from '../../lib/links'
import { MY_PROJECTS_GATE, SlotFeet, SlotOutlet, useGate, useSlotItems } from '../../runtime'
import { ownAddress, useMyCallsPage, useOwnLedger } from './data'
import { NS } from './i18n'
import { Delivery, OwnCallsTable, OwnVolume, ProjectOrigin } from './parts'
import './my.css'

type Tab = 'overview' | 'calls' | 'rules'
const TABS = ['overview', 'calls', 'rules'] as const

function useProjectName(): string {
  const byName = useMatch({ from: '/my/projects/by-name', shouldThrow: false })
  const dynamic = useMatch({ from: '/my/projects/$name', shouldThrow: false })
  const search = useSearch({ strict: false }) as { name?: unknown }
  if (byName) return typeof search.name === 'string' ? search.name : ''
  return dynamic?.params.name ?? ''
}

export default function MyProjectPage() {
  const { t } = useTranslation(NS)
  const allowed = useGate(MY_PROJECTS_GATE)
  const name = useProjectName()
  return allowed ? (
    <Detail key={name} name={name} />
  ) : (
    <div className="page">
      <PageHeader title={t('nav.myProjects')} />
      <EmptyLine framed>{t('gate.forbidden')}</EmptyLine>
    </div>
  )
}

function Detail({ name }: { name: string }) {
  const { t } = useTranslation(NS)
  const address = useSearch({ strict: false }) as Address
  useCanonicalWindow(address)
  const [tab, setTab] = useTabParam<Tab>(TABS)
  const ledger = useOwnLedger()
  // EXTERNAL: Read from the list because browser RFC 3986 path normalization folds trailing "." and ".." segments.
  const query = useMyProjects()
  const project = query.data?.projects.find((p) => p.name === name)
  const missing = name === '' || (query.data !== undefined && project === undefined)
  return (
    <div className="page my-project">
      <DetailHeader
        crumbs={[{ label: t('project.crumb'), link: myProjectsLink() }, ...(name === '' ? [] : [{ label: name, mono: false }])]}
        title={name === '' ? t('nav.myProjects') : name}
        marks={project ? <ProjectOrigin project={project} /> : undefined}
        actions={project && ledger ? <PeriodSwitch /> : undefined}
      />
      {missing ? (
        <EmptyLine
          framed
          action={
            <AppLinkTo link={myProjectsLink()} className={buttonClass('secondary', 'sm')}>
              {t('project.back')}
            </AppLinkTo>
          }
        >
          {t('project.gone')}
        </EmptyLine>
      ) : project === undefined ? (
        <DataState query={query} framed />
      ) : (
        <>
          <StaleNote query={query} />
          {ledger ? <Hero name={name} address={address} /> : <OwnMetrics name={name} />}
          <PageTabs<Tab> label={t('project.tabs.label')} value={tab} onChange={setTab} items={TABS.map((v) => ({ value: v, label: t(`project.tabs.${v}`) }))} />
          {tab === 'rules' ? <Rules project={project} /> : !ledger ? <EmptyLine framed>{t('ledgerOff')}</EmptyLine> : tab === 'overview' ? <Overview name={name} address={address} /> : <Calls name={name} address={address} />}
        </>
      )}
    </div>
  )
}

function useOwnStats(name: string, address: Address, extra: Record<string, string> = {}) {
  const plan = requestWindow({ period: address.period === 'all' ? undefined : address.period, from: address.from, to: address.to }, snapshotNow())
  const query = useMyCallsStats(toMyStatsQuery({ project: name, ...extra, ...(plan.ok ? plan.params : {}) }), { enabled: plan.ok })
  return { ok: plan.ok, query }
}

function OwnMetrics({ name }: { name: string }) {
  return (
    <LoneMetrics items={useSlotItems('my:project:metrics')} project={name} className="my-kpis">
      <SlotOutlet name="my:project:metrics" props={{ project: name, stats: undefined }} />
    </LoneMetrics>
  )
}

function Hero({ name, address }: { name: string; address: Address }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const { ok, query } = useOwnStats(name, address, { dimension: 'model' })
  const answer = query.data
  const metrics = useSlotItems('my:project:metrics')
  const buckets = useMemo(() => (answer ? fillBuckets(answer.window, answer.bucket_ms, answer.buckets) : []), [answer])
  if (!ok || answer === undefined || emptyWindow(answer.window)) {
    return (
      <>
        <OwnMetrics name={name} />
        {!ok ? <EmptyLine framed>{t('calls.blocked.window')}</EmptyLine> : answer === undefined ? <DataState query={query} framed /> : <EmptyLine framed>{t('noWindow')}</EmptyLine>}
      </>
    )
  }
  const { total } = answer
  const refused = total.outcomes.refused ?? 0
  const link = (extra: Search) => myCallsLink({ project: name, ...extra })
  const share = (answer.groups ?? []).flatMap((g) => (g.key !== null && g.calls > 0 ? [{ key: g.key, label: g.key, mono: true, value: g.calls, formatted: fmtInt(g.calls, lang) }] : []))
  return (
    <>
      <StaleNote query={query} />
      <section className="my-hero" aria-label={t('project.overview')}>
        <div className="my-hero__left">
          <div className="my-kpis">
            <div className="my-kpi">
              <span className="my-kpi__label">{t('projects.requests')}</span>
              <span className="my-kpi__row">
                <NumLink to={link({})} className="display-40">
                  {fmtInt(total.calls, lang)}
                </NumLink>
                {refused > 0 ? (
                  <AppLinkTo link={link({ outcome: 'refused' })} className="my-quiet tnum">
                    {t('editorial.inclRefused', { n: fmtInt(refused, lang) })}
                  </AppLinkTo>
                ) : null}
              </span>
            </div>
            <div className="my-kpi">
              <span className="my-kpi__label">{t('projects.usage')}</span>
              <span className="display-40 my-kpi__usage">
                <UsageKeyNum usage={total.usage} />
              </span>
              <span className="my-note">
                <UsageFlow usage={total.usage} />
              </span>
            </div>
            <SlotOutlet name="my:project:metrics" props={{ project: name, stats: answer }} />
          </div>
          <SlotFeet items={metrics} props={{ project: name, stats: answer }} />
          <AreaCurve buckets={buckets} label={t('project.curve')} />
        </div>
        <div className="my-hero__right">
          <Delivery metrics={total} scope={{ project: name }} />
          {share.length > 0 ? (
            <div className="my-hero__share">
              <ShareBar title={t('editorial.modelShare')} items={share} otherLabel={t('editorial.otherModels')} formatValue={(v) => fmtInt(v, lang)} />
            </div>
          ) : null}
        </div>
      </section>
    </>
  )
}

function Overview({ name, address }: { name: string; address: Address }) {
  const { t, i18n } = useTranslation(NS)
  const n = (v: number) => fmtInt(v, i18n.language)
  const { query } = useOwnStats(name, address, { dimension: 'model' })
  const losses = useOwnStats(name, address, { dimension: 'code', segment: 'not_recovered' })
  const total = query.data?.total
  const link = (extra: Search) => myCallsLink({ project: name, ...extra })
  if (!losses.ok) return null
  return (
    <>
      {total ? (
        <SummaryRow
          size="num"
          items={[
            { label: t('project.queued'), value: n(total.queued_calls), link: link({ queued: true }) },
            { label: t('project.switched'), value: n(total.switched_calls), link: link({ switched: true }) },
            { label: t('project.waited'), value: n(total.waited_calls), link: link({ waited: true }) },
          ]}
        />
      ) : null}
      <Panel title={t('project.losses')} flush>
        <StaleNote query={losses.query} />
        {losses.query.data === undefined ? (
          <DataState query={losses.query} />
        ) : (
          <LossGroupList groups={losses.query.data.groups ?? []} empty={t('project.lossesNone')} linkOf={(g) => link({ result: 'not_recovered', ...(g.key === null ? { code_missing: true } : { code: g.key }) })} />
        )}
      </Panel>
    </>
  )
}

const RESULTS = ['all', 'first_try', 'recovered', 'not_recovered', 'other'] as const
type Result = (typeof RESULTS)[number]

function Calls({ name, address }: { name: string; address: Address }) {
  const { t } = useTranslation(NS)
  const { period, from, to, result, page } = address
  const own = ownAddress({ project: name, period: period === 'all' ? undefined : period, from, to, result, page })
  const data = useMyCallsPage(own)
  const list = data.list.data
  const total = data.tiles.data?.total
  const at = (RESULTS as readonly unknown[]).includes(result) ? (result as Result) : result === undefined ? 'all' : null
  const linkOf = (next: Search) => myProjectLink(name, { tab: 'calls', ...next })
  if (data.plan.blocked) return <EmptyLine framed>{t(data.plan.blocked.kind === 'window' ? 'calls.blocked.window' : 'calls.blocked.filter', { key: data.plan.blocked.key })}</EmptyLine>
  return (
    <div className="my-block">
      <StatusCounts<Result>
        label={t('calls.outcomeLabel')}
        value={at}
        busy={!total && !data.tiles.isError}
        linkOf={(v) => linkOf({ result: v === 'all' ? null : v })}
        items={RESULTS.map((v) => ({ value: v, label: t(v === 'other' ? 'result.otherRefused' : `result.${v}`), count: total ? (v === 'all' ? total.calls : total.segments[v]) : null, ...(v === 'not_recovered' ? { tone: 'bad' as const } : {}) }))}
      />
      <OwnVolume id="my-project" chart={data.chart} refused={data.refused} lane={at === 'all'} />
      <StaleNote query={data.list} />
      {list === undefined ? (
        <DataState query={data.list} framed />
      ) : (
        <Panel flush>
          <OwnCallsTable rows={list.rows} rates={list} label={t('calls.table')} empty={t(at === 'all' ? 'noCalls' : 'calls.noMatch')} hideProject flat={at === 'not_recovered'} />
          <Pager page={Math.floor(list.offset / list.limit) + 1} pages={Math.max(1, Math.ceil(list.total / list.limit))} total={list.total} pageSize={list.limit} linkOf={(p) => linkOf({ result: at === 'all' || at === null ? null : at, page: p > 1 ? p : null })} />
        </Panel>
      )}
    </div>
  )
}

function Rules({ project }: { project: MyProject }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const count = (n: number | null) => (n === null ? t('project.unlimited') : fmtInt(n, lang))
  const deadline = (() => {
    if (project.deadline === null) return t('project.deadlineUnset')
    if (project.deadline === 'none') return t('project.deadlineNone')
    const ms = parseGoDuration(project.deadline)
    return ms === null ? project.deadline : ms === 0 ? t('project.deadlineNone') : fmtWaitParts(ms, lang)
  })()
  return (
    <SummaryRow
      columns={3}
      items={[
        { label: t('origin.label'), value: t(project.is_personal ? 'origin.personal' : `origin.${project.origin}`) },
        { label: t('project.policy'), value: project.policy ?? t('project.policyNone'), mono: project.policy !== null },
        { label: t('project.deadline'), value: deadline },
        { label: t('project.concurrency'), value: count(project.max_concurrency) },
        { label: t('project.queue'), value: count(project.queue_limit) },
        { label: t('project.wait'), value: project.queue_wait_s === null ? t('project.unlimited') : t('project.seconds', { n: fmtInt(project.queue_wait_s, lang) }) },
        {
          label: t('project.models'),
          wide: true,
          value:
            project.models === null ? (
              t('projects.modelsAll')
            ) : project.models.length === 0 ? (
              t('projects.modelsNone')
            ) : (
              <span className="my-chips">
                {project.models.map((m) => (
                  <Chip key={m}>{m}</Chip>
                ))}
              </span>
            ),
        },
      ]}
    />
  )
}
