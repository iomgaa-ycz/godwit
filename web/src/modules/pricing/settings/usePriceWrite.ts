import { useCallback, useRef } from 'react'
import { deletePriceOverride, setPriceOverride, useWrite, type ActionState } from '../../../data'
import type { DeletePriceOverrideBody, PriceOverrideResult, SetPriceOverrideBody } from '../../../data/contract'

export type PriceChange = { set: SetPriceOverrideBody } | { clear: DeletePriceOverrideBody }

const targetOf = (change: PriceChange): string => ('set' in change ? change.set : change.clear).account ?? ''
const send = (change: PriceChange): Promise<PriceOverrideResult> => ('set' in change ? setPriceOverride(change.set) : deletePriceOverride(change.clear))

export function usePriceWrite(): [(change: PriceChange) => Promise<PriceOverrideResult | null>, ActionState<PriceOverrideResult>, () => void] {
  const [run, state, reset] = useWrite('pricing', targetOf, send)
  const busy = useRef(false)
  const once = useCallback(
    async (change: PriceChange) => {
      if (busy.current) return null
      busy.current = true
      try {
        return await run(change)
      } finally {
        busy.current = false
      }
    },
    [run],
  )
  return [once, state, reset]
}
