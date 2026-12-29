import { useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { TrendSpark } from '../../components/data/charts'
import { ProjectName } from '../../components/data/names'
import { ShareBar, type ShareItem } from '../../components/data/ShareBar'
import { useFormatTokenFigure } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { Chip } from '../../components/ui/badge'
import { Na, PageHeader } from '../../components/ui/page'
import { PeriodSwitch } from '../../components/ui/period'
import { snapshotNow, toMyStatsQuery, useMyCallsStats, useMyProjects, type MyProject } from '../../data'
import { deliveryOf, fillBuckets } from '../../data/views/stats'
import { requestWindow, windowWord } from '../../data/views/window'
import { fmtInt, fmtShare } from '../../lib/format'
import { myProjectLink } from '../../lib/links'
import { usageView } from '../../lib/usage'
import { MY_PROJECTS_GATE, useGate } from '../../runtime'
import { useOwnLedger } from './data'
import { NS } from './i18n'
import { ProjectOrigin } from './parts'
import './my.css'

/** `/my/projects` 我的项目: the projects the user belongs to, with the user's own calls in each. */
export default function MyProjectsPage() {
  const { t } = useTranslation(NS)
  return useGate(MY_PROJECTS_GATE) ? (
    <List />
  ) : (
    <div className="page">
      <PageHeader title={t('nav.myProjects')} />
      <EmptyLine framed>{t('gate.forbidden')}</EmptyLine>
    </div>
  )
}

/** The models of a project the user may call, in a line; the first few by name, and how many there are. */
function Models({ models }: { models: MyProject['models'] }) {
  const { t, i18n } = useTranslation(NS)
  if (models === null) return <span>{t('projects.modelsAll')}</span>
  if (models.length === 0) return <span>{t('projects.modelsNone')}</span>
  const shown = models.slice(0, 3)
  return (
    <span>
      <span className="mono">{shown.join(' · ')}</span>
      {models.length > shown.length ? ` ${t('projects.modelsMore', { n: fmtInt(models.length, i18n.language) })}` : null}
    </span>
  )
}

function List() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const tokens = useFormatTokenFigure()
  const search = useSearch({ from: '/my/projects' })
  useCanonicalWindow(search)
  const ledger = useOwnLedger()
  const plan = requestWindow(search, snapshotNow())
  const word = windowWord(plan)
  const projects = useMyProjects()
  const stats = useMyCallsStats(toMyStatsQuery({ dimension: 'project', ...(plan.ok ? plan.params : {}) }), { enabled: ledger && plan.ok })
  const answer = stats.data
  const groups = new Map((answer?.groups ?? []).map((g) => [g.key, g]))
  const rows = (projects.data?.projects ?? []).map((project) => {
    const group = groups.get(project.name)
    // Over the default week the list itself brings the figures; every other window is counted by the calls.
    const own = word === '7d' ? project.own_summary : null
    return {
      project,
      buckets: answer ? fillBuckets(answer.window, answer.bucket_ms, group?.buckets ?? []) : null,
      calls: own?.calls ?? (answer ? (group?.calls ?? 0) : null),
      usage: own?.usage ?? (answer ? (group?.usage ?? {}) : null),
      delivery: answer ? (group ? deliveryOf(group) : { rate: null, notRecovered: 0 }) : null,
    }
  })
  type Item = ShareItem & { estimated: boolean; partial: boolean }
  const spent = rows.flatMap<Item>(({ project, usage }) => {
    const total = usage ? usageView(usage).total : null
    return total && total.value > 0 ? [{ key: project.name, label: project.name, value: total.value, estimated: total.estimated, partial: total.partial, formatted: tokens(total) }] : []
  })
  const called = rows.flatMap<Item>(({ project, calls }) => (calls ? [{ key: project.name, label: project.name, value: calls, estimated: false, partial: false, formatted: fmtInt(calls, lang) }] : []))
  const byToken = spent.length > 0
  const share = byToken ? spent : called
  const spentOf = (usage: (typeof rows)[number]['usage']) => {
    const total = usage ? usageView(usage).total : null
    return total ? tokens(total) : null
  }

  return (
    <div className="page my-projects">
      <PageHeader title={t('nav.myProjects')} actions={ledger ? <PeriodSwitch /> : undefined} />
      {ledger ? null : <p className="my-note">{t('ledgerOff')}</p>}
      {share.length > 0 ? (
        <section className="my-strip-line">
          <ShareBar<Item>
            title={t('projects.share', { win: t(`win.${word}`) })}
            items={share}
            otherLabel={t('editorial.otherProjects')}
            formatValue={(v) => fmtInt(v, lang)}
            formatOther={byToken ? (rest, sum) => tokens({ value: sum, estimated: rest.some((r) => r.estimated), partial: rest.some((r) => r.partial) }) : undefined}
          />
        </section>
      ) : null}
      {ledger && !plan.ok ? <EmptyLine framed>{t('calls.blocked.window')}</EmptyLine> : null}
      {ledger && plan.ok && stats.isError ? <DataState query={stats} /> : null}
      <StaleNote query={projects} />
      {projects.data === undefined ? (
        <DataState query={projects} framed />
      ) : rows.length === 0 ? (
        <EmptyLine framed>{t('projects.none')}</EmptyLine>
      ) : (
        <ul className="my-rows" aria-label={t('projects.list')}>
          {rows.map(({ project, buckets, calls, usage, delivery }) => (
            <li key={project.name} className="my-row">
              <span className="my-row__main">
                <span className="my-row__head">
                  <AppLinkTo link={myProjectLink(project.name)} className="my-row__name">
                    <ProjectName project={project.name} link={false} />
                  </AppLinkTo>
                  <ProjectOrigin project={project} />
                </span>
                <span className="my-row__meta">
                  {project.policy === null ? <span>{t('projects.policyDefault')}</span> : <Chip title={t('projects.policy', { name: project.policy })}>{project.policy}</Chip>}
                  <Models models={project.models} />
                </span>
              </span>
              {ledger ? (
                <span className="my-row__sums tnum">
                  <span className="my-row__spark">{buckets ? <TrendSpark buckets={buckets} title={`${t('projects.trend')} · ${t(`win.${word}`)}`} label={t('projects.trendLabel', { project: project.name, win: t(`win.${word}`) })} /> : null}</span>
                  <span className="my-row__sum">
                    <span>{t('projects.requests')}</span>
                    <span>{calls === null ? <Na /> : fmtInt(calls, lang)}</span>
                  </span>
                  <span className="my-row__sum">
                    <span>{t('projects.delivery')}</span>
                    <span className={delivery && delivery.notRecovered > 0 ? 'tone-bad emph' : undefined}>{delivery === null || delivery.rate === null ? <Na /> : fmtShare(delivery.rate)}</span>
                  </span>
                  <span className="my-row__sum">
                    <span>{t('projects.usage')}</span>
                    <span>{spentOf(usage) ?? <Na />}</span>
                  </span>
                </span>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
