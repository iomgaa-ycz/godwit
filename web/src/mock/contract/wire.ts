import type { AdminApi } from '../../data/api'

type Body = Record<string, unknown>
type Call = (api: AdminApi, arg: { id: string; query: Body; body: Body }) => Promise<unknown>
const as = <T>(v: unknown): T => v as T

const ROUTES: Partial<Record<string, Call>> = {
  'GET users': (a) => a.teamUsers(),
  'GET users/*': (a, { id }) => a.teamUser(id),
  'POST users': (a, { body }) => a.createUser(as(body)),
  'POST users/role': (a, { body }) => a.changeUserRole(as(body)),
  'POST users/reset-password': (a, { body }) => a.resetUserPassword(as(body)),
  'POST users/enable': (a, { body }) => a.enableUser(as(body)),
  'POST users/disable': (a, { body }) => a.disableUser(as(body)),
  'POST users/access': (a, { body }) => a.changeUserAccess(as(body)),
  'GET groups': (a) => a.teamGroups(),
  'GET groups/*': (a, { id }) => a.teamGroup(id),
  'POST groups/create': (a, { body }) => a.createGroup(as(body)),
  'POST groups/update': (a, { body }) => a.updateGroup(as(body)),
  'POST groups/delete': (a, { body }) => a.deleteGroup(as(body)),
  'GET projects': (a) => a.teamProjects(),
  'GET projects/*': (a, { id }) => a.teamProject(id),
  'POST projects/create': (a, { body }) => a.createProject(as(body)),
  'POST projects/update': (a, { body }) => a.updateProject(as(body)),
  'POST projects/delete': (a, { body }) => a.deleteProject(as(body)),
  'POST projects/members/grant': (a, { body }) => a.grantProjectMember(as(body)),
  'POST projects/members/revoke': (a, { body }) => a.revokeProjectMember(as(body)),
  'GET keys': (a, { query }) => a.teamKeys(as(query)),
  'GET keys/*': (a, { id }) => a.teamKey(id),
  'POST keys': (a, { body }) => a.createKey(as(body)),
  'POST keys/derive': (a, { body }) => a.deriveKey(as(body)),
  'POST keys/rotate': (a, { body }) => a.rotateKey(as(body)),
  'POST keys/access': (a, { body }) => a.changeKeyAccess(as(body)),
  'POST keys/disable': (a, { body }) => a.disableKey(as(body)),
  'POST pricing/overrides/set': (a, { body }) => a.setPriceOverride(as(body)),
  'POST pricing/overrides/delete': (a, { body }) => a.deletePriceOverride(as(body)),
  'POST accounts/reset-breaker': (a, { body }) => a.resetBreaker(as(body)),
  'GET budgets': (a) => a.budgets(),
  'POST budgets/create': (a, { body }) => a.createBudget(as(body)),
  'POST budgets/update': (a, { body }) => a.updateBudget(as(body)),
  'POST budgets/delete': (a, { body }) => a.deleteBudget(as(body)),
  'POST budgets/reset': (a, { body }) => a.resetBudget(as(body)),
  'GET my/budgets': (a) => a.myBudgets(),
  'POST my/budgets/create': (a, { body }) => a.createMyBudget(as(body)),
  'POST my/budgets/update': (a, { body }) => a.updateMyBudget(as(body)),
  'POST my/budgets/delete': (a, { body }) => a.deleteMyBudget(as(body)),
  'POST my/budgets/reset': (a, { body }) => a.resetMyBudget(as(body)),
  'GET my/sources': (a) => a.mySources(),
  'GET my/projects': (a) => a.myProjects(),
  'GET my/projects/*': (a, { id }) => a.myProject(id),
  'GET my/calls': (a, { query }) => a.myCalls(as(query)),
  'GET my/calls/stats': (a, { query }) => a.myCallsStats(as(query)),
  'GET my/calls/*': (a, { id }) => a.myCall(id),
  'GET my/keys': (a, { query }) => a.myKeys(as(query)),
  'GET my/keys/*': (a, { id }) => a.myKey(id),
  'POST my/keys': (a, { body }) => a.createMyKey(as(body)),
  'POST my/keys/derive': (a, { body }) => a.deriveMyKey(as(body)),
  'POST my/keys/rotate': (a, { body }) => a.rotateMyKey(as(body)),
  'POST my/keys/narrow': (a, { body }) => a.narrowMyKey(as(body)),
  'POST my/keys/disable': (a, { body }) => a.disableMyKey(as(body)),
}

export function teamAnswer(api: AdminApi, method: string, url: string, body: unknown): Promise<unknown> | null {
  const { pathname, searchParams } = new URL(url, 'http://gateway.test')
  const path = pathname.replace(/^\/admin\/v1\//, '')
  const last = path.lastIndexOf('/')
  const exact = ROUTES[`${method} ${path}`]
  const route = exact ?? ROUTES[`${method} ${path.slice(0, last)}/*`]
  if (!route) return null
  const query = Object.fromEntries([...searchParams].map(([k, v]) => [k, v === 'true' ? true : v]))
  return route(api, { id: exact ? '' : decodeURIComponent(path.slice(last + 1)), query, body: (body ?? {}) as Body })
}
