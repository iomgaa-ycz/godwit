import type { TFunction } from 'i18next'
export type Currency = 'CNY' | 'USD'

const nf = new Map<string, Intl.NumberFormat>()
function numberFormat(lang: string, opts: Intl.NumberFormatOptions): Intl.NumberFormat {
  const key = lang + JSON.stringify(opts)
  let f = nf.get(key)
  if (!f) {
    f = new Intl.NumberFormat(lang, opts)
    nf.set(key, f)
  }
  return f
}

export function fmtInt(n: number, lang: string): string {
  return numberFormat(lang, { maximumFractionDigits: 0 }).format(Math.round(n))
}

export function fmtCompact(n: number, lang: string): string {
  if (!lang.startsWith('zh')) return numberFormat(lang, { notation: 'compact', maximumFractionDigits: 1 }).format(n)
  const abs = Math.abs(n)
  if (abs >= 1e8) return `${numberFormat(lang, { maximumFractionDigits: 2 }).format(n / 1e8)} 亿`
  if (abs >= 1e5) return `${numberFormat(lang, { maximumFractionDigits: 0 }).format(n / 1e4)} 万`
  if (abs >= 1e4) return `${numberFormat(lang, { maximumFractionDigits: 1 }).format(n / 1e4)} 万`
  return numberFormat(lang, { maximumFractionDigits: 0 }).format(n)
}

export function fmtPct(x: number, digits = 1): string {
  return `${(x * 100).toFixed(digits)}%`
}

export function fmtMoney(v: number, currency: Currency, lang = 'zh-CN'): string {
  const sym = currency === 'USD' ? '$' : '¥'
  return sym + numberFormat(lang, { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(v)
}

function pad(n: number): string {
  return n < 10 ? `0${n}` : String(n)
}

export function fmtClock(t: number, seconds = false): string {
  const d = new Date(t)
  const base = `${pad(d.getHours())}:${pad(d.getMinutes())}`
  return seconds ? `${base}:${pad(d.getSeconds())}` : base
}

export function fmtDur(ms: number, t: TFunction, precise = false): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return t('dur.s', { n: s })
  const m = Math.floor(s / 60)
  if (m < 60) {
    const rs = s % 60
    return precise && m < 10 && rs > 0 ? t('dur.ms', { m, s: rs }) : t('dur.m', { n: m })
  }
  const h = Math.floor(m / 60)
  if (h < 24) {
    const rm = m % 60
    return rm ? t('dur.hm', { h, m: rm }) : t('dur.h', { n: h })
  }
  const d = Math.floor(h / 24)
  const rh = h % 24
  return rh ? t('dur.dh', { d, h: rh }) : t('dur.d', { n: d })
}

export function fmtCountdown(ms: number, t: TFunction): string {
  const s = Math.max(0, Math.round(ms / 1000))
  const m = Math.floor(s / 60)
  const h = Math.floor(m / 60)
  if (m < 1) return t('left.s', { s })
  if (h < 1) return t('left.ms', { m, s: s % 60 })
  return h < 24 ? t('left.hm', { h, m: m % 60 }) : t('left.dh', { d: Math.floor(h / 24), h: h % 24 })
}

export function fmtLatency(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 10_000) return `${(ms / 1000).toFixed(1)} s`
  return `${Math.round(ms / 1000)} s`
}

function sameDay(a: Date, b: Date): boolean {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
}

