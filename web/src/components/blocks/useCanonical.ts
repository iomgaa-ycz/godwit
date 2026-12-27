import { useEffect } from 'react'
import { sameAddress, type Address } from '../../data/views/calls'
import { withoutRange } from '../../data/views/window'
import { useRewriteSearch } from './PageTabs'

/**
 * After a page mounts, rewrite its address once into the canonical form (old
 * words become the contract's, defaults and empty keys go). It is a `replace`,
 * so no history entry is added, and an address that is already canonical is
 * left alone, so it never loops.
 */
export function useCanonical(address: Address, canonical: Address): void {
  const rewrite = useRewriteSearch()
  const same = sameAddress(address, canonical)
  const key = JSON.stringify(canonical)
  useEffect(() => {
    if (!same) rewrite(() => JSON.parse(key) as Record<string, unknown>, { hash: true })
  }, [same, key, rewrite])
}

/** For the pages that read only the window from the address (home, project, refused): the old `range` word is rewritten once into `period`. */
export function useCanonicalWindow(address: Address): void {
  useCanonical(address, withoutRange(address))
}
