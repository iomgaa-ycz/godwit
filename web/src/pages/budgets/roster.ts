import { useQueries, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { readAhead, reads, useAccounts, useConfig, useTeamKeys, useTeamProjects, useTeamUsers, type TeamKey, type WireAccountDetail } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { poolModels } from '../../data/views/rules'
import type { BudgetTargets } from '../../modules/budgets/shared/BudgetForm'
import type { ModelCatalog } from '../../modules/budgets/shared/Models'
import { expiredKeys } from '../../modules/budgets/shared/rules'
import type { KeyNames } from '../../modules/budgets/shared/words'
import { NS } from './i18n'

const EVERY_KEY = { include_archived: true }
const NO_KEYS: readonly TeamKey[] = []

function useKeyLabel(): (key: TeamKey) => string {
  const { t } = useTranslation(NS)
  return useMemo(() => (key) => (key.owner_username === '' ? key.name : t('keyName', { name: key.name, owner: key.owner_username })), [t])
}

export function useKeyNames(): KeyNames {
  const label = useKeyLabel()
  const keys = useTeamKeys(EVERY_KEY).data?.keys ?? NO_KEYS
  return useMemo(() => new Map(keys.map((k) => [k.id, label(k)])), [keys, label])
}

export const useExpiredKeys = (): ReadonlySet<string> => expiredKeys(useTeamKeys(EVERY_KEY).data?.keys)

export function useKeyOf(id: string | undefined): TeamKey | undefined {
  const keys = useTeamKeys(EVERY_KEY).data?.keys
  return useMemo(() => (id === undefined ? undefined : keys?.find((k) => k.id === id)), [keys, id])
}

export function useTargets(): { targets: BudgetTargets; isShort: boolean } {
  const label = useKeyLabel()
  const users = useTeamUsers()
  const projects = useTeamProjects()
  const keys = useTeamKeys(EVERY_KEY)
  const config = useConfig()
  const targets = useMemo(() => {
    const own = keys.data?.keys.filter((k) => k.status === 'active').map((k) => ({ id: k.id, label: label(k) })) ?? []
    const written = (config.data?.keys ?? []).filter((k) => (keys.data === undefined || k.origin === 'config') && !own.some((o) => o.id === k.id))
    return {
      projects: (projects.data ?? config.data)?.projects.map((p) => p.name) ?? [],
      users: (users.data?.users ?? []).filter((u) => u.status === 'active').map((u) => ({ id: u.id, label: u.username })),
      keys: [...own, ...written.map((k) => ({ id: k.id, label: k.id }))],
    }
  }, [users.data, projects.data, keys.data, config.data, label])
  return { targets, isShort: [users, projects, keys, config].some((q) => q.isError && q.data === undefined) }
}

const isRenamed = (item: unknown): item is { name: string; alias: string } => typeof item === 'object' && item !== null && typeof Reflect.get(item, 'name') === 'string' && typeof Reflect.get(item, 'alias') === 'string'

export function aliasesOf({ file, models }: Pick<WireAccountDetail, 'file' | 'models'>): { alias: string; model: string }[] {
  const served = new Set(models.map(modelKey))
  const written: unknown = file?.models
  return (Array.isArray(written) ? written : []).filter(isRenamed).flatMap(({ name, alias }) => (served.has(modelKey(alias)) ? [{ alias, model: name }] : []))
}

export function useCatalog(): { catalog: ModelCatalog | null; isShort: boolean } {
  const client = useQueryClient()
  const accounts = useAccounts().data?.accounts
  const ids = useMemo(() => (accounts ?? []).filter((a) => a.configured_models.length > 0).map((a) => a.id), [accounts])
  useEffect(() => readAhead(client, ids.map(reads.account)), [client, ids])
  const files = useQueries({ queries: ids.map((id) => ({ queryKey: reads.account(id).key, enabled: false })) })
  const details = files.map((q) => q.data as WireAccountDetail | undefined)
  return {
    catalog: accounts === undefined ? null : { models: poolModels(accounts), aliases: details.flatMap((d) => (d ? aliasesOf(d) : [])) },
    isShort: files.some((q) => q.isError) || details.some((d) => d?.file === null),
  }
}
