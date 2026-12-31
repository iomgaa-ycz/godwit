import { useMatch, useNavigate, useSearch } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { CallsTable } from '../../components/blocks/CallsTable'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { Pager } from '../../components/blocks/DataTable'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { StatusCounts } from '../../components/blocks/ListHeader'
import { LoneMetrics } from '../../components/blocks/LoneMetrics'
import { LossGroupList } from '../../components/blocks/LossGroupList'
import { PageTabs, useTabParam } from '../../components/blocks/PageTabs'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { VolumeChart } from '../../components/blocks/VolumeChart'
import { openRescueDrawer } from '../../components/blocks/rescueHost'
import { AreaCurve } from '../../components/data/AreaCurve'
import { DeliveryPanel } from '../../components/data/DeliveryPanel'
import { When } from '../../components/data/names'
import { OutcomeWord } from '../../components/data/Outcome'
import { ShareBar, type ShareItem } from '../../components/data/ShareBar'
import { ProjectState } from '../../components/data/StateLabel'
import { UsageFlow, UsageKeyNum, UsageLines } from '../../components/data/Usage'
import { EventsBlock } from '../../components/events/EventsBlock'
import { NS_EVENTS } from '../../components/events/i18n'
import { KeyTreeList } from '../../components/keys'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge, Chip } from '../../components/ui/badge'
import { Button, buttonClass } from '../../components/ui/button'
import { NumLink } from '../../components/ui/num-link'
import { Panel } from '../../components/ui/panel'
import { PeriodSwitch } from '../../components/ui/period'
import { Tooltip } from '../../components/ui/tooltip'
import { fmtInt, fmtWaitParts } from '../../lib/format'
import { callsLink, plainLink, projectLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { usageView } from '../../lib/usage'
import { snapshotNow, useConfig, useProjectData, useTeamKeys, useTeamProjects } from '../../data'
import { readCalls } from '../../data/views/calls'
import { isPersonalProject, originOf } from '../../data/views/rules'
import { formatInstant } from '../../data/views/settings'
import { fillBuckets, subtractRefusedBuckets } from '../../data/views/stats'
import { emptyWindow, windowWord } from '../../data/views/window'
import { KEYS_GATE, SlotFeet, SlotOutlet, useGate, useHasFeature, useHasPermission, useSlotItems } from '../../runtime'
import { ExportButton } from './Export'
import { KeyWord } from './KeyWord'
import { NewKey } from './NewKey'
import { RulesTab } from './Rules'
import { NS } from './i18n'
import './project.css'

type ProjectTab = 'overview' | 'calls' | 'rules'
const TABS = ['overview', 'calls', 'rules'] as const

function useProjectName(): string {
  const byName = useMatch({ from: '/projects/by-name', shouldThrow: false })
  const dynamic = useMatch({ from: '/projects/$name', shouldThrow: false })
  const search = useSearch({ strict: false }) as { name?: string | number | boolean }
  if (byName) return typeof search.name === 'string' ? search.name : ''
  return dynamic?.params.name ?? ''
}

export default function ProjectPage() {
  const { t, i18n } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const lang = i18n.language
  const name = useProjectName()
  const address = useSearch({ strict: false }) as Record<string, string | number | boolean>
  const [tab, setTab] = useTabParam<ProjectTab>(TABS)
  useCanonicalWindow(address)
  const canReadProjects = useHasPermission('projects.read_all')
  const canReadGateway = useHasPermission('gateway.read')
  const canReadAccounts = useHasPermission('accounts.read_all')
  const hasLedger = useHasFeature('ledger')
  const hasEvents = useHasFeature('events')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const eventsOn = hasEvents && canReadAccounts
  const data = useProjectData(canReadProjects ? name : '', address, tab)
  const configQuery = useConfig({ enabled: canReadProjects })
  const managesKeys = useGate(KEYS_GATE)
  const canReadUsers = useHasPermission('team.manage')
  const team = useTeamProjects({ enabled: canReadProjects }).data?.projects
  const crumbs = [{ label: t('nav.projects'), link: plainLink('/projects') }, { label: name, mono: false }]
  const running = data.status.data?.running_projects

  const summary = data.summary.data
  const metrics = useSlotItems('project:metrics')
  const filledBuckets = useMemo(
    () => (summary ? fillBuckets(summary.window, summary.bucket_ms, summary.buckets) : []),
    [summary],
  )
  const chartBuckets = useMemo(() => {
    const refusedCount = summary?.total.outcomes.refused ?? 0
    if (refusedCount <= 0) return filledBuckets
    return subtractRefusedBuckets(filledBuckets, data.refusedBuckets.data?.buckets)
  }, [filledBuckets, summary, data.refusedBuckets.data])

  const modelShare = useMemo<ShareItem[]>(
    () =>
      (data.byModel.data?.groups ?? [])
        .filter((g) => g.key !== null && g.calls > 0)
        .map((g) => ({
          key: g.key as string,
          label: g.key as string,
          mono: true,
          value: g.calls,
          formatted: fmtInt(g.calls, lang),
        })),
    [data.byModel.data, lang],
  )

  const keyCallMap = useMemo(() => {
    const m = new Map<string, number>()
    for (const g of data.byKey.data?.groups ?? []) {
      if (g.key) m.set(g.key, g.calls)
    }
    return m
  }, [data.byKey.data])
  const totalKeyCalls = useMemo(() => {
    let sum = 0
    for (const g of data.byKey.data?.groups ?? []) sum += g.calls
    return sum
  }, [data.byKey.data])

  if (!canReadProjects) {
    return (
      <div className="page proj">
        <DetailHeader crumbs={crumbs} title={name} />
        <EmptyLine framed>{t('noPermission')}</EmptyLine>
      </div>
    )
  }

  if (name === '') {
    return (
      <div className="page">
        <EmptyLine framed>{t('noName')}</EmptyLine>
      </div>
    )
  }

  const emptyCover = summary ? emptyWindow(summary.window) : false
  const win = t(`win.${windowWord(data.window)}`)
  const total = summary?.total
  const link = (extra: Record<string, string | number | boolean>) => callsLink({ project: name, ...extra })
  const used = total && usageView(total.usage)
  const refusedCount = total?.outcomes.refused ?? 0

  const cfgProject = configQuery.data?.projects.find((p) => p.name === name)
  const boundKeys = (configQuery.data?.keys ?? []).filter((k) => k.projects.includes(name))

  const origin = originOf(name, configQuery.data?.projects, team)
  const marks = (
    <>
      {origin ? <Chip title={`${t('origin.label')} · ${t(`origin.${origin}`)}`}>{origin}</Chip> : null}
      {isPersonalProject(name) ? <Badge>{t('origin.personal')}</Badge> : null}
    </>
  )

  const list = data.list.data
  const read = readCalls({ ...address, project: name }, snapshotNow())
  const result = read.result
  const page = read.page

  const refusedApplied = refusedCount > 0 && data.refusedBuckets.data !== undefined
  const volumeNote = [
    summary?.window.clipped ? t('since', { from: formatInstant(summary.window.from, lang) }) : null,
    refusedApplied ? t('editorial.chartNoRefused') : null,
  ]
    .filter(Boolean)
    .join(' · ')

  return (
    <div className="page proj">
      <DetailHeader
        crumbs={crumbs}
        title={name}
        marks={marks}
        state={running === undefined ? undefined : <ProjectState status={running.includes(name) ? 'running' : 'quiet'} />}
        actions={
          <>
            <PeriodSwitch />
            <ExportButton key={name} project={name} address={address} disabled={!summary || emptyCover} />
            {managesKeys && canReadUsers ? <NewKey key={`key ${name}`} project={name} /> : null}
          </>
        }
      />

      {summary && !emptyCover && !data.blocked && total ? (
        <>
          <StaleNote query={data.summary} />
          <section className="proj-hero" aria-label={t('overview')}>
            <div className="proj-hero__left">
              <div className="proj-kpis">
                <div className="proj-kpi">
                  <span className="proj-kpi__label">{t('editorial.requests')}</span>
                  <div className="proj-kpi__val-row">
                    <NumLink to={link({})} className="display-40" tip={t('tip.calls', { project: name, win, n: fmtInt(total.calls, lang) })}>
                      {fmtInt(total.calls, lang)}
                    </NumLink>
                    {refusedCount > 0 ? (
                      <AppLinkTo link={link({ outcome: 'refused' })} className="proj-kpi__refused tnum">
                        {t('editorial.inclRefused', { n: fmtInt(refusedCount, lang) })}
                      </AppLinkTo>
                    ) : null}
                  </div>
                </div>
                <div className="proj-kpi">
                  <span className="proj-kpi__label">{t('editorial.usageToken')}</span>
                  <div className="proj-kpi__val-row">
                    {used?.total ? (
                      <Tooltip content={<UsageLines view={used} sum />}>
                        <span className="display-40 proj-kpi__usage">
                          <UsageKeyNum usage={total.usage} />
                        </span>
                      </Tooltip>
                    ) : (
                      <span className="display-40 proj-kpi__usage">
                        <UsageKeyNum usage={total.usage} />
                      </span>
                    )}
                  </div>
                  <span className="proj-kpi__sub">
                    <UsageFlow usage={total.usage} />
                  </span>
                </div>
                <SlotOutlet name="project:metrics" props={{ project: name, stats: summary }} />
              </div>
              <SlotFeet items={metrics} props={{ project: name, stats: summary }} />
              <AreaCurve buckets={filledBuckets} label={t('volume')} />
            </div>

            <div className="proj-hero__right">
              <DeliveryPanel metrics={total} scope={{ project: name }} blockedFailures={total.blocked_failures} />
              {modelShare.length > 0 ? (
                <div className="proj-model-share">
                  <ShareBar
                    title={t('editorial.modelShare')}
                    items={modelShare}
                    otherLabel={t('editorial.otherModels')}
                    formatValue={(v) => fmtInt(v, lang)}
                  />
                </div>
              ) : null}
            </div>
          </section>

          <section className="proj-policy" aria-label={t('rulesTab')}>
            <div className="proj-policy__counts">
              <div className="proj-policy__metric">
                <span className="proj-policy__label">{t('sum.queued')}</span>
                <NumLink to={link({ queued: true })} className="proj-policy__num tnum" tip={t('tip.queued', { win, n: fmtInt(total.queued_calls, lang) })}>
                  {fmtInt(total.queued_calls, lang)}
                </NumLink>
              </div>
              <div className="proj-policy__metric">
                <span className="proj-policy__label">{t('sum.switched')}</span>
                <NumLink to={link({ switched: true })} className="proj-policy__num tnum" tip={t('tip.switched', { win, n: fmtInt(total.switched_calls, lang) })}>
                  {fmtInt(total.switched_calls, lang)}
                </NumLink>
              </div>
            </div>
            <span className="proj-policy__sep" aria-hidden="true" />
            <div className="proj-policy__meta">
              {cfgProject?.policy ? <Chip>{cfgProject.policy}</Chip> : null}
              {cfgProject?.queue_wait_s ? (
                <span className="proj-policy__rule tnum">{t('policySummary.queueWait', { n: cfgProject.queue_wait_s })}</span>
              ) : null}
              {cfgProject?.deadline ? (
                <span className="proj-policy__rule tnum">{t('policySummary.deadline', { v: cfgProject.deadline })}</span>
              ) : null}
              {cfgProject?.accounts && cfgProject.accounts.length > 0 ? (
                <span className="proj-policy__rule tnum">{t('policySummary.accounts', { n: fmtInt(cfgProject.accounts.length, lang) })}</span>
              ) : null}
              {cfgProject?.models && cfgProject.models.length > 0 ? (
                <span className="proj-policy__rule tnum">{t('policySummary.models', { n: fmtInt(cfgProject.models.length, lang) })}</span>
              ) : null}
              {boundKeys.length > 0 ? (
                <span className="proj-policy__keys tnum">
                  {boundKeys.slice(0, 3).map((k) => (
                    <Chip key={k.id} mono={false}>
                      <KeyWord id={k.id} />
                    </Chip>
                  ))}
                  {boundKeys.length > 3 ? <span className="muted">+{boundKeys.length - 3}</span> : null}
                </span>
              ) : null}
            </div>
            <Button variant="ghost" size="xs" className="proj-policy__go" onClick={() => setTab('rules')}>
              {t('rulesTab')}
              <ArrowRight size={13} strokeWidth={2} aria-hidden="true" />
            </Button>
          </section>
        </>
      ) : (
        <LoneMetrics items={metrics} project={name} className="proj-kpis">
          <SlotOutlet name="project:metrics" props={{ project: name, stats: undefined }} />
        </LoneMetrics>
      )}

      <PageTabs<ProjectTab>
        label={t('tabs')}
        value={tab}
        onChange={setTab}
        items={[
          { value: 'overview', label: t('overview') },
          { value: 'calls', label: t('calls') },
          { value: 'rules', label: t('rulesTab') },
        ]}
      />

      {tab === 'rules' ? (
        <RulesTab project={name} />
      ) : !ledgerOn ? (
        <EmptyLine framed>{t(hasLedger ? 'noCallsPermRules' : 'ledgerOffRules')}</EmptyLine>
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
          <section className={managesKeys || canReadGateway ? 'proj-lower' : 'proj-lower proj-lower--single'} aria-label={t('overview')}>
            {managesKeys ? (
              <div className="proj-lower__left">
                <div className="proj-block__head">
                  <h2 className="proj-block__title">{t('boundKeysTitle')}</h2>
                </div>
                <TeamKeys project={name} calls={data.byKey.data ? keyCallMap : undefined} />
              </div>
            ) : canReadGateway ? (
              <div className="proj-lower__left">
                <div className="proj-block__head">
                  <h2 className="proj-block__title">{t('boundKeysTitle')}</h2>
                </div>
                {!configQuery.data ? (
                  <DataState query={configQuery} />
                ) : boundKeys.length > 0 ? (
                  <ul className="proj-key-list">
                    {boundKeys.map((k) => {
                      const calls = keyCallMap.get(k.id) ?? 0
                      const pct = totalKeyCalls > 0 ? Math.round((calls / totalKeyCalls) * 100) : 0
                      return (
                        <li key={k.id} className="proj-key-row">
                          <div className="proj-key-row__info">
                            <span className={monoClass(k.id)}>{k.id}</span>
                            <span className="proj-key-row__meta">
                              {k.byok ? 'BYOK · ' : ''}
                              {t('keyProjects', { count: k.projects.length, n: fmtInt(k.projects.length, lang) })}
                            </span>
                          </div>
                          {data.byKey.data && totalKeyCalls > 0 ? (
                            <div className="proj-key-row__share tnum">
                              <span className="proj-key-row__track" aria-hidden="true">
                                <span className="proj-key-row__fill" style={{ width: `${pct}%` }} />
                              </span>
                              <span className="proj-key-row__pct">{pct}%</span>
                            </div>
                          ) : null}
                        </li>
                      )
                    })}
                  </ul>
                ) : (
                  <p className="proj-empty">{t('noBoundKeys')}</p>
                )}
              </div>
            ) : null}
            <div className="proj-lower__right">
              <div className="proj-block__head">
                <h2 className="proj-block__title">{t('recentCallsTitle')}</h2>
                <Button variant="ghost" size="xs" onClick={() => setTab('calls')}>
                  {t('allCalls')}
                  <ArrowRight size={13} strokeWidth={2} aria-hidden="true" />
                </Button>
              </div>
              {!data.recentCalls.data ? (
                <DataState query={data.recentCalls} />
              ) : data.recentCalls.data.rows.length > 0 ? (
                <ul className="proj-call-list">
                  {data.recentCalls.data.rows.map((row) => (
                    <li key={`${row.id}@${row.process_start}`}>
                      <button
                        type="button"
                        className="proj-call-row"
                        onClick={(e) =>
                          openRescueDrawer({
                            id: row.id,
                            processStart: row.process_start,
                            model: row.model ?? undefined,
                            project: row.project,
                            sourceEl: e.currentTarget,
                          })
                        }
                      >
                        <span className="proj-call-row__when">
                          <When t={Date.parse(row.started_at)} />
                        </span>
                        <span className={row.model ? `proj-call-row__model ${monoClass(row.model)}` : 'proj-call-row__model'}>{row.model ?? '—'}</span>
                        <span className="proj-call-row__outcome">
                          <OutcomeWord call={row} />
                        </span>
                        <span className="proj-call-row__dur tnum">{fmtWaitParts(row.duration_ms, lang)}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="proj-empty">{t('noCalls')}</p>
              )}
            </div>
          </section>
          {data.refusedBuckets.isError ? <DataState query={data.refusedBuckets} /> : null}
          <VolumeChart
            id="project"
            title={t('volume')}
            buckets={chartBuckets}
            window={summary.window}
            empty={
              refusedApplied && summary.total.calls > 0 && chartBuckets.every((b) => b.calls === 0)
                ? t('onlyRefused')
                : t('noCalls')
            }
            exclRefused={refusedApplied}
            note={volumeNote || undefined}
          />
          <Panel title={t('reasons')} flush>
            <StaleNote query={data.groups} />
            {data.groups.data ? (
              <LossGroupList
                groups={data.groups.data.groups ?? []}
                empty={t('reasonsEmpty')}
                linkOf={(g) =>
                  callsLink(
                    g.key === null
                      ? { project: name, result: 'not_recovered', code_missing: true }
                      : { project: name, result: 'not_recovered', code: g.key },
                  )
                }
              />
            ) : data.win === null ? (
              <EmptyLine>{t('reasonsEmpty')}</EmptyLine>
            ) : (
              <DataState query={data.groups} />
            )}
          </Panel>
          {eventsOn ? <EventsBlock read={data.events} title={tEvents('affected')} quiet /> : null}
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
                ...(total.segments.undetermined > 0 || result === 'undetermined'
                  ? [{ value: 'undetermined', label: t('result.undetermined'), count: total.segments.undetermined } as const]
                  : []),
                { value: 'not_recovered', label: t('result.not_recovered'), count: total.segments.not_recovered, tone: 'bad' },
                ...(total.segments.other > 0 || result === 'other'
                  ? [{ value: 'other', label: t('result.otherRefused'), count: total.segments.other, hint: t('result.otherHint') } as const]
                  : []),
              ]}
            />
          ) : null}
          <StaleNote query={data.list} />
          {list ? (
            <Panel flush>
              {list.rows.length === 0 && list.total > 0 ? (
                <EmptyLine
                  action={
                    <AppLinkTo link={projectLink(name, { tab: 'calls', result: result ?? null, page: null })} className={buttonClass('secondary', 'sm')}>
                      {t('firstPage')}
                    </AppLinkTo>
                  }
                >
                  {t('noSuchPage')}
                </EmptyLine>
              ) : (
                <>
                  <CallsTable rows={list.rows} rates={list} empty={t('noCalls')} label={t('tableLabel')} hideProject flat={result === 'not_recovered'} />
                  <Pager
                    page={page}
                    pages={Math.max(1, Math.ceil(list.total / list.limit))}
                    total={list.total}
                    pageSize={list.limit}
                    linkOf={(p) => projectLink(name, { tab: 'calls', result: result ?? null, page: p > 1 ? p : null })}
                  />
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

function TeamKeys({ project, calls }: { project: string; calls?: ReadonlyMap<string, number> }) {
  const { t } = useTranslation(NS)
  const navigate = useNavigate()
  const query = useTeamKeys()
  if (!query.data) return <DataState query={query} />
  const own = isPersonalProject(project) ? project.slice(1) : null
  const keys = query.data.keys.filter((k) => k.bound_project === project || k.projects.includes(project) || (own !== null && k.no_project === 'personal' && k.owner_username === own))
  return (
    <>
      <StaleNote query={query} />
      {keys.length === 0 ? (
        <p className="proj-empty">{t('noTeamKeys')}</p>
      ) : (
        <KeyTreeList
          keys={keys}
          selected={null}
          calls={calls}
          showOwner
          onSelect={(k) => void navigate({ to: '/keys', search: { key: k.id } })}
        />
      )}
    </>
  )
}
