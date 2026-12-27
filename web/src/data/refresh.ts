// The one way a write or a recovery marks reads stale. A first read that has
// no data yet is in flight as one shared promise; invalidating alone would
// let that old answer stand as the fresh one. So every key is cancelled first
// and only then invalidated, which starts the read again.

import type { QueryClient, QueryKey } from '@tanstack/react-query'

export async function refreshKeys(client: QueryClient, keys: readonly QueryKey[]): Promise<void> {
  await Promise.all(keys.map((queryKey) => client.cancelQueries({ queryKey })))
  await Promise.all(keys.map((queryKey) => client.invalidateQueries({ queryKey })))
}

/** Every mounted query, after a ban lifts: cancel, then invalidate. */
export async function refreshAll(client: QueryClient): Promise<void> {
  await client.cancelQueries()
  await client.invalidateQueries()
}
