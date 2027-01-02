import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { shapeOf } from '../../components/live/Dot'
import { accountStreams, callsOf, capacityOf, foldAccounts, keep, NO_PROJECT, perSecond, recent, REST, type Seen, type Size, type Stream } from '../../components/live/graph'
import { useSeen, useStage } from '../../components/live/hooks'
import { NS_LIVE } from '../../components/live/i18n'
import { LiveLegend, NodeKey, RecentEnds } from '../../components/live/Legend'
import { LiveRing, type RingNode } from '../../components/live/LiveRing'
import { AppLinkTo } from '../../components/ui/app-link'
import { NumLink } from '../../components/ui/num-link'
import { Na } from '../../components/ui/page'
import { snapshotNow, useAccounts, useCallsStats, useLive, useStatus, type WireAccount } from '../../data'
import { toStatsQuery } from '../../data/contract'
import { countBuckets } from '../../data/views/accounts'
import { nowOf } from '../../data/views/home'
import { requestWindow, type WindowKeys } from '../../data/views/window'
import { fmtInt } from '../../lib/format'
import { accountLink, callsLink, plainLink, type AppLink } from '../../lib/links'
import { useHasFeature, useHasPermission, type OverviewSlotProps } from '../../runtime'
import { NS } from './i18n'

const PROJECTS = 8
const FIRST_SIZE = { width: 954, height: 225 }
const NO_STREAMS: Stream[] = []

function useProjectNodes(seen: Seen, streams: readonly Stream[], told: boolean, windowSearch: OverviewSlotProps['windowSearch']): RingNode[] {
  const { t, i18n } = useTranslation(NS_LIVE)
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const known = useCallsStats(toStatsQuery({ dimension: 'project', ...(w.ok ? w.params : {}) }), { enabled: w.ok && hasLedger && canReadCalls }).data?.groups
  return useMemo(() => {
    const inWindow = (known ?? []).filter((g) => g.calls > (g.outcomes.refused ?? 0)).map((g) => (g.key === null || g.key === 'none' ? NO_PROJECT : g.key))
    const { shown, rest } = keep([...recent(seen, 'from'), ...inWindow, ...seen.from.keys()], PROJECTS)
    const calling = new Set(streams.filter((s) => callsOf(s) > 0).map((s) => s.from))
    const shapeFor = (ids: readonly string[]) => (!told || ids.some((id) => calling.has(id)) ? 'project' : 'idle')
    const nodes = shown.map((id): RingNode => ({
      id,
      label: id === NO_PROJECT ? t('noProject') : id,
      shape: shapeFor([id]),
      link: callsLink({ result: 'running', project: id === NO_PROJECT ? 'none' : id }),
      members: [id],
    }))
    if (rest.length === 0) return nodes
    return [...nodes, { id: REST, label: t('restProjects', { count: rest.length, n: fmtInt(rest.length, i18n.language) }), shape: shapeFor(rest), link: plainLink('/projects'), members: rest, merged: true }]
  }, [known, seen, streams, told, t, i18n.language])
}

function useAccountNodes(accounts: readonly WireAccount[] | undefined, seen: Seen, streams: readonly Stream[], told: boolean, size: Size): RingNode[] {
  const { t, i18n } = useTranslation([NS_LIVE, 'translation'])
  const canReadAccounts = useHasPermission('accounts.read_all')
  return useMemo(() => {
    const calling = new Set(streams.filter((s) => callsOf(s) > 0).map((s) => s.to))
    const isBusy = (a: { id: string }) => !told || calling.has(a.id)
    const listed = new Set(accounts?.map((a) => a.id))
    const unlisted = [...new Set(streams.flatMap((s) => (s.to === null || listed.has(s.to) ? [] : [s.to])))].map((id) => ({ id, state: 'normal' as const, needs_person: false, callable: true }))
    const { shown, rest } = foldAccounts([...(accounts ?? []), ...unlisted], recent(seen, 'to'), capacityOf(size))
    return [
      ...shown.map((a): RingNode => ({
        id: a.id,
        label: a.id,
        shape: shapeOf(a.state, isBusy(a)),
        link: canReadAccounts ? accountLink(a.id) : callsLink({ result: 'running', account: a.id }),
        members: [a.id],
        ...(a.state === 'normal' ? {} : { state: t(`translation:state.${a.state}`) }),
      })),
      ...rest.map(({ bucket, accounts: merged }): RingNode => ({
        id: `${REST}${bucket}`,
        label: t(`rest.${bucket}`, { n: fmtInt(merged.length, i18n.language) }),
        shape: bucket === 'attention' ? 'locked' : bucket === 'resting' ? 'cooling' : shapeOf('normal', merged.some(isBusy)),
        link: plainLink('/accounts', { bucket }),
        members: merged.map((a) => a.id),
        merged: true,
      })),
    ]
  }, [accounts, seen, streams, told, size, canReadAccounts, t, i18n.language])
}

