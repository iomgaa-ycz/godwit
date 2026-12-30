import { useAccounts, usePresets } from '../../../data'
import { presetMap } from '../../../data/views/accounts'
import { useHasPermission } from '../../../runtime'

export function useMayIncludePlans(only?: readonly string[]): boolean {
  const canRead = useHasPermission('accounts.read_all')
  const accounts = useAccounts()
  const rows = accounts.data?.accounts
  const scoped = only === undefined ? rows : rows?.filter((a) => only.includes(a.id))
  const presetsInUse = new Set(scoped?.flatMap((a) => (a.preset === null ? [] : [a.preset])))
  const needPresets = canRead && presetsInUse.size > 0
  const presets = usePresets({ enabled: needPresets })
  if (!canRead) return true
  if (rows === undefined) return accounts.isError
  if (only !== undefined && only.some((id) => !rows.some((a) => a.id === id))) return true
  if (!needPresets) return false
  if (presets.data === undefined) return presets.isError
  const groups = presetMap(presets.data.presets)
  return (scoped ?? []).some((a) => a.preset !== null && groups.get(a.preset)?.group !== 'payg')
}
