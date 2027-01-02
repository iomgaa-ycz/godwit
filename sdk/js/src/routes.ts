import { pathEscape, queryEscape } from './encoding.js'
import type { operations } from './generated/openapi.js'
import type { SHAPES } from './generated/shapes.js'

const MY_CALL_FILTERS = [
  'period',
  'start_time',
  'end_time',
  'call_id',
  'project',
  'declared_project',
  'key_id',
  'session',
  'call_kind',
  'protocol',
  'ingress',
  'policy',
  'policy_source',
  'deadline_source',
  'model',
  'candidate_model',
  'outcome',
  'reason',
  'code',
  'stop',
  'category',
  'mark',
  'admission',
  'segment',
  'status',
  'upstream_status',
  'stream',
  'cache_hit',
  'direct_key',
  'queued',
  'waited',
  'failed',
  'switched',
  'code_missing',
  'cost_missing',
  'list_unpriced',
] as const

const CALL_FILTERS = [
  ...MY_CALL_FILTERS,
  'account',
  'adapter',
  'skip_reason',
  'event',
  'event_impact',
  'pricing_status',
] as const
const CALL_PAGE = ['phase', 'measure', 'sort_by', 'order', 'offset', 'limit'] as const

export interface Route {
  readonly method: 'GET' | 'POST'
  readonly path: string
  readonly answer: keyof typeof SHAPES
  readonly query?: readonly string[]
}

export const ROUTES = {
  accounts: { method: 'GET', path: '/admin/v1/accounts', answer: 'Accounts' },
  account: { method: 'GET', path: '/admin/v1/accounts/{id}', answer: 'AccountDetail' },
  create_account: { method: 'POST', path: '/admin/v1/accounts/create', answer: 'WriteResult' },
  update_account: { method: 'POST', path: '/admin/v1/accounts/update', answer: 'WriteResult' },
  delete_account: { method: 'POST', path: '/admin/v1/accounts/delete', answer: 'WriteResult' },
  clear_cooldown: { method: 'POST', path: '/admin/v1/accounts/clear-cooldown', answer: 'ClearCooldown' },
  reset_breaker: { method: 'POST', path: '/admin/v1/accounts/reset-breaker', answer: 'ResetBreaker' },
  restore: { method: 'POST', path: '/admin/v1/accounts/restore', answer: 'Restore' },
  refresh_models: { method: 'POST', path: '/admin/v1/accounts/refresh-models', answer: 'RefreshModels' },
  presets: { method: 'GET', path: '/admin/v1/presets', answer: 'Presets' },
  calls: {
    method: 'GET',
    path: '/admin/v1/calls',
    answer: 'CallsAnswer',
    query: [...CALL_FILTERS, ...CALL_PAGE],
  },
  calls_stats: {
    method: 'GET',
    path: '/admin/v1/calls/stats',
    answer: 'CallsStatsAnswer',
    query: [...CALL_FILTERS, 'dimension', 'while_full'],
  },
  call_detail: { method: 'GET', path: '/admin/v1/calls/{id}', answer: 'CallDetail' },
  events: {
    method: 'GET',
    path: '/admin/v1/events',
    answer: 'EventsAnswer',
    query: [
      'account',
      'model',
      'project',
      'ongoing',
      'kind',
      'period',
      'start_time',
      'end_time',
      'sort_by',
      'order',
      'offset',
      'limit',
    ],
  },
  event_detail: { method: 'GET', path: '/admin/v1/events/{id}', answer: 'EventDetail' },
  counters: { method: 'GET', path: '/admin/v1/counters', answer: 'Counters' },
  status: { method: 'GET', path: '/admin/v1/status', answer: 'Status' },
  config: { method: 'GET', path: '/admin/v1/config', answer: 'Config' },
  plugins: { method: 'GET', path: '/admin/v1/plugins', answer: 'Plugins' },
  pricing: { method: 'GET', path: '/admin/v1/pricing', answer: 'Pricing' },
  budgets: { method: 'GET', path: '/admin/v1/budgets', answer: 'BudgetsAnswer' },
  capabilities: { method: 'GET', path: '/admin/v1/capabilities', answer: 'Capabilities' },
  my_tokens: { method: 'GET', path: '/admin/v1/my/tokens', answer: 'MyTokensAnswer' },
  revoke_my_token: { method: 'POST', path: '/admin/v1/my/tokens/revoke', answer: 'RevokeMyTokenResult' },
  reload: { method: 'POST', path: '/admin/v1/reload', answer: 'Reload' },
  codex_login_start: { method: 'POST', path: '/admin/v1/codex/login/start', answer: 'CodexLoginStarted' },
  codex_login_relogin: { method: 'POST', path: '/admin/v1/codex/login/relogin', answer: 'CodexLoginStarted' },
  codex_login_status: { method: 'POST', path: '/admin/v1/codex/login/status', answer: 'CodexLoginStatus' },
  codex_login_cancel: { method: 'POST', path: '/admin/v1/codex/login/cancel', answer: 'CodexLoginStatus' },
  team_users: { method: 'GET', path: '/admin/v1/users', answer: 'TeamUsers' },
  team_user: { method: 'GET', path: '/admin/v1/users/{id}', answer: 'TeamUser' },
  disable_user: { method: 'POST', path: '/admin/v1/users/disable', answer: 'TeamUser' },
  change_user_access: { method: 'POST', path: '/admin/v1/users/access', answer: 'TeamUser' },
  team_groups: { method: 'GET', path: '/admin/v1/groups', answer: 'TeamGroups' },
  team_group: { method: 'GET', path: '/admin/v1/groups/{name}', answer: 'TeamGroup' },
  create_group: { method: 'POST', path: '/admin/v1/groups/create', answer: 'TeamGroup' },
  update_group: { method: 'POST', path: '/admin/v1/groups/update', answer: 'TeamGroup' },
  delete_group: { method: 'POST', path: '/admin/v1/groups/delete', answer: 'DeleteGroupResult' },
  team_projects: { method: 'GET', path: '/admin/v1/projects', answer: 'TeamProjects' },
  team_project: { method: 'GET', path: '/admin/v1/projects/{name}', answer: 'TeamProject' },
  create_project: { method: 'POST', path: '/admin/v1/projects/create', answer: 'TeamProject' },
  update_project: { method: 'POST', path: '/admin/v1/projects/update', answer: 'TeamProject' },
  delete_project: { method: 'POST', path: '/admin/v1/projects/delete', answer: 'DeleteProjectResult' },
  grant_project_member: { method: 'POST', path: '/admin/v1/projects/members/grant', answer: 'GrantMemberResult' },
  revoke_project_member: { method: 'POST', path: '/admin/v1/projects/members/revoke', answer: 'RevokeMemberResult' },
  team_keys: { method: 'GET', path: '/admin/v1/keys', answer: 'TeamKeys', query: ['owner', 'include_archived'] },
  team_key: { method: 'GET', path: '/admin/v1/keys/{id}', answer: 'TeamKey' },
  disable_key: { method: 'POST', path: '/admin/v1/keys/disable', answer: 'DisableKeyResult' },
  my_budgets: { method: 'GET', path: '/admin/v1/my/budgets', answer: 'MyBudgetsAnswer' },
  my_sources: { method: 'GET', path: '/admin/v1/my/sources', answer: 'MySourcesAnswer' },
  my_projects: { method: 'GET', path: '/admin/v1/my/projects', answer: 'MyProjectsAnswer' },
  my_project: { method: 'GET', path: '/admin/v1/my/projects/{name}', answer: 'MyProject' },
  my_calls: {
    method: 'GET',
    path: '/admin/v1/my/calls',
    answer: 'MyCallsAnswer',
    query: [...MY_CALL_FILTERS, ...CALL_PAGE],
  },
  my_calls_stats: {
    method: 'GET',
    path: '/admin/v1/my/calls/stats',
    answer: 'MyCallsStatsAnswer',
    query: [...MY_CALL_FILTERS, 'dimension'],
  },
  my_call: { method: 'GET', path: '/admin/v1/my/calls/{id}', answer: 'MyCallDetail' },
  my_keys: { method: 'GET', path: '/admin/v1/my/keys', answer: 'MyKeysAnswer', query: ['include_archived'] },
  my_key: { method: 'GET', path: '/admin/v1/my/keys/{id}', answer: 'MyKey' },
  disable_my_key: { method: 'POST', path: '/admin/v1/my/keys/disable', answer: 'DisableKeyResult' },
} as const satisfies Partial<Record<keyof operations, Route>>

