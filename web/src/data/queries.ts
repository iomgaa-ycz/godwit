import type { QueryClient } from '@tanstack/react-query'
import { useMemo } from 'react'
import type { EventsQuery } from './api'
import { snapshotNow } from './clock'
import { toCallsQuery, toStatsQuery } from './contract'
import { readAhead, reads, useCallList, useCallsStats, useConfig, useEvents, useStatus, type Read } from './hooks'
import { DAY_BY_ACCOUNT, DAY_BY_MODEL, dayEvents } from './views/account'
import { planCalls, type Address, type Blocked, type CallsPlan } from './views/calls'
import { requestWindow, sameWindow, type WindowKeys } from './views/window'

const RUNNING_POLL = 5_000

const callsQueries = (plan: CallsPlan) => ({
  list: toCallsQuery(plan.list ?? {}),
  running: toCallsQuery(plan.runningCount ?? {}),
  tiles: toStatsQuery(plan.tiles ?? {}),
  chart: toStatsQuery(plan.chart ?? {}),
  groups: toStatsQuery(plan.groups ?? {}),
})

export function useCallsPage(address: Address, enabled = true) {
  const key = JSON.stringify(address)
  const plan = useMemo(() => planCalls(JSON.parse(key) as Address, snapshotNow()), [key])
  const on = (q: unknown): { enabled: boolean } => ({ enabled: enabled && q !== null })
  const q = callsQueries(plan)
  const list = useCallList(q.list, { ...on(plan.list), ...(plan.running ? { every: RUNNING_POLL } : {}) })
  const running = useCallList(q.running, { ...on(plan.runningCount), every: RUNNING_POLL })
  const tiles = useCallsStats(q.tiles, on(plan.tiles))
  const chart = useCallsStats(q.chart, on(plan.chart))
  const chartWin = chart.data ? sameWindow(chart.data.window) : null
  const needRefusedSub =
    enabled &&
    plan.chart !== null &&
    plan.chart.outcome === undefined &&
    chartWin !== null &&
    (chart.data?.total.outcomes.refused ?? 0) > 0
  const { period: _dropPeriod, start_time: _dropStart, end_time: _dropEnd, ...chartFilters } = plan.chart ?? {}
  const refusedChart = useCallsStats(
    toStatsQuery({ ...chartFilters, outcome: 'refused', ...chartWin }),
    { enabled: needRefusedSub },
  )
  const groups = useCallsStats(q.groups, on(plan.groups))
  return { plan, list, running, tiles, chart, refusedChart, groups }
}

export interface Windowed {
  window: ReturnType<typeof requestWindow>
  blocked: Blocked | null
}

const windowOf = (a: WindowKeys): Windowed => {
  const window = requestWindow(a, snapshotNow())
  return { window, blocked: window.ok ? null : { kind: 'window', key: 'from' } }
}

const weekForAll = <T extends WindowKeys>(a: T): T => (a.period === 'all' ? { ...a, period: undefined, range: undefined } : a)

const homeQueries = (params: object) => ({
  projects: toStatsQuery({ dimension: 'project', ...params }),
  refused: toStatsQuery({ outcome: 'refused', dimension: 'key_id', ...params }),
  events: { limit: 5, sort_by: 'end', order: 'desc', ...params } as EventsQuery,
})

export function useHomeData(address: WindowKeys) {
  const w = windowOf(address)
  const q = homeQueries(w.window.ok ? w.window.params : {})
  const status = useStatus({ every: 15_000 })
  const projects = useCallsStats(q.projects, { enabled: w.window.ok })
  const refused = useCallsStats(q.refused, { enabled: w.window.ok })
  const events = useEvents(q.events, { enabled: w.window.ok, every: 15_000 })
  const config = useConfig()
  return { ...w, status, projects, refused, events, config }
}

export function useProjectsListData(address: WindowKeys, enabled = true) {
  const w = windowOf(address)
  const q = homeQueries(w.window.ok ? w.window.params : {})
  const status = useStatus({ every: 15_000, enabled })
  const projects = useCallsStats(q.projects, { enabled: enabled && w.window.ok })
  const config = useConfig({ enabled })
  return { ...w, status, projects, config }
}

