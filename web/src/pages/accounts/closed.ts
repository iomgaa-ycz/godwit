import { useState } from 'react'
import { readLocal, writeLocal } from '../../lib/store'

const KEY = 'godwit.accounts.closed'

/** The groups this browser keeps closed; anything but a list of strings reads as none. */
function read(): string[] {
  try {
    const v: unknown = JSON.parse(readLocal(KEY) ?? '[]')
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []
  } catch {
    return []
  }
}

export interface ClosedGroups {
  has: (id: string) => boolean
  set: (ids: readonly string[], closed: boolean) => void
  /** Opens one group in the full list, whatever filter is on now. */
  open: (id: string) => void
}

/**
 * Which groups of the account table are closed. The choice is remembered in
 * this browser. A filter starts with every group it leaves open, since the
 * reader asked for exactly those rows; what is closed under it is forgotten
 * with it and never touches the remembered choice.
 */
export function useClosedGroups(filter: string | undefined): ClosedGroups {
  const [kept, setKept] = useState(read)
  const [under, setUnder] = useState<{ filter: string | undefined; ids: string[] }>({ filter: undefined, ids: [] })
  const filtered = under.filter === filter ? under.ids : []
  const now = filter ? filtered : kept
  const keep = (ids: string[]) => {
    writeLocal(KEY, ids.length ? JSON.stringify(ids) : null)
    setKept(ids)
  }
  const without = (list: string[], ids: readonly string[]) => list.filter((x) => !ids.includes(x))
  return {
    has: (id) => now.includes(id),
    set: (ids, closed) => {
      const next = closed ? [...without(now, ids), ...ids] : without(now, ids)
      if (filter) setUnder({ filter, ids: next })
      else keep(next)
    },
    open: (id) => keep(without(kept, [id])),
  }
}
