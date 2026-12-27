import '../../i18n'
import { afterEach, expect, test, vi } from 'vitest'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, mountApp, queries, settled } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()

test('the reads of the calls page that go out together are at most six, and the filter choices are read only after the list has answered', async () => {
  let open = 0
  let peak = 0
  let release: () => void = () => {}
  const held = new Promise<void>((r) => (release = r))
  const slow = <A extends unknown[], R>(read: (...a: A) => Promise<R>, hold?: Promise<void>) => async (...a: A): Promise<R> => {
    open++
    peak = Math.max(peak, open)
    await (hold ?? new Promise((r) => setTimeout(r, 30)))
    try {
      return await read(...a)
    } finally {
      open--
    }
  }
  const calls = async (q: Record<string, unknown>) => (q.segment === 'running' ? world.calls(q as never) : slow(world.calls, held)(q as never))
  await mountApp('/calls', { calls: calls as never, callsStats: slow(world.callsStats), status: slow(world.status), config: slow(world.config), accounts: slow(world.accounts) })
  await vi.waitFor(() => expect(queries('callsStats').length).toBeGreaterThan(0))
  await new Promise((r) => setTimeout(r, 150))
  expect(queries('config')).toHaveLength(0)
  expect(queries('accounts')).toHaveLength(0)
  release()
  await settled()
  await vi.waitFor(() => expect(queries('config')).toHaveLength(1))
  await vi.waitFor(() => expect(queries('accounts')).toHaveLength(1))
  expect(peak).toBeGreaterThan(1)
  expect(peak).toBeLessThanOrEqual(6)
})
