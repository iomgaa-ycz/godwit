import { useNavigate, useRouterState } from '@tanstack/react-router'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { fmtClock, fmtDay } from '../../lib/format'
import { DEFAULT_PERIOD, snapshotNow, type Period } from '../../data'
import { Button } from './button'
import { Segmented } from './segmented'

const num = (v: unknown): number | undefined => {
  const n = typeof v === 'number' ? v : typeof v === 'string' && v !== '' ? Number(v) : NaN
  return Number.isFinite(n) ? n : undefined
}

/** The window the current page counts over: `from`/`to` when set, else `period` (default 7 days). */
export function usePeriod(): { period: Period; from?: number; to?: number } {
  const search = useRouterState({ select: (s) => s.location.search as Record<string, unknown> })
  const period: Period = search.period === '24h' || search.period === '7d' ? search.period : DEFAULT_PERIOD
  const from = num(search.from)
  const to = num(search.to)
  return from != null && to != null && to > from ? { period, from, to } : { period }
}

/**
 * The window switch for the page-header actions (project detail) and the
 * calls filter bar: 过去 24 小时 / 过去 7 天. When a chart or an event
 * narrowed the window to a span, it shows the span with "清除时段" instead.
 * Writes `period` to the URL, so links built in lib/links.ts carry it.
 */
export function PeriodSwitch() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const w = usePeriod()
  const go = (patch: Record<string, unknown>) =>
    void navigate({ to: '.', search: (prev: Record<string, unknown>) => ({ ...prev, page: undefined, ...patch }) } as unknown as Parameters<typeof navigate>[0])
  if (w.from != null && w.to != null) {
    return (
      <span className="period period--span" role="group" aria-label={t('period.label')}>
        <span className="period__span">
          {fmtDay(w.from, snapshotNow(), i18n.language)} <span className="mono">{fmtClock(w.from)}</span>–<span className="mono">{fmtClock(w.to)}</span>
        </span>
        <Button variant="secondary" size="sm" onClick={() => go({ from: undefined, to: undefined })}>
          <X size={14} strokeWidth={2} aria-hidden="true" />
          {t('period.clear')}
        </Button>
      </span>
    )
  }
  return (
    <Segmented<Period>
      label={t('period.label')}
      value={w.period}
      onChange={(period) => go({ period: period === DEFAULT_PERIOD ? undefined : period, from: undefined, to: undefined })}
      options={[
        { value: '24h', label: t('period.24h') },
        { value: '7d', label: t('period.7d') },
      ]}
    />
  )
}
