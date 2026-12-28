import { ArrowRight } from 'lucide-react'
import { useMemo } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { AttentionCard, accountRows, type AttentionRow } from '../../components/blocks/AttentionCard'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { AccountCapsules } from '../../components/data/AccountCapsules'
import { AreaCurve } from '../../components/data/AreaCurve'
import { TrendSpark } from '../../components/data/charts'
import { DeliveryPanel } from '../../components/data/DeliveryPanel'
import { ProjectName } from '../../components/data/names'
import { ProjectState } from '../../components/data/StateLabel'
import { UsageFlow, UsageKeyNum, UsageLines, UsageTotal } from '../../components/data/Usage'
import { EventsBlock } from '../../components/events/EventsBlock'
import { NS_EVENTS } from '../../components/events/i18n'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { NumLink } from '../../components/ui/num-link'
import { Na } from '../../components/ui/page'
import { Tooltip } from '../../components/ui/tooltip'
import { fmtInt, fmtShare } from '../../lib/format'
import { callsLink, plainLink, refusedLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { ackRefused, isRefusedAcked, useRefusedAcks } from '../../lib/refused-ack'
import { usageView } from '../../lib/usage'
import { snapshotNow, useAccounts, useCallsStats, useConfig, useEvents, usePresets, useStatus, type EventsQuery } from '../../data'
import { toStatsQuery } from '../../data/contract'
import { countBuckets, needsPresets, presetMap } from '../../data/views/accounts'
import { nowOf, projectRows, refusedKeys } from '../../data/views/home'
import { deliveryOf, fillBuckets } from '../../data/views/stats'
import { emptyWindow, requestWindow, windowWord, type WindowKeys } from '../../data/views/window'
import { useHasFeature, useHasPermission, type OverviewSlotProps } from '../../runtime'
import { NS } from './i18n'

const RECENT_LIMIT = 6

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
              {refusedCount > 0 ? (
                <AppLinkTo link={refusedLink()} className="ov-kpi__refused tnum">
                  {t('editorial.inclRefused', { n: fmtInt(refusedCount, lang) })}
                </AppLinkTo>
              ) : null}
            </div>
          </div>
          <div className="ov-kpi">
            <span className="ov-kpi__label">{t('editorial.usageToken')}</span>
            <div className="ov-kpi__val-row">
              {total ? (
                used?.total ? (
                  <Tooltip content={<UsageLines view={used} sum />}>
                    <span className="display-40 ov-kpi__usage">
                      <UsageKeyNum usage={total.usage} />
                    </span>
                  </Tooltip>
                ) : (
                  <span className="display-40 ov-kpi__usage">
                    <UsageKeyNum usage={total.usage} />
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
        </div>
        {stats && !emptyWindow(stats.window) ? (
          <AreaCurve buckets={buckets} label={t('over', { of: t('col.calls'), win: t(`winWord.${word}`) })} />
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

export function OverviewPulseSlot() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const canReadAccounts = useHasPermission('accounts.read_all')
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const statusQuery = useStatus({ every: 15_000 })
  const accountsQuery = useAccounts({ every: 15_000 })
  const status = statusQuery.data
  const accounts = accountsQuery.data?.accounts
  const now = status ? nowOf(status) : null
  const acctBuckets = accounts ? countBuckets(accounts) : null
  const canOpenRunning = hasLedger && canReadCalls

  return (
    <>
      <StaleNote query={statusQuery} />
      <section className="ov-pulse" aria-label={t('pulse')}>
        <div className="ov-pulse__live">
          <div className="ov-pulse__metric">
            <span className="ov-pulse__label">{t('inFlight')}</span>
            {now ? (
              canOpenRunning ? (
                <NumLink to={callsLink({ result: 'running' })} className="ov-pulse__num tnum" tip={t('inFlightTip', { n: fmtInt(now.inFlight, lang) })}>
                  {fmtInt(now.inFlight, lang)}
                </NumLink>
              ) : (
                <span className="ov-pulse__num tnum">{fmtInt(now.inFlight, lang)}</span>
              )
            ) : (
              <span className="ov-pulse__num">
                <Na />
              </span>
            )}
          </div>
          <div className="ov-pulse__metric">
            <span className="ov-pulse__label">{t('queued')}</span>
            {now ? (
              canOpenRunning ? (
                <NumLink
                  to={callsLink({ result: 'running', phase: 'queued' })}
                  className="ov-pulse__num tnum"
                  tip={t('queuedTip', { n: fmtInt(now.queued, lang) })}
                >
                  {fmtInt(now.queued, lang)}
                </NumLink>
              ) : (
                <span className="ov-pulse__num tnum">{fmtInt(now.queued, lang)}</span>
              )
            ) : (
              <span className="ov-pulse__num">
                <Na />
              </span>
            )}
          </div>
        </div>

        <span className="ov-pulse__sep" aria-hidden="true" />

        <div className="ov-pulse__pool">
          <div className="ov-pulse__metric">
            <span className="ov-pulse__label">{t('callable')}</span>
            {now ? (
              canReadAccounts ? (
                <NumLink to={plainLink('/accounts')} className="ov-pulse__num tnum" tip={t('callableTip', { n: now.callable, total: now.total })}>
                  {`${fmtInt(now.callable, lang)} / ${fmtInt(now.total, lang)}`}
                </NumLink>
              ) : (
                <span className="ov-pulse__num tnum">{`${fmtInt(now.callable, lang)} / ${fmtInt(now.total, lang)}`}</span>
              )
            ) : (
              <span className="ov-pulse__num">
                <Na />
              </span>
            )}
          </div>
          {accounts && accounts.length > 0 ? <AccountCapsules accounts={accounts} /> : null}
        </div>

        <div className="ov-pulse__aside">
          {now && now.withoutCallable > 0 ? (
            canReadAccounts ? (
              <AppLinkTo link={plainLink('/accounts', { bucket: 'attention' })} className="ov-pulse__flag tone-bad tnum">
                {t('withoutCallable', { count: now.withoutCallable })}
              </AppLinkTo>
            ) : (
              <span className="ov-pulse__flag tone-bad tnum">{t('withoutCallable', { count: now.withoutCallable })}</span>
            )
          ) : null}
          {acctBuckets && acctBuckets.resting > 0 ? (
            <AppLinkTo link={plainLink('/accounts', { bucket: 'resting' })} className="ov-pulse__flag tone-warn tnum">
              {t('editorial.restingSummary', { n: fmtInt(acctBuckets.resting, lang) })}
            </AppLinkTo>
          ) : null}
          {acctBuckets && acctBuckets.attention > 0 ? (
            <AppLinkTo link={plainLink('/accounts', { bucket: 'attention' })} className="ov-pulse__flag tone-bad tnum">
              {t('editorial.attentionSummary', { n: fmtInt(acctBuckets.attention, lang) })}
            </AppLinkTo>
          ) : null}
        </div>
      </section>
      {!status && statusQuery.isError ? <DataState query={statusQuery} /> : null}
    </>
  )
}

export function OverviewAttentionSlot({ windowSearch }: OverviewSlotProps) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const canReadAccounts = useHasPermission('accounts.read_all')
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const params = w.ok ? w.params : {}

  const accountsQuery = useAccounts({ every: 15_000 })
  const accounts = accountsQuery.data?.accounts
  const presetsQuery = usePresets({ enabled: needsPresets(accounts) })
  const presets = useMemo(() => presetMap(presetsQuery.data?.presets), [presetsQuery.data])
  const refusedEnabled = w.ok && hasLedger && canReadCalls
  const refusedQuery = useCallsStats(toStatsQuery({ outcome: 'refused', dimension: 'key_id', ...params }), { enabled: w.ok })
  const acks = useRefusedAcks()
  const refused = useMemo(
    () => (refusedQuery.data ? refusedKeys(refusedQuery.data).filter((g) => !isRefusedAcked(g, acks)) : []),
    [refusedQuery.data, acks],
  )

  if (!canReadAccounts && !refusedEnabled) return null

  const attentionRows: AttentionRow[] = [
    ...(accounts ? accountRows(accounts, presets) : []),
    ...refused.map((r) => ({
      key: `refused-${r.key ?? ''}`,
      body: (
        <Trans
          t={t}
          i18nKey={r.key === null ? 'refusedNoKey' : 'refusedKey'}
          count={r.calls}
          values={{ key: r.key, n: fmtInt(r.calls, lang) }}
          components={{
            k: <span className={r.key === null ? undefined : monoClass(r.key)} />,
            n: <NumLink to={callsLink({ outcome: 'refused', ...(r.key ? { key_id: r.key } : {}) })} emph className="tnum" />,
          }}
        />
      ),
      action: (
        <AppLinkTo link={refusedLink()} className={buttonClass('secondary', 'sm')}>
          {t('attention.seeRefused')}
        </AppLinkTo>
      ),
      dismiss: {
        label: r.key === null ? t('dismissNoKey') : t('dismissKey', { key: r.key }),
        tip: t('dismissTip'),
        onPress: () => ackRefused([r]),
      },
    })),
  ]

  const attentionFailures = [
    ...(canReadAccounts && accountsQuery.isError ? [{ key: 'accounts', what: t('unreadAccounts'), query: accountsQuery }] : []),
    ...(refusedEnabled && refusedQuery.isError ? [{ key: 'refused', what: t('unreadRefused'), query: refusedQuery }] : []),
  ]

  if (attentionRows.length > 0 || attentionFailures.length > 0) {
    return <AttentionCard variant="editorial" rows={attentionRows} failures={attentionFailures} />
  }

  const waitingAccounts = canReadAccounts && !accountsQuery.isSuccess
  const waitingRefused = refusedEnabled && !refusedQuery.isSuccess
  if (waitingAccounts || waitingRefused) {
    return (
      <div className="ov-block">
        <div className="ov-block__head">
          <h2 className="ov-block__title">{t('editorial.attentionTitle')}</h2>
        </div>
        <p className="ov-clear" aria-busy="true">
          {t('data.loading')}
        </p>
      </div>
    )
  }

  const refusedMissingWindow = hasLedger && canReadCalls && !w.ok
  const missingAccountsScope = !canReadAccounts
  const missingRefusedScope = hasLedger && !canReadCalls
  if (refusedMissingWindow || missingAccountsScope || missingRefusedScope) {
    const partialMsg = refusedMissingWindow
      ? t('badWindow')
      : missingAccountsScope
        ? t('partialNoAccounts')
        : t('partialNoRefused')
    return (
      <div className="ov-block">
        <div className="ov-block__head">
          <h2 className="ov-block__title">{t('editorial.attentionTitle')}</h2>
        </div>
        <p className="ov-clear">{partialMsg}</p>
      </div>
    )
  }

  return (
    <div className="ov-block">
      <div className="ov-block__head">
        <h2 className="ov-block__title">{t('editorial.attentionTitle')}</h2>
      </div>
      <p className="ov-clear">{t('editorial.attentionClear')}</p>
    </div>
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
  const recentProjects = projects.slice(0, RECENT_LIMIT)
  const emptyProjects = !w.ok ? t('badWindow') : stats && emptyWindow(stats.window) ? t('noWindow') : t('tableEmpty')

  return (
    <section className="ov-block" aria-label={t('editorial.recentProjects')}>
      <div className="ov-block__head">
        <h2 className="ov-block__title">{t('editorial.recentProjects')}</h2>
        <AppLinkTo link={plainLink('/projects')} className="ov-block__more">
          {t('editorial.allProjects')}
          <ArrowRight size={13} strokeWidth={2} aria-hidden="true" />
        </AppLinkTo>
      </div>
      {recentProjects.length > 0 ? (
        <ul className="ov-proj-list">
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

export function OverviewRecentEventsSlot({ windowSearch }: OverviewSlotProps) {
  const { t } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const params = w.ok ? w.params : {}
  const eventsQuery = useEvents({ limit: 5, sort_by: 'end', order: 'desc', ...params } as EventsQuery, { enabled: w.ok, every: 15_000 })
  const word = windowWord(w)
  const win = t(`win.${word}`)

  if (!w.ok) return null
  return (
    <div className="ov-events">
      <EventsBlock read={eventsQuery} title={tEvents('recent')} win={win} compact />
    </div>
  )
}
