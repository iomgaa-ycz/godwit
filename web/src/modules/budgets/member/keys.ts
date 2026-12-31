import { useMemo } from 'react'
import { useMyKeys, type MyKeyDetail } from '../../../data'
import { expiredKeys } from '../shared/rules'
import type { KeyNames } from '../shared/words'

export function useOwnKeys(enabled: boolean): { keys: readonly MyKeyDetail[] | undefined; names: KeyNames; expired: ReadonlySet<string> } {
  const keys = useMyKeys({ include_archived: true }, { enabled }).data?.keys
  const names = useMemo(() => new Map(keys?.map((k) => [k.id, k.name])), [keys])
  return { keys, names, expired: expiredKeys(keys) }
}
