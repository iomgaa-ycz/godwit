import { useRouter, useRouterState } from '@tanstack/react-router'
import { useEffect, useRef, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../blocks/DataState'
import { useReasonWords } from '../blocks/LossGroupList'
import { AccountName, ProjectName, When, WhenRange } from '../data/names'
import { AppLinkTo } from '../ui/app-link'
import { resolveTransientTrigger, type FocusableElement } from '../ui/overlay'
import { Sheet, SheetSection } from '../ui/sheet'
import { useEvent } from '../../data'
import { failureCode } from '../../data'
import type { EventDetail, EventImpactGroup, PoolEvent } from '../../data'
import { callCounts, eventCallsAddress, IMPACT_ORDER, impactAddress, isEventId } from '../../data/views/events'
import { callsLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useHasFeature, useHasPermission } from '../../runtime'
import { NS_EVENTS } from './i18n'
import { EventOutcome, EventReach, EventTitle, Phrases, useConfigChanged, useNeedsPerson } from './parts'

/** Where focus goes when the panel closes: the link that opened it, or the band button behind a popover that is gone. */
function useOpener(ev: string | undefined) {
  const opener = useRef<{ link: Element | null; trigger: FocusableElement | null }>({ link: null, trigger: null })
  useEffect(() => {
    const note = (e: Event) => {
      const link = e.target instanceof Element ? e.target.closest('[data-event-open]') : null
      if (!link) return
      opener.current = { link, trigger: resolveTransientTrigger(link) }
    }
    document.addEventListener('click', note, true)
    return () => document.removeEventListener('click', note, true)
  }, [])
  return (): FocusableElement | null => {
    const { link, trigger } = opener.current
    const own = link?.isConnected && link.getAttribute('data-event-open') === ev ? link : null
    const found = own ?? [...document.querySelectorAll('[data-event-open]')].find((el) => el.getAttribute('data-event-open') === ev) ?? (trigger?.isConnected ? trigger : null)
    return found instanceof HTMLElement || found instanceof SVGElement ? found : null
  }
}

/**
 * The panel that tells one event whole, opened by `ev` in the address and hosted once in the shell. Closing writes the address
 * without `ev`, unless something else already changed it (a row, a link): then the new address decides. A later read that fails
 * keeps what was shown, under the words of that failure; an event that is gone is said instead.
 */
export function EventSheetHost() {
  const { t } = useTranslation(NS_EVENTS)
  const router = useRouter()
  const at = useRouterState({ select: (s) => s.location })
  const ev = typeof (at.search as Record<string, unknown>).ev === 'string' ? ((at.search as Record<string, unknown>).ev as string) : undefined
  const hasEvents = useHasFeature('events')
  const canReadAccounts = useHasPermission('accounts.read_all')
  const eventsAllowed = hasEvents && canReadAccounts
  const valid = ev !== undefined && isEventId(ev)
  const read = useEvent(valid ? ev : '', { live: true, enabled: eventsAllowed })
  const changed = useConfigChanged(read.data?.events_config, ev ?? '')
  const needsPerson = useNeedsPerson()
  const panel = useRef<HTMLDivElement>(null)
  const committed = useRef(router.history.location.href)
  useEffect(() => {
    committed.current = router.history.location.href
  }, [router, at.href])
  const before = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (before.current !== undefined && ev !== undefined && ev !== before.current) panel.current?.focus({ preventScroll: true })
    before.current = ev
  }, [ev])
  const back = useOpener(ev)
  if (ev === undefined || !eventsAllowed) return null
  const close = () => {
    if (router.history.location.href !== committed.current) return
    void router.navigate({ to: '.', search: (prev: Record<string, unknown>) => ({ ...prev, ev: undefined }), resetScroll: false } as never)
  }
  const gone = read.isError && failureCode(read.error) === 'event_not_found'
  const detail = gone ? undefined : read.data
  let body: ReactNode
  if (!valid) body = <p className="evsheet__note">{t('badLink')}</p>
  else if (gone)
    body = (
      <>
        <p className="evsheet__note">{t('sheet.gone')}</p>
        {changed ? <p className="evsheet__note">{t('configChanged')}</p> : null}
      </>
    )
  else if (detail === undefined) body = read.isError ? <DataState query={read} /> : <p className="evsheet__note late">{t('loading')}</p>
  else
    body = (
      <>
        <StaleNote query={read} />
        <Detail detail={detail} needsPerson={needsPerson} changed={changed} />
      </>
    )
  return (
    <Sheet
      ref={panel}
      open
      onOpenChange={(open) => {
        if (!open) close()
      }}
      title={detail?.event.id === ev ? <EventTitle event={detail.event} needsPerson={needsPerson} /> : t('tag.label')}
      description={detail?.event.id === ev ? <Span event={detail.event} needsPerson={needsPerson} /> : undefined}
      className="evsheet"
      keepOpenOn={(el) => el.closest('a[href], .pop, .pop-trigger') !== null}
      returnFocus={back}
      footer={detail?.event.id === ev ? <Foot detail={detail} /> : undefined}
    >
      <div className="evsheet__body">{body}</div>
    </Sheet>
  )
}

/** "Wed 18:00 – 18:50 · back to normal", or "since today 02:35 · going on". */
function Span({ event, needsPerson }: { event: PoolEvent; needsPerson: readonly string[] }) {
  const { t } = useTranslation(NS_EVENTS)
  const start = Date.parse(event.started_at)
  return (
    <>
      {event.ended_at === null ? <Trans t={t} i18nKey="sheet.from" components={{ w: <When t={start} inText /> }} /> : <WhenRange from={start} to={Date.parse(event.ended_at)} />}
      {' · '}
      <EventOutcome event={event} needsPerson={needsPerson} />
    </>
  )
}