export function useProjectData(project: string, address: WindowKeys & Address, tab: 'overview' | 'calls' | 'rules') {
  const w = windowOf(address)
  const params = w.window.ok ? w.window.params : {}
  const status = useStatus({ every: 15_000 })
  const summary = useCallsStats(toStatsQuery({ project, ...params }), { enabled: w.window.ok && project !== '' })
  const win = summary.data ? sameWindow(summary.data.window) : null
  const byModel = useCallsStats(toStatsQuery({ project, dimension: 'model', ...win }), { enabled: win !== null && project !== '' })
  const refusedBuckets = useCallsStats(toStatsQuery({ project, outcome: 'refused', ...win }), {
    enabled: win !== null && project !== '' && tab === 'overview' && (summary.data?.total.outcomes.refused ?? 0) > 0,
  })
  const groups = useCallsStats(toStatsQuery({ project, dimension: 'code', segment: 'not_recovered', ...win }), { enabled: win !== null && project !== '' && tab === 'overview' })
  const byKey = useCallsStats(toStatsQuery({ project, dimension: 'key_id', ...win }), { enabled: win !== null && project !== '' && tab === 'overview' })
  const key = JSON.stringify({ ...weekForAll(address), project, tab: undefined })
  const plan = useMemo(() => planCalls(JSON.parse(key) as Address, snapshotNow()), [key])
  const list = useCallList(toCallsQuery(plan.list ?? {}), { enabled: project !== '' && tab === 'calls' && plan.list !== null, ...(plan.running ? { every: RUNNING_POLL } : {}) })
  const recentCalls = useCallList(toCallsQuery({ project, sort_by: 'start', order: 'desc', limit: 5, ...win }), {
    enabled: win !== null && project !== '' && tab === 'overview',
  })
  const events = useEvents({ project, limit: 5, sort_by: 'end', order: 'desc', ...params }, { enabled: w.window.ok && project !== '' && tab === 'overview', every: 30_000 })
  return { ...w, status, summary, byModel, byKey, refusedBuckets, groups, win, plan, list, recentCalls, events }
}

export function useRefusedData(address: WindowKeys & Address) {
  const w = windowOf(address)
  const params = w.window.ok ? w.window.params : {}
  const total = useCallsStats(toStatsQuery({ outcome: 'refused', ...params }), { enabled: w.window.ok })
  const byKey = useCallsStats(toStatsQuery({ outcome: 'refused', dimension: 'key_id', ...params }), { enabled: w.window.ok })
  const byProject = useCallsStats(toStatsQuery({ outcome: 'refused', dimension: 'declared_project', ...params }), { enabled: w.window.ok })
  const notAllowed = useCallsStats(toStatsQuery({ outcome: 'refused', code: 'project_not_allowed', ...params }), { enabled: w.window.ok })
  const noProject = useCallsStats(toStatsQuery({ outcome: 'refused', code: 'project_required', ...params }), { enabled: w.window.ok })
  const key = JSON.stringify(weekForAll(address))
  const plan = useMemo(() => planCalls({ ...(JSON.parse(key) as Address), outcome: 'refused', result: undefined }, snapshotNow()), [key])
  const rows = { plan, list: useCallList(toCallsQuery(plan.list ?? {}), { enabled: plan.list !== null }) }
  return { ...w, total, byKey, byProject, notAllowed, noProject, rows }
}

const OPENS = {
  overview: () => {
    const w = requestWindow({}, snapshotNow())
    const q = homeQueries(w.ok ? w.params : {})
    return [reads.status(), reads.callsStats(q.projects), reads.callsStats(q.refused), reads.events(q.events), reads.config(), reads.accounts(), reads.presets()]
  },
  projects: () => {
    const w = requestWindow({}, snapshotNow())
    const q = homeQueries(w.ok ? w.params : {})
    return [reads.status(), reads.callsStats(q.projects), reads.config()]
  },
  calls: () => {
    const q = callsQueries(planCalls({}, snapshotNow()))
    return [reads.calls(q.list), reads.calls(q.running), reads.callsStats(q.tiles), reads.callsStats(q.chart), reads.callsStats(q.groups), reads.status()]
  },
  accounts: (narrow) => [reads.accounts(), reads.status(), reads.events(dayEvents()), ...(narrow ? [] : [reads.callsStats(DAY_BY_ACCOUNT), reads.callsStats(DAY_BY_MODEL)]), reads.config(), reads.presets()],
  settings: () => [reads.config()],
  team: () => [reads.teamGroups(), reads.teamUsers(), reads.accounts()],
  keys: () => [reads.teamKeys({}), reads.teamUsers()],
  budgets: () => [reads.budgets()],
  myHome: () => [reads.mySources(), reads.myProjects(), reads.myKeys({})],
  myKeys: () => [reads.myKeys({})],
  myProjects: () => [reads.myProjects()],
  myCalls: () => [reads.myProjects(), reads.myKeys({})],
} satisfies Record<string, (narrow: boolean) => Read<unknown>[]>

export type TopPage = keyof typeof OPENS

export const readPageAhead = (client: QueryClient, page: TopPage, narrow: boolean): void => readAhead(client, OPENS[page](narrow))
