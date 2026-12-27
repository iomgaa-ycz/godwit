import { memo, useMemo, useState, type ComponentProps, type ReactElement, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { fmtInt } from '../../lib/format'
import { callsLink } from '../../lib/links'
import type { CallsWindow, EventsAnswer, PoolEvent, WireCallsStats } from '../../data'
import { channelCounts, spansOn, type AccountSpan } from '../../data/views/events'
import { formatInstant } from '../../data/views/settings'
import { busiestOf, hoursOf, SHADES, type Hour } from '../../data/views/strip'
import { When, WhenRange } from '../data/names'
import { AppLinkTo } from '../ui/app-link'
import { Peek } from '../ui/peek'
import { Popover } from '../ui/popover'
import { Tooltip } from '../ui/tooltip'
import { NS_EVENTS } from './i18n'
import { EventOpenLink, EventTitle } from './parts'

type Window = Pick<CallsWindow, 'from' | 'to' | 'requested_from'>
/** The day's calls by account, the same answer for every strip of a list; undefined until it is read. */
type DayStats = Pick<WireCallsStats, 'window' | 'bucket_ms' | 'groups'>
type Look = Pick<Hour, 'state' | 'shade' | 'lost'>

const DAY_HOURS = 24

/** One block of a strip or of its legend: the hour's trouble, or how busy it was; a red cap when a call of it was lost. */
const lookOf = ({ state, shade, lost }: Look): string => ['band__hour', `band__hour--${state === 'active' ? `on-${shade}` : state}`, lost > 0 ? 'has-lost' : ''].filter(Boolean).join(' ')

/** The hours side by side, all of one width or, `toScale`, each as wide as it is long. */
function Blocks({ hours, toScale = false, onPoint, className, ...rest }: { hours: readonly Hour[]; toScale?: boolean; onPoint?: (i: number) => void } & ComponentProps<'span'>) {
  return (
    <span {...rest} className={`band ${className}`} aria-hidden="true">
      {hours.map((h, i) => (
        <span key={h.from} className={lookOf(h)} style={toScale ? { flexGrow: h.to - h.from } : undefined} onPointerEnter={onPoint ? () => onPoint(i) : undefined} />
      ))}
    </span>
  )
}

/**
 * One account's last day, a block an hour: green where it had calls, the
 * stronger the more; amber where it cooled, striped amber where its breaker was
 * open, red where its credential was locked; pale where nothing happened, and
 * hatched before the ledger's records. A red cap marks an hour with a call
 * that nothing rescued. Pointing at a block says the hour in words; a press on
 * the strip opens the day: its calls, its busiest hour and every trouble with
 * its event. Without the calls (`stats` unread) it shows the troubles alone.
 *
 * In a list (`compact`) every strip has 24 equal blocks; on the account's page
 * (`detail`) they stand on the time axis of the chart above them.
 */
export const StatusBand = memo(function StatusBand({ account, events, window, stats, size }: { account: string; events: readonly PoolEvent[]; window: Window; stats?: DayStats; size: 'compact' | 'detail' }) {
  const { t, i18n } = useTranslation(NS_EVENTS)
  const [at, setAt] = useState(0)
  const own = stats?.groups?.find((g) => g.key === account)
  const spans = useMemo(() => spansOn(events, account, window), [events, account, window])
  const hours = useMemo(() => hoursOf(spans, window, stats ? { ...stats, buckets: own?.buckets ?? [] } : null, size === 'compact' ? DAY_HOURS : undefined), [spans, window, stats, own, size])
  const day = stats ? { calls: own?.calls ?? 0, lost: own?.segments.not_recovered ?? 0 } : null
  const said = [
    ...(day && day.calls > 0 ? [t('chart.callsN', { count: day.calls, n: fmtInt(day.calls, i18n.language) })] : []),
    ...(day && day.lost > 0 ? [t('band.lost', { count: day.lost, n: fmtInt(day.lost, i18n.language) })] : []),
    ...channelCounts(spans).map((c) => t('band.part', { channel: t(`channel.${c.channel}`), n: c.n })),
  ]
  const strip = <Blocks hours={hours} className={`band--${size}`} toScale={size === 'detail'} onPoint={setAt} />
  const label = said.length > 0 ? t('band.some', { account, parts: said.join(t('band.join')) }) : t(day ? 'band.none' : 'band.quiet', { account })
  if (said.length === 0) {
    return (
      <span role="img" aria-label={label} className="band-block">
        {strip}
      </span>
    )
  }
  return (
    <span className="band-block">
      <Popover label={t('band.card', { account })} triggerLabel={label} triggerClassName="band-trigger" width={344} content={<DayCard account={account} hours={hours} day={day} spans={spans} bars={size === 'compact'} />}>
        <Tooltip delay={0} content={hours[at] ? <HourLine hour={hours[at]} /> : null}>
          {strip}
        </Tooltip>
      </Popover>
    </span>
  )
})

/** "周五 22:00 – 23:00 · 冷却 · 53 个调用 · 1 个没救回来". */
function HourLine({ hour: h }: { hour: Hour }) {
  const { t, i18n } = useTranslation(NS_EVENTS)
  const trouble = h.state === 'credential' || h.state === 'breaker' || h.state === 'cooldown'
  const said = [
    trouble ? t(`channel.${h.state}`) : null,
    h.state === 'none' ? t('band.unkept') : h.calls === null ? (trouble ? null : t('legend.quiet.name')) : h.calls === 0 ? t('band.noCalls') : t('chart.callsN', { count: h.calls, n: fmtInt(h.calls, i18n.language) }),
    h.lost > 0 ? t('band.lost', { count: h.lost, n: fmtInt(h.lost, i18n.language) }) : null,
  ].filter(Boolean)
  return (
    <>
      <WhenRange from={h.from} to={h.to} />
      {said.map((word) => ` · ${word}`)}
    </>
  )
}

/** What a press on a strip opens: the day in numbers, its hours drawn larger, then every trouble with a way to its event. */
function DayCard({ account, hours, day, spans, bars }: { account: string; hours: readonly Hour[]; day: { calls: number; lost: number } | null; spans: readonly AccountSpan[]; bars: boolean }) {
  const { t, i18n } = useTranslation(NS_EVENTS)
  const lang = i18n.language
  const busiest = busiestOf(hours)
  const most = busiest?.calls ?? 0
  return (
    <div className="daycard">
      <p className="daycard__head">
        <span className="mono">{account}</span>
        <span>{t('band.day')}</span>
      </p>
      {day === null ? (
        <p>{t('band.uncounted')}</p>
      ) : (
        <p className="daycard__sum">
          <span className="daycard__calls">{day.calls === 0 ? t('band.noCalls') : t('chart.callsN', { count: day.calls, n: fmtInt(day.calls, lang) })}</span>
          {day.lost > 0 ? <span className="daycard__lost">{t('band.lost', { count: day.lost, n: fmtInt(day.lost, lang) })}</span> : null}
          {day.calls > 0 ? (
            <AppLinkTo link={callsLink({ account, period: '24h' })} className="link daycard__open">
              {t('band.openCalls')}
            </AppLinkTo>
          ) : null}
        </p>
      )}
      {busiest ? (
        <p>
          <Trans t={t} i18nKey="band.busiest" values={{ n: fmtInt(most, lang) }} count={most} components={{ w: <WhenRange from={busiest.from} to={busiest.to} inText /> }} />
        </p>
      ) : null}
      {bars && hours.length > 0 ? (
        <div className="daycard__chart">
          {most > 0 ? (
            <span className="daycard__bars" aria-hidden="true">
              {hours.map((h) => (
                <span key={h.from} className="daycard__bar" style={{ height: `${((h.calls ?? 0) / most) * 100}%`, minHeight: h.calls ? 2 : 0 }} />
              ))}
            </span>
          ) : null}
          <Blocks hours={hours} className="band--card" />
          <DayEnds from={hours[0].from} to={hours[hours.length - 1].to} />
        </div>
      ) : null}
      {spans.length > 0 ? <SpanList spans={spans} /> : <p className="daycard__quiet">{t('band.noTrouble')}</p>}
    </div>
  )
}

function DayEnds({ from, to }: { from: number; to: number }) {
  return (
    <span className="band__ends" aria-hidden="true">
      <When t={from} />
      <When t={to} />
    </span>
  )
}

/** The head of the strips' column, as wide as a strip: where a day begins, what it is, where it ends. */
export function BandHead({ children }: { children: string }) {
  const { t } = useTranslation(NS_EVENTS)
  return (
    <span className="band-head">
      <span className="band-head__end mono" aria-hidden="true">
        -24h
      </span>
      {children}
      <span className="band-head__end" aria-hidden="true">
        {t('band.now')}
      </span>
    </span>
  )
}

/**
 * What the colours of the strips stand for, behind the word it is given: each
 * state with the blocks that draw it and one plain line. Without the calls
 * there is no green to explain, and no record only where the ledger does not
 * reach.
 */
export function BandKey({ counted, clipped, children }: { counted: boolean; clipped: boolean; children: ReactElement }) {
  const { t } = useTranslation(NS_EVENTS)
  const row = (word: string, looks: readonly Look[]) => (
    <div key={word}>
      <dt>
        <span className="band-key__look" aria-hidden="true">
          {looks.map((look) => (
            <span key={look.shade} className={lookOf(look)} />
          ))}
        </span>
        {t(`legend.${word}.name`)}
      </dt>
      <dd>{t(`legend.${word}.def`, { mid: SHADES[1], high: SHADES[2] })}</dd>
    </div>
  )
  const plain = (state: Hour['state']) => row(state, [{ state, shade: 0, lost: 0 }])
  return (
    <Peek
      card
      content={
        <div className="band-key">
          <p className="daycard__head">
            <span className="band-key__title">{t('legend.title')}</span>
            <span>{t('legend.scale')}</span>
          </p>
          <dl>
            {counted ? [row('active', SHADES.map((_, i) => ({ state: 'active', shade: i + 1, lost: 0 }))), plain('idle')] : plain('quiet')}
            {plain('cooldown')}
            {plain('breaker')}
            {plain('credential')}
            {counted ? row('lost', [{ state: 'active', shade: 2, lost: 1 }]) : null}
            {clipped ? plain('none') : null}
          </dl>
        </div>
      }
    >
      {children}
    </Peek>
  )
}

/** The strip of a day without calls, where no chart stands over it: its name before it and the two ends of its day under it. */
export function BandAlone({ name, window, children }: { name: ReactNode; window: Window; children: ReactNode }) {
  return (
    <div className="band-alone">
      {name}
      {children}
      <DayEnds from={Date.parse(window.from)} to={Date.parse(window.to)} />
    </div>
  )
}

/** Under the strips, the ends of what they draw: the first record, where it lies inside the day, and the newest 500 events where there are more. */
export function BandLimits({ answer, since = null }: { answer: Pick<EventsAnswer, 'events' | 'total'>; since?: string | null }) {
  const { t, i18n } = useTranslation(NS_EVENTS)
  const cut = answer.total > answer.events.length
  if (since === null && !cut) return null
  return (
    <p className="band-limits">
      {since === null ? null : <span>{t('band.since', { from: formatInstant(since, i18n.language) })}</span>}
      {cut ? <span>{t('band.cut')}</span> : null}
    </p>
  )
}

function SpanList({ spans }: { spans: readonly AccountSpan[] }) {
  const { t } = useTranslation(NS_EVENTS)
  return (
    <ul className="band-list">
      {spans.map((s, i) => (
        <li key={i}>
          <span className="band-list__line">
            <span className={lookOf({ state: s.channel, shade: 0, lost: 0 })} aria-hidden="true" />
            <span className="band-list__what">{t(`channel.${s.channel}`)}</span>
            <span className="band-list__when">
              {s.to === null ? (
                <>
                  <When t={Date.parse(s.from)} /> – {t('sheet.running')}
                </>
              ) : (
                <WhenRange from={Date.parse(s.from)} to={Date.parse(s.to)} />
              )}
            </span>
          </span>
          <span className="band-list__line">
            <EventTitle event={s.event} />
            <EventOpenLink id={s.event.id} className="band-list__open">
              {t('open')}
            </EventOpenLink>
          </span>
        </li>
      ))}
    </ul>
  )
}
