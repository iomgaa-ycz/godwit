import type { Amount } from '../shared/amount'

export const sameAmount = (a: Amount | null, b: Amount | null): boolean => {
  if (a?.kind === 'known' && b?.kind === 'known') return a.micros === b.micros && a.atLeast === b.atLeast
  return a?.kind === 'word' && b?.kind === 'word' && a.word === b.word
}
