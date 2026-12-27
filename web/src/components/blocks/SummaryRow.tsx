import type { CSSProperties, ReactNode } from 'react'
import type { AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { NumLink } from '../ui/num-link'
import { KeyNum } from '../ui/page'
import { Term, type TermKey } from '../ui/term'

export interface SummaryItem {
  label: ReactNode
  /** A Term key makes the label carry its definition on hover (once per view). */
  term?: TermKey
  value: ReactNode
  /** The value opens this (a count opens its calls). It keeps its ink. */
  link?: AppLink
  /** What the click shows: "swe-eval 过去 7 天没救回来的 81 个调用". */
  tip?: ReactNode
  /** An identifier or a clock time: Mono, but a name with more than ASCII in it is Sans. */
  mono?: boolean
  /** Paint the value red-900 (a non-zero 没救回来). */
  tone?: 'bad'
  /** One small L2 line under the value ("挡下 1,648 次失败" under 救回). */
  sub?: ReactNode
  /** A stronger line before it: the cells after it count something else (now, then the window). */
  divided?: boolean
  /** It takes a whole row (what a call used, part by part); `narrow`: only where the grid has two columns on a phone. */
  wide?: boolean | 'narrow'
}

/**
 * A framed grid of facts: equal cells with hairlines between them, so no cell
 * ever wraps alone onto a second line. `size="num"` sets the values as key
 * numbers in one row (project detail: six counts) and, once one cell has a
 * line under its value, keeps that line in every cell, so the figures share one
 * baseline; `size="kv"`
 * sets 14 px values in `columns` columns (account detail: 4 × 2). Medium
 * screens take three columns (four figures keep their row; two for `kv`),
 * narrow ones two.
 * A string value with a trailing unit splits it off ("4.57亿" → 4.57 + 亿).
 */
export function SummaryRow({ items, size = 'kv', columns }: { items: SummaryItem[]; size?: 'num' | 'kv'; columns?: number }) {
  const lined = size === 'num' && items.some((it) => it.sub)
  const n = columns ?? items.length
  const medium = size === 'kv' ? Math.min(n, 2) : n === 4 ? 4 : Math.min(n, 3)
  return (
    <dl className={`summary summary--${size}`} style={{ '--n': n, '--medium': medium } as CSSProperties}>
      {items.map((it, i) => {
        const value = size === 'num' && typeof it.value === 'string' ? <KeyNum value={it.value} /> : it.mono ? <span className={typeof it.value === 'string' ? monoClass(it.value) : 'mono'}>{it.value}</span> : it.value
        const cls = it.tone === 'bad' ? 'summary__value tone-bad' : 'summary__value'
        return (
          <div key={i} className={['summary__item', it.divided ? 'is-divided' : '', it.wide === 'narrow' ? 'is-wide-narrow' : it.wide ? 'is-wide' : ''].filter(Boolean).join(' ')}>
            <dt className="summary__label">{it.term ? <Term k={it.term}>{it.label}</Term> : it.label}</dt>
            <dd className={cls}>
              {it.link ? (
                <NumLink to={it.link} tip={it.tip}>
                  {value}
                </NumLink>
              ) : (
                value
              )}
              {it.sub || lined ? <span className="summary__sub">{it.sub}</span> : null}
            </dd>
          </div>
        )
      })}
    </dl>
  )
}
