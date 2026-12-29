import { useSearch } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { TrendSpark } from '../../components/data/charts'
import { ProjectName, When } from '../../components/data/names'
import { ShareBar, type ShareItem } from '../../components/data/ShareBar'
import { ProjectState } from '../../components/data/StateLabel'
import { UsageTotal, useFormatTokenFigure } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge, Chip } from '../../components/ui/badge'
import { FoldRow } from '../../components/ui/fold'
import { NumLink } from '../../components/ui/num-link'
import { Na, PageHeader } from '../../components/ui/page'
import { PeriodSwitch } from '../../components/ui/period'
import { fmtInt, fmtShare } from '../../lib/format'
import { callsLink, projectLink } from '../../lib/links'
import { usageView } from '../../lib/usage'
import { useProjectsListData, useTeamProjects } from '../../data'
import { foldProjects, projectRows, type ProjectRow } from '../../data/views/home'
import { isPersonalProject, originOf, type Origin } from '../../data/views/rules'
import { deliveryOf } from '../../data/views/stats'
import { emptyWindow, windowWord } from '../../data/views/window'
import { useHasFeature, useHasPermission } from '../../runtime'
import { NS } from './i18n'
import './projects.css'

export default function ProjectsPage() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const formatTokenFigure = useFormatTokenFigure()
  const search = useSearch({ from: '/projects' })
  useCanonicalWindow(search)
  const [all, setAll] = useState(false)
  const canReadProjects = useHasPermission('projects.read_all')
  const canReadGateway = useHasPermission('gateway.read')
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const data = useProjectsListData(search, canReadProjects)
  const team = useTeamProjects().data?.projects
  const status = data.status.data
  const stats = data.projects.data
  const word = windowWord(data.window)
  const win = t(`win.${word}`)
  const configured = data.config.data?.projects
  const markOf = (name: string | null) => (name === null ? null : <Marks origin={originOf(name, configured, team)} personal={isPersonalProject(name)} />)
  const cfgMap = useMemo(() => new Map((configured ?? []).map((p) => [p.name, p])), [configured])
  const projects = useMemo(
    () => (stats ? projectRows(stats, status ? status.running_projects : null, configured?.map((p) => p.name)) : []),
    [stats, status, configured],
  )
  const fold = foldProjects(projects)

  if (!canReadProjects) {
    return (
      <div className="page plist-page">
        <PageHeader title={t('nav.projects')} />
        <EmptyLine framed>{t('noPermission')}</EmptyLine>
      </div>
    )
  }

  if (!ledgerOn) {
    const ledgerMsg = !canReadGateway
      ? t(hasLedger ? 'noStatsOrConfig' : 'ledgerOffNoConfig')
      : t(hasLedger ? 'noStatsConfigOnly' : 'ledgerOff')
    return (
      <div className="page plist-page">
        <PageHeader title={t('nav.projects')} />
        <EmptyLine framed>{ledgerMsg}</EmptyLine>
        {!canReadGateway ? null : !data.config.data ? (
          <DataState query={data.config} framed />
        ) : configured && configured.length > 0 ? (
          <ul className="plist-rows">
            {configured.map((p) => (
              <li key={p.name} className="plist-row">
                <AppLinkTo link={projectLink(p.name, { tab: 'rules' })} className="plist-row__main">
                  <div className="plist-row__head">
                    <span className="plist-row__name">
                      <ProjectName project={p.name} link={false} />
                    </span>
                    {markOf(p.name)}
                    {status ? <ProjectState status={status.running_projects.includes(p.name) ? 'running' : 'quiet'} /> : null}
                  </div>
                  <div className="plist-row__meta">
                    <Chip>{p.policy ?? t('policyDefault')}</Chip>
                    <span className="plist-row__models">
                      {p.models && p.models.length > 0 ? p.models.join(' · ') : t('modelsAll')}
                    </span>
                  </div>
                </AppLinkTo>
              </li>
            ))}
          </ul>
        ) : (
          <EmptyLine framed>{t('noConfigured')}</EmptyLine>
        )}
      </div>
    )
  }

  type ProjectShareItem = ShareItem & { estimated?: boolean; partial?: boolean }
  const withTokens = projects
    .map((r) => ({ r, total: usageView(r.usage).total }))
    .filter((x): x is { r: ProjectRow; total: NonNullable<ReturnType<typeof usageView>['total']> } => x.total !== null && x.total.value > 0)
  const hasTokenShare = withTokens.length > 0
  const shareItems: ProjectShareItem[] = hasTokenShare
    ? withTokens.map(({ r, total }) => ({
        key: r.name ?? 'none',
        label: r.name ?? t('common.noProject'),
        value: total.value,
        estimated: total.estimated,
        partial: total.partial,
        formatted: formatTokenFigure(total),
      }))
    : projects
        .filter((r) => r.calls > 0)
        .map((r) => ({
          key: r.name ?? 'none',
          label: r.name ?? t('common.noProject'),
          value: r.calls,
          formatted: fmtInt(r.calls, lang),
        }))
  const nameOf = (r: ProjectRow) => r.name ?? t('common.noProject')
  const holdBack = !!stats && canReadGateway && (!status || data.config.isPending) && projects.length === 0 && !emptyWindow(stats.window)
  const empty = data.blocked ? t('badWindow') : stats && emptyWindow(stats.window) ? t('noWindow') : t('tableEmpty')
  const visibleRows = all ? projects : fold.shown

  return (
    <div className="page plist-page">
      <PageHeader title={t('nav.projects')} actions={<PeriodSwitch />} />
      {shareItems.length > 0 && !data.blocked ? (
        <section className="plist-dist">
          <ShareBar
            title={t('usageDistributionTitle', { win: t(`win.${word}`) })}
            items={shareItems}
            otherLabel={t('editorial.otherProjects')}
            formatValue={(v) => (hasTokenShare ? formatTokenFigure({ value: v, estimated: false }) : fmtInt(v, lang))}
            formatOther={
              hasTokenShare
                ? (rest, sum) =>
                    formatTokenFigure({
                      value: sum,
                      estimated: rest.some((item) => item.estimated),
                      partial: rest.some((item) => item.partial),
                    })
                : undefined
            }
          />
        </section>
      ) : null}
      {!holdBack && data.status.isError ? <DataState query={data.status} /> : null}
      <section className="plist-body" aria-label={t('nav.projects')}>
        <StaleNote query={data.projects} />
        {data.blocked || (stats && !holdBack) ? (
          visibleRows.length === 0 ? (
            <EmptyLine framed>{empty}</EmptyLine>
          ) : (
            <ul className="plist-rows">
              {visibleRows.map((r) => {
                const cfg = r.name ? cfgMap.get(r.name) : undefined
                const d = deliveryOf({ calls: r.calls, segments: r.segments, outcomes: { refused: r.refused } })
                return (
                  <li key={r.name ?? 'none'} className={r.calls === 0 || r.name === null ? 'plist-row is-idle' : 'plist-row'}>
                    <div className="plist-row__left">
                      <div className="plist-row__head">
                        <AppLinkTo link={projectLink(r.name)} className="plist-row__name">
                          <ProjectName project={r.name} link={false} />
                        </AppLinkTo>
                        {markOf(r.name)}
                        {r.running !== null ? <ProjectState status={r.running ? 'running' : 'quiet'} /> : null}
                        {r.name === null && r.refused > 0 ? (
                          <span className="plist-row__refused muted">{t('refusedIn', { n: fmtInt(r.refused, lang) })}</span>
                        ) : null}
                      </div>
                      <div className="plist-row__meta">
                        {cfg?.policy ? <Chip>{cfg.policy}</Chip> : null}
                        {cfg ? (
                          <span className="plist-row__models">
                            {cfg.models && cfg.models.length > 0 ? cfg.models.join(' · ') : t('modelsAll')}
                          </span>
                        ) : null}
                        <span className="plist-row__last">
                          {r.last_call_at === null ? t('lastNone') : <When t={Date.parse(r.last_call_at)} />}
                        </span>
                      </div>
                    </div>
                    <div className="plist-row__right">
                      <div className="plist-row__spark">
                        <TrendSpark
                          buckets={r.buckets}
                          title={`${t('trend')} · ${win}`}
                          label={t('trendLabel', { project: nameOf(r), win })}
                        />
                      </div>
                      <div className="plist-row__metric">
                        <span className="plist-row__mlabel">{t('col.calls')}</span>
                        <span className="plist-row__mval tnum">
                          {r.calls > 0 ? (
                            <NumLink to={callsLink({ project: r.name ?? 'none' })} tip={t('callsTip', { project: nameOf(r), win, n: fmtInt(r.calls, lang) })}>
                              {fmtInt(r.calls, lang)}
                            </NumLink>
                          ) : (
                            '0'
                          )}
                        </span>
                      </div>
                      <div className="plist-row__metric">
                        <span className="plist-row__mlabel">{t('editorial.deliveryRate')}</span>
                        <span className="plist-row__mval tnum">
                          {d.rate === null ? (
                            <Na />
                          ) : r.segments.not_recovered > 0 ? (
                            <NumLink to={callsLink({ project: r.name ?? 'none', result: 'not_recovered' })} className="tone-bad emph">
                              {fmtShare(d.rate)}
                            </NumLink>
                          ) : (
                            fmtShare(d.rate)
                          )}
                        </span>
                      </div>
                      <div className="plist-row__metric plist-row__metric--usage">
                        <span className="plist-row__mlabel">{t('col.usage')}</span>
                        <span className="plist-row__mval tnum">
                          <UsageTotal usage={r.usage} />
                        </span>
                      </div>
                    </div>
                  </li>
                )
              })}
            </ul>
          )
        ) : (
          <DataState query={holdBack ? data.status : data.projects} framed />
        )}
        {fold.hidden ? (
          <FoldRow open={all} onToggle={() => setAll(!all)}>
            {all ? t('foldLess') : t(fold.lossy ? 'foldMoreLossy' : 'foldMore', { n: fold.hidden, m: fold.lossy })}
          </FoldRow>
        ) : null}
      </section>
    </div>
  )
}

/** Beside a project's name: where it is written down, and whether it is one user's own. */
function Marks({ origin, personal }: { origin: Origin | null; personal: boolean }) {
  const { t } = useTranslation(NS)
  return (
    <>
      {origin ? <Chip title={`${t('origin.label')} · ${t(`origin.${origin}`)}`}>{origin}</Chip> : null}
      {personal ? <Badge>{t('origin.personal')}</Badge> : null}
    </>
  )
}
