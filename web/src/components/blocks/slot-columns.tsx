import { SlotCell, SlotHeader, type ColumnSlotItem } from '../../runtime'
import type { Column } from './DataTable'

export function slotColumns<Row, C>(items: readonly ColumnSlotItem<Row, C>[], context: C): Column<Row>[] {
  return items.map((item) => ({
    key: item.id,
    header: <SlotHeader item={item} />,
    num: true,
    ...(item.width === undefined ? {} : { width: item.width }),
    cell: (row) => <SlotCell item={item} row={row} context={context} />,
  }))
}
