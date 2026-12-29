import { useMemo } from 'react'
import { useAccounts, useConfig, useTeamGroups, useTeamProjects, useTeamUsers, type TeamGroup, type TeamProject, type TeamUser, type WireAccount } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { poolModels, userReach } from '../../data/views/rules'
import type { KeyChoices } from './scope'

export interface Pool {
  groups: readonly TeamGroup[]
  projects: readonly TeamProject[]
  models: readonly { model: string; fallback: readonly string[] }[]
  accounts: readonly WireAccount[]
}

export const mayUseProject = (user: Pick<TeamUser, 'id' | 'username'>, project: Pick<TeamProject, 'name' | 'is_personal' | 'members'>): boolean =>
  project.is_personal ? project.name === `~${user.username}` : project.members.some((m) => m.user_id === user.id)

export function effectiveAccounts(owner: TeamUser, groups: readonly TeamGroup[], accounts: readonly WireAccount[]): Set<string> {
  const reach = userReach(owner, groups)
  return new Set(accounts.filter(reach.account).map((a) => a.id))
}

const unique = (list: readonly string[]): string[] => [...new Set(list)].sort()

export function choicesOf(owner: TeamUser | null, pool: Pool): KeyChoices {
  if (owner === null) return { projects: [], models: [], source_tags: [], accounts: [] }
  const admin = owner.role === 'admin'
  const reach = userReach(owner, pool.groups)
  const reached = effectiveAccounts(owner, pool.groups, pool.accounts)
  const accounts = pool.accounts.filter((a) => reached.has(a.id))

  const granted = [...pool.groups.filter((g) => g.members.some((m) => m.user_id === owner.id)).map((g) => g.source_access), ...(owner.extra_sources ? [owner.extra_sources] : [])]
  const held = owner.restrict_sources?.source_tags ?? []
  const tags =
    admin || granted.some((g) => g.all)
      ? accounts.flatMap((a) => a.source_tags)
      : granted.flatMap((g) => g.source_tags ?? []).filter((tag) => (held.length === 0 || held.includes(tag)) && pool.accounts.some((a) => a.source_tags.includes(tag)))

  const served = new Set(accounts.flatMap((a) => a.models.map(modelKey)))
  const answers = (name: string): boolean => served.has(modelKey(name)) || pool.models.some((m) => modelKey(m.model) === modelKey(name) && m.fallback.some((f) => served.has(modelKey(f)) && reach.model(f)))
  const known = poolModels([{ id: '', source_tags: [], models: pool.models.map((m) => m.model) }, ...pool.accounts])

  return {
    projects: unique(pool.projects.filter((p) => mayUseProject(owner, p)).map((p) => p.name)),
    models: known.filter((m) => reach.model(m) && (admin || answers(m))),
    source_tags: unique(tags),
    accounts: accounts.map(({ id, source_tags }) => ({ id, source_tags })),
  }
}

export function useGrants() {
  const users = useTeamUsers()
  const groups = useTeamGroups()
  const projects = useTeamProjects()
  const config = useConfig()
  const accounts = useAccounts()
  const pool = useMemo<Pool | null>(
    () => (groups.data && projects.data && config.data && accounts.data ? { groups: groups.data.groups, projects: projects.data.projects, models: config.data.models, accounts: accounts.data.accounts } : null),
    [groups.data, projects.data, config.data, accounts.data],
  )
  const waiting = [users, groups, projects, config, accounts].find((q) => q.isError && q.data === undefined) ?? users
  return { users: users.data?.users, pool, waiting }
}
