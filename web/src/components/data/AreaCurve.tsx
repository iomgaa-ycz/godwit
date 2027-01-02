import { useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { valueTicks } from '../../lib/chart'
import { fmtClock, fmtCompact, fmtDate, fmtInt, spanKind } from '../../lib/format'
import type { CountBucket } from '../../data'
import { useWidth } from './useWidth'

const PAD_TOP = 24
const PAD_RIGHT = 12
const PAD_BOTTOM = 24
const PAD_LEFT = 36
const PEAK_ROOM = 76
const HOUR_MS = 3_600_000

function peakPer(buckets: readonly { from: number; to: number }[]): 'Day' | 'Hour' | 'Span' {
  const hours = Math.max(...buckets.map((b) => b.to - b.from)) / HOUR_MS
  if (hours >= 20 && hours <= 25) return 'Day'
  return hours === 1 ? 'Hour' : 'Span'
}

function monotonePath(pts: readonly { x: number; y: number }[]): string {
  const n = pts.length
  if (n === 0) return ''
  if (n === 1) return `M${pts[0].x.toFixed(1)},${pts[0].y.toFixed(1)}`
  if (n === 2) return `M${pts[0].x.toFixed(1)},${pts[0].y.toFixed(1)}L${pts[1].x.toFixed(1)},${pts[1].y.toFixed(1)}`

  const dx: number[] = []
  const m: number[] = []
  for (let i = 0; i < n - 1; i++) {
    const d = pts[i + 1].x - pts[i].x
    dx.push(d)
    m.push(d > 0 ? (pts[i + 1].y - pts[i].y) / d : 0)
  }
  const t: number[] = Array.from({ length: n }, () => 0)
  t[0] = m[0]
  t[n - 1] = m[n - 2]
  for (let i = 1; i < n - 1; i++) {
    if (m[i - 1] * m[i] <= 0) {
      t[i] = 0
    } else {
      const w1 = 2 * dx[i] + dx[i - 1]
      const w2 = dx[i] + 2 * dx[i - 1]
      t[i] = (w1 + w2) / (w1 / m[i - 1] + w2 / m[i])
    }
  }
  for (let i = 0; i < n - 1; i++) {
    if (m[i] === 0) {
      t[i] = 0
      t[i + 1] = 0
    } else {
      const a = t[i] / m[i]
      const b = t[i + 1] / m[i]
      const h = Math.hypot(a, b)
      if (h > 3) {
        const s = 3 / h
        t[i] = s * a * m[i]
        t[i + 1] = s * b * m[i]
      }
    }
  }

  let d = `M${pts[0].x.toFixed(1)},${pts[0].y.toFixed(1)}`
  for (let i = 0; i < n - 1; i++) {
    const step = dx[i] / 3
    const c1x = pts[i].x + step
    const c1y = pts[i].y + t[i] * step
    const c2x = pts[i + 1].x - step
    const c2y = pts[i + 1].y - t[i + 1] * step
    d += `C${c1x.toFixed(1)},${c1y.toFixed(1)} ${c2x.toFixed(1)},${c2y.toFixed(1)} ${pts[i + 1].x.toFixed(1)},${pts[i + 1].y.toFixed(1)}`
  }
  return d
}

export function AreaCurve({
  buckets,
  height = 176,
  label,
}: {
  buckets: readonly CountBucket[]
  height?: number
  label: string
}) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const gradId = useId()
  const [boxRef, rawWidth] = useWidth<HTMLDivElement>(640)
  const [hoverIdx, setHoverIdx] = useState<number | null>(null)
  const [prevLen, setPrevLen] = useState(buckets.length)
  if (prevLen !== buckets.length) {
    setPrevLen(buckets.length)
    if (hoverIdx !== null && hoverIdx >= buckets.length) setHoverIdx(null)
  }
  const width = Math.max(240, rawWidth)

  const parsed = useMemo(
    () =>
      buckets.map((b) => ({
        from: Date.parse(b.from),
        to: Date.parse(b.to),
        calls: b.calls,
        recovered: b.segments.recovered,
        notRecovered: b.segments.not_recovered,
      })),
    [buckets],
  )

  if (parsed.length === 0) return null

  const plotW = Math.max(120, width - PAD_LEFT - PAD_RIGHT)
  const plotH = Math.max(40, height - PAD_TOP - PAD_BOTTOM)
  const maxVal = Math.max(...parsed.map((b) => b.calls), 0)
  const ticks = valueTicks(Math.max(1, maxVal))
  const topVal = ticks[ticks.length - 1]
  const baseY = PAD_TOP + plotH

  const pts = parsed.map((b, i) => ({
    x: parsed.length === 1 ? PAD_LEFT + plotW / 2 : PAD_LEFT + (i / (parsed.length - 1)) * plotW,
    y: baseY - (b.calls / topVal) * plotH,
    bucket: b,
    idx: i,
  }))

  const lineD = monotonePath(pts)
  const areaD =
    pts.length > 1
      ? `${lineD}L${pts[pts.length - 1].x.toFixed(1)},${baseY.toFixed(1)}L${pts[0].x.toFixed(1)},${baseY.toFixed(1)}Z`
      : ''

  let peakRecIdx = -1
  let peakRecVal = 0
  for (let i = 0; i < parsed.length; i++) {
    if (parsed[i].recovered > peakRecVal) {
      peakRecVal = parsed[i].recovered
      peakRecIdx = i
    }
  }

  const peakX = pts[peakRecIdx]?.x ?? 0
  const peakAt = peakX > width - PEAK_ROOM ? { x: width - 4, textAnchor: 'end' as const } : peakX < PAD_LEFT + PEAK_ROOM ? { x: Math.max(PAD_LEFT + 2, peakX - 12), textAnchor: 'start' as const } : { x: peakX, textAnchor: 'middle' as const }

  const start = parsed[0].from
  const end = parsed[parsed.length - 1].to
  const stepMs = Math.max(1, parsed[0].to - parsed[0].from)
  const daySpan = spanKind(start, end) === 'day' || stepMs >= 20 * HOUR_MS
  const labelSlotW = daySpan ? 84 : 60
  const maxLabels = Math.max(2, Math.floor(plotW / labelSlotW) + 1)
  const labelStep = Math.max(1, Math.ceil((parsed.length - 1) / Math.max(1, maxLabels - 1)))
  const picked: typeof pts = []
  for (let i = 0; i < pts.length; i++) {
    const isLast = i === pts.length - 1
    if (i === 0 || isLast || i % labelStep === 0) {
      if (isLast && picked.length > 0 && pts[i].x - picked[picked.length - 1].x < labelSlotW * 0.95) {
        picked[picked.length - 1] = pts[i]
      } else {
        picked.push(pts[i])
      }
    }
  }
  const axisTicks = picked.map((p) => ({
    ...(p.x + PAD_RIGHT >= width - 0.5 ? { x: width, anchor: 'end' as const } : { x: p.x, anchor: 'middle' as const }),
    clock: !daySpan,
    text: daySpan ? fmtDate(p.bucket.from + (p.bucket.to - p.bucket.from) / 2, lang) : fmtClock(p.bucket.from),
  }))
  const activeIdx = hoverIdx !== null && hoverIdx < pts.length ? hoverIdx : null
  const active = activeIdx !== null ? pts[activeIdx] : null

  const bucketWhen = (from: number, to: number) => {
    if (daySpan || to - from >= 20 * HOUR_MS) return fmtDate(from + (to - from) / 2, lang)
    return `${fmtDate(from, lang)} ${fmtClock(from)}`
  }

  return (
    <div ref={boxRef} className="acurve" onMouseLeave={() => setHoverIdx(null)}>
      <svg className="acurve__svg" width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="group" aria-label={label}>
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" className="acurve__grad-top" />
            <stop offset="100%" className="acurve__grad-bot" />
          </linearGradient>
        </defs>
        {ticks.map((n) => {
          const yPos = baseY - (n / topVal) * plotH
          return (
            <g key={n}>
              <line className={n === 0 ? 'acurve__base' : 'acurve__grid'} x1={PAD_LEFT} x2={width - PAD_RIGHT} y1={yPos} y2={yPos} />
              <text className="acurve__y" x={PAD_LEFT - 8} y={yPos + 4} textAnchor="end">
                {fmtCompact(n, lang)}
              </text>
            </g>
          )
        })}
        {maxVal > 0 && areaD ? <path className="acurve__area" fill={`url(#${gradId})`} d={areaD} /> : null}
        {maxVal > 0 && lineD ? <path className="acurve__line" d={lineD} /> : null}
        {pts.length === 1 && pts[0].bucket.calls > 0 ? (
          <circle className="acurve__active-dot" cx={pts[0].x} cy={pts[0].y} r="3.5" />
        ) : null}
        {pts.map((p) =>
          p.bucket.recovered > 0 ? (
            <circle
              key={`rec-${p.idx}`}
              className="acurve__rec-dot"
              cx={p.x}
              cy={p.y}
              r={p.idx === hoverIdx ? 4.5 : 3.25}
            />
          ) : null,
        )}
        {peakRecIdx >= 0 && peakRecVal > 0 ? (
          <text
            className="acurve__peak"
            {...peakAt}
            y={Math.max(14, pts[peakRecIdx].y - 10)}
          >
            {t(`editorial.peak${peakPer(parsed)}`, { n: fmtInt(peakRecVal, lang) })}
          </text>
        ) : null}
        {active ? (
          <>
            <line className="acurve__cross" x1={active.x} x2={active.x} y1={PAD_TOP - 4} y2={baseY} />
            <circle className="acurve__active-dot" cx={active.x} cy={active.y} r="4" />
          </>
        ) : null}
        {axisTicks.map((tick) => (
          <text
            key={tick.x}
            className={tick.clock ? 'acurve__x mono' : 'acurve__x'}
            x={tick.x}
            y={height - 4}
            textAnchor={tick.anchor}
          >
            {tick.text}
          </text>
        ))}
        {pts.map((p) => {
          const halfSlot = pts.length > 1 ? plotW / (2 * (pts.length - 1)) : plotW / 2
          const rx = Math.max(PAD_LEFT, p.x - halfSlot)
          const rw = Math.min(width - PAD_RIGHT, p.x + halfSlot) - rx
          const whenLabel = bucketWhen(p.bucket.from, p.bucket.to)
          const callsLabel = t('chart.callsN', { count: p.bucket.calls, n: fmtInt(p.bucket.calls, lang) })
          const aria =
            p.bucket.recovered > 0
              ? `${whenLabel} ${callsLabel}, ${t('editorial.recoveredIn', { n: fmtInt(p.bucket.recovered, lang) })}`
              : `${whenLabel} ${callsLabel}`
          return (
            <rect
              key={`hit-${p.idx}`}
              className="acurve__hit"
              x={rx}
              y={PAD_TOP - 6}
              width={Math.max(6, rw)}
              height={plotH + 12}
              tabIndex={activeIdx === null ? (p.idx === 0 ? 0 : -1) : p.idx === activeIdx ? 0 : -1}
              role="button"
              aria-label={aria}
              onMouseEnter={() => setHoverIdx(p.idx)}
              onFocus={() => setHoverIdx(p.idx)}
              onBlur={() => setHoverIdx(null)}
              onKeyDown={(e) => {
                if (e.key === 'ArrowRight' && p.idx < pts.length - 1) {
                  e.preventDefault()
                  setHoverIdx(p.idx + 1)
                  const next = e.currentTarget.nextElementSibling as SVGRectElement | null
                  next?.focus()
                } else if (e.key === 'ArrowLeft' && p.idx > 0) {
                  e.preventDefault()
                  setHoverIdx(p.idx - 1)
                  const prev = e.currentTarget.previousElementSibling as SVGRectElement | null
                  prev?.focus()
                }
              }}
            />
          )
        })}
      </svg>
      {active ? (
        <div
          className="acurve__tip"
          style={{
            left: `${Math.min(Math.max(active.x, 84), width - 84)}px`,
          }}
        >
          <span className="acurve__tip-when tnum">{bucketWhen(active.bucket.from, active.bucket.to)}</span>
          <span className="acurve__tip-val tnum">{t('chart.callsN', { count: active.bucket.calls, n: fmtInt(active.bucket.calls, lang) })}</span>
          {active.bucket.recovered > 0 ? (
            <span className="acurve__tip-rec tnum">{t('editorial.recoveredIn', { n: fmtInt(active.bucket.recovered, lang) })}</span>
          ) : null}
          {active.bucket.notRecovered > 0 ? (
            <span className="acurve__tip-bad tnum">
              {t('result.not_recovered')} {fmtInt(active.bucket.notRecovered, lang)}
            </span>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
