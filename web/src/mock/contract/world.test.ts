import { QueryClient } from '@tanstack/react-query'
import { expect, test } from 'vitest'
import { createWorld } from './world'

const KEY = 'sk-TEST-ONLY-9f3a'
const PROXY = 'http://proxy-user:TEST-ONLY-pass@proxy.test:8080'
const GONE = 'TEST-ONLY'

async function everything(world: ReturnType<typeof createWorld>, ids: string[]): Promise<string> {
  const client = new QueryClient()
  await client.fetchQuery({ queryKey: ['accounts', {}], queryFn: () => world.accounts() })
  await client.fetchQuery({ queryKey: ['status', {}], queryFn: () => world.status() })
  for (const id of ids) await client.fetchQuery({ queryKey: ['account', { id }], queryFn: () => world.account(id) })
  return JSON.stringify(client.getQueryCache().getAll().map((q) => [q.queryKey, q.state.data]))
}

test('the credential and the proxy address a person writes never come back from the development backend, in a file or in any cached answer', async () => {
  const world = createWorld()
  await world.createAccount({ account: 'made', preset: 'glm-coding', definition: { adapter: 'openai-compat', credential: KEY, proxy: PROXY, models: ['m1'] } })
  expect((await world.account('made')).file).toEqual({ adapter: 'openai-compat', models: ['m1'] })
  await world.updateAccount({ account: 'made', patch: { credential: KEY + '-2', proxy: PROXY + '/2', weight: 3 } })
  await world.updateAccount({ account: 'glm-main', patch: { credential: KEY, proxy: PROXY } })
  const file = (await world.account('made')).file
  expect(file).toMatchObject({ weight: 3 })
  expect(file).not.toHaveProperty('credential')
  expect(file).not.toHaveProperty('proxy')
  expect((await world.account('made')).proxy_set).toBe(true)
  expect(await everything(world, ['made', 'glm-main'])).not.toContain(GONE)
})

test('a Codex login written with a proxy leaves it out of every answer too', async () => {
  const world = createWorld()
  const { session } = await world.startCodexLogin({ account: 'codex-new', proxy: PROXY, models: ['gpt-5.5-codex'] })
  for (let i = 0; i < 4; i++) await world.codexLoginStatus({ session })
  expect(await everything(world, ['codex-new'])).not.toContain(GONE)
})

test('resetting an open breaker ends its wait and leaves it open; any other breaker stays as it is', async () => {
  const world = createWorld()
  expect(await world.resetBreaker({ account: 'qwen.backup' })).toMatchObject({ reset: true, breaker: { state: 'open' } })
  const { state, breaker, recovers_at, snapshot_at } = { ...(await world.account('qwen.backup')) }
  expect([state, breaker.open_until, recovers_at].map((v) => (v === 'breaker_open' ? v : Date.parse(v ?? '') <= Date.parse(snapshot_at)))).toEqual(['breaker_open', true, true])
  for (const a of (await world.accounts()).accounts.filter((a) => a.breaker.state !== 'open')) expect(await world.resetBreaker({ account: a.id }), a.id).toEqual({ account: a.id, reset: false, breaker: a.breaker })
})