export type Operation = keyof typeof ROUTES

export function routePath(route: Route, target: string | undefined): string {
  const [segment, parameter] = /\{(\w+)\}/.exec(route.path) ?? []
  if (segment === undefined) return route.path
  if (typeof target !== 'string' || !target) throw new TypeError(`the ${parameter} must be a nonempty string`)
  if (!target.isWellFormed()) throw new TypeError(`the ${parameter} contains a lone surrogate`)
  return route.path.replace(segment, () => pathEscape(target))
}

function queryValue(name: string, value: unknown): string {
  if (typeof value === 'boolean' || (typeof value === 'number' && Number.isFinite(value))) return String(value)
  if (typeof value !== 'string') throw new TypeError(`filter ${name} must be a string, a finite number or a boolean`)
  if (!value.isWellFormed()) throw new TypeError(`filter ${name} contains a lone surrogate`)
  return value
}

export function routeQuery(route: Route, filters: Readonly<Record<string, unknown>>): string {
  const pairs: string[] = []
  for (const [name, value] of Object.entries(filters).toSorted(([left], [right]) => (left < right ? -1 : 1))) {
    if (!route.query?.includes(name)) throw new TypeError(`unknown filter: ${name}`)
    if (value !== undefined && value !== null) pairs.push(`${name}=${queryEscape(queryValue(name, value))}`)
  }
  return pairs.length === 0 ? '' : `?${pairs.join('&')}`
}
