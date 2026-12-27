import type { ReactNode } from 'react'
import { Panel } from '../ui/panel'

/**
 * The one-sentence empty state: "过去 24 小时没有没救回来的
 * 调用". L2, no icon; inside a panel it takes the panel's padding. Never an
 * empty chart. A new object adds its next step as `action`. `framed` brings
 * the panel along, for a line that is all a page or a block has to say: on the
 * bare page the words would stand alone. `late` is for a wait that is mostly
 * over before its words are read.
 */
export function EmptyLine({ children, action, framed, late }: { children: ReactNode; action?: ReactNode; framed?: boolean; late?: boolean }) {
  const line = (
    <p className={late ? 'empty-line late' : 'empty-line'}>
      {children}
      {action ? <span className="empty-line__action">{action}</span> : null}
    </p>
  )
  return framed ? <Panel flush>{line}</Panel> : line
}
