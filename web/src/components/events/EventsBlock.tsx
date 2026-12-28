import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../blocks/DataState'
import { EmptyLine } from '../blocks/EmptyLine'
import { When } from '../data/names'
import { AppLinkTo } from '../ui/app-link'
import { Panel } from '../ui/panel'
import type { EventsAnswer, PoolEvent } from '../../data'
import { eventCallsAddress } from '../../data/views/events'
import { callsLink } from '../../lib/links'
import { NS_EVENTS } from './i18n'
import { EventOutcome, EventReach, EventTitle, Phrases, useConfigChanged, useNeedsPerson } from './parts'

type Read = { data?: EventsAnswer; isError: boolean; error: unknown; refetch?: () => unknown }

function EventRow({ event, needsPerson }: { event: PoolEvent; needsPerson: readonly string[] }) {
  return (
    <li>
      <AppLinkTo link={callsLink(eventCallsAddress(event.id, false))} className="evrow">
        <span className="evrow__when">
          <When t={Date.parse(event.started_at)} />
        </span>
        <span className="evrow__main">
          <EventTitle event={event} needsPerson={needsPerson} />
          <Phrases className="evrow__sub" parts={[<EventReach key="reach" event={event} />, <EventOutcome key="outcome" event={event} needsPerson={needsPerson} />]} />
        </span>
        <ChevronRight size={14} strokeWidth={2} className="evrow__chev" aria-hidden="true" />
      </AppLinkTo>
    </li>
  )
}

/**
 * The latest events of the window as rows that open the calls of each event. On the home page an empty list says so; on a project
 * page an empty list, and the time before the first answer, show nothing, while a failed read always says what failed. Rows already
 * shown stay when a later read fails, under the words of that failure.
 */
export function EventsBlock({
  read,
  title,
  win,
  quiet,
  compact = false,
}: {
  read: Read
  title: string
  win?: string
  quiet?: boolean
  compact?: boolean
}) {
  const { t } = useTranslation(NS_EVENTS)
  const needsPerson = useNeedsPerson()
  const changed = useConfigChanged(read.data?.events_config)
  const data = read.data
  if (quiet && !read.isError && (data === undefined || data.total === 0)) return null
  return (
    <Panel
      flush
      title={title}
      actions={data !== undefined && data.total > data.events.length ? <span className="evblock__more">{t('more', { total: data.total, n: data.events.length })}</span> : undefined}
      className={compact ? 'evblock evblock--compact' : 'evblock'}
    >
      {data !== undefined && data.total > 0 ? (
        <>
          <StaleNote query={read} />
          <ul className="evlist">
            {data.events.map((e) => (
              <EventRow key={e.id} event={e} needsPerson={needsPerson} />
            ))}
          </ul>
        </>
      ) : data === undefined || read.isError ? (
        <DataState query={read} />
      ) : (
        <EmptyLine>{t('empty', { win })}</EmptyLine>
      )}
      {changed ? <p className="evblock__note">{t('configChanged')}</p> : null}
    </Panel>
  )
}
