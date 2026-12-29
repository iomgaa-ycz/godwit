import { cleanup, render, screen, waitFor } from '@testing-library/react'
import type { Context } from '@deepseek-ai/cordis'
import { Activity } from 'lucide-react'
import { afterEach, expect, test } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES, type Capabilities, type CapabilityPermission } from '../data/contract'
import { MEMBER_CAPABILITIES, TEAM_ADMIN_CAPABILITIES } from '../mock/contract/samples'
import { ConsoleRuntimeProvider, createConsoleContext, isMemberActor, KEYS_GATE, MY_CALLS_GATE, MY_KEYS_GATE, MY_PROJECTS_GATE, registerSlot, satisfiesGate, TEAM_GATE, useGate, useIsMember, whenCapability, type CapabilityGate } from './index'

afterEach(cleanup)

const without = (caps: Capabilities, ...gone: CapabilityPermission[]): Capabilities => ({ ...caps, permissions: caps.permissions.filter((p) => !gone.includes(p)) })
const teamOff = (caps: Capabilities): Capabilities => ({ ...caps, features: { ...caps.features, team: false } })
const navOf = (ctx: Context) => ctx.slots.list('nav').map((i) => i.id)

test('a member is told by the role of the actor; a gateway that names nobody has an administrator', () => {
  expect(isMemberActor(MEMBER_CAPABILITIES)).toBe(true)
  for (const caps of [TEAM_ADMIN_CAPABILITIES, SINGLE_ADMIN_CAPABILITIES, null]) expect(isMemberActor(caps)).toBe(false)
})

test.each<[string, CapabilityGate, Capabilities | null, boolean]>([
  ['one of several permissions is enough', { anyPermission: ['team.manage', 'keys.manage_all'] }, without(TEAM_ADMIN_CAPABILITIES, 'team.manage'), true],
  ['none of several is not', { anyPermission: ['team.manage', 'keys.manage_all'] }, without(TEAM_ADMIN_CAPABILITIES, 'team.manage', 'keys.manage_all'), false],
  ['an empty group is met by nobody', { anyPermission: [] }, TEAM_ADMIN_CAPABILITIES, false],
  ['a member gate and a member', { role: 'member' }, MEMBER_CAPABILITIES, true],
  ['a member gate and an administrator', { role: 'member' }, TEAM_ADMIN_CAPABILITIES, false],
  ['an administrator gate and an unnamed actor', { role: 'admin' }, SINGLE_ADMIN_CAPABILITIES, true],
  ['an administrator gate and a member', { role: 'admin' }, MEMBER_CAPABILITIES, false],
  ['nobody signed in', { role: 'admin' }, null, false],
  ['a signed-out answer', { role: 'member' }, { ...MEMBER_CAPABILITIES, authenticated: false }, false],
  ['a password that has to change first', { role: 'member' }, { ...MEMBER_CAPABILITIES, must_change_password: true }, false],
  ['the team page on a gateway without a team', TEAM_GATE, teamOff(TEAM_ADMIN_CAPABILITIES), false],
  ['the team page for whoever manages projects only', TEAM_GATE, without(TEAM_ADMIN_CAPABILITIES, 'team.manage', 'keys.manage_all'), true],
  ['the keys page without keys.manage_all', KEYS_GATE, without(TEAM_ADMIN_CAPABILITIES, 'keys.manage_all'), false],
  ['the keys page of an administrator', KEYS_GATE, TEAM_ADMIN_CAPABILITIES, true],
  ['the keys of a member', MY_KEYS_GATE, MEMBER_CAPABILITIES, true],
  ['the projects of a member without projects.read_own', MY_PROJECTS_GATE, without(MEMBER_CAPABILITIES, 'projects.read_own'), false],
  ['the calls of a member without a ledger', MY_CALLS_GATE, { ...MEMBER_CAPABILITIES, features: { ...MEMBER_CAPABILITIES.features, ledger: false } }, false],
])('%s', (_what, gate, caps, open) => {
  expect(satisfiesGate(caps, gate)).toBe(open)
})

test('a module behind anyPermission and role comes and goes with the capabilities, whichever permission carries it', async () => {
  const host = createConsoleContext((ctx) => {
    whenCapability(ctx, { name: 'any', role: 'admin', anyPermission: ['team.manage', 'keys.manage_all'] }, (sub) =>
      registerSlot(sub, 'nav', { id: 'any', group: 'usage', order: 1, to: '/x', labelKey: 'x', icon: Activity, match: () => false }))
  }, TEAM_ADMIN_CAPABILITIES)
  const shows = (on: boolean) => waitFor(() => expect(navOf(host.ctx)).toEqual(on ? ['any'] : []))
  await shows(true)
  host.ctx.capabilities.set(without(TEAM_ADMIN_CAPABILITIES, 'team.manage'))
  await shows(true)
  host.ctx.capabilities.set(without(TEAM_ADMIN_CAPABILITIES, 'team.manage', 'keys.manage_all'))
  await shows(false)
  host.ctx.capabilities.set(without(TEAM_ADMIN_CAPABILITIES, 'keys.manage_all'))
  await shows(true)
  host.ctx.capabilities.set({ ...MEMBER_CAPABILITIES, permissions: TEAM_ADMIN_CAPABILITIES.permissions })
  await shows(false)
  host.dispose()
})

test('useIsMember and useGate follow the capabilities of the provider', async () => {
  function Probe() {
    return <output>{`${useIsMember() ? 'member' : 'admin'} ${useGate(TEAM_GATE) ? 'team' : 'no team'}`}</output>
  }
  const at = (caps: Capabilities) => (
    <ConsoleRuntimeProvider registerModules={() => {}} capabilitiesOverride={caps}>
      <Probe />
    </ConsoleRuntimeProvider>
  )
  const { rerender } = render(at(MEMBER_CAPABILITIES))
  expect(screen.getByRole('status').textContent).toBe('member no team')
  rerender(at(TEAM_ADMIN_CAPABILITIES))
  await waitFor(() => expect(screen.getByRole('status').textContent).toBe('admin team'))
})
