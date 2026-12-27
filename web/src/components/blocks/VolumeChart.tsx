import { useState, type ReactNode } from 'react'
import { readLocal, writeLocal } from '../../lib/store'
import type { CallsWindow, StatsBucket } from '../../data'
import { OutcomeBars, OutcomeLegend } from '../data/charts'
import { FoldButton } from '../ui/fold'
import { Panel } from '../ui/panel'

/**
 * The collapsible volume chart (the log pages of Vercel,
 * Langfuse, Bifrost): calls per bucket coloured by result, and how many of each
 * bucket were not recovered. The head keeps the title, the legend and the
 * toggle, so a collapsed chart is one line. The choice is remembered per `id`
 * in this browser. With no calls it is not drawn: say so in one line instead
 * (`empty`).
 */
export function VolumeChart({
  id,
  title,
  buckets,
  window,
  onSelect,
  height,
  lane,
  collapsible = true,
  empty,
  aside,
  note,
}: {
  id: string
  title: ReactNode
  buckets: StatsBucket[]
  /** The span the numbers cover: an edge bucket partly outside it says so. */
  window?: Pick<CallsWindow, 'from' | 'to'>
  onSelect?: (from: number, to: number) => void
  height?: number
  /** False where the list shows another result only: no lane of losses, there are none. */
  lane?: boolean
  collapsible?: boolean
  /** One sentence when every bucket is empty. */
  empty?: ReactNode
  aside?: ReactNode
  /** One faint line inside the chart ("周五 18:30 开始"). */
  note?: ReactNode
}) {
  const key = `godwit.chart.${id}`
  const [open, setOpen] = useState(() => !collapsible || readLocal(key) !== '0')
  const hasCalls = buckets.some((b) => b.calls > 0)
  const toggle = () => {
    writeLocal(key, open ? '0' : null)
    setOpen(!open)
  }
  return (
    <Panel
      className={open ? 'vchart' : 'vchart is-collapsed'}
      title={title}
      sub={hasCalls && open ? <OutcomeLegend buckets={buckets} /> : undefined}
      actions={
        <>
          {aside}
          {collapsible ? <FoldButton open={open} onToggle={toggle} /> : null}
        </>
      }
    >
      {open ? hasCalls ? <OutcomeBars buckets={buckets} window={window} height={height} lane={lane} onSelect={onSelect} note={note} /> : <p className="empty-line">{empty}</p> : null}
    </Panel>
  )
}
