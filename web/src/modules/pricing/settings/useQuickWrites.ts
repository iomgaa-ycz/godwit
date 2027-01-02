import { useState } from 'react'
import type { ActionState } from '../../../data'
import type { PriceOverride, PriceOverrideResult } from '../../../data/contract'
import { againBody, clearBody, freeBody } from './draft'
import { rowKeyOf, targetKey, type Overrides, type Target, type Told } from './prices'
import { usePriceWrite, type PriceChange } from './usePriceWrite'

export type QuickAct = 'free' | 'clear'

interface Done {
  act: QuickAct
  target: Target
  before: PriceOverride | null
  revision: number | null
  rank: number
}

export interface QuickWrites {
  state: ActionState<PriceOverrideResult>
  pending: string | null
  held: ReadonlyMap<string, number>
  kept: readonly Target[]
  undoOf: (target: Target) => QuickAct | null
  free: (target: Target, rank: number) => void
  clear: (target: Target, rank: number) => void
  undo: (target: Target) => void
  letGo: () => void
  reset: () => void
}

function isStanding({ revision, before }: Done, live: PriceOverride | null): boolean {
  if (revision === null) return live === null || live.revision === before?.revision
  return live === null || live.revision <= revision
}

export function useQuickWrites(overrides: Overrides, currency: string, onDone: (told: Told) => void): QuickWrites {
  const [write, state, reset] = usePriceWrite()
  const [pending, setPending] = useState<string | null>(null)
  const [done, setDone] = useState<ReadonlyMap<string, Done>>(new Map())
  const liveAt = (target: Target): PriceOverride | null => overrides.get(targetKey(target)) ?? null

  const held = new Map([...done.values()].map((d) => [rowKeyOf(d.target), d.rank]))
  const placeOf = (target: Target, rank: number): number => held.get(rowKeyOf(target)) ?? rank

  const run = async (act: Told['act'], target: Target, change: PriceChange, next: (revision: number | null) => Done | null) => {
    const key = targetKey(target)
    if (pending !== null) return
    setPending(key)
    const result = await write(change)
    setPending(null)
    if (result === null) return
    const made = next(result.revision)
    setDone((was) => new Map([...[...was].filter(([k]) => k !== key), ...(made ? [[key, made] as const] : [])]))
    onDone({ act, target })
  }

  return {
    state,
    pending,
    held,
    kept: [...done.values()].map((d) => d.target),
    undoOf: (target) => {
      const last = done.get(targetKey(target))
      return last && isStanding(last, liveAt(target)) ? last.act : null
    },
    free: (target, rank) => {
      const before = liveAt(target)
      void run('freed', target, { set: freeBody(target, currency, before?.revision ?? null) }, (revision) => ({ act: 'free', target, before, revision, rank: placeOf(target, rank) }))
    },
    clear: (target, rank) => {
      const before = liveAt(target)
      if (before !== null) void run('cleared', target, { clear: clearBody(target, before.revision) }, (revision) => ({ act: 'clear', target, before, revision, rank: placeOf(target, rank) }))
    },
    undo: (target) => {
      const last = done.get(targetKey(target))
      if (last) void run('undone', target, last.before === null ? { clear: clearBody(target, last.revision) } : { set: againBody(last.before, last.revision) }, () => null)
    },
    letGo: () => setDone(new Map()),
    reset,
  }
}
