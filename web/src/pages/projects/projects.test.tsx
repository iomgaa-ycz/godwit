import '../../i18n'
import { screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries, settled, TEAM_ADMIN_CAPABILITIES } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const marksOf = (name: string): (string | null)[] | null => {
  const head = [...main().querySelectorAll('.plist-row__head')].find((h) => h.querySelector('.plist-row__name')?.textContent === name)
  return head ? [...head.querySelectorAll('.chip.mono, .badge')].map((e) => e.textContent) : null
}
const world = createWorld()
/** The list with calls of the named projects alone. */
const callsOf = (...names: string[]) => ({
  callsStats: async (q: Parameters<typeof world.callsStats>[0]) => {
    const a = await world.callsStats(q)
    const g = a.groups?.[0] as NonNullable<typeof a.groups>[number]
    return q.dimension === 'project' ? { ...a, groups: names.map((key) => ({ ...g, key, calls: 3, outcomes: {} })) } : a
  },
})

test('a row says where its project is written down, and marks one user\'s own', async () => {
  await mountApp('/projects', callsOf('beta', '~lin', 'unknown'), TEAM_ADMIN_CAPABILITIES)
  await waitFor(() => expect(marksOf('beta')).toEqual(['store']))
  expect(marksOf('~lin')).toEqual(['store', '个人项目'])
  expect(marksOf('unknown')).toEqual([])
  await waitFor(() => expect(marksOf('eval')).toEqual(['config']))
  expect(main().querySelector('.plist-row__name .mono')).toBeNull()
})

test('without the team the configuration alone tells it, and the team is not asked', async () => {
  await mountApp('/projects', callsOf('beta'))
  await settled()
  await waitFor(() => expect(marksOf('eval')).toEqual(['config']))
  expect(marksOf('beta')).toEqual([])
  expect(queries('teamProjects')).toHaveLength(0)
})

test('the list of a gateway without a ledger marks them too', async () => {
  await mountApp('/projects', {}, { ...SINGLE_ADMIN_CAPABILITIES, features: { ...SINGLE_ADMIN_CAPABILITIES.features, ledger: false } })
  await screen.findByText('eval')
  expect(marksOf('eval')).toEqual(['config'])
})
