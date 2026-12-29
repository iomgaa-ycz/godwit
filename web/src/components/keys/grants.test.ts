import { beforeAll, expect, test } from 'vitest'
import type { TeamUser } from '../../data'
import { createWorld } from '../../mock/contract/world'
import { choicesOf, effectiveAccounts, mayUseProject, type Pool } from './grants'

let pool: Pool
let users: readonly TeamUser[]
beforeAll(async () => {
  const api = createWorld({ me: 'usr_dev' })
  const [people, { groups }, { projects }, { accounts }] = await Promise.all([api.teamUsers(), api.teamGroups(), api.teamProjects(), api.accounts()])
  users = people.users
  pool = { groups, projects, models: [{ model: 'glm-5.3', fallback: [] }, { model: 'claude-sonnet-5-5', fallback: [] }], accounts }
})
const of = (id: string, over: Partial<TeamUser> = {}): TeamUser => ({ ...(users.find((u) => u.id === id) as TeamUser), ...over })
const ids = (list: readonly { id: string }[]) => list.map((a) => a.id).sort()

test('a member is offered what their groups and their own additions give, and no more', () => {
  const lin = choicesOf(of('usr_lin'), pool)
  expect(lin.projects).toEqual(['beta', 'lab/eval', '~lin'])
  expect(lin.source_tags).toEqual(['cn', 'shared'])
  expect(ids(lin.accounts)).toContain('custom-a')
  expect(ids(lin.accounts)).not.toContain('codex-a')
  expect([...effectiveAccounts(of('usr_lin'), pool.groups, pool.accounts)].sort()).toEqual(ids(lin.accounts))
  expect(choicesOf(null, pool)).toEqual({ projects: [], models: [], source_tags: [], accounts: [] })
})

test('an administrator reaches every account and model, and only the projects they are a member of', () => {
  const admin = choicesOf(of('usr_dev'), pool)
  expect(admin.accounts).toHaveLength(pool.accounts.length)
  expect(admin.projects).toEqual(['~admin'])
  const granted = pool.projects.map((p) => (p.name === 'beta' ? { ...p, members: [...p.members, { user_id: 'usr_dev', username: 'admin', granted_at: '' }] } : p))
  expect(choicesOf(of('usr_dev'), { ...pool, projects: granted }).projects).toEqual(['beta', '~admin'])
  const lab = pool.projects.find((p) => p.name === 'lab/eval')!
  expect(['usr_dev', 'usr_lin', 'usr_wei'].map((id) => mayUseProject(of(id), lab))).toEqual([false, true, false])
})

test('what a user is held to is taken off, whatever the role', () => {
  const held = { restrict_sources: { all: false, source_tags: ['cn'], accounts: [] }, restrict_models: { all: false, models: ['GLM-5.3'] } }
  for (const id of ['usr_wei', 'usr_dev']) {
    const choices = choicesOf(of(id, held), pool)
    expect(choices.models).toEqual(['glm-5.3'])
    expect(choices.accounts.length).toBeGreaterThan(0)
    expect(choices.accounts.every((a) => a.source_tags.includes('cn'))).toBe(true)
  }
  expect(choicesOf(of('usr_wei', held), pool).source_tags).toEqual(['cn'])
})

test('a configured name that only falls back is offered to a member whose accounts serve, and who may call, what it falls back to', () => {
  const named: Pool = { ...pool, models: [{ model: 'house', fallback: ['nobody', 'GLM-5.3'] }, { model: 'far', fallback: ['nobody'] }] }
  const models = (over: Partial<TeamUser> = {}, id = 'usr_lin') => choicesOf(of(id, over), named).models
  expect(models()).toContain('house')
  expect(models()).not.toContain('far')
  expect(models({ restrict_models: { all: false, models: ['house'] } })).toEqual([])
  expect(models({ restrict_models: { all: false, models: ['house', 'glm-5.3'] } })).toEqual(['glm-5.3', 'house'])
  expect(models({}, 'usr_dev')).toEqual(expect.arrayContaining(['house', 'far']))
})