function Reading({ label, value, link, tip }: { label: string; value: string | null; link?: AppLink | false; tip?: string }) {
  let shown: ReactNode = value ?? <Na />
  if (link && value !== null)
    shown = (
      <NumLink to={link} tip={tip}>
        {value}
      </NumLink>
    )
  return (
    <span className="ov-inst__item">
      {label} <b className="ov-inst__num tnum">{shown}</b>
    </span>
  )
}

export function OverviewLiveSlot({ windowSearch }: OverviewSlotProps) {
  const { t, i18n } = useTranslation(NS)
  const { t: tl } = useTranslation(NS_LIVE)
  const n = (v: number) => fmtInt(v, i18n.language)
  const canReadAccounts = useHasPermission('accounts.read_all')
  const canReadCalls = useHasPermission('calls.read_all')
  const canOpenRunning = useHasFeature('ledger') && canReadCalls
  const statusQuery = useStatus({ every: 15_000 })
  const accountsQuery = useAccounts({ every: 15_000 })
  const { link, frame } = useLive()
  const stage = useStage(FIRST_SIZE)
  const streams = useMemo(() => (frame ? accountStreams(frame.flows) : NO_STREAMS), [frame])
  const seen = useSeen(frame, streams)
  const left = useProjectNodes(seen, streams, frame !== null, windowSearch)
  const accounts = accountsQuery.data?.accounts
  const right = useAccountNodes(accounts, seen, streams, frame !== null, stage.size)

  const now = statusQuery.data ? nowOf(statusQuery.data) : null
  const buckets = accounts ? countBuckets(accounts) : null
  const usable = accounts && buckets ? { n: buckets.normal, total: accounts.length } : now && { n: now.callable, total: now.total }
  const flying = frame?.in_flight ?? now?.inFlight ?? null
  const queued = frame?.queued ?? now?.queued ?? null
  const rate = frame ? perSecond(frame.recent) : null
  const cut = !canReadCalls || link === 'refused' ? tl('refused') : link === 'broken' ? tl('broken') : frame === null ? tl('connecting') : null

  return (
    <>
      <StaleNote query={statusQuery} />
      <section className="ov-live" aria-label={tl('title')}>
        <div className="ov-inst">
          <span className={link === 'open' ? 'ov-inst__title is-open' : 'ov-inst__title'}>{tl('title')}</span>
          <Reading
            label={t('inFlight')}
            value={flying === null ? null : n(flying)}
            link={canOpenRunning && callsLink({ result: 'running' })}
            tip={flying === null ? undefined : t('inFlightTip', { n: n(flying) })}
          />
          <Reading
            label={t('queued')}
            value={queued === null ? null : n(queued)}
            link={canOpenRunning && callsLink({ result: 'running', phase: 'queued' })}
            tip={queued === null ? undefined : t('queuedTip', { n: n(queued) })}
          />
          <Reading label={tl('throughput')} value={rate === null ? '–' : tl('perSecond', { n: new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 }).format(rate) })} />
          <Reading
            label={t('callable')}
            value={usable && `${n(usable.n)} / ${n(usable.total)}`}
            link={canReadAccounts && plainLink('/accounts')}
            tip={usable ? t('callableTip', { n: n(usable.n), total: n(usable.total) }) : undefined}
          />
          <span className="ov-inst__flags">
            {buckets && buckets.resting > 0 ? (
              <AppLinkTo link={plainLink('/accounts', { bucket: 'resting' })} className="ov-inst__flag tone-warn tnum">
                {t('editorial.restingSummary', { n: n(buckets.resting) })}
              </AppLinkTo>
            ) : null}
            {buckets && buckets.attention > 0 ? (
              <AppLinkTo link={plainLink('/accounts', { bucket: 'attention' })} className="ov-inst__flag tone-bad tnum">
                {t('editorial.attentionSummary', { n: n(buckets.attention) })}
              </AppLinkTo>
            ) : null}
          </span>
        </div>
        <LiveRing stage={stage} left={left} right={right} streams={streams} to="accounts" dim={frame === null} className="ov-ring" />
        <div className="ov-live__foot">
          <span className="ov-live__keys">
            {frame === null ? <span role="status">{cut}</span> : <LiveLegend stages={frame} />}
            <NodeKey />
          </span>
          {frame ? (
            <span className="ov-live__recent">
              <RecentEnds recent={frame.recent} />
              {frame.omitted.calls > 0 ? <span className="tnum">{frame.recent.window_s > 0 ? ' · ' : null}{tl('omitted', { n: n(frame.omitted.calls) })}</span> : null}
            </span>
          ) : null}
        </div>
      </section>
      {!statusQuery.data && statusQuery.isError && !frame ? <DataState query={statusQuery} /> : null}
    </>
  )
}
