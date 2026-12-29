import type { ReactNode } from 'react'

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

export function splitUnit(v: string): [string, string] {
  const m = /^(.*\d)(\D*)$/.exec(v)
  return m ? [m[1], m[2]] : [v, '']
}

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

export function Na({ label }: { label?: string }) {
  return (
    <span className="na" aria-label={label}>
      —
    </span>
  )
}
