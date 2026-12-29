import { useState, type ReactNode } from 'react'
import { readLocal, writeLocal } from '../../lib/store'
import type { CallsWindow, StatsBucket } from '../../data'
import { OutcomeBars, OutcomeLegend } from '../data/charts'
import { FoldButton } from '../ui/fold'
import { Panel } from '../ui/panel'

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
  refusedOnly = false,
  exclRefused = false,
}: {
  id: string
  title: ReactNode
  buckets: StatsBucket[]
  window?: Pick<CallsWindow, 'from' | 'to'>
  onSelect?: (from: number, to: number) => void
  height?: number
  lane?: boolean
  collapsible?: boolean
  empty?: ReactNode
  aside?: ReactNode
  note?: ReactNode
  refusedOnly?: boolean
  exclRefused?: boolean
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
      sub={hasCalls && open ? <OutcomeLegend buckets={buckets} refusedOnly={refusedOnly} exclRefused={exclRefused} /> : undefined}
      actions={
        <>
          {aside}
          {collapsible ? <FoldButton open={open} onToggle={toggle} /> : null}
        </>
      }
    >
      {open ? (
        hasCalls ? (
          <OutcomeBars buckets={buckets} window={window} height={height} lane={lane} onSelect={onSelect} note={note} refusedOnly={refusedOnly} exclRefused={exclRefused} />
        ) : (
          <p className="empty-line">{empty}</p>
        )
      ) : null}
    </Panel>
  )
}
