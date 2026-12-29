import type { QueryClient, QueryKey } from '@tanstack/react-query'

export async function refreshKeys(client: QueryClient, keys: readonly QueryKey[]): Promise<void> {
  await Promise.all(keys.map((queryKey) => client.cancelQueries({ queryKey })))
  await Promise.all(keys.map((queryKey) => client.invalidateQueries({ queryKey })))
}

export async function refreshAll(client: QueryClient): Promise<void> {
  await client.cancelQueries()
  await client.invalidateQueries()
}
