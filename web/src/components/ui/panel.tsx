import type { ReactNode } from 'react'

/** The one container: surface, 6px radius, one hairline, optional header row. `flush` lets a table run to the edges. */
export function Panel({
  title,
  sub,
  actions,
  children,
  className,
  id,
  flush,
}: {
  title?: ReactNode
  sub?: ReactNode
  actions?: ReactNode
  children: ReactNode
  className?: string
  id?: string
  flush?: boolean
}) {
  const headingId = id ? `${id}-title` : undefined
  return (
    <section className={['panel', className ?? ''].join(' ')} id={id} aria-labelledby={title ? headingId : undefined}>
      {title || actions ? (
        <header className={sub && actions ? 'panel__head panel__head--two' : 'panel__head'}>
          <div className="panel__title">
            {title ? <h2 id={headingId}>{title}</h2> : null}
            {sub ? <span className="panel__sub">{sub}</span> : null}
          </div>
          {actions ? <div className="panel__actions">{actions}</div> : null}
        </header>
      ) : null}
      <div className={flush ? 'panel__body panel__body--flush' : 'panel__body'}>{children}</div>
    </section>
  )
}

/** Geist Skeleton: gray-100 block with a gray-200 shimmer, radius 5. */
export function Skeleton({ h = 16, w = '100%', className }: { h?: number; w?: number | string; className?: string }) {
  return <span className={['skeleton', className ?? ''].join(' ')} style={{ height: h, width: w }} aria-hidden="true" />
}

/** Empty state: icon tile, title, one teaching sentence, optional action. */
export function EmptyState({ icon, title, body, action }: { icon?: ReactNode; title: ReactNode; body?: ReactNode; action?: ReactNode }) {
  return (
    <div className="empty">
      {icon ? <span className="empty__icon">{icon}</span> : null}
      <p className="empty__title">{title}</p>
      {body ? <p className="empty__body">{body}</p> : null}
      {action}
    </div>
  )
}
