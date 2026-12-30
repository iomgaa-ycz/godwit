import type { Context } from '@deepseek-ai/cordis'
import { waitFor } from '@testing-library/react'
import { expect, test, vi } from 'vitest'
import type { Capabilities } from '../data/contract'
import { MEMBER_CAPABILITIES, TEAM_ADMIN_CAPABILITIES, withPricing } from '../mock/contract/samples'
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

const areas = vi.hoisted(() => ({ on: new Set<string>() }))
const area = vi.hoisted(() => (name: string) => ({
  [`registerPricing${name}`]: (ctx: Context) =>
    ctx.effect(() => {
      areas.on.add(name)
      return () => areas.on.delete(name)
    }),
}))
vi.mock('./pricing/overview/register', () => area('Overview'))
vi.mock('./pricing/settings/register', () => area('Settings'))
vi.mock('./pricing/calls/register', () => area('Calls'))
vi.mock('./pricing/projects/register', () => area('Projects'))
vi.mock('./pricing/accounts/register', () => area('Accounts'))
vi.mock('./pricing/member/register', () => area('Member'))

test('the pricing areas follow the feature, the role and the permissions, and none is there while pricing is off', async () => {
  const on = () => [...areas.on].sort()
  const admin = withPricing(TEAM_ADMIN_CAPABILITIES)
  const host = createConsoleContext(registerConsoleModules, TEAM_ADMIN_CAPABILITIES)
  await waitFor(() => expect(navOf(host.ctx)).toContain('overview'))
  expect(on()).toEqual([])
  host.ctx.capabilities.set(admin)
  await waitFor(() => expect(on()).toEqual(['Accounts', 'Calls', 'Overview', 'Projects', 'Settings']))
  host.ctx.capabilities.set({ ...admin, permissions: ['gateway.read'] })
  await waitFor(() => expect(on()).toEqual(['Overview', 'Settings']))
  host.ctx.capabilities.set(withPricing(MEMBER_CAPABILITIES))
  await waitFor(() => expect(on()).toEqual(['Member']))
  host.ctx.capabilities.set(MEMBER_CAPABILITIES)
  await waitFor(() => expect(on()).toEqual([]))
  host.dispose()
})
