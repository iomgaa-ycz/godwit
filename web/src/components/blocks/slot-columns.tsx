import type { ReactNode } from 'react'
import { SlotCell, SlotHeader, type ColumnSlotItem } from '../../runtime'
import type { Column } from './DataTable'

export function slotColumns<Row, C>(items: readonly ColumnSlotItem<Row, C>[], context: C): Column<Row>[] {
  return items.map((item) => ({
    key: item.id,
    header: <SlotHeader item={item} context={context} />,
    num: true,
    ...(item.width === undefined ? {} : { width: item.width }),
    cell: (row) => <SlotCell item={item} row={row} context={context} />,
  }))
}

export function mergedHeader<Row, C>(own: ReactNode, items: readonly ColumnSlotItem<Row, C>[], context: C): ReactNode {
  if (items.length === 0) return own
  return (
    <span className="crow">
      {own}
      {items.map((item) => (
        <span key={item.id} className="crow__line">
          <SlotHeader item={item} context={context} />
        </span>
      ))}
    </span>
  )
}
