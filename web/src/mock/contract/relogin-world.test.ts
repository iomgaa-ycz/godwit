import { expect, test } from 'vitest'
import { createWorld } from './world'

const finish = async (world: ReturnType<typeof createWorld>, session: string) => {
  const seen = []
  for (let i = 0; i < 4; i++) seen.push(await world.codexLoginStatus({ session }))
  return seen
}

test('a sign-in again that succeeds unlocks the account and changes nothing else', async () => {
  const world = createWorld()
  const before = (await world.accounts()).accounts.find((a) => a.id === 'codex-a')
  expect(before).toMatchObject({ credential_locked: true, needs_person: true })
  const started = await world.startCodexRelogin({ account: 'codex-a' })
  const seen = await finish(world, started.session)
  expect(seen.map((s) => s.status)).toEqual(['pending', 'writing', 'done', 'done'])
  const after = (await world.accounts()).accounts.find((a) => a.id === 'codex-a')
  expect(after).toMatchObject({ credential_locked: false, needs_person: false, state: 'normal', models: before?.models, limits: before?.limits })
  expect((await world.accounts()).accounts).toHaveLength((await createWorld().accounts()).accounts.length)
})

test.each([
  ['account_mismatch', ['pending', 'failed']],
  ['account_changed', ['pending', 'writing', 'failed']],
] as const)('a sign-in again that ends in %s fails with it and leaves the account locked', async (end, statuses) => {
  const world = createWorld({ relogin: { 'codex-a': end } })
  const { session } = await world.startCodexRelogin({ account: 'codex-a' })
  const seen = await finish(world, session)
  expect(seen.map((s) => s.status).filter((s, i, all) => all.indexOf(s) === i)).toEqual(statuses)
  expect(seen.at(-1)).toMatchObject({ status: 'failed', error: end })
  expect((await world.accounts()).accounts.find((a) => a.id === 'codex-a')).toMatchObject({ credential_locked: true })
})

test('a start for an account that is not there, not Codex, or already signing in is refused like the gateway refuses it', async () => {
  const world = createWorld()
  await expect(world.startCodexRelogin({ account: 'nope' })).rejects.toEqual({ code: 'account_not_found', status: 404 })
  await expect(world.startCodexRelogin({ account: 'glm-main' })).rejects.toEqual({ code: 'invalid_account', status: 400, message: 'adapter: not codex' })
  await world.startCodexRelogin({ account: 'codex-a' })
  await expect(world.startCodexRelogin({ account: 'codex-a' })).rejects.toEqual({ code: 'login_in_progress', status: 409 })
})

test('a sign-in again can be cancelled while it waits', async () => {
  const world = createWorld()
  const { session } = await world.startCodexRelogin({ account: 'codex-a' })
  expect(await world.cancelCodexLogin({ session })).toMatchObject({ status: 'cancelled' })
  expect((await world.accounts()).accounts.find((a) => a.id === 'codex-a')).toMatchObject({ credential_locked: true })
})
