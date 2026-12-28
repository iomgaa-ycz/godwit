import { useState, type ReactNode } from 'react'
import { fmtShare } from '../../lib/format'

export interface ShareItem {
  key: string
  label: ReactNode
  mono?: boolean
  value: number
  formatted: ReactNode
}

const SEG_CLASSES = ['sharebar__seg--0', 'sharebar__seg--1', 'sharebar__seg--2', 'pat-share-stripe'] as const

export function ShareBar<T extends ShareItem = ShareItem>({
  title,
  items,
  otherLabel,
  formatValue,
  formatOther,
}: {
  title: ReactNode
  items: readonly T[]
  otherLabel: string
  formatValue: (v: number) => ReactNode
  formatOther?: (rest: readonly T[], sum: number) => ReactNode
}) {
  const [hover, setHover] = useState<string | null>(null)
  const positive = items.filter((i) => i.value > 0).sort((a, b) => b.value - a.value)
  const total = positive.reduce((s, i) => s + i.value, 0)
  if (total <= 0) return null

  const rest = positive.slice(3)
  const restSum = rest.reduce((s, i) => s + i.value, 0)
  const grouped: ShareItem[] =
    positive.length <= 4
      ? positive
      : [
          ...positive.slice(0, 3),
          {
            key: '__other__',
            label: otherLabel,
            value: restSum,
            formatted: formatOther ? formatOther(rest, restSum) : formatValue(restSum),
          },
        ]

  return (
    <div className="sharebar">
      <div className="sharebar__head">
        <span className="sharebar__title">{title}</span>
      </div>
      <div className="sharebar__track" aria-hidden="true">
        {grouped.map((item, i) => {
          const dimmed = hover !== null && hover !== item.key
          return (
            <span
              key={item.key}
              className={['sharebar__seg', SEG_CLASSES[Math.min(i, 3)], dimmed ? 'is-dim' : ''].filter(Boolean).join(' ')}
              style={{ width: `${(item.value / total) * 100}%` }}
              onMouseEnter={() => setHover(item.key)}
              onMouseLeave={() => setHover(null)}
            />
          )
        })}
      </div>
      <ul className="sharebar__legend">
        {grouped.map((item, i) => {
          const dimmed = hover !== null && hover !== item.key
          return (
            <li
              key={item.key}
              className={dimmed ? 'sharebar__item is-dim' : 'sharebar__item'}
              onMouseEnter={() => setHover(item.key)}
              onMouseLeave={() => setHover(null)}
            >
              <span className={['sharebar__swatch', SEG_CLASSES[Math.min(i, 3)]].join(' ')} aria-hidden="true" />
              <span className={item.mono ? 'sharebar__name mono' : 'sharebar__name'}>{item.label}</span>
              <span className="sharebar__val tnum">{item.formatted}</span>
              <span className="sharebar__pct tnum">{fmtShare(item.value / total)}</span>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
