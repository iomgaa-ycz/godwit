import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { shapeOf } from '../../components/live/Dot'
import { callsOf, inFlight, keep, modelStreams, NO_PROJECT, recent, REST, type Stream } from '../../components/live/graph'
import { useRetryNote, useSeen, useStage } from '../../components/live/hooks'
import { NS_LIVE } from '../../components/live/i18n'
import { RecentEnds } from '../../components/live/Legend'
import { LiveRing, type RingNode } from '../../components/live/LiveRing'
import { NumLink } from '../../components/ui/num-link'
import { toMyCallsQuery, useMyCalls, useMyKeys, useMyLive, type MyLiveFrame } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { fmtInt } from '../../lib/format'
import { myCallsLink, myProjectsLink, type AppLink } from '../../lib/links'
import { useHasPermission } from '../../runtime'
import { useOwnLedger } from './data'
import { NS } from './i18n'
import type { OwnModel } from './models'

const MOST = 5
const QUIET_MS = 30_000
const FIRST_SIZE = { width: 904, height: 110 }
const NO_STREAMS: Stream[] = []

const hasTraffic = (f: MyLiveFrame): boolean => f.in_flight + f.queued + Object.values(f.pulse).reduce((n, v) => n + v, 0) > 0

function useHeldFrame(): { frame: MyLiveFrame | null; lost: 'broken' | 'refused' | null } {
  const { link, frame } = useMyLive()
  const lost = link === 'broken' || link === 'refused' ? link : null
  const [last, setLast] = useState(frame)
  const shown = lost === null ? (frame ?? last) : null
  if (shown !== last) setLast(shown)
  return { frame: shown, lost }
}

function useUnfolded(busy: boolean): boolean {
  const [open, setOpen] = useState(busy)
  if (busy && !open) setOpen(true)
  useEffect(() => {
    if (busy || !open) return
    const timer = setTimeout(() => setOpen(false), QUIET_MS)
    return () => clearTimeout(timer)
  }, [busy, open])
  return busy || open
}

function useKeyLines(frame: MyLiveFrame): (project: string) => string | null {
  const { t, i18n } = useTranslation(NS)
  const { t: tl } = useTranslation(NS_LIVE)
  const canKeys = useHasPermission('keys.manage_own')
  const keys = useMyKeys({ include_archived: false }, { enabled: canKeys }).data?.keys
  return (project) => {
    const by = new Map<string, number>()
    for (const f of frame.flows) if ((f.project ?? NO_PROJECT) === project && inFlight(f) > 0) by.set(f.key_id, (by.get(f.key_id) ?? 0) + inFlight(f))
    if (by.size < 2) return null
    const shares = [...by].sort((a, b) => b[1] - a[1]).map(([id, n]) => tl('share', { name: keys?.find((k) => k.id === id)?.name ?? t('live.someKey'), n: fmtInt(n, i18n.language) }))
    return t('live.byKey', { list: shares.join(tl('join')) })
  }
}

function Flows({ frame, models }: { frame: MyLiveFrame; models: readonly OwnModel[] }) {
  const { t, i18n } = useTranslation(NS)
  const { t: tl } = useTranslation(NS_LIVE)
  const stage = useStage(FIRST_SIZE)
  const streams = useMemo(() => (frame.flows.length > 0 ? modelStreams(frame.flows) : NO_STREAMS), [frame])
  const seen = useSeen(frame, streams)
  const keyLines = useKeyLines(frame)
  const busy = (side: 'from' | 'to', ids: readonly string[]): boolean => streams.some((s) => ids.includes(s[side] ?? NO_PROJECT) && callsOf(s) > 0)
  const merged = (side: 'from' | 'to', rest: readonly string[], word: string): Omit<RingNode, 'link'> => ({ id: REST, label: tl(word, { count: rest.length, n: fmtInt(rest.length, i18n.language) }), shape: busy(side, rest) ? (side === 'from' ? 'project' : 'normal') : 'idle', members: rest, merged: true })

  const projects = keep([...recent(seen, 'from'), ...seen.from.keys()], MOST)
  const left: RingNode[] = projects.shown.map((id) => {
    const byKey = keyLines(id)
    return {
      id,
      label: id === NO_PROJECT ? tl('noProject') : id,
      shape: busy('from', [id]) ? 'project' : 'idle',
      link: myCallsLink({ result: 'running', project: id === NO_PROJECT ? 'none' : id }),
      members: [id],
      ...(byKey === null ? {} : { more: <p className="lcard__ends">{byKey}</p> }),
    }
  })
  if (projects.rest.length > 0) left.push({ ...merged('from', projects.rest, 'restProjects'), link: myProjectsLink() })

  const named = keep([...recent(seen, 'to'), ...seen.to.keys()], MOST)
  const right: RingNode[] = named.shown.map((id) => {
    const model = models.find((m) => m.key === modelKey(id))
    const recovering = model !== undefined && model.callable === 0
    return {
      id,
      label: id,
      shape: recovering ? 'cooling' : shapeOf('normal', busy('to', [id])),
      link: myCallsLink({ result: 'running', model: id }),
      members: [id],
      ...(recovering ? { state: t('live.recovering') } : {}),
    }
  })
  if (named.rest.length > 0) right.push({ ...merged('to', named.rest, 'restModels'), link: myCallsLink({ result: 'running' }) })

  return <LiveRing stage={stage} left={left} right={right} streams={streams} to="models" className="my-stream__ring" />
}

function Running() {
  const { t, i18n } = useTranslation(NS)
  const ledger = useOwnLedger()
  const total = useMyCalls(toMyCallsQuery({ segment: 'running', limit: 1 }), { enabled: ledger, every: 15_000 }).data?.total
  if (total === undefined || total === null) return null
  return <span className="tnum">{t('live.running', { n: fmtInt(total, i18n.language) })}</span>
}

export function OwnLive({ models }: { models: readonly OwnModel[] }) {
  const { t, i18n } = useTranslation(NS)
  const { t: tl } = useTranslation(NS_LIVE)
  const ledger = useOwnLedger()
  const mayRead = useHasPermission('calls.read_own')
  const { frame, lost } = useHeldFrame()
  const unfolded = useUnfolded(frame !== null && hasTraffic(frame))
  const noteOf = useRetryNote()
  const n = (v: number) => fmtInt(v, i18n.language)
  const figure = (word: string, v: number, link?: AppLink) => (
    <span>
      {word} <b className="my-stream__n tnum">{ledger && link ? <NumLink to={link}>{n(v)}</NumLink> : n(v)}</b>
    </span>
  )
  if (!mayRead) return null
  return (
    <section className="my-stream" aria-label={t('live.title')}>
      {frame === null ? (
        <p className="my-stream__line">
          {lost === null ? null : <Running />}
          <span role="status">{tl(lost ?? 'connecting')}</span>
        </p>
      ) : !unfolded ? (
        <p className="my-stream__line">{t('live.idle')}</p>
      ) : (
        <>
          <p className="my-stream__line">
            <strong className="my-stream__title">{t('live.title')}</strong>
            {figure(tl('inFlight'), frame.in_flight, myCallsLink({ result: 'running' }))}
            {figure(tl('queued'), frame.queued, myCallsLink({ result: 'running', phase: 'queued' }))}
            {figure(tl('streaming'), frame.streaming)}
            {frame.retrying > 0 ? <span className="tone-warn tnum">{noteOf(frame)}</span> : null}
            <RecentEnds recent={frame.recent} className="my-stream__recent" />
          </p>
          <Flows frame={frame} models={models} />
        </>
      )}
    </section>
  )
}
