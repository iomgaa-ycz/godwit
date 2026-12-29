import type { ReactNode } from 'react'
import { Panel } from '../ui/panel'

export function EmptyLine({ children, action, framed, late }: { children: ReactNode; action?: ReactNode; framed?: boolean; late?: boolean }) {
  const line = (
    <p className={late ? 'empty-line late' : 'empty-line'}>
      {children}
      {action ? <span className="empty-line__action">{action}</span> : null}
    </p>
  )
  return framed ? <Panel flush>{line}</Panel> : line
}
