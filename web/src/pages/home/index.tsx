import { useSearch } from '@tanstack/react-router'
import { useMemo, useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { AttentionCard, accountRows, type AttentionRow } from '../../components/blocks/AttentionCard'
import { DataTable, type Column } from '../../components/blocks/DataTable'
import { EventsBlock } from '../../components/events/EventsBlock'
import { NS_EVENTS } from '../../components/events/i18n'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { SummaryRow, type SummaryItem } from '../../components/blocks/SummaryRow'
import { TrendSpark } from '../../components/data/charts'
import { ProjectName, When } from '../../components/data/names'
import { ProjectState } from '../../components/data/StateLabel'
import { UsageFlow, UsageKeyNum, UsageLines, UsageTotal } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { FoldRow } from '../../components/ui/fold'
import { NumLink } from '../../components/ui/num-link'
import { Na, PageHeader } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { PeriodSwitch } from '../../components/ui/period'
import { Term } from '../../components/ui/term'
import { fmtInt, fmtShare } from '../../lib/format'
import { callsLink, plainLink, projectLink, refusedLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useNarrow } from '../../lib/narrow'
import { ackRefused, isRefusedAcked, useRefusedAcks } from '../../lib/refused-ack'
import { usageView } from '../../lib/usage'
import { useAccounts, useHomeData, usePresets } from '../../data'
import { needsPresets, presetMap } from '../../data/views/accounts'
import { foldProjects, nowOf, projectRows, refusedKeys, type Now, type ProjectRow } from '../../data/views/home'
import { emptyWindow, windowWord } from '../../data/views/window'
import { NS } from './i18n'
import './home.css'

type Stats = NonNullable<ReturnType<typeof useHomeData>['projects']['data']>

/**
 * `/` 项目: is anything wrong now, and how is each job doing? The title with
 * the window switch, one row of six figures (now, then the window), "要你处理"
 * only when a person must act (accounts that need one, keys whose calls were
 * refused since someone last saw them), the project table over the window,
 * and what happened to the pool.
 */
export default function HomePage() {
  const { t, i18n } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const lang = i18n.language
  const search = useSearch({ from: '/' })
  useCanonicalWindow(search)
  const [all, setAll] = useState(false)
  const narrow = useNarrow()
  const data = useHomeData(search)
  const accountsQuery = useAccounts({ every: 15_000 })
  const accounts = accountsQuery.data?.accounts
  const presetsQuery = usePresets({ enabled: needsPresets(accounts) })
  const presets = useMemo(() => presetMap(presetsQuery.data?.presets), [presetsQuery.data])
  const status = data.status.data
  const stats = data.projects.data
  const word = windowWord(data.window)
  const win = t(`win.${word}`)
  const configured = data.config.data?.projects
  const projects = useMemo(() => (stats ? projectRows(stats, status ? status.running_projects : null, configured?.map((p) => p.name)) : []), [stats, status, configured])
  const acks = useRefusedAcks()
  const refused = useMemo(() => (data.refused.data ? refusedKeys(data.refused.data).filter((g) => !isRefusedAcked(g, acks)) : []), [data.refused.data, acks])
  const fold = foldProjects(projects)

  const rows: AttentionRow[] = [
    ...(accounts ? accountRows(accounts, presets) : []),
    ...refused.map((r) => ({
      key: `refused-${r.key ?? ''}`,
      body: (
        <Trans
          t={t}
          i18nKey={r.key === null ? 'refusedNoKey' : 'refusedKey'}
          count={r.calls}
          values={{ key: r.key, n: fmtInt(r.calls, lang) }}
          components={{ k: <span className={r.key === null ? undefined : monoClass(r.key)} />, n: <NumLink to={callsLink({ outcome: 'refused', ...(r.key ? { key_id: r.key } : {}) })} emph className="tnum" /> }}
        />
      ),
      action: (
        <AppLinkTo link={refusedLink()} className={buttonClass('secondary', 'sm')}>
          {t('attention.seeRefused')}
        </AppLinkTo>
      ),
      dismiss: { label: r.key === null ? t('dismissNoKey') : t('dismissKey', { key: r.key }), tip: t('dismissTip'), onPress: () => ackRefused([r]) },
    })),
  ]

  const nameOf = (r: ProjectRow) => r.name ?? t('common.noProject')
  const caught = useCaught()
  const columns: Column<ProjectRow>[] = [
    {
      key: 'name',
      header: t('col.project'),
      primary: true,
      cell: (r) => (
        <span className="home-name">
          <ProjectName project={r.name} link={false} />
          {r.name === null && r.refused > 0 ? <span className="muted">{narrow ? '' : '· '}{t('refusedIn', { n: fmtInt(r.refused, lang) })}</span> : null}
          {narrow && r.running !== null ? <ProjectState status={r.running ? 'running' : 'quiet'} /> : null}
        </span>
      ),
    },
    { key: 'state', header: t('state'), className: 'home-c-state', cell: (r) => (r.running === null ? <Na label={t('stateNone')} /> : <ProjectState status={r.running ? 'running' : 'quiet'} />) },
    { key: 'last', header: t('col.last'), className: 'home-c-last', cell: (r) => (r.last_call_at === null ? <Na label={t('lastNone')} /> : <When t={Date.parse(r.last_call_at)} />) },
    {
      key: 'calls',
      header: t('col.calls'),
      num: true,
      className: 'home-c-calls',
      cell: (r) =>
        r.calls ? (
          <NumLink to={callsLink({ project: r.name ?? 'none' })} tip={t('callsTip', { project: nameOf(r), win, n: fmtInt(r.calls, lang) })}>
            {fmtInt(r.calls, lang)}
          </NumLink>
        ) : (
          '0'
        ),
    },
    { key: 'usage', header: <Term k="usage" />, num: true, className: 'home-c-usage', cell: (r) => <UsageTotal usage={r.usage} /> },
    {
      key: 'recovered',
      header: <Term k="saved" />,
      num: true,
      className: 'home-c-absorbed',
      cell: (r) =>
        r.segments.recovered ? (
          <NumLink to={callsLink({ project: r.name ?? 'none', result: 'recovered' })} tip={caught(t('recoveredTip', { project: nameOf(r), win, n: fmtInt(r.segments.recovered, lang) }), r.blocked_failures)}>
            {fmtInt(r.segments.recovered, lang)}
          </NumLink>
        ) : (
          <span className="muted">0</span>
        ),
    },
    {
      key: 'not_recovered',
      header: <Term k="unsaved" />,
      num: true,
      answer: true,
      className: 'home-c-loss',
      cell: (r) => (
        <span className="home-loss">
          {r.segments.not_recovered ? (
            <NumLink to={callsLink({ project: r.name ?? 'none', result: 'not_recovered' })} className="home-loss__n" tip={t('notRecoveredTip', { project: nameOf(r), win, n: fmtInt(r.segments.not_recovered, lang) })}>
              {fmtInt(r.segments.not_recovered, lang)}
            </NumLink>
          ) : (
            <span className="muted">0</span>
          )}
          <span className="home-loss__share">{r.segments.not_recovered ? fmtShare(r.segments.not_recovered / r.calls) : ''}</span>
        </span>
      ),
    },
    {
      key: 'trend',
      header: t('trend'),
      className: 'home-c-trend',
      cell: (r) => <TrendSpark buckets={r.buckets} title={t('over', { of: t('trend'), win: t(`winWord.${word}`) })} label={t('trendLabel', { project: nameOf(r), win })} />,
    },
  ]

  // A narrow row keeps the name, with the state under it, and the two counts.
  const shown = narrow ? columns.filter((c) => ['name', 'calls', 'not_recovered'].includes(c.key)) : columns

  const holdBack = !!stats && (!status || data.config.isPending) && projects.length === 0 && !emptyWindow(stats.window)
  const empty = data.blocked ? t('badWindow') : stats && emptyWindow(stats.window) ? t('noWindow') : t('tableEmpty')
  return (
    <div className="page home-main">
      <PageHeader title={t('nav.projects')} actions={<PeriodSwitch />} />
      <Pulse now={status ? nowOf(status) : null} total={stats && !emptyWindow(stats.window) ? stats.total : null} win={win} word={t(`winWord.${word}`)} />
      {!holdBack && data.status.isError ? <DataState query={data.status} /> : null}
      <AttentionCard
        rows={rows}
        failures={[
          ...(accountsQuery.isError ? [{ key: 'accounts', what: t('unreadAccounts'), query: accountsQuery }] : []),
          ...(data.refused.isError ? [{ key: 'refused', what: t('unreadRefused'), query: data.refused }] : []),
        ]}
      />
      <Panel flush className="home-books">
        <StaleNote query={data.projects} />
        {data.blocked || (stats && !holdBack) ? (
          <DataTable label={t('table')} columns={shown} rows={all ? projects : fold.shown} rowKey={(r) => r.name ?? 'none'} rowLink={(r) => projectLink(r.name)} rowClass={(r) => (r.calls === 0 ? 'is-idle' : undefined)} empty={empty} />
        ) : (
          <DataState query={holdBack ? data.status : data.projects} />
        )}
        {fold.hidden ? (
          <FoldRow open={all} onToggle={() => setAll(!all)}>
            {all ? t('foldLess') : t(fold.lossy ? 'foldMoreLossy' : 'foldMore', { n: fold.hidden, m: fold.lossy })}
          </FoldRow>
        ) : null}
      </Panel>
      {data.blocked ? null : <EventsBlock read={data.events} title={tEvents('recent')} win={win} />}
    </div>
  )
}

/** What a recovered count opens and, on a second line, how many failures its callers never saw. */
function useCaught() {
  const { t, i18n } = useTranslation(NS)
  return (opens: string, failures: number): ReactNode =>
    failures > 0 ? (
      <>
        {opens}
        <br />
        {t('caught', { count: failures, n: fmtInt(failures, i18n.language) })}
      </>
    ) : (
      opens
    )
}

/**
 * Six equal figures: what is going on now (in flight, queued, accounts that
 * can take calls), a stronger line, then the window of the page (calls, usage,
 * calls lost). A source that is not read leaves a dash in its cells. In
 * flight and queued open the calls running now, the rest what they count.
 */
function Pulse({ now, total, win, word }: { now: Now | null; total: Stats['total'] | null; win: string; word: string }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const caught = useCaught()
  const lost = total?.segments.not_recovered ?? 0
  const used = total && usageView(total.usage)
  const live = (of: string): string => t('live', { of })
  const over = (of: string): string => t('over', { of, win: word })
  const items: SummaryItem[] = [
    now
      ? { label: live(t('inFlight')), term: 'inFlight', value: fmtInt(now.inFlight, lang), link: callsLink({ result: 'running' }), tip: t('inFlightTip', { n: fmtInt(now.inFlight, lang) }) }
      : { label: live(t('inFlight')), value: <Na /> },
    now
      ? { label: live(t('queued')), value: fmtInt(now.queued, lang), link: callsLink({ result: 'running', phase: 'queued' }), tip: t('queuedTip', { n: fmtInt(now.queued, lang) }) }
      : { label: live(t('queued')), value: <Na /> },
    now
      ? {
          label: live(t('callable')),
          value: `${now.callable}/${now.total}`,
          link: plainLink('/accounts'),
          tip: t('callableTip', { n: now.callable, total: now.total }),
          sub: now.withoutCallable ? <span className="tone-bad">{t('withoutCallable', { count: now.withoutCallable })}</span> : undefined,
        }
      : { label: live(t('callable')), value: <Na /> },
    total
      ? {
          label: over(t('col.calls')),
          divided: true,
          value: fmtInt(total.calls, lang),
          link: callsLink(),
          tip: t('allCallsTip', { win, n: fmtInt(total.calls, lang) }),
          sub: total.segments.recovered ? (
            <Trans t={t} i18nKey="ofRecovered" values={{ n: fmtInt(total.segments.recovered, lang) }} components={{ n: <NumLink to={callsLink({ result: 'recovered' })} tip={caught(t('allRecoveredTip', { win, n: fmtInt(total.segments.recovered, lang) }), total.blocked_failures)} /> }} />
          ) : undefined,
        }
      : { label: over(t('col.calls')), divided: true, value: <Na /> },
    total
      ? { label: over(t('term.usage.name')), value: <UsageKeyNum usage={total.usage} />, link: callsLink(), tip: used?.total ? <UsageLines view={used} sum /> : undefined, sub: <UsageFlow usage={total.usage} /> }
      : { label: over(t('term.usage.name')), value: <Na /> },
    total
      ? {
          label: over(t('term.unsaved.name')),
          value: fmtInt(lost, lang),
          ...(lost ? { link: callsLink({ result: 'not_recovered' }), tip: t('allLostTip', { win, n: fmtInt(lost, lang) }), tone: 'bad' as const, sub: fmtShare(lost / total.calls) } : {}),
        }
      : { label: over(t('term.unsaved.name')), value: <Na /> },
  ]
  return (
    <section className="home-now" aria-label={t('pulse')}>
      <SummaryRow items={items} size="num" />
    </section>
  )
}
