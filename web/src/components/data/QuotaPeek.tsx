import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { snapshotNow, type WireQuota } from '../../data'
import { fmtDayTime } from '../../lib/format'
import { FigurePeek } from '../ui/figure'
import { quotaLabel } from './QuotaMeter'

type QuotaWindow = WireQuota['windows'][number]

const isSpan = ({ name, span_seconds: span }: QuotaWindow): boolean => name !== 'balance' && (name !== 'interval' || (span ?? 0) > 0)

function sharesOf(used: number): { used: string; left: string } {
  if (used > 0 && used < 1) return { used: '<1%', left: '>99%' }
  if (used > 99 && used < 100) return { used: '>99%', left: '<1%' }
  const whole = Math.round(used)
  return { used: `${whole}%`, left: `${Math.max(0, 100 - whole)}%` }
}

export function QuotaPeek({ windows, children }: { windows: readonly QuotaWindow[]; children: ReactNode }) {
  const { t, i18n } = useTranslation()
  if (windows.length === 0) return <>{children}</>
  const rows = windows.flatMap((q) => {
    const label = quotaLabel(q, t)
    return [
      { name: isSpan(q) ? t('quota.window', { name: label }) : label, value: t('quota.usedLeft', sharesOf(q.used_percent)) },
      ...(q.resets_at === null ? [] : [{ name: t('quota.resetsAt'), value: fmtDayTime(Date.parse(q.resets_at), snapshotNow(), i18n.language) }]),
    ]
  })
  return (
    <FigurePeek title={t('quota.title')} rows={rows}>
      {children}
    </FigurePeek>
  )
}