function Detail({ detail, needsPerson, changed }: { detail: EventDetail; needsPerson: readonly string[]; changed: boolean }) {
  const { t } = useTranslation(NS_EVENTS)
  const e = detail.event
  const open = e.ended_at === null
  const spans = e.account_spans
  return (
    <>
      {changed ? <p className="evsheet__note">{t('configChanged')}</p> : null}
      <SheetSection title={t('sheet.path')}>
        <ul className="evpath">
          {spans.length > 0
            ? spans.map((s, i) => (
                <li key={i}>
                  <AccountName id={s.account} />
                  <span>{t(`channel.${s.channel}`)}</span>
                  <span className="evpath__when">
                    {s.ended_at === null ? (
                      <>
                        <When t={Date.parse(s.started_at)} /> – {t('sheet.running')}
                      </>
                    ) : (
                      <WhenRange from={Date.parse(s.started_at)} to={Date.parse(s.ended_at)} />
                    )}
                  </span>
                  {open && s.ended_at === null && needsPerson.includes(s.account) ? <span className="evt-out evt-out--person">{t('recovery.person')}</span> : null}
                </li>
              ))
            : e.accounts.map((a) => (
                <li key={a}>
                  <AccountName id={a} />
                  {open && needsPerson.includes(a) ? <span className="evt-out evt-out--person">{t('recovery.person')}</span> : null}
                </li>
              ))}
        </ul>
        <p className="evpath__models">
          <span>{t('sheet.models')}</span> {e.models.map((m) => (
            <span key={m} className={['evpath__model', monoClass(m)].filter(Boolean).join(' ')}>
              {m}
            </span>
          ))}
        </p>
      </SheetSection>
      <SheetSection title={t('sheet.impact')} aside={<EventReach event={e} />}>
        <Impacts detail={detail} />
      </SheetSection>
    </>
  )
}

/** Projects by name, the calls that named none last. */
const byProject = (a: string, b: string): number => Number(a === 'none') - Number(b === 'none') || a.localeCompare(b)

interface Line {
  key: string
  group: EventImpactGroup
  /** The calls of every group folded into this line. */
  calls: number
  /** A reason with no words of its own: no link, counts added. */
  folded: boolean
}

function Impacts({ detail }: { detail: EventDetail }) {
  const { t } = useTranslation(NS_EVENTS)
  const words = useReasonWords()
  const lines: Line[] = []
  for (const g of detail.impacts) {
    const folded = g.impact === 'unsaved' && g.code !== null && !words(g.code).known
    const key = JSON.stringify(folded ? [g.project, g.policy] : [g.project, g.policy, g.impact, g.code, g.filter.code_missing ?? null])
    const same = lines.find((l) => l.key === key)
    if (same) same.calls += g.calls
    else lines.push({ key, group: g, calls: g.calls, folded })
  }
  lines.sort((a, b) => byProject(a.group.project, b.group.project) || IMPACT_ORDER.indexOf(a.group.impact) - IMPACT_ORDER.indexOf(b.group.impact))
  if (lines.length === 0) return <p className="evsheet__note">{t('sheet.none')}</p>
  const policies = detail.event.policies.length > 1
  const total = detail.totals
  return (
    <table className="evimpact">
      <thead>
        <tr>
          <th>{t('sheet.project')}</th>
          <th>{t('sheet.outcome')}</th>
          {policies ? <th>{t('sheet.policy')}</th> : null}
          <th className="num">{t('sheet.calls')}</th>
        </tr>
      </thead>
      <tbody>
        {lines.map((l) => (
          <tr key={l.key}>
            <td>
              <ProjectName project={l.group.project === 'none' ? null : l.group.project} link={false} />
            </td>
            <td>
              {t(`impact.${l.group.impact}`)}
              {l.group.impact === 'unsaved' ? <span className="muted"> · {l.folded ? t('group.other') : words(l.group.code).text}</span> : null}
            </td>
            {policies ? <td className={monoClass(l.group.policy)}>{l.group.policy}</td> : null}
            <td className="num tnum">{l.folded ? l.calls : <AppLinkTo link={callsLink(impactAddress(l.group.filter))}>{l.calls}</AppLinkTo>}</td>
          </tr>
        ))}
      </tbody>
      <tfoot>
        <tr>
          <th>{t('sheet.total')}</th>
          <td className="num tnum" colSpan={policies ? 3 : 2}>
            <Phrases end parts={IMPACT_ORDER.filter((k) => total[k] > 0).map((k) => `${t(`impact.${k}`)} ${total[k]}`).concat(t('sheet.affected', { n: total.affected_calls }))} />
          </td>
        </tr>
      </tfoot>
    </table>
  )
}

function Foot({ detail }: { detail: EventDetail }) {
  const { t } = useTranslation(NS_EVENTS)
  const { ended, running } = callCounts(detail.totals)
  return (
    <>
      <AppLinkTo link={callsLink(eventCallsAddress(detail.event.id, false))}>{t('sheet.endedCalls', { n: ended })}</AppLinkTo>
      {running > 0 ? <AppLinkTo link={callsLink(eventCallsAddress(detail.event.id, true))}>{t('sheet.runningCalls', { k: running })}</AppLinkTo> : null}
    </>
  )
}
