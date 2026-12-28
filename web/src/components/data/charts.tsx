import { useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { barWidth, smoothPath, timeAxis, valueTicks } from '../../lib/chart'
import { fmtClock, fmtCompact, fmtDate, fmtDur, fmtInt, fmtShare, fmtSpan, spanKind } from '../../lib/format'
import { useNarrow } from '../../lib/narrow'
import type { CallsWindow, StatsBucket } from '../../data'
import { Button } from '../ui/button'
import { Hint } from '../ui/hint'
import { Peek, PeekClose } from '../ui/peek'
import { useWidth } from './useWidth'

const HOUR = 3_600_000
const sum = (list: readonly number[]) => list.reduce((a, b) => a + b, 0)

// ---------------------------------------------------------------------------
// TrendSpark: a project row's little trend

const SPARK = { width: 112, height: 24, top: 3, base: 22, side: 2 }

/** As many buckets with losses as a card names, the worst ones; it counts the rest. */
const NAMED = 8

const lostOf = (b: StatsBucket) => b.segments.not_recovered

/**
 * Calls per bucket as one small line on its baseline, against the row's own
 * busiest bucket; one bucket alone is a dot. At rest that is all: how many
 * calls were lost stands in the row beside it. Its card (pointing, focus, or
 * a press that holds it) says how many calls there were, when most of them
 * came and when some were lost, and while it is open a red dot on the line
 * marks each of those times; without calls there is nothing to open. `title`
 * heads the card, `label` names the whole for a reader who does not see it.
 */
export function TrendSpark({ buckets, title, label }: { buckets: readonly StatsBucket[]; title: string; label: string }) {
  const fill = useId()
  const [open, setOpen] = useState(false)
  const max = Math.max(...buckets.map((b) => b.calls), 0)
  const alone = buckets.length === 1
  const gap = (SPARK.width - 2 * SPARK.side) / Math.max(1, buckets.length - 1)
  const points = buckets.map((b, i) => ({ x: alone ? SPARK.width / 2 : SPARK.side + i * gap, y: SPARK.base - (max > 0 ? b.calls / max : 0) * (SPARK.base - SPARK.top), lost: open && lostOf(b) > 0 }))
  const line = smoothPath(points.map((p) => p.y), SPARK.side, gap)
  const drawing = (
    <svg width={SPARK.width} height={SPARK.height} viewBox={`0 0 ${SPARK.width} ${SPARK.height}`} aria-hidden="true">
      <linearGradient id={fill} x1="0" y1="0" x2="0" y2="1">
        <stop offset="0" className="trend__from" />
        <stop offset="1" className="trend__to" />
      </linearGradient>
      <line className="trend__base" x1="0" x2={SPARK.width} y1={SPARK.base + 0.5} y2={SPARK.base + 0.5} />
      {max > 0 ? (
        <>
          <path fill={`url(#${fill})`} d={`${line}V${SPARK.base}H${SPARK.side}Z`} />
          <path className="trend__line" d={line} />
          {points.map((p) => (p.lost || alone ? <circle key={p.x} className={p.lost ? 'trend__dot trend__dot--lost' : 'trend__dot'} cx={p.x} cy={p.y} r="2.5" /> : null))}
        </>
      ) : null}
    </svg>
  )
  if (max === 0) {
    return (
      <span className="trend" role="img" aria-label={label}>
        {drawing}
      </span>
    )
  }
  return (
    <Peek card onOpen={setOpen} content={<SparkCard buckets={buckets} title={title} />}>
      <button type="button" className="peek trend" aria-label={label}>
        {drawing}
      </button>
    </Peek>
  )
}

/** The calls of the whole trend, its busiest bucket, and each bucket with lost calls: "12/22 周二", or with the hour. */
function SparkCard({ buckets, title }: { buckets: readonly StatsBucket[]; title: string }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const count = (n: number) => fmtInt(n, lang)
  const when = (b: StatsBucket) => {
    const from = Date.parse(b.from)
    return Date.parse(b.to) - from >= 24 * HOUR ? fmtDate(from + 12 * HOUR, lang) : <Moment t={from} />
  }
  const total = sum(buckets.map((b) => b.calls))
  const peak = buckets.reduce((most, b) => (b.calls > most.calls ? b : most))
  const lossy = buckets.filter((b) => lostOf(b) > 0)
  const byLoss = [...lossy].sort((a, b) => lostOf(b) - lostOf(a))
  const [named, rest] = [lossy.filter((b) => byLoss.indexOf(b) < NAMED), byLoss.slice(NAMED)]
  return (
    <div className="ocard">
      <p className="ocard__when">{title}</p>
      <p className="ocard__total">{t('chart.callsN', { count: total, n: count(total) })}</p>
      <ul className="ocard__list">
        {buckets.length > 1 ? (
          <li className="ocard__row">
            {t('chart.busiest')}
            <span className="ocard__share">{when(peak)}</span>
            <span className="ocard__n">{count(peak.calls)}</span>
          </li>
        ) : null}
        <li className={lossy.length > 0 ? 'ocard__row' : 'ocard__row is-zero'}>
          {t('result.not_recovered')}
          <span className="ocard__n">{count(sum(lossy.map(lostOf)))}</span>
        </li>
        {buckets.length > 1
          ? named.map((b) => (
              <li key={b.from} className="ocard__row">
                <span className="lostdot" aria-hidden="true" />
                <span className="ocard__share">{when(b)}</span>
                <span className="ocard__n">{count(lostOf(b))}</span>
              </li>
            ))
          : null}
        {rest.length > 0 ? (
          <li className="ocard__row">
            <span className="ocard__share">{t('chart.moreLost', { count: rest.length })}</span>
            <span className="ocard__n">{count(sum(rest.map(lostOf)))}</span>
          </li>
        ) : null}
      </ul>
    </div>
  )
}

/** A local date and a clock time: the clock is Mono, the weekday is not. */
function Moment({ t }: { t: number }) {
  const { i18n } = useTranslation()
  return (
    <>
      {fmtDate(t, i18n.language)} <span className="mono">{fmtClock(t)}</span>
    </>
  )
}

// ---------------------------------------------------------------------------
// OutcomeBars: calls per bucket, stacked by result

const SEGS = ['first_try', 'recovered', 'undetermined', 'other', 'not_recovered'] as const
type Seg = (typeof SEGS)[number]
const SEG_CLASS: Record<Seg, string> = { first_try: 'c-first', recovered: 'c-absorbed', undetermined: 'c-neutral', other: 'c-other', not_recovered: 'c-bad' }
/** A bucket counts the refused calls among the other endings, and says so: the filters count them apart. */
const SEG_NAME: Record<Seg, string> = { first_try: 'result.first_try', recovered: 'result.recovered', undetermined: 'result.undetermined', other: 'result.otherRefused', not_recovered: 'result.not_recovered' }

/** Room above the highest value line for its label, and the lane of losses under the zero line, clear of the label of the zero. */
const HEAD = 8
const LANE = 10 + 22

interface Bucket {
  from: number
  to: number
  calls: number
  segments: StatsBucket['segments']
}

type Window = Pick<CallsWindow, 'from' | 'to'>

/**
 * The drawn parts of one bar, bottom up. The bar is as high as its calls, to
 * the pixel, never higher, and one pixel when it is less than one. A part
 * thinner than a pixel is left to the card, a lost one to the lane too, and
 * its room to the part under it. Between two parts one of them gives up a
 * pixel to the surface, unless that is all it has.
 */
function partsOf(b: Bucket, scale: number): { seg: Seg; from: number; to: number }[] {
  if (b.calls === 0) return []
  const height = Math.max(1, Math.round(b.calls * scale))
  let below = 0
  const parts = SEGS.flatMap((seg) => {
    const n = b.segments[seg]
    const from = Math.round(below * scale)
    below += n
    return n * scale >= 1 ? [{ seg, from, to: height }] : []
  })
  if (parts.length === 0) return [{ seg: SEGS.reduce((most, seg) => (b.segments[seg] > b.segments[most] ? seg : most)), from: 0, to: height }]
  parts[0].from = 0
  for (let i = 1; i < parts.length; i++) parts[i - 1].to = parts[i].from
  const tall = (p: { from: number; to: number }) => p.to - p.from
  for (let i = 1; i < parts.length; i++) {
    const [under, over] = [parts[i - 1], parts[i]]
    if (Math.max(tall(under), tall(over)) === 1) continue
    if (tall(under) >= tall(over)) under.to -= 1
    else over.from += 1
  }
  return parts
}

/** The part of a bucket inside the window its numbers cover: an edge bucket is cut short, and only what is left can be looked at. */
function clip(b: Bucket, window: Window | undefined): [from: number, to: number] {
  const [from, to] = window ? [Date.parse(window.from), Date.parse(window.to)] : [NaN, NaN]
  return [from > b.from ? from : b.from, to < b.to ? to : b.to]
}

/** A block standing on `y + height`, its two upper corners rounded when it is the top of its bar. */
function block(x: number, y: number, width: number, height: number, round: boolean): string {
  const r = round ? Math.min(2, height, width / 2) : 0
  return `M${x},${y + height}V${y + r}Q${x},${y} ${x + r},${y}H${x + width - r}Q${x + width},${y} ${x + width},${y + r}V${y + height}Z`
}

/**
 * Calls per bucket stacked by the five results, on a value axis and a local
 * time axis, and under the zero line how many of each bucket were not
 * recovered, which no red sliver on a bar of a hundred thousand can say.
 *
 * Every bucket is a button as wide as its share of the plot: hover, focus and
 * the arrow keys show its exact numbers in a card, a press keeps the card.
 * With `onSelect(from, to)` (milliseconds) the press narrows the list to the
 * bucket instead; where there is no hover to look first, by touch or on a
 * narrow screen, it opens the card, and the card has the button.
 *
 * Buckets so many that their dots would run together have one thin line for a
 * lane, and only the lost ones are marked on it.
 *
 * `window` is the span the numbers cover: an edge bucket partly outside it is
 * named, and chosen, by the part inside. `track` is a second reading laid on
 * the same time axis. `label` names the chart where "calls over time" is not
 * all there is to say. `lane={false}` leaves out the lane while there is no
 * lost call to name (a list narrowed to another result).
 */
export function OutcomeBars({
  buckets: wire,
  height = 140,
  onSelect,
  note,
  window,
  track,
  label,
  lane: wanted = true,
  refusedOnly = false,
  exclRefused = false,
}: {
  buckets: StatsBucket[]
  height?: number
  onSelect?: (from: number, to: number) => void
  note?: ReactNode
  window?: Window
  track?: { label: ReactNode; node: ReactNode }
  label?: string
  lane?: boolean
  refusedOnly?: boolean
  exclRefused?: boolean
}) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const narrow = useNarrow()
  const hatch = useId()
  const lostDots = useId()
  const otherStripe = useId()
  const [cols, width] = useWidth<HTMLDivElement>(1200)
  const slots = useRef<(HTMLElement | null)[]>([])
  const [hover, setHover] = useState<number | null>(null)
  const [stop, setStop] = useState<number | null>(null)
  const buckets = useMemo<Bucket[]>(() => wire.map((b) => ({ ...b, from: Date.parse(b.from), to: Date.parse(b.to) })), [wire])
  if (!buckets.length) return null

  const slot = width / buckets.length
  const bar = barWidth(slot, buckets.length)
  const ticks = valueTicks(Math.max(...buckets.map((b) => b.calls)))
  const top = ticks[ticks.length - 1]
  const y = (n: number) => HEAD + height - Math.round((n / top) * height)
  const zero = HEAD + height
  const lane = !refusedOnly && (wanted || buckets.some((b) => b.segments.not_recovered > 0))
  // Dots three pixels wide need as much between them to be dots.
  const dense = slot < 6
  const total = zero + (lane ? LANE : 1)
  const start = buckets[0].from
  const span = buckets[buckets.length - 1].to - start
  const place = (iso: string) => Math.min(100, Math.max(0, ((Date.parse(iso) - start) / span) * 100))
  const tabStop = stop !== null && stop < buckets.length ? stop : Math.max(0, buckets.findIndex((b) => b.calls > 0))

  const move = (e: KeyboardEvent, i: number) => {
    const to = e.key === 'ArrowLeft' ? i - 1 : e.key === 'ArrowRight' ? i + 1 : e.key === 'Home' ? 0 : e.key === 'End' ? buckets.length - 1 : null
    const next = to === null ? undefined : slots.current[to]
    if (!next) return
    e.preventDefault()
    next.focus()
  }

  return (
    <div className="obars">
      {note ? <p className="obars__note">{note}</p> : null}
      <div className="obars__plot" style={{ height: total }} role="group" aria-label={label ?? t('chart.bars')}>
        <span aria-hidden="true">
          {ticks.map((n) => (
            <span key={n} className="obars__y" style={{ top: y(n) }}>
              {fmtCompact(n, lang)}
            </span>
          ))}
          {lane ? <span className="obars__lane">{t(narrow ? 'chart.laneShort' : 'chart.lane')}</span> : null}
        </span>
        <div className={lane && dense ? 'obars__cols is-dense' : 'obars__cols'} ref={cols}>
          {buckets.map((b, i) => {
            const lost = b.segments.not_recovered
            const loss = fmtInt(lost, lang)
            const [from, to] = clip(b, window)
            const select = onSelect && b.calls > 0 ? () => onSelect(from, to) : undefined
            return (
              <Peek
                key={b.from}
                card
                delay={0}
                onOpen={(open) => setHover((was) => (open ? i : was === i ? null : was))}
                press={(pointer) => {
                  if (!select || (pointer !== '' && (narrow || pointer !== 'mouse'))) return false
                  select()
                  return true
                }}
                content={(held) => <BucketCard bucket={b} window={window} select={select} held={held} refusedOnly={refusedOnly} exclRefused={exclRefused} />}
              >
                <button
                  type="button"
                  ref={(el) => {
                    slots.current[i] = el
                  }}
                  className={['obars__col', hover === i ? 'is-hover' : '', select ? 'is-live' : ''].filter(Boolean).join(' ')}
                  tabIndex={i === tabStop ? 0 : -1}
                  aria-label={`${fmtSpan(from, to, lang)}: ${fmtInt(b.calls, lang)}`}
                  onFocus={() => setStop(i)}
                  onKeyDown={(e) => move(e, i)}
                >
                  {!lane || (dense && lost === 0) ? null : lost === 0 ? (
                    <span className="obars__dot" />
                  ) : slot < Math.max(32, loss.length * 7 + 4) ? (
                    <span className="obars__dot obars__dot--lost" />
                  ) : (
                    <span className="obars__loss">{loss}</span>
                  )}
                </button>
              </Peek>
            )
          })}
        </div>
        <svg className="obars__svg" width={width} height={total} aria-hidden="true">
          <defs>
            <pattern id={hatch} width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(135)">
              <rect className="obars__hatch-bg" width="6" height="6" />
              <rect className="obars__hatch" width="2.5" height="6" />
            </pattern>
            <pattern id={otherStripe} width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <rect className="obars__hatch-bg" width="5" height="5" />
              <rect className="obars__other-hatch" width="1.5" height="5" />
            </pattern>
            <pattern id={lostDots} width="6" height="6" patternUnits="userSpaceOnUse">
              <rect className="obars__lost-bg" width="6" height="6" />
              <circle className="obars__lost-dot" cx="3" cy="3" r="1" />
            </pattern>
          </defs>
          {ticks.slice(1).map((n) => (
            <line key={n} className="obars__line" x1="0" x2={width} y1={y(n) + 0.5} y2={y(n) + 0.5} />
          ))}
          {buckets.map((b, i) => {
            const x = Math.round(i * slot + (slot - bar) / 2)
            if (refusedOnly) {
              if (b.calls === 0) return null
              const h = Math.max(1, Math.round((b.calls / top) * height))
              return (
                <g key={b.from} className={hover === i ? 'is-hover' : undefined}>
                  <path className="obars__seg c-refused" d={block(x, zero - h, bar, h, true)} />
                </g>
              )
            }
            const parts = partsOf(b, height / top)
            return (
              <g key={b.from} className={hover === i ? 'is-hover' : undefined}>
                {parts.map((p, k) => {
                  const last = k === parts.length - 1
                  const outlined = p.seg === 'other' || p.seg === 'undetermined'
                  const inset = outlined && p.to - p.from > 2 ? 0.5 : 0
                  const fillUrl =
                    p.seg === 'undetermined'
                      ? `url(#${hatch})`
                      : p.seg === 'other'
                        ? `url(#${otherStripe})`
                        : p.seg === 'not_recovered'
                          ? `url(#${lostDots})`
                          : undefined
                  return (
                    <path
                      key={p.seg}
                      className={`obars__seg ${SEG_CLASS[p.seg]}`}
                      style={fillUrl ? { fill: fillUrl } : undefined}
                      d={block(x + inset, zero - p.to + inset, bar - 2 * inset, p.to - p.from - 2 * inset, last)}
                    />
                  )
                })}
              </g>
            )
          })}
          <line className="obars__zero" x1="0" x2={width} y1={zero + 0.5} y2={zero + 0.5} />
        </svg>
      </div>
      {track ? (
        <div className="obars__track">
          <span className="obars__track-label">{track.label}</span>
          <div style={window ? { marginLeft: `${place(window.from)}%`, marginRight: `${100 - place(window.to)}%` } : undefined}>{track.node}</div>
        </div>
      ) : null}
      <div className="obars__axis" aria-hidden="true">
        {timeAxis(start, buckets[0].to - start, buckets.length, width, lang).map((at) => (
          <span key={at.x} className={at.clock ? 'obars__tick mono' : 'obars__tick'} style={{ left: at.x }}>
            {at.text}
          </span>
        ))}
      </div>
    </div>
  )
}

