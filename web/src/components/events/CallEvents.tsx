import { useTranslation } from 'react-i18next'
import { CellError } from '../blocks/DataState'
import { AppLinkTo } from '../ui/app-link'
import { failureCode, useEvent } from '../../data'
import type { CallEvent } from '../../data'
import { impactOf, likeThisAddress } from '../../data/views/events'
import { callsLink } from '../../lib/links'
import { NS_EVENTS } from './i18n'
import { EventOpenLink, EventTitle, Phrases } from './parts'

/** The events a call belongs to, one line each; nothing for a call that belongs to none. */
export function CallEvents({ events }: { events: readonly CallEvent[] | null }) {
  if (events === null || events.length === 0) return null
  return (
    <div className="evcalls">
      {events.map((e) => (
        <CallEventLine key={e.id} entry={e} />
      ))}
    </div>
  )
}

function CallEventLine({ entry }: { entry: CallEvent }) {
  const { t } = useTranslation(NS_EVENTS)
  const read = useEvent(entry.id)
  if (read.isError && failureCode(read.error) === 'event_not_found') return <p className="evcall">{t('gone')}</p>
  if (read.isError && !read.data)
    return (
      <p className="evcall">
        {t('inAnEvent')} <CellError query={read} />
      </p>
    )
  const detail = read.data
  if (!detail) return null
  const impact = impactOf(entry)
  const belongs = (
    <>
      {t('event.belongsTo')}{' '}
      <EventOpenLink id={entry.id} className="id-link">
        <EventTitle event={detail.event} />
      </EventOpenLink>
    </>
  )
  if (impact === null) return <p className="evcall">{belongs}</p>
  const word = t(`impact.${impact}`)
  return (
    <p className="evcall">
      <Phrases parts={[belongs, t('call.this', { impact: word }), <AppLinkTo key="like" link={callsLink(likeThisAddress(entry.id, impact))} className="link">{t('call.like', { impact: word, n: detail.totals[impact] })}</AppLinkTo>]} />
    </p>
  )
}
