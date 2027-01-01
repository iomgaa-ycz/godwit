import { expect, test } from 'vitest'
import { readLiveFrame, readMyLiveFrame, type LiveFrame } from '../../data/contract'
import { liveWorld, type LiveScene } from './live'
import { createWorld } from './world'

const DOWN = { code: 'live_unavailable', status: 503, retry_after_s: 5 }

async function watch(scene: LiveScene, own = false) {
  const live = liveWorld(scene)
  const world = createWorld({ me: 'usr_lin', live, crowd: scene === 'crowd' })
  const reader = (await (own ? world.myLiveStream() : world.liveStream())).getReader()
  const said = async (): Promise<string | null> => {
    const { done, value } = await reader.read()
    return done ? null : new TextDecoder().decode(value)
  }
  expect(await said()).toBe('retry: 3000\n\n')
  const frame = async () => JSON.parse(/^event: frame\ndata: (.+)\n\n$/.exec((await said()) ?? '')?.[1] ?? 'null') as unknown
  return { live, world, said, frame }
}
const sum = (frame: LiveFrame, key: 'queued' | 'waiting' | 'attempting' | 'streaming' | 'retrying'): number => frame.flows.reduce((n, f) => n + f[key], 0)

test('an idle gateway has no flow, and its next beat is a heartbeat', async () => {
  const w = await watch('idle')
  expect(readLiveFrame(await w.frame())).toMatchObject({ in_flight: 0, flows: [], recent: { window_s: 10, ended: 0 } })
  w.live.advance()
  expect(await w.said()).toBe(':\n\n')
})

test.each(['busy', 'retry', 'crowd'] as const)('%s: every beat is a whole frame whose flows add up to its totals, on accounts the list has', async (scene) => {
  const w = await watch(scene)
  const { accounts } = await w.world.accounts()
  const ids = new Set(accounts.map((a) => a.id))
  expect(accounts).toHaveLength(scene === 'crowd' ? 50 : 12)
  let switched = 0
  w.live.advance(40)
  for (let i = 0; i < 41; i++) {
    const frame = readLiveFrame(await w.frame())
    switched += frame.pulse.switched
    for (const key of ['queued', 'waiting', 'attempting', 'streaming', 'retrying'] as const) expect(sum(frame, key), key).toBe(frame[key])
    expect(frame.in_flight).toBe(frame.waiting + frame.attempting)
    expect(frame.recent.recovered + frame.recent.not_recovered).toBeLessThanOrEqual(frame.recent.ended)
    for (const f of frame.flows) expect(f.account === null || ids.has(f.account), f.account ?? '').toBe(true)
  }
  expect(switched).toBeGreaterThan(0)
})

test('the scene can change while someone watches: it goes down, refuses, and comes back', async () => {
  const w = await watch('retry')
  expect(readLiveFrame(await w.frame()).retrying).toBeGreaterThan(0)
  w.live.play('broken')
  expect(await w.said()).toBeNull()
  await expect(w.world.liveStream()).rejects.toEqual(DOWN)
  w.live.play('busy')
  await expect(w.world.liveStream()).resolves.toBeInstanceOf(ReadableStream)
})

test('a member sees the calls of their own keys, and no account', async () => {
  const w = await watch('busy', true)
  const answer = await w.frame()
  const frame = readMyLiveFrame(answer)
  expect(frame.flows.length).toBeGreaterThan(0)
  expect(new Set(frame.flows.map((f) => f.key_id))).toEqual(new Set(['key_lin_main', 'key_lin_ci']))
  expect(JSON.stringify(answer)).not.toContain('"account"')
})
