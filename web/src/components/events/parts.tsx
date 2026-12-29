import { useRouterState } from '@tanstack/react-router'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { useStatus } from '../../data'
import { outcomeOf, reachOf, sameConfig, subjectOf, toneOf } from '../../data/views/events'
import type { EventsConfig, PoolEvent } from '../../data'
import { fmtClock } from '../../lib/format'
import { eventSheetLink, type Search } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { AppLinkTo } from '../ui/app-link'
import { NS_EVENTS } from './i18n'

export function useNeedsPerson(): readonly string[] {
  const status = useStatus()
  return status.data?.accounts.needs_person ?? []
}

export function EventOpenLink({ id, className, children }: { id: string; className?: string; children: ReactNode }) {
  const at = useRouterState({ select: (s) => s.location })
  return (
    <AppLinkTo link={eventSheetLink(id, { pathname: at.pathname, search: at.search as Search })} resetScroll={false} className={className} data-event-open={id}>
      {children}
    </AppLinkTo>
  )
}

export function Phrases({ parts, className, end = false }: { parts: readonly ReactNode[]; className?: string; end?: boolean }) {
  const dot = <span className="phrases__dot"> · </span>
  return (
    <span className={['phrases', end ? 'phrases--end' : '', className ?? ''].filter(Boolean).join(' ')}>
      {parts.map((part, i) => (
        <span key={i} className="phrases__part">
          {!end && i > 0 ? dot : null}
          {part}
          {end && i < parts.length - 1 ? dot : null}
        </span>
      ))}
    </span>
  )
}

export function EventTitle({ event, needsPerson }: { event: Pick<PoolEvent, 'kind' | 'accounts' | 'models' | 'ended_at'>; needsPerson?: readonly string[] }) {
  const { t } = useTranslation(NS_EVENTS)
  const { name, more } = subjectOf(event)
  return (
    <span className="evt">
      <span className="evt__head">
        <span className={`evt__dot evt__dot--${toneOf(event, needsPerson)}${event.ended_at === null ? ' is-on' : ''}`} aria-hidden="true" />
        <span className={['evt__name', monoClass(name)].filter(Boolean).join(' ')}>{name}</span>
        {more > 0 ? (
          <>
            {' '}
            <span className="evt__more">+{more}</span>
          </>
        ) : null}
      </span>{' '}
      <span className="evt__kind">{t(`event.kind.${event.kind}`)}</span>
    </span>
  )
}

export function EventOutcome({ event, needsPerson }: { event: Pick<PoolEvent, 'ended_at' | 'accounts' | 'recovers_at'>; needsPerson: readonly string[] }) {
  const { t } = useTranslation(NS_EVENTS)
  const o = outcomeOf(event, needsPerson)
  if (o.kind === 'over') return <span className="evt-out">{t('recovery.over')}</span>
  if (o.kind === 'person') return <span className="evt-out evt-out--person">{t('recovery.person')}</span>
  return (
    <span className="evt-out">
      {t('recovery.open')}
      {o.recoversAt === null ? null : (
        <>
          {' · '}
          <Trans t={t} i18nKey="expected" values={{ time: fmtClock(o.recoversAt) }} components={{ m: <span className="mono" /> }} />
        </>
      )}
    </span>
  )
}

export function EventReach({ event }: { event: Pick<PoolEvent, 'affected_calls' | 'projects'> }) {
  const { t } = useTranslation(NS_EVENTS)
  const r = reachOf(event)
  if (r.kind === 'none') return <span>{t('reach.none')}</span>
  const calls = t('reach.calls', { count: r.calls })
  return <span className="tnum">{r.kind === 'jobs' ? t('reach.jobs', { count: r.jobs, calls }) : t('reach.only', { calls })}</span>
}

export function useConfigChanged(config: EventsConfig | undefined, scope = ''): boolean {
  const first = useRef<EventsConfig | undefined>(undefined)
  const at = useRef(scope)
  const [changed, setChanged] = useState(false)
  useEffect(() => {
    if (at.current !== scope) {
      at.current = scope
      first.current = undefined
      setChanged(false)
    }
    if (config === undefined) return
    if (first.current === undefined) first.current = config
    else if (!sameConfig(first.current, config)) setChanged(true)
  }, [config, scope])
  return changed
}
