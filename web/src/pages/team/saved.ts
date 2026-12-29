import { useCallback, useMemo, useState } from 'react'

/**
 * A list as the last writes left it: the answer of a write stands in for its
 * row until the list is read again, so a save neither flashes back to the old
 * values nor opens on a row the list does not have yet. `null` stands for a row
 * that was deleted.
 */
export function useSaved<T>(items: readonly T[] | undefined, readAt: number, keyOf: (item: T) => string): [T[] | undefined, (key: string, item: T | null) => void] {
  const [saved, setSaved] = useState<Record<string, { item: T | null; at: number }>>({})
  const list = useMemo(() => {
    if (items === undefined) return undefined
    const over = new Map(Object.entries(saved).filter(([, s]) => s.at === readAt))
    const out: T[] = []
    for (const x of items) {
      const s = over.get(keyOf(x))
      if (s === undefined) out.push(x)
      else if (s.item !== null) out.push(s.item)
      over.delete(keyOf(x))
    }
    for (const s of over.values()) if (s.item !== null) out.push(s.item)
    return out
  }, [items, saved, readAt, keyOf])
  const put = useCallback((key: string, item: T | null) => setSaved((s) => ({ ...s, [key]: { item, at: readAt } })), [readAt])
  return [list, put]
}
