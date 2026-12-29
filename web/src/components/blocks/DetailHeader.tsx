import type { ReactNode } from 'react'
import { Breadcrumb, type Crumb } from '../ui/breadcrumb'

/**
 * A detail page's head: the way back ("账号 / acct-13"),
 * the name (Sans 24, never Mono) with its state word right
 * after it and, before that, the plain marks of what it is, one or two actions on the right, and an optional line under it
 * (a call's ID with its copy button, an event link). Nothing else.
 */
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
