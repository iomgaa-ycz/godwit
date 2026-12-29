import { CircleSlash, Wallet } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { snapshotNow, type WireAccount, type WireQuota } from '../../data'
import type { MeterKind } from '../../data/views/accounts'
import { fmtAhead, fmtDur } from '../../lib/format'
import { Na } from '../ui/page'
import { NS_DATA } from './i18n'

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

export function quotaLabel(q: Pick<WireQuota['windows'][number], 'name' | 'span_seconds'>, t: ReturnType<typeof useTranslation>['t']): string {
  if (NAMED.has(q.name)) return t(`quota.${q.name}`, { defaultValue: q.name })
  if (q.span_seconds !== null && q.span_seconds > 0) return fmtDur(q.span_seconds * 1000, t)
  if (q.name === 'interval') return t('quota.interval')
  return q.name
}

export function QuotaLines({ windows, max = 2, stale = false }: { windows: WireQuota['windows']; max?: number; stale?: boolean }) {
  const { t, i18n } = useTranslation()
  return (
    <div className="qlines">
      {windows.slice(0, max).map((q) => {
        const used = q.used_percent / 100
        const tone = quotaTone(used, stale)
        return (
          <div key={q.name} className={`qline qline--${tone}`}>
            <span className="qline__label">{quotaLabel(q, t)}</span>
            <Bar value={used} tone={tone} />
            <span className="qline__pct">{shareUsed(q.used_percent)}</span>
            <span className="qline__reset">{q.resets_at === null ? null : t('quota.resets', { time: fmtAhead(Date.parse(q.resets_at), snapshotNow(), i18n.language) })}</span>
          </div>
        )
      })}
    </div>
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
        {windows.length > 0 ? <QuotaLines windows={windows} max={max} stale={account.state === 'locked'} /> : null}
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