export function fmtWhen(t: number, now: number, lang: string, seconds = false): string {
  const d = new Date(t)
  const n = new Date(now)
  const time = fmtClock(t, seconds)
  if (sameDay(d, n)) return time
  const y = new Date(now)
  y.setDate(y.getDate() - 1)
  if (sameDay(d, y)) return lang.startsWith('zh') ? `昨天 ${time}` : `yesterday ${time}`
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${time}`
}

export function fmtList(items: string[], lang: string): string {
  return fmtListParts(items, lang)
    .map((p) => p.value)
    .join('')
}

export function fmtListParts(items: string[], lang: string): { type: 'element' | 'literal'; value: string }[] {
  if (lang.startsWith('zh')) return items.flatMap((x, i) => (i ? [{ type: 'literal' as const, value: '、' }, { type: 'element' as const, value: x }] : [{ type: 'element' as const, value: x }]))
  return new Intl.ListFormat('en', { style: 'long', type: 'conjunction' }).formatToParts(items).map((p) => ({ type: p.type, value: p.value }))
}

export function fmtHours(seconds: number, lang: string): string {
  if (seconds > 0 && seconds < 360) return fmtWaitParts(seconds * 1000, lang)
  const v = numberFormat(lang, { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(Math.round((seconds / 3600) * 10) / 10)
  return lang.startsWith('zh') ? `${v} 小时` : `${v} h`
}

export function waitParts(ms: number): { h: number; m: number; s: number } {
  const total = Math.max(0, Math.round(ms / 1000))
  return { h: Math.floor(total / 3600), m: Math.floor((total % 3600) / 60), s: total % 60 }
}

export function fmtWaitParts(ms: number, lang: string, opts: { seconds?: boolean; tenths?: boolean } = {}): string {
  const zh = lang.startsWith('zh')
  const u = zh ? { h: ' 小时', m: ' 分', s: ' 秒' } : { h: ' h', m: ' min', s: ' s' }
  if (ms > 0 && ms < 100) return `<0.1${u.s}`
  if (ms < (opts.tenths ? 59_950 : 10_000)) {
    const v = Math.round(ms / 100) / 10
    return `${Number.isInteger(v) ? v : v.toFixed(1)}${u.s}`
  }
  const { h, m, s } = waitParts(ms)
  if (h) return [`${h}${u.h}`, m ? `${m}${u.m}` : '', opts.seconds && s ? `${s}${u.s}` : ''].filter(Boolean).join(' ')
  if (m) return s ? `${m}${u.m} ${s}${u.s}` : zh ? `${m} 分钟` : `${m}${u.m}`
  return `${s}${u.s}`
}

export function fmtBrief(ms: number): string {
  const inUnits = (one: number) => (ms / one < 9.95 ? Math.round((ms / one) * 10) / 10 : Math.round(ms / one))
  if (Math.round(ms) < 1000) return `${Math.round(ms)}ms`
  if (inUnits(1e3) < 60) return `${inUnits(1e3)}s`
  if (inUnits(60e3) < 60) return `${inUnits(60e3)}m`
  return `${inUnits(3600e3)}h`
}

const ZH_DAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const EN_DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']

export function fmtDayTime(t: number, now: number, lang: string, seconds = false): string {
  const d = new Date(t)
  const n = new Date(now)
  const zh = lang.startsWith('zh')
  const time = fmtClock(t, seconds)
  if (sameDay(d, n)) return `${zh ? '今天' : 'Today'} ${time}`
  const days = Math.round((new Date(n.getFullYear(), n.getMonth(), n.getDate()).getTime() - new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()) / 86_400_000)
  if (days > 0 && days < 7) return `${(zh ? ZH_DAYS : EN_DAYS)[d.getDay()]} ${time}`
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${time}`
}

export function fmtAhead(t: number, now: number, lang: string): string {
  const d = new Date(t)
  if (sameDay(d, new Date(now))) return fmtClock(t)
  return t - now < 6 * 86_400_000 ? `${fmtDate(t, lang, 'day')} ${fmtClock(t)}` : fmtDate(t, lang, 'date')
}

export function fmtDate(t: number, lang: string, part: 'both' | 'date' | 'day' = 'both'): string {
  const d = new Date(t)
  const zh = lang.startsWith('zh')
  const date = `${d.getMonth() + 1}/${d.getDate()}`
  const day = (zh ? ZH_DAYS : EN_DAYS)[d.getDay()]
  if (part !== 'both') return part === 'date' ? date : day
  return zh ? `${date} ${day}` : `${day} ${date}`
}

export function spanKind(from: number, to: number): 'day' | 'hours' | 'days' {
  if (!sameDay(new Date(from), new Date(to - 1))) return 'days'
  return fmtClock(from) === '00:00' && fmtClock(to) === '00:00' ? 'day' : 'hours'
}

export function fmtSpan(from: number, to: number, lang: string): string {
  const kind = spanKind(from, to)
  if (kind === 'day') return fmtDate(from, lang)
  const start = `${fmtDate(from, lang)} ${fmtClock(from)}`
  return kind === 'hours' ? `${start}–${fmtClock(to)}` : `${start} – ${fmtDate(to, lang)} ${fmtClock(to)}`
}

export function fmtDay(t: number, now: number, lang: string, inText = false): string {
  const s = fmtDayTime(t, now, lang)
  const day = s.slice(0, s.lastIndexOf(' '))
  return inText && day === 'Today' ? 'today' : day
}

export function fmtTokens(n: number, lang: string, tight = false): string {
  if (Math.abs(n) < 1e4) return fmtInt(n, lang)
  if (!lang.startsWith('zh')) return fmtCompact(n, lang)
  const big = Math.abs(n) >= 1e8
  const digits = big ? 2 : Math.abs(n) < 1e7 ? 1 : 0
  return `${numberFormat(lang, { maximumFractionDigits: digits }).format(n / (big ? 1e8 : 1e4))}${tight ? '' : ' '}${big ? '亿' : '万'}`
}

export function fmtShare(x: number): string {
  if (x === 0 || x === 1) return `${x * 100}%`
  if (x > 0 && x < 0.0001) return '<0.01%'
  if (x > 0.999 && x < 1) return '>99.9%'
  return `${(x * 100).toFixed(x < 0.01 ? 2 : 1)}%`
}

export function fmtWhole(iso: string): string {
  const d = new Date(iso)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`
}
