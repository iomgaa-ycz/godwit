// How the page of a call says a time and a span of time: "298 ms", "4.2 秒",
// "48.3 秒", "7 分 40 秒", whole minutes as "2 分钟" (never a bare "2 分"). In
// English the unit stands right at its figure, as on a chart: "7m 40s".

import { useTranslation } from 'react-i18next'
import { fmtClock, fmtDate, fmtLatency, fmtWaitParts } from '../../lib/format'
import { NS } from './i18n'
import type { Span } from './steps'

export function spanText(ms: number, lang: string): string {
  return tight(ms > 0 && ms < 1000 ? fmtLatency(ms) : fmtWaitParts(ms, lang, { tenths: true }), lang)
}

/** An English span with its units set close: "1 h 5 min" as "1h 5m". */
export const tight = (text: string, lang: string): string => (lang.startsWith('zh') ? text : text.replace(/ (?:(h|s|ms)|min)\b/g, (_, unit: string | undefined) => unit ?? 'm'))

/** A clock time to the second, with its date when that is not the day of `start`. */
export function clockOf(at: number, start: number, lang: string): string {
  const clock = fmtClock(at, true)
  return new Date(at).toDateString() === new Date(start).toDateString() ? clock : `${fmtDate(at, lang, 'date')} ${clock}`
}

export const clockMs = (at: number): string => `${fmtClock(at, true)}.${String(new Date(at).getMilliseconds()).padStart(3, '0')}`

/** How long a stretch took. One bounded only by the step after it says "at most", and never less than the millisecond the record's times are cut to. */
export function useLength(): (s: Span | null) => string {
  const { t, i18n } = useTranslation(NS)
  return (s) => {
    if (s === null) return ''
    const ms = s.to - s.from
    return s.exact ? spanText(ms, i18n.language) : t('tl.atMost', { dur: spanText(Math.max(1, ms), i18n.language) })
  }
}
