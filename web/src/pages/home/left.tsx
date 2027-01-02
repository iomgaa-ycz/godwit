import { ArrowRight } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AttentionCard } from '../../components/blocks/AttentionCard'
import { EventsBlock } from '../../components/events/EventsBlock'
import { NS_EVENTS } from '../../components/events/i18n'
import { AppLinkTo } from '../../components/ui/app-link'
import { Tabs, TabsContent } from '../../components/ui/tabs'
import { snapshotNow, useEvents, type EventsQuery } from '../../data'
import { requestWindow, windowWord, type WindowKeys } from '../../data/views/window'
import { fmtInt } from '../../lib/format'
import { plainLink, type AppLink } from '../../lib/links'
import { AttentionReports, useHasFeature, useHasPermission, type AttentionReport, type OverviewSlotProps } from '../../runtime'
import { useOneScreen, useWholeRows } from './fit'
import { NS } from './i18n'

const EVENTS = 5
const EVENTS_ON_ONE_SCREEN = 4

export type LeftTab = 'attention' | 'events'

export function More({ link }: { link: AppLink }) {
  const { t } = useTranslation(NS)
  return (
    <AppLinkTo link={link} className="ov-block__more">
      {t('seeAll')}
      <ArrowRight size={13} strokeWidth={2} aria-hidden="true" />
    </AppLinkTo>
  )
}

function Attention({ reports, headed }: { reports: readonly AttentionReport[]; headed: boolean }) {
  const { t } = useTranslation(NS)
  const oneScreen = useOneScreen()
  const list = useWholeRows(oneScreen, 'scroll')
  const rows = reports.flatMap((r) => r.rows)
  const failures = reports.flatMap((r) => r.failures)
  if (rows.length > 0 || failures.length > 0) return <AttentionCard variant="editorial" rows={rows} failures={failures} headed={headed} folds={!oneScreen} listRef={list} />

  const waiting = reports.some((r) => r.waiting)
  const note = reports.find((r) => r.note !== null)?.note
  return (
    <div className="ov-block">
      {headed ? (
        <div className="ov-block__head">
          <h2 className="ov-block__title">{t('attention.title')}</h2>
        </div>
      ) : null}
      <p className="ov-clear" aria-busy={waiting || undefined}>
        {waiting ? t('data.loading') : (note ?? t('editorial.attentionClear'))}
      </p>
    </div>
  )
}

function Events({ windowSearch, headed = false }: OverviewSlotProps & { headed?: boolean }) {
  const { t } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const oneScreen = useOneScreen()
  const list = useWholeRows(oneScreen, 'hide')
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const query = useEvents({ limit: EVENTS, sort_by: 'end', order: 'desc', ...(w.ok ? w.params : {}) } as EventsQuery, { enabled: w.ok, every: 15_000 })
  return <EventsBlock read={query} title={tEvents('recent')} win={t(`win.${windowWord(w)}`)} compact headed={headed} listRef={list} most={oneScreen ? EVENTS_ON_ONE_SCREEN : EVENTS} />
}

const decided = (reports: readonly AttentionReport[]): boolean => reports.every((r) => !r.waiting || r.failures.length > 0)
const count = (reports: readonly AttentionReport[]): number => reports.reduce((n, r) => n + r.rows.length, 0)
const asks = (reports: readonly AttentionReport[]): boolean => reports.some((r) => r.rows.length > 0 || r.failures.length > 0)

function LeftTabs({ reports, tab, onTab, windowSearch }: OverviewSlotProps & { reports: readonly AttentionReport[]; tab: LeftTab | null; onTab: (tab: LeftTab) => void }) {
  const { t, i18n } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const first = decided(reports) ? (asks(reports) ? 'attention' : 'events') : null
  useEffect(() => {
    if (tab === null && first !== null) onTab(first)
  }, [tab, first, onTab])
  const shown = tab ?? first ?? 'attention'
  const waiting = count(reports)
  return (
    <div className="ov-tabs">
      <Tabs<LeftTab>
        value={shown}
        onChange={onTab}
        label={t('lowerTabs')}
        items={[
          {
            value: 'attention',
            label: (
              <>
                {t('attention.title')}
                {waiting > 0 ? <span className="ov-tabs__n tnum">{fmtInt(waiting, i18n.language)}</span> : null}
              </>
            ),
          },
          { value: 'events', label: tEvents('recent') },
        ]}
      >
        <TabsContent value="attention" forceMount hidden={shown !== 'attention'} className="ov-tabs__panel" tabIndex={-1}>
          <Attention reports={reports} headed={false} />
        </TabsContent>
        <TabsContent value="events" forceMount hidden={shown !== 'events'} className="ov-tabs__panel" tabIndex={-1}>
          <Events windowSearch={windowSearch} />
        </TabsContent>
      </Tabs>
      {shown === 'events' ? <More link={plainLink('/accounts')} /> : null}
    </div>
  )
}

export function OverviewLeftSlot(props: OverviewSlotProps) {
  const [tab, setTab] = useState<LeftTab | null>(null)
  const hasEvents = useHasFeature('events')
  const canReadAccounts = useHasPermission('accounts.read_all')
  const tabbed = hasEvents && canReadAccounts && requestWindow(props.windowSearch as WindowKeys, snapshotNow()).ok
  return (
    <AttentionReports props={props}>
      {(reports) => (tabbed ? <LeftTabs {...props} reports={reports} tab={tab} onTab={setTab} /> : <Attention reports={reports} headed />)}
    </AttentionReports>
  )
}

export function OverviewEventsSlot(props: OverviewSlotProps) {
  const canReadGateway = useHasPermission('gateway.read')
  const { ok } = requestWindow(props.windowSearch as WindowKeys, snapshotNow())
  return canReadGateway || !ok ? null : <Events {...props} headed />
}
