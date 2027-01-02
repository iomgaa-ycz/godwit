import { useState } from 'react'
import type { ActionState } from '../../../data'
import type { PriceOverride, PriceOverrideResult } from '../../../data/contract'
import { usePriceWrite, type PriceChange } from './usePriceWrite'

export interface Edit<D> {
  draft: D
  touched: boolean
  revision: number | null
  moved: boolean
  waiting: boolean
  state: ActionState<PriceOverrideResult>
  change: (next: D) => void
  show: (next: D) => void
  aim: (next: PriceOverride | null) => void
  send: (change: PriceChange) => Promise<PriceOverrideResult | null>
}

const revisionOf = (saved: PriceOverride | null): number | null => saved?.revision ?? null

export function useEdit<D>(live: PriceOverride | null, read: (saved: PriceOverride | null) => D): Edit<D> {
  const revision = revisionOf(live)
  const [draft, setDraft] = useState(() => read(live))
  const [touched, setTouched] = useState(false)
  const [seen, setSeen] = useState(revision)
  const [sent, setSent] = useState<number | null>(null)
  const [write, state, reset] = usePriceWrite()
  const moved = revision !== seen
  if (moved && !touched) {
    setSeen(revision)
    setDraft(read(live))
  }
  return {
    draft,
    touched,
    revision,
    moved: moved && touched,
    waiting: state.failure?.code === 'revision_conflict' && revision === sent,
    state,
    change: (next) => {
      setDraft(next)
      setTouched(true)
    },
    show: setDraft,
    aim: (next) => {
      reset()
      setSeen(revisionOf(next))
      if (!touched) setDraft(read(next))
    },
    send: (change) => {
      setSent(revision)
      return write(change)
    },
  }
}
