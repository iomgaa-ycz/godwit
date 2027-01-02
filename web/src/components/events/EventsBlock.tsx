import { ChevronRight } from 'lucide-react'
import type { Ref } from 'react'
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

export function EventsBlock({
  read,
  title,
  win,
  quiet,
  compact = false,
  headed = true,
  listRef,
  most,
}: {
  read: Read
  title: string
  win?: string
  quiet?: boolean
  compact?: boolean
  headed?: boolean
  listRef?: Ref<HTMLUListElement>
  most?: number
}) {
  const { t } = useTranslation(NS_EVENTS)
  const needsPerson = useNeedsPerson()
  const changed = useConfigChanged(read.data?.events_config)
  const data = read.data
  if (quiet && !read.isError && (data === undefined || data.total === 0)) return null
  const events = data?.events.slice(0, most) ?? []
  const unlisted = headed && data !== undefined && data.total > events.length
  return (
    <Panel
      flush
      title={headed ? title : undefined}
      actions={unlisted ? <span className="evblock__more">{t('more', { total: data.total, n: events.length })}</span> : undefined}
      className={compact ? 'evblock evblock--compact' : 'evblock'}
    >
      {data !== undefined && data.total > 0 ? (
        <>
          <StaleNote query={read} />
          <ul ref={listRef} className="evlist">
            {events.map((e) => (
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
