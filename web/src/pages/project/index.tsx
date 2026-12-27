import { useMatch, useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { CallsTable } from '../../components/blocks/CallsTable'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { Pager } from '../../components/blocks/DataTable'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { EventsBlock } from '../../components/events/EventsBlock'
import { NS_EVENTS } from '../../components/events/i18n'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { StatusCounts } from '../../components/blocks/ListHeader'
import { LossGroupList } from '../../components/blocks/LossGroupList'
import { PageTabs, useTabParam } from '../../components/blocks/PageTabs'
import { ProjectState } from '../../components/data/StateLabel'
import { UsageFlow, UsageKeyNum, UsageLines } from '../../components/data/Usage'
import { SummaryRow, type SummaryItem } from '../../components/blocks/SummaryRow'
import { VolumeChart } from '../../components/blocks/VolumeChart'
import { Panel } from '../../components/ui/panel'
import { PeriodSwitch } from '../../components/ui/period'
import { fmtInt, fmtShare } from '../../lib/format'
import { callsLink, plainLink, projectLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { usageView } from '../../lib/usage'
import { snapshotNow, useProjectData } from '../../data'
import { formatInstant } from '../../data/views/settings'
import { readCalls } from '../../data/views/calls'
import { emptyWindow, windowWord } from '../../data/views/window'
import { fillBuckets } from '../../data/views/stats'
import { ExportButton } from './Export'
import { RulesTab } from './Rules'
import { NS } from './i18n'
import './project.css'

type ProjectTab = 'overview' | 'calls' | 'rules'
const TABS = ['overview', 'calls', 'rules'] as const

/** The name of the page: the path's for `/projects/$name`, the query's first for `/projects/by-name`, each only from its own place. */
function useProjectName(): string {
  const byName = useMatch({ from: '/projects/by-name', shouldThrow: false })
  const dynamic = useMatch({ from: '/projects/$name', shouldThrow: false })
  const search = useSearch({ strict: false }) as { name?: string | number | boolean }
  if (byName) return typeof search.name === 'string' ? search.name : ''
  return dynamic?.params.name ?? ''
}

/**
 * `/projects/…` 项目详情: the head (name, window, export), six counts that
 * each open their calls, then three tabs: 概况 (calls over time, why calls were
 * not recovered), 调用 (this project's calls) and 规矩 (its configuration).
 * The rules do not come from the ledger, so the tabs stand when the window has
 * no ledger or its read failed; the two ledger tabs then say so.
 */
export default function ProjectPage() {
  const { t, i18n } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const lang = i18n.language
  const name = useProjectName()
  const address = useSearch({ strict: false }) as Record<string, string | number | boolean>
  const [tab, setTab] = useTabParam<ProjectTab>(TABS)
  useCanonicalWindow(address)
  const data = useProjectData(name, address, tab)
  const crumbs = [{ label: t('nav.projects'), link: plainLink('/') }, { label: name, mono: monoClass(name) !== undefined }]
  const running = data.status.data?.running_projects
  if (name === '') {
    return (
      <div className="page">
        <EmptyLine framed>{t('noName')}</EmptyLine>
      </div>
    )
  }
  const summary = data.summary.data
  const emptyCover = summary ? emptyWindow(summary.window) : false
  const win = t(`win.${windowWord(data.window)}`)
  const total = summary?.total
  const link = (extra: Record<string, string | number | boolean>) => callsLink({ project: name, ...extra })
  const used = total && usageView(total.usage)
  const items: SummaryItem[] = total
    ? [
        { label: t('sum.calls'), value: fmtInt(total.calls, lang), link: link({}), tip: t('tip.calls', { project: name, win, n: fmtInt(total.calls, lang) }) },
        {
          label: t('sum.notRecovered'),
          term: 'unsaved',
          value: fmtInt(total.segments.not_recovered, lang),
          link: link({ result: 'not_recovered' }),
          tip: t('tip.notRecovered', { win, n: fmtInt(total.segments.not_recovered, lang) }),
          tone: total.segments.not_recovered > 0 ? 'bad' : undefined,
          sub: total.calls > 0 && total.segments.not_recovered > 0 ? fmtShare(total.segments.not_recovered / total.calls) : undefined,
        },
        {
          label: t('sum.recovered'),
          term: 'saved',
          value: fmtInt(total.segments.recovered, lang),
          link: link({ result: 'recovered' }),
          tip: t('tip.recovered', { win, n: fmtInt(total.segments.recovered, lang) }),
          sub: total.blocked_failures > 0 ? t('sum.blocked', { n: fmtInt(total.blocked_failures, lang) }) : undefined,
        },
        { label: t('sum.queued'), term: 'queued', value: fmtInt(total.queued_calls, lang), link: link({ queued: true }), tip: t('tip.queued', { win, n: fmtInt(total.queued_calls, lang) }) },
        { label: t('sum.switched'), term: 'switched', value: fmtInt(total.switched_calls, lang), link: link({ switched: true }), tip: t('tip.switched', { win, n: fmtInt(total.switched_calls, lang) }) },
        { label: t('sum.usage'), term: 'usage', value: <UsageKeyNum usage={total.usage} />, link: link({}), tip: used?.total ? <UsageLines view={used} sum /> : undefined, sub: used?.total ? <UsageFlow usage={total.usage} /> : undefined },
      ]
    : []

  const list = data.list.data
  const read = readCalls({ ...address, project: name }, snapshotNow())
  const result = read.result
  const page = read.page

  return (
    <div className="page proj">
      <DetailHeader crumbs={crumbs} title={name} state={running === undefined ? undefined : <ProjectState status={running.includes(name) ? 'running' : 'quiet'} />} actions={<><PeriodSwitch /><ExportButton key={name} project={name} address={address} disabled={!summary || emptyCover} /></>} />
      {summary && !emptyCover && !data.blocked ? (
        <>
          <StaleNote query={data.summary} />
          <SummaryRow items={items} size="num" />
        </>
      ) : null}
      <PageTabs<ProjectTab> label={t('tabs')} value={tab} onChange={setTab} items={[{ value: 'overview', label: t('overview') }, { value: 'calls', label: t('calls') }, { value: 'rules', label: t('rulesTab') }]} />
      {tab === 'rules' ? (
        <RulesTab project={name} />
      ) : data.blocked ? (
        <EmptyLine framed>{t('badWindow')}</EmptyLine>
      ) : !summary ? (
        <DataState query={data.summary} framed />
      ) : emptyCover ? (
        <>
          <StaleNote query={data.summary} />
          <EmptyLine framed>{t('noWindow')}</EmptyLine>
        </>
      ) : tab === 'overview' ? (
        <>
          <VolumeChart id="project" title={t('volume')} buckets={fillBuckets(summary.window, summary.bucket_ms, summary.buckets)} window={summary.window} empty={t('noCalls')} note={summary.window.clipped ? t('since', { from: formatInstant(summary.window.from, lang) }) : undefined} />
          <Panel title={t('reasons')} flush>
            <StaleNote query={data.groups} />
            {data.groups.data ? (
              <LossGroupList
                groups={data.groups.data.groups ?? []}
                empty={t('reasonsEmpty')}
                linkOf={(g) => callsLink(g.key === null ? { project: name, result: 'not_recovered', code_missing: true } : { project: name, result: 'not_recovered', code: g.key })}
              />
            ) : data.win === null ? (
              <EmptyLine>{t('reasonsEmpty')}</EmptyLine>
            ) : (
              <DataState query={data.groups} />
            )}
          </Panel>
          <EventsBlock read={data.events} title={tEvents('affected')} quiet />
        </>
      ) : (
        <div className="proj-calls">
          {total ? (
            <StatusCounts
              label={t('col.outcome')}
              value={result === undefined ? 'all' : result}
              linkOf={(v) => projectLink(name, { tab: 'calls', result: v === 'all' ? null : v, page: null })}
              items={[
                { value: 'all', label: t('result.all'), count: total.calls },
                { value: 'first_try', label: t('result.first_try'), count: total.segments.first_try },
                { value: 'recovered', label: t('result.recovered'), count: total.segments.recovered },
                ...(total.segments.undetermined > 0 || result === 'undetermined' ? [{ value: 'undetermined', label: t('result.undetermined'), count: total.segments.undetermined } as const] : []),
                { value: 'not_recovered', label: t('result.not_recovered'), count: total.segments.not_recovered, tone: 'bad' },
                ...(total.segments.other > 0 || result === 'other' ? [{ value: 'other', label: t('result.otherRefused'), count: total.segments.other, hint: t('result.otherHint') } as const] : []),
              ]}
            />
          ) : null}
          <StaleNote query={data.list} />
          {list ? (
            <Panel flush>
              {list.rows.length === 0 && list.total > 0 ? (
                <EmptyLine action={<AppLinkTo link={projectLink(name, { tab: 'calls', result: result ?? null, page: null })} className={buttonClass('secondary', 'sm')}>{t('firstPage')}</AppLinkTo>}>{t('noSuchPage')}</EmptyLine>
              ) : (
                <>
                  <CallsTable rows={list.rows} empty={t('noCalls')} label={t('tableLabel')} hideProject flat={result === 'not_recovered'} />
                  <Pager page={page} pages={Math.max(1, Math.ceil(list.total / list.limit))} total={list.total} pageSize={list.limit} linkOf={(p) => projectLink(name, { tab: 'calls', result: result ?? null, page: p > 1 ? p : null })} />
                </>
              )}
            </Panel>
          ) : (
            <DataState query={data.list} framed />
          )}
        </div>
      )}
    </div>
  )
}
