import type { CapabilityGate } from './context'

export const TEAM_GATE = { feature: 'team', anyPermission: ['team.manage', 'projects.manage', 'keys.manage_all'] } as const satisfies CapabilityGate
export const KEYS_GATE = { feature: 'team', permission: 'keys.manage_all' } as const satisfies CapabilityGate
export const MY_KEYS_GATE = { permission: 'keys.manage_own' } as const satisfies CapabilityGate
export const MY_PROJECTS_GATE = { permission: 'projects.read_own' } as const satisfies CapabilityGate
export const BUDGETS_GATE = { feature: 'budgets', permission: 'budgets.read_all' } as const satisfies CapabilityGate
export const MY_BUDGETS_GATE = { feature: 'budgets', permission: 'budgets.read_own' } as const satisfies CapabilityGate
export const MY_CALLS_GATE = { feature: 'ledger', permission: 'calls.read_own' } as const satisfies CapabilityGate
