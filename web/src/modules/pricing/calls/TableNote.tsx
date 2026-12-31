import type { RateFields } from '../../../data'
import { useMayIncludePlans } from '../../../components/money/plans'
import { RateNote } from '../../../components/money/RateNote'

export function TableNote({ rates }: { rates: RateFields }) {
  const plan = useMayIncludePlans()
  if (rates.currency === null) return null
  return (
    <div className="border-t border-line px-4 py-2.5">
      <RateNote rates={rates} audience="admin" plan={plan} />
    </div>
  )
}