/**
 * The exact numbers of one bucket: its local span, that it is cut short when
 * the window holds only a part of it, its calls and their results. Only a
 * record of an older version leaves a result undetermined: that line stands
 * where there are some. What a press does, or once the card is held the button
 * that does it.
 */
function BucketCard({ bucket: b, window, select, held, refusedOnly = false, exclRefused = false }: { bucket: Bucket; window?: Window; select?: () => void; held: boolean; refusedOnly?: boolean; exclRefused?: boolean }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const [from, to] = clip(b, window)
  const kind = spanKind(from, to)
  const labelKey = (seg: Seg) => (seg === 'other' && exclRefused ? 'result.other' : SEG_NAME[seg])
  return (
    <div className="ocard">
      <p className="ocard__when">
        {kind === 'day' ? fmtDate(from, lang) : <Moment t={from} />}
        {kind === 'hours' ? <span className="mono">–{fmtClock(to)}</span> : null}
        {kind === 'days' ? (
          <>
            {' – '}
            <Moment t={to} />
          </>
        ) : null}
      </p>
      {to - from < b.to - b.from ? <p className="ocard__note">{t('chart.partial', { span: fmtDur(to - from, t) })}</p> : null}
      <p className="ocard__total">{t('chart.callsN', { count: b.calls, n: fmtInt(b.calls, lang) })}</p>
      {refusedOnly ? null : (
        <ul className="ocard__list">
          {SEGS.filter((seg) => seg !== 'undetermined' || b.segments[seg] > 0).map((seg) => (
            <li key={seg} className={b.segments[seg] > 0 ? 'ocard__row' : 'ocard__row is-zero'}>
              <span className={`legend__sw ${SEG_CLASS[seg]}`} aria-hidden="true" />
              {t(labelKey(seg))}
              {seg === 'not_recovered' && b.segments[seg] > 0 ? <span className="ocard__share">{fmtShare(b.segments[seg] / b.calls)}</span> : null}
              <span className="ocard__n">{fmtInt(b.segments[seg], lang)}</span>
            </li>
          ))}
        </ul>
      )}
      {!select ? null : held ? (
        <PeekClose asChild>
          <Button onClick={select}>{t('chart.view')}</Button>
        </PeekClose>
      ) : (
        <p className="ocard__foot">{t('chart.select')}</p>
      )}
    </div>
  )
}

export function OutcomeLegend({ buckets, refusedOnly = false, exclRefused = false }: { buckets: readonly StatsBucket[]; refusedOnly?: boolean; exclRefused?: boolean }) {
  const { t } = useTranslation()
  if (refusedOnly) {
    return (
      <ul className="legend" aria-label={t('chart.legend')}>
        <li>
          <span className="legend__sw c-refused" />
          {t('result.refused')}
        </li>
      </ul>
    )
  }
  const present = SEGS.filter((s) => buckets.some((b) => b.segments[s] > 0))
  return (
    <ul className="legend" aria-label={t('chart.legend')}>
      {present.map((s) => (
        <li key={s}>
          <span className={`legend__sw ${SEG_CLASS[s]}`} />
          {s === 'other' ? (
            <Hint text={t(exclRefused ? 'result.otherAcceptedHint' : 'result.otherHint')}>
              {t(exclRefused ? 'result.other' : SEG_NAME[s])}
            </Hint>
          ) : (
            t(SEG_NAME[s])
          )}
        </li>
      ))}
    </ul>
  )
}
