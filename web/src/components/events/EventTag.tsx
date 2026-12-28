import { Trans, useTranslation } from 'react-i18next'
import { CellError } from '../blocks/DataState'
import { failureCode, useEvent } from '../../data'
import type { EventImpact } from '../../data'
import { useHasFeature, useHasPermission } from '../../runtime'
import { NS_EVENTS } from './i18n'
import { EventOpenLink, EventTitle } from './parts'

/**
 * What the calls page's tag says for an address with an event or an event impact: "Event <title> · impact" with a link that opens
 * the panel, "Not in any event", or "Event impact · impact" alone. The title comes from the event itself, read once.
 */
export function EventTag({ event, impact }: { event: string | undefined; impact: EventImpact | undefined }) {
  const { t } = useTranslation(NS_EVENTS)
  const word = impact === undefined ? undefined : t(`impact.${impact}`)
  if (event === undefined) return <span className="fchip__value">{t('tag.impact', { impact: word })}</span>
  if (event === 'none') return <span className="fchip__value">{t('tag.none')}</span>
  return <KnownEvent id={event} word={word} />
}

function KnownEvent({ id, word }: { id: string; word: string | undefined }) {
  const { t } = useTranslation(NS_EVENTS)
  const hasEvents = useHasFeature('events')
  const canReadAccounts = useHasPermission('accounts.read_all')
  const eventsAllowed = hasEvents && canReadAccounts
  const read = useEvent(id, { enabled: eventsAllowed })
  if (!eventsAllowed) {
    if (word !== undefined) return <span className="fchip__value">{t('tag.impact', { impact: word })}</span>
    return <span className="fchip__value">{t(hasEvents ? 'tag.noPermission' : 'tag.disabled')}</span>
  }
  if (read.isError && failureCode(read.error) === 'event_not_found') return <span className="fchip__value">{t('goneTag')}</span>
  if (read.isError && !read.data)
    return (
      <span className="fchip__value">
        {t('unreadTag')} <CellError query={read} />
      </span>
    )
  if (!read.data) return <span className="fchip__value late">{t('loading')}</span>
  return (
    <>
      <span className="fchip__value">
        <Trans t={t} i18nKey={word === undefined ? 'tag.event' : 'tag.eventImpact'} values={{ impact: word }} components={{ title: <EventTitle event={read.data.event} /> }} />
      </span>
      <EventOpenLink id={id} className="fchip__via">
        {t('tag.via')}
      </EventOpenLink>
    </>
  )
}
