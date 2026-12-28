import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, expect, test } from 'vitest'
import { injectBackend } from './backend'
import { CapabilitiesOverrideContext } from './capabilities-context'
import type { Capabilities } from './contract'
import { backend as fake } from './fake'
import { useCallsStats, useCallsStatsQueries, useConfig } from './hooks'
import { ensureSession } from './session'

const FULL: Capabilities = {
  initialized: true,
  authenticated: true,
  must_change_password: false,
  actor: null,
  features: { ledger: true, events: true, team: false, pricing: false, budgets: false },
  permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'],
}

afterEach(() => {
  cleanup()
  injectBackend(null)
})

test('useRead and useCallsStatsQueries immediately mask cached data when a feature or permission is revoked', async () => {
  injectBackend(fake)
  await ensureSession('/')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let currentCaps: Capabilities = FULL

  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(
      QueryClientProvider,
      { client },
      createElement(CapabilitiesOverrideContext.Provider, { value: currentCaps }, children),
    )

  const { result, rerender } = renderHook(
    () => ({
      config: useConfig(),
      stats: useCallsStats({ dimension: 'project', period: '7d' }),
      batch: useCallsStatsQueries([{ dimension: 'account', period: 'last:24h' }]),
    }),
    { wrapper },
  )

  await waitFor(() => {
    expect(result.current.config.data).toBeDefined()
    expect(result.current.stats.data).toBeDefined()
    expect(result.current.batch[0]?.data).toBeDefined()
  })

  // Hot-revoke ledger feature and gateway.read permission while cached data still lives in QueryClient
  currentCaps = {
    ...FULL,
    features: { ...FULL.features, ledger: false },
    permissions: FULL.permissions.filter((p) => p !== 'gateway.read'),
  }
  act(() => {
    rerender()
  })

  expect(result.current.config.data).toBeUndefined()
  expect(result.current.config.isError).toBe(false)
  expect(result.current.config.isSuccess).toBe(false)
  expect(result.current.stats.data).toBeUndefined()
  expect(result.current.stats.isSuccess).toBe(false)
  expect(result.current.batch[0]?.data).toBeUndefined()
  expect(result.current.batch[0]?.isSuccess).toBe(false)

  // Re-granting capabilities restores immediate access to the cached data cleanly
  currentCaps = FULL
  act(() => {
    rerender()
  })
  expect(result.current.config.data).toBeDefined()
  expect(result.current.stats.data).toBeDefined()
  expect(result.current.batch[0]?.data).toBeDefined()
})
