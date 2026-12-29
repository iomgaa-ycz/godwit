// The gates of the pages that not every session has: the navigation mounts an
// entry by them and the router draws the page behind the same one, so an
// address typed by hand gets no further than the menu would.

import type { CapabilityGate } from './context'

/** Any one of the team's own permissions opens the page; each of its tabs asks for its own. */
export const TEAM_GATE = { feature: 'team', anyPermission: ['team.manage', 'projects.manage', 'keys.manage_all'] } as const satisfies CapabilityGate
export const KEYS_GATE = { feature: 'team', permission: 'keys.manage_all' } as const satisfies CapabilityGate
export const MY_KEYS_GATE = { permission: 'keys.manage_own' } as const satisfies CapabilityGate
export const MY_PROJECTS_GATE = { permission: 'projects.read_own' } as const satisfies CapabilityGate
export const MY_CALLS_GATE = { feature: 'ledger', permission: 'calls.read_own' } as const satisfies CapabilityGate
