import { useEffect } from 'react'
import { sameAddress, type Address } from '../../data/views/calls'
import { withoutRange } from '../../data/views/window'
import { useRewriteSearch } from './PageTabs'

export function useCanonical(address: Address, canonical: Address): void {
  const rewrite = useRewriteSearch()
  const same = sameAddress(address, canonical)
  const key = JSON.stringify(canonical)
  useEffect(() => {
    if (!same) rewrite(() => JSON.parse(key) as Record<string, unknown>, { hash: true })
  }, [same, key, rewrite])
}

export function useCanonicalWindow(address: Address): void {
  useCanonical(address, withoutRange(address))
}
