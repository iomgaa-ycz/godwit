import type { CSSProperties, ReactNode } from 'react'
import type { AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { NumLink } from '../ui/num-link'
import { KeyNum } from '../ui/page'
import { Term, type TermKey } from '../ui/term'

export interface SummaryItem {
  label: ReactNode
  term?: TermKey
  value: ReactNode
  link?: AppLink
  tip?: ReactNode
  mono?: boolean
  tone?: 'bad'
  sub?: ReactNode
  divided?: boolean
  wide?: boolean | 'narrow'
}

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
