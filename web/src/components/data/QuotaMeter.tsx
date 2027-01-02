import { CircleSlash, Wallet } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { WireAccount, WireQuota } from '../../data'
import type { MeterKind } from '../../data/views/accounts'
import { fmtDur } from '../../lib/format'
import { Na } from '../ui/page'
import { NS_DATA } from './i18n'
import { QuotaPeek } from './QuotaPeek'

export const QUOTA_WARN = 0.8

type Tone = 'warn' | 'ok' | 'stale'

export function quotaTone(used: number, stale = false): Tone {
  if (stale) return 'stale'
  if (used >= QUOTA_WARN) return 'warn'
  return 'ok'
}

export function Bar({ value, tone }: { value: number; tone: Tone }) {
  return (
    <span className={`bar bar--${tone}`} aria-hidden="true">
      {value > 0 ? <span className="bar__fill" style={{ width: `${Math.min(100, value * 100)}%` }} /> : null}
    </span>
  )
}

const shareUsed = (percent: number): string => (percent > 0 && percent < 1 ? '<1%' : `${Math.round(percent)}%`)

const NAMED: ReadonlySet<string> = new Set(['5h', 'weekly', 'monthly', 'balance'])

type NamedWindow = Pick<WireQuota['windows'][number], 'name' | 'span_seconds'>
type Words = ReturnType<typeof useTranslation>['t']

export function quotaLabel(q: NamedWindow, t: Words): string {
  if (NAMED.has(q.name)) return t(`quota.${q.name}`, { defaultValue: q.name })
  if (q.span_seconds !== null && q.span_seconds > 0) return fmtDur(q.span_seconds * 1000, t)
  if (q.name === 'interval') return t('quota.interval')
  return q.name
}

const SPAN_UNITS = [
  ['d', 86_400],
  ['h', 3_600],
  ['m', 60],
] as const

function spanMark(seconds: number): string {
  let rest = seconds
  const parts = SPAN_UNITS.map(([unit, size]) => {
    const n = Math.floor(rest / size)
    rest -= n * size
    return n > 0 ? `${n}${unit}` : ''
  })
  return parts.join('') || `${seconds}s`
}

const SHORT: Readonly<Record<string, string>> = { '5h': '5h', weekly: '7d' }

export function quotaMark(q: NamedWindow, t: Words): string {
  if (q.span_seconds !== null && q.span_seconds > 0) return spanMark(q.span_seconds)
  return SHORT[q.name] ?? t(`quota.${NAMED.has(q.name) ? q.name : 'interval'}`)
}

function QuotaLines({ windows, max, stale }: { windows: WireQuota['windows']; max: number; stale: boolean }) {
  const { t } = useTranslation()
  return (
    <span className="qlines">
      {windows.slice(0, max).map((q) => {
        const used = q.used_percent / 100
        const tone = quotaTone(used, stale)
        return (
          <span key={q.name} className={`qline qline--${tone}`}>
            <span className="qline__label">{quotaMark(q, t)}</span>
            <Bar value={used} tone={tone} />
            <span className="qline__pct">{shareUsed(q.used_percent)}</span>
          </span>
        )
      })}
    </span>
  )
}

export function BalanceLine({ amount, currency, low = false }: { amount: string; currency: string; low?: boolean }) {
  const { t } = useTranslation()
  return (
    <div className={low ? 'bline bline--low' : 'bline'}>
      <span className="bline__label">
        {low ? <Wallet size={14} strokeWidth={2} aria-hidden="true" /> : null}
        {t('quota.balance')}
      </span>
      <span className="bline__amount">
        {currency} {amount}
      </span>
    </div>
  )
}

export function MeterCell({ account, max = 2, metering }: { account: Pick<WireAccount, 'quota' | 'state'>; max?: number; metering?: MeterKind }) {
  const { t } = useTranslation(NS_DATA)
  const quota = account.quota
  const windows = metering === 'none' ? [] : (quota?.windows ?? [])
  const balances = metering === 'none' ? [] : (quota?.balances ?? [])
  if (windows.length > 0 || balances.length > 0) {
    const low = account.state === 'low_balance' || account.state === 'balance_exhausted'
    return (
      <>
        {windows.length > 0 ? (
          <QuotaPeek windows={windows}>
            <QuotaLines windows={windows} max={max} stale={account.state === 'locked'} />
          </QuotaPeek>
        ) : null}
        {balances.map((b, i) => (
          <BalanceLine key={`${b.currency}#${i}`} amount={b.total} currency={b.currency} low={low} />
        ))}
      </>
    )
  }
  if (metering === 'unknown') return <Na />
  if (metering !== undefined && metering !== 'none') return <span className="ink-2">{t('meter.unread')}</span>
  return (
    <span className="nometer">
      <CircleSlash size={14} strokeWidth={2} aria-hidden="true" />
      {t('quota.none')}
    </span>
  )
}
