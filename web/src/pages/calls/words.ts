import { useTranslation } from 'react-i18next'
import { fmtClock, fmtDate, fmtLatency, fmtWaitParts } from '../../lib/format'
import { NS } from './i18n'
import type { Span } from './steps'

export function spanText(ms: number, lang: string): string {
  return tight(ms > 0 && ms < 1000 ? fmtLatency(ms) : fmtWaitParts(ms, lang, { tenths: true }), lang)
}

export const tight = (text: string, lang: string): string => (lang.startsWith('zh') ? text : text.replace(/ (?:(h|s|ms)|min)\b/g, (_, unit: string | undefined) => unit ?? 'm'))

export function clockOf(at: number, start: number, lang: string): string {
  const clock = fmtClock(at, true)
  return new Date(at).toDateString() === new Date(start).toDateString() ? clock : `${fmtDate(at, lang, 'date')} ${clock}`
}

export const clockMs = (at: number): string => `${fmtClock(at, true)}.${String(new Date(at).getMilliseconds()).padStart(3, '0')}`

export function useLength(): (s: Span | null) => string {
  const { t, i18n } = useTranslation(NS)
  return (s) => {
    if (s === null) return ''
    const ms = s.to - s.from
    return s.exact ? spanText(ms, i18n.language) : t('tl.atMost', { dur: spanText(Math.max(1, ms), i18n.language) })
  }
}
