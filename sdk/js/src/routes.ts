import { pathEscape, queryEscape } from './encoding.js'
import type { operations } from './generated/openapi.js'
import type { SHAPES } from './generated/shapes.js'

const CALL_STATS_FILTERS = [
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
  'account',
  'adapter',
  'outcome',
  'reason',
  'code',
  'stop',
  'category',
  'mark',
  'admission',
  'skip_reason',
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
  'event',
  'event_impact',
] as const

export interface Route {
  readonly method: 'GET' | 'POST'
  readonly path: string
  readonly answer: keyof typeof SHAPES
  readonly query?: readonly string[]
}

/** The management routes this SDK calls, by operationId. Browser-only routes are not among them. */
export const ROUTES = {
  accounts: { method: 'GET', path: '/admin/v1/accounts', answer: 'Accounts' },
  account: { method: 'GET', path: '/admin/v1/accounts/{id}', answer: 'AccountDetail' },
  create_account: { method: 'POST', path: '/admin/v1/accounts/create', answer: 'WriteResult' },
  update_account: { method: 'POST', path: '/admin/v1/accounts/update', answer: 'WriteResult' },
  delete_account: { method: 'POST', path: '/admin/v1/accounts/delete', answer: 'WriteResult' },
  clear_cooldown: { method: 'POST', path: '/admin/v1/accounts/clear-cooldown', answer: 'ClearCooldown' },
  restore: { method: 'POST', path: '/admin/v1/accounts/restore', answer: 'Restore' },
  refresh_models: { method: 'POST', path: '/admin/v1/accounts/refresh-models', answer: 'RefreshModels' },
  presets: { method: 'GET', path: '/admin/v1/presets', answer: 'Presets' },
  calls: {
    method: 'GET',
    path: '/admin/v1/calls',
    answer: 'CallsAnswer',
    query: [...CALL_STATS_FILTERS, 'phase', 'measure', 'sort_by', 'order', 'offset', 'limit'],
  },
  calls_stats: {
    method: 'GET',
    path: '/admin/v1/calls/stats',
    answer: 'CallsStatsAnswer',
    query: [...CALL_STATS_FILTERS, 'dimension', 'while_full'],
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
  capabilities: { method: 'GET', path: '/admin/v1/capabilities', answer: 'Capabilities' },
  my_tokens: { method: 'GET', path: '/admin/v1/my/tokens', answer: 'MyTokensAnswer' },
  revoke_my_token: { method: 'POST', path: '/admin/v1/my/tokens/revoke', answer: 'RevokeMyTokenResult' },
  reload: { method: 'POST', path: '/admin/v1/reload', answer: 'Reload' },
  codex_login_start: { method: 'POST', path: '/admin/v1/codex/login/start', answer: 'CodexLoginStarted' },
  codex_login_relogin: { method: 'POST', path: '/admin/v1/codex/login/relogin', answer: 'CodexLoginStarted' },
  codex_login_status: { method: 'POST', path: '/admin/v1/codex/login/status', answer: 'CodexLoginStatus' },
  codex_login_cancel: { method: 'POST', path: '/admin/v1/codex/login/cancel', answer: 'CodexLoginStatus' },
} as const satisfies Partial<Record<keyof operations, Route>>

export type Operation = keyof typeof ROUTES

/** Fills the `{id}` segment of a route. */
export function routePath(route: Route, id: string | undefined): string {
  if (!route.path.includes('{id}')) return route.path
  if (typeof id !== 'string' || !id) throw new TypeError('the id must be a nonempty string')
  if (!id.isWellFormed()) throw new TypeError('the id contains a lone surrogate')
  return route.path.replace('{id}', () => pathEscape(id))
}

function queryValue(name: string, value: unknown): string {
  if (typeof value === 'boolean' || (typeof value === 'number' && Number.isFinite(value))) return String(value)
  if (typeof value !== 'string') throw new TypeError(`filter ${name} must be a string, a finite number or a boolean`)
  if (!value.isWellFormed()) throw new TypeError(`filter ${name} contains a lone surrogate`)
  return value
}

/** Encodes filters sorted by name; undefined and null leave a filter out. */
export function routeQuery(route: Route, filters: Readonly<Record<string, unknown>>): string {
  const pairs: string[] = []
  for (const [name, value] of Object.entries(filters).toSorted(([left], [right]) => (left < right ? -1 : 1))) {
    if (!route.query?.includes(name)) throw new TypeError(`unknown filter: ${name}`)
    if (value !== undefined && value !== null) pairs.push(`${name}=${queryEscape(queryValue(name, value))}`)
  }
  return pairs.length === 0 ? '' : `?${pairs.join('&')}`
}
