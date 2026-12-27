// The geometry of the charts, apart from their drawing: where the value lines
// sit, how wide a bar is, what the time axis says, how a small line runs.

import { fmtClock, fmtDate } from './format'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

/**
 * The value axis: 0 and two or three even steps that reach the tallest bar. A
 * step is 1, 2, 2.5, 4 or 5 × 10ⁿ; up to three calls get a line each.
 */
export function valueTicks(max: number): number[] {
  if (max <= 3) return Array.from({ length: Math.max(1, Math.ceil(max)) + 1 }, (_, i) => i)
  const unit = 10 ** Math.floor(Math.log10(max / 3))
  const steps = [1, 2, 2.5, 4, 5, 10].map((m) => m * unit).filter(Number.isInteger)
  const reach = [3, 2].flatMap((lines) => steps.filter((step) => step * lines >= max).map((step) => ({ step, lines })))
  const { step, lines } = reach.reduce((best, next) => (next.step * next.lines < best.step * best.lines ? next : best))
  return Array.from({ length: lines + 1 }, (_, i) => i * step)
}

/** How wide a bar is: a few buckets keep slim bars with air around them, many fill their slots but for a hairline. */
export function barWidth(slot: number, buckets: number): number {
  if (buckets <= 10) return Math.max(2, Math.min(36, Math.floor(slot * 0.42)))
  if (buckets <= 32) return Math.max(2, Math.min(18, Math.floor(slot * 0.56)))
  return Math.max(Math.min(3, slot), Math.floor(slot - 2))
}

export interface AxisLabel {
  /** Pixels from the left of the plot, where the label is centred. */
  x: number
  text: string
  /** A clock time (Mono); a date has a weekday in it and is Sans. */
  clock: boolean
}

/** The room "12/18 周五", "12/18" and "23:30" take with the air around them. */
const DAY_NAME = 76
const DATE = 44
const CLOCK = 48
const STRIDES = [MINUTE, 5 * MINUTE, 10 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, DAY, 2 * DAY, 7 * DAY]

/**
 * What stands under `count` equal buckets of `step` milliseconds from `from`.
 *
 * Buckets of a day or more are cut at midnight UTC, which is 08:00 in Shanghai,
 * so each is named by the local day most of it falls on: the one twelve hours
 * after it starts. Where a name is wider than its bucket only every second or
 * third has one, counted back from the newest, never the weekday alone, which a
 * week and a day has twice. A name goes at most 8 pixels past the plot.
 * Shorter buckets get clock times on round local hours, a whole number of
 * buckets apart, the new day's name in place of 00:00 (its weekday alone where
 * the date has no room), at most nine of them. Where none falls inside, as in a
 * ledger one bucket old, the first bucket is named by its start. A span that
 * cannot be read has no labels.
 */
export function timeAxis(from: number, step: number, count: number, width: number, lang: string): AxisLabel[] {
  const span = count * step
  if (!(Number.isFinite(from) && Number.isFinite(span) && span > 0 && width > 0)) return []
  const slot = width / count
  if (step >= DAY) {
    const whole = step === DAY && (count <= 10 || slot >= DAY_NAME)
    const every = Math.ceil((whole ? DAY_NAME : DATE) / slot)
    const most = width + 8 - (whole ? 30 : 16)
    return Array.from({ length: count }, (_, i) => i)
      .filter((i) => (count - 1 - i) % every === 0)
      .map((i) => ({ x: Math.min((i + 0.5) * slot, most), text: fmtDate(from + i * step + 12 * HOUR, lang, whole ? 'both' : 'date'), clock: false }))
  }
  const stride = STRIDES.find((s) => s % step === 0 && s >= span / 9 && (s / span) * width >= CLOCK) ?? 7 * DAY
  const room = (stride / span) * width
  const first = new Date(from)
  const out: AxisLabel[] = []
  for (let k = 0; ; k++) {
    const at = new Date(first.getFullYear(), first.getMonth(), first.getDate(), 0, (k * stride) / MINUTE).getTime()
    if (!(at < from + span)) break
    const x = ((at - from) / span) * width
    const midnight = new Date(at).getHours() === 0 && new Date(at).getMinutes() === 0
    const names = midnight ? [...(room >= 80 ? [fmtDate(at, lang)] : []), fmtDate(at, lang, 'day')] : [fmtClock(at)]
    const text = names.find((name) => x >= name.length * 4 && x <= width - name.length * 4)
    if (text !== undefined) out.push({ x, text, clock: !midnight })
  }
  return out.length > 0 ? out : [{ x: slot / 2, text: fmtClock(from), clock: true }]
}

/** A smooth line through evenly spaced heights that never rises above or dips below them (monotone cubic, Fritsch and Carlson), as an SVG path. */
export function smoothPath(ys: readonly number[], left: number, step: number): string {
  if (ys.length === 0) return ''
  const slopes = ys.slice(1).map((y, i) => (y - ys[i]) / step)
  const last = slopes.length - 1
  const inner = (i: number) => (Math.sign(slopes[i - 1]) + Math.sign(slopes[i])) * Math.min(Math.abs(slopes[i - 1]), Math.abs(slopes[i]), Math.abs(slopes[i - 1] + slopes[i]) / 4)
  const tangent = (i: number): number => {
    if (last <= 0) return slopes[0] ?? 0
    if (i === 0) return (3 * slopes[0] - inner(1)) / 2
    if (i === ys.length - 1) return (3 * slopes[last] - inner(last)) / 2
    return inner(i)
  }
  const n = (v: number) => String(Math.round(v * 100) / 100)
  let d = `M${n(left)},${n(ys[0])}`
  for (let i = 1; i < ys.length; i++) {
    const x = left + i * step
    d += `C${n(x - (2 * step) / 3)},${n(ys[i - 1] + (tangent(i - 1) * step) / 3)} ${n(x - step / 3)},${n(ys[i] - (tangent(i) * step) / 3)} ${n(x)},${n(ys[i])}`
  }
  return d
}
