import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { AreaCurve } from '../../components/data/AreaCurve'
import { TrendSpark } from '../../components/data/charts'
import { DeliveryPanel } from '../../components/data/DeliveryPanel'
import { ProjectName } from '../../components/data/names'
import { ProjectState } from '../../components/data/StateLabel'
import { UsageFlow, UsageKeyNum, UsageLines, UsageTotal } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { NumLink } from '../../components/ui/num-link'
import { Na } from '../../components/ui/page'
import { Tooltip } from '../../components/ui/tooltip'
import { fmtInt, fmtShare } from '../../lib/format'
import { callsLink, plainLink, refusedLink } from '../../lib/links'
import { usageView } from '../../lib/usage'
import { snapshotNow, useCallsStats, useConfig, useStatus } from '../../data'
import { toStatsQuery } from '../../data/contract'
import { projectRows } from '../../data/views/home'
import { deliveryOf, fillBuckets } from '../../data/views/stats'
import { emptyWindow, requestWindow, windowWord, type WindowKeys } from '../../data/views/window'
import { SlotOutlet, type OverviewSlotProps } from '../../runtime'
import { useOneScreen, useWholeRows } from './fit'
import { NS } from './i18n'
import { More } from './left'

const RECENT = 6
const RECENT_ON_ONE_SCREEN = 4
const CURVE_ON_ONE_SCREEN = 96

export function OverviewHeroSlot({ windowSearch }: OverviewSlotProps) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const params = w.ok ? w.params : {}
  const projectsQuery = useCallsStats(toStatsQuery({ dimension: 'project', ...params }), { enabled: w.ok })
  const stats = projectsQuery.data
  const word = windowWord(w)
  const win = t(`win.${word}`)
  const total = stats && !emptyWindow(stats.window) ? stats.total : null
  const buckets = useMemo(
    () => (stats && !emptyWindow(stats.window) ? fillBuckets(stats.window, stats.bucket_ms, stats.buckets) : []),
    [stats],
  )
  const used = total ? usageView(total.usage) : null
  const refusedCount = total?.outcomes.refused ?? 0
  const oneScreen = useOneScreen()

  return (
    <section className="ov-hero" aria-label={t('pulse')}>
      <div className="ov-hero__left">
        <StaleNote query={projectsQuery} />
        <div className="ov-kpis">
          <div className="ov-kpi">
            <span className="ov-kpi__label">{t('editorial.requests')}</span>
            <div className="ov-kpi__val-row">
              {total ? (
                <NumLink to={callsLink()} className="display-40" tip={t('allCallsTip', { win, n: fmtInt(total.calls, lang) })}>
                  {fmtInt(total.calls, lang)}
                </NumLink>
              ) : (
                <span className="display-40">
                  <Na />
                </span>
              )}
            </div>
            {refusedCount > 0 ? (
              <AppLinkTo link={refusedLink()} className="ov-kpi__sub ov-kpi__refused tnum">
                {t('editorial.inclRefused', { n: fmtInt(refusedCount, lang) })}
              </AppLinkTo>
            ) : null}
          </div>
          <div className="ov-kpi">
            <span className="ov-kpi__label">{t('editorial.usageToken')}</span>
            <div className="ov-kpi__val-row">
              {total ? (
                used?.total ? (
                  <Tooltip content={<UsageLines view={used} sum />}>
                    <span className="display-40 ov-kpi__usage">
                      <UsageKeyNum usage={total.usage} bare />
                    </span>
                  </Tooltip>
                ) : (
                  <span className="display-40 ov-kpi__usage">
                    <UsageKeyNum usage={total.usage} bare />
                  </span>
                )
              ) : (
                <span className="display-40">
                  <Na />
                </span>
              )}
            </div>
            {total ? (
              <span className="ov-kpi__sub">
                <UsageFlow usage={total.usage} />
              </span>
            ) : null}
          </div>
          <SlotOutlet name="overview:kpi" props={{ windowSearch }} />
        </div>
        {stats && !emptyWindow(stats.window) ? (
          <AreaCurve buckets={buckets} height={oneScreen ? CURVE_ON_ONE_SCREEN : undefined} label={t('over', { of: t('col.calls'), win: t(`winWord.${word}`) })} />
        ) : projectsQuery.isError ? (
          <DataState query={projectsQuery} />
        ) : null}
      </div>

      <div className="ov-hero__right">
        <DeliveryPanel metrics={total} blockedFailures={total?.blocked_failures ?? 0} />
      </div>
    </section>
  )
}

export function OverviewRecentProjectsSlot({ windowSearch }: OverviewSlotProps) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const params = w.ok ? w.params : {}
  const statusQuery = useStatus({ every: 15_000 })
  const projectsQuery = useCallsStats(toStatsQuery({ dimension: 'project', ...params }), { enabled: w.ok })
  const configQuery = useConfig()
  const stats = projectsQuery.data
  const status = statusQuery.data
  const word = windowWord(w)
  const win = t(`win.${word}`)
  const configured = configQuery.data?.projects
  const projects = useMemo(
    () => (stats ? projectRows(stats, status ? status.running_projects : null, configured?.map((p) => p.name)) : []),
    [stats, status, configured],
  )
  const oneScreen = useOneScreen()
  const list = useWholeRows(oneScreen, 'hide')
  const recentProjects = projects.slice(0, oneScreen ? RECENT_ON_ONE_SCREEN : RECENT)
  const emptyProjects = !w.ok ? t('badWindow') : stats && emptyWindow(stats.window) ? t('noWindow') : t('tableEmpty')

  return (
    <section className="ov-block" aria-label={t('editorial.recentProjects')}>
      <div className="ov-block__head">
        <h2 className="ov-block__title">{t('editorial.recentProjects')}</h2>
        <More link={plainLink('/projects')} />
      </div>
      {recentProjects.length > 0 ? (
        <ul ref={list} className="ov-proj-list">
          {recentProjects.map((r) => {
            const d = deliveryOf({ calls: r.calls, segments: r.segments, outcomes: { refused: r.refused } })
            const nameLabel = r.name ?? t('common.noProject')
            return (
              <li key={r.name ?? 'none'} className={r.calls === 0 ? 'ov-proj-row is-idle' : 'ov-proj-row'}>
                <div className="ov-proj-row__name">
                  <ProjectName project={r.name} />
                  {r.running !== null ? <ProjectState status={r.running ? 'running' : 'quiet'} /> : null}
                </div>
                <div className="ov-proj-row__spark">
                  <TrendSpark
                    buckets={r.buckets}
                    title={t('over', { of: t('trend'), win: t(`winWord.${word}`) })}
                    label={t('trendLabel', { project: nameLabel, win })}
                  />
                </div>
                <div className="ov-proj-row__calls tnum">
                  {r.calls > 0 ? <NumLink to={callsLink({ project: r.name ?? 'none' })}>{fmtInt(r.calls, lang)}</NumLink> : '0'}
                </div>
                <div className={r.segments.not_recovered > 0 ? 'ov-proj-row__rate tnum tone-bad' : 'ov-proj-row__rate tnum'}>
                  {d.rate === null ? <Na /> : fmtShare(d.rate)}
                </div>
                <div className="ov-proj-row__usage tnum">
                  <UsageTotal usage={r.usage} />
                </div>
              </li>
            )
          })}
        </ul>
      ) : !w.ok ? null : projectsQuery.isError ? (
        <DataState query={projectsQuery} />
      ) : !stats ? (
        <p className="ov-clear" aria-busy="true">
          {t('data.loading')}
        </p>
      ) : (
        <p className="ov-clear">{emptyProjects}</p>
      )}
    </section>
  )
}
