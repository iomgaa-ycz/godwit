import type { ReactNode } from 'react'

/**
 * Page title row used by every page except the overview: heading-24 title,
 * one line of copy, optional back link above. `actions` sit on the right,
 * top-aligned with the title (on a phone they wrap under the copy). `meta`
 * (the page's AttentionBar, or a line of facts) gets its own full-width line
 * below title and copy, so it never shares a line with the actions.
 */
export function PageHeader({ title, sub, actions, back, meta }: { title: ReactNode; sub?: ReactNode; actions?: ReactNode; back?: ReactNode; meta?: ReactNode }) {
  return (
    <header className="page-head">
      {back ? <div className="page-head__back">{back}</div> : null}
      <div className="page-head__row">
        <div className="page-head__text">
          <h1 className="page-head__title">{title}</h1>
          {sub ? <p className="page-head__sub">{sub}</p> : null}
        </div>
        {actions ? <div className="page-head__actions">{actions}</div> : null}
      </div>
      {meta ? <div className="page-head__meta">{meta}</div> : null}
    </header>
  )
}

/** Label/value pairs in a two-column grid (detail pages, config views). */
export function DescList({ items, columns = 2 }: { items: { label: ReactNode; value: ReactNode; mono?: boolean; wide?: boolean }[]; columns?: 1 | 2 | 3 | 4 }) {
  return (
    <dl className={`desc desc--${columns}`}>
      {items.map((it, i) => (
        <div key={i} className={it.wide ? 'desc__item is-wide' : 'desc__item'}>
          <dt>{it.label}</dt>
          <dd>{it.mono ? <span className="mono">{it.value}</span> : it.value}</dd>
        </div>
      ))}
    </dl>
  )
}

/**
 * Split a formatted key number into figure and trailing unit: "99.43%" →
 * ["99.43", "%"], "5.86亿" → ["5.86", "亿"], "1.5 s" → ["1.5", " s"].
 * Leading currency stays with the figure ("¥132.61").
 */
export function splitUnit(v: string): [string, string] {
  const m = /^(.*\d)(\D*)$/.exec(v)
  return m ? [m[1], m[2]] : [v, '']
}

/**
 * A key number: Geist Sans 24/32/500 with
 * proportional figures; a trailing unit or CJK magnitude drops to 14px L2.
 * Pass `unit` explicitly, or a string whose trailing unit is split off.
 */
export function KeyNum({ value, unit, className }: { value: ReactNode; unit?: ReactNode; className?: string }) {
  let figure = value
  let tail = unit
  if (typeof value === 'string' && unit === undefined) [figure, tail] = splitUnit(value)
  return (
    <span className={['num-key', className ?? ''].filter(Boolean).join(' ')}>
      {figure}
      {tail ? <span className="num-key__unit">{tail}</span> : null}
    </span>
  )
}

/** Unknown or not applicable: an em dash in L3, never "N/A" or blank. */
export function Na({ label }: { label?: string }) {
  return (
    <span className="na" aria-label={label}>
      —
    </span>
  )
}
