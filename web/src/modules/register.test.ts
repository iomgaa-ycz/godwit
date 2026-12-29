import type { Context } from '@deepseek-ai/cordis'
import { waitFor } from '@testing-library/react'
import { expect, test } from 'vitest'
import type { Capabilities } from '../data/contract'
import { MEMBER_CAPABILITIES, TEAM_ADMIN_CAPABILITIES } from '../mock/contract/samples'
import { createConsoleContext } from '../runtime'
import { registerConsoleModules } from './register'

const teamOff = (caps: Capabilities): Capabilities => ({ ...caps, features: { ...caps.features, team: false } })
const navOf = (ctx: Context) => ctx.slots.list('nav').map((i) => i.id)

test('the console gives a member the four entries of their own and an administrator none of them', async () => {
  const host = createConsoleContext(registerConsoleModules, MEMBER_CAPABILITIES)
  await waitFor(() => expect(navOf(host.ctx)).toEqual(['my', 'myKeys', 'myProjects', 'myCalls']))
  expect(new Set(host.ctx.slots.list('nav').map((i) => i.group))).toEqual(new Set(['member']))
  host.ctx.capabilities.set(TEAM_ADMIN_CAPABILITIES)
  await waitFor(() => expect(navOf(host.ctx).sort()).toEqual(['accounts', 'calls', 'keys', 'overview', 'projects', 'settings', 'team']))
  host.ctx.capabilities.set(teamOff(TEAM_ADMIN_CAPABILITIES))
  await waitFor(() => expect(navOf(host.ctx).sort()).toEqual(['accounts', 'calls', 'overview', 'projects', 'settings']))
  host.dispose()
})

test('a member with every permission still has their own entries and no other', async () => {
  const host = createConsoleContext(registerConsoleModules, { ...MEMBER_CAPABILITIES, permissions: TEAM_ADMIN_CAPABILITIES.permissions })
  await waitFor(() => expect(navOf(host.ctx)).toEqual(['my', 'myKeys', 'myProjects', 'myCalls']))
  host.dispose()
})
