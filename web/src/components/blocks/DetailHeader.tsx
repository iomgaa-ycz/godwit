import type { ReactNode } from 'react'
import { Breadcrumb, type Crumb } from '../ui/breadcrumb'

export function DetailHeader({ crumbs, title, marks, state, actions, meta }: { crumbs: Crumb[]; title: ReactNode; marks?: ReactNode; state?: ReactNode; actions?: ReactNode; meta?: ReactNode }) {
  return (
    <header className="dhead">
      <Breadcrumb items={crumbs} />
      <div className="dhead__row">
        <div className="dhead__name">
          <h1 className="dhead__title">{title}</h1>
          {marks}
          {state ? <span className="dhead__state">{state}</span> : null}
        </div>
        {actions ? <div className="dhead__actions">{actions}</div> : null}
      </div>
      {meta ? <div className="dhead__meta">{meta}</div> : null}
    </header>
  )
}
