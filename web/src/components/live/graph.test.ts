import { expect, test } from 'vitest'
import type { LiveFlow, WireAccount } from '../../data'
import { accountStreams, capacityOf, centreOf, chordsOf, chordWidth, foldAccounts, gapOf, keep, look, MOTES, MOTES_PER_CHORD, moveMotes, NO_PROJECT, NOTHING_SEEN, perSecond, pointOn, radiusOf, recent, settleMotes, spotsOf, topStreams, type Chord } from './graph'

const PULSE = { started: 0, released: 0, switched: 0, ended: 0, recovered: 0, not_recovered: 0 }
const flow = (project: string | null, account: string | null, over: Partial<LiveFlow> = {}): LiveFlow => ({ project, model: 'm', account, queued: 0, waiting: 0, attempting: 1, streaming: 0, retrying: 0, pulse: PULSE, ...over })
const chord = (key: string, over: Partial<Chord> = {}): Chord => ({ key, from: key, to: 'a', calls: 1, retrying: 0, out: 0, back: 0, sent: 0, switched: 0, ...over })
const place = (...ids: string[]) => ids.map((id) => ({ id, members: [id] }))
const RING = { width: 954, height: 225 }

test('nodes sit in order on two facing arcs, evenly apart and inside the box', () => {
  for (const size of [RING, { width: 660, height: 190 }, { width: 340, height: 296 }, { width: 904, height: 110 }]) {
    const room = capacityOf(size)
    const [centre, r] = [centreOf(size), radiusOf(size)]
    const [left, right] = [spotsOf(size, room, 'from'), spotsOf(size, room, 'to')]
    left.forEach((spot, i) => {
      expect(spot.x + right[i].x).toBeCloseTo(2 * centre.x)
      expect(spot.y).toBeCloseTo(right[i].y)
      expect(centre.x - spot.x).toBeGreaterThan(0)
      expect(centre.x - spot.x).toBeLessThanOrEqual(r)
      if (i > 0) expect(spot.y - left[i - 1].y).toBeGreaterThanOrEqual(15)
    })
    expect(left[0].y).toBeGreaterThanOrEqual(0)
    expect(left.at(-1)!.y).toBeLessThanOrEqual(size.height)
  }
  expect([capacityOf(RING), gapOf(RING, 3), spotsOf(RING, 1, 'to')[0].y]).toEqual([14, 30, 112.5])
  expect(spotsOf({ width: 0, height: 0 }, 2, 'from').every(({ x, y }) => Number.isFinite(x) && Number.isFinite(y))).toBe(true)
})

test('accounts that fit are all drawn; of fifty the busy ones keep their name and the rest fold by what they need', () => {
  const account = (n: number, state: WireAccount['state'] = 'normal') => ({ id: `pool-${n}`, state, needs_person: state === 'locked', callable: state === 'normal' })
  const few = [account(10), account(2, 'locked'), account(1)]
  expect(foldAccounts(few, [], 3)).toEqual({ shown: [few[2], few[1], few[0]], rest: [] })
  const fifty = Array.from({ length: 50 }, (_, i) => account(i + 1, i < 4 ? 'locked' : i < 10 ? 'cooling' : 'normal'))
  const room = capacityOf(RING)
  const active = ['gone', ...fifty.slice(8, 40).map((a) => a.id)]
  const { shown, rest } = foldAccounts(fifty, active, room)
  expect(shown.map((a) => a.id)).toEqual(Array.from({ length: 11 }, (_, i) => `pool-${i + 9}`))
  expect(rest.map((g) => [g.bucket, g.accounts.length])).toEqual([['normal', 31], ['resting', 4], ['attention', 4]])
  expect(shown.length + rest.length).toBeLessThanOrEqual(room)
  expect(new Set([...shown, ...rest.flatMap((g) => g.accounts)]).size).toBe(50)
})

test('names keep their seats while they have calls, and lose them only after ten quiet seconds', () => {
  const at = (seconds: number, ...projects: (string | null)[]) => (seen: typeof NOTHING_SEEN) => look(seen, accountStreams(projects.map((p) => flow(p, 'a'))), seconds * 1000)
  const first = at(1, 'b', null, 'a10', 'a9')(NOTHING_SEEN)
  expect(recent(first, 'from')).toEqual(['a9', 'a10', 'b', NO_PROJECT])
  const later = at(8, 'new', 'b')(first)
  expect(recent(later, 'from')).toEqual(['a9', 'a10', 'b', NO_PROJECT, 'new'])
  expect(recent(at(12, 'b')(later), 'from')).toEqual(['b', 'new'])
  expect(keep(['b', 'new', 'b', 'a', NO_PROJECT], 3)).toEqual({ shown: ['a', 'b', 'new'], rest: [NO_PROJECT] })
})

test('calls of two models between the same ends are one flow, and folded nodes share their chords', () => {
  const streams = accountStreams([flow('p', 'a', { streaming: 1 }), flow('p', 'a', { model: 'n', attempting: 2, retrying: 1, pulse: { ...PULSE, released: 2, switched: 1 } }), flow('p', 'b'), flow('q', null, { queued: 3, attempting: 0 })])
  expect(streams).toHaveLength(3)
  expect(streams[0]).toMatchObject({ attempting: 3, streaming: 1, retrying: 1, sent: 2, switched: 1 })
  const [one, ...others] = chordsOf(streams, place('p', 'q'), [{ id: '+', members: ['a', 'b'] }])
  expect(others).toEqual([])
  expect(one).toMatchObject({ from: 'p', to: '+', calls: 4, out: 3, back: 1, retrying: 1, sent: 2, switched: 1 })
  expect(chordsOf(streams, place('p'), place('b')).map((c) => c.calls)).toEqual([1])
  expect(topStreams(streams, 'to', 2)).toEqual([{ id: 'a', calls: 3 }, { id: null, calls: 3 }])
})

test('a chord widens with its calls from one to five pixels', () => {
  const widths = [0, 1, 4, 16, 81, 10_000].map(chordWidth)
  expect(widths).toEqual([1, 1, 1.5, 2.5, 5, 5])
})

test('particles follow real calls: at most three a chord and 140 in all, looping while calls last and gone when they end', () => {
  const busy = settleMotes([], [chord('k', { out: 1, back: 100 })])
  expect(busy.map((m) => m.kind).sort()).toEqual(['back', 'back', 'out'])
  expect(busy).toHaveLength(MOTES_PER_CHORD)
  const moved = moveMotes(busy, 5)
  expect(moved).toHaveLength(3)
  expect(settleMotes(moved, [chord('k', { out: 1, back: 100 })])).toEqual(moved)
  expect(settleMotes(moved, [chord('k')])).toEqual([])
  expect(settleMotes(moved, [])).toEqual([])
  const crowd = settleMotes([], Array.from({ length: 200 }, (_, i) => chord(`k${i}`, { back: 9 })))
  expect([crowd.length, new Set(crowd.map((m) => m.key)).size]).toEqual([MOTES, MOTES])
  for (const quiet of [chord('k', { calls: 3, retrying: 2 }), chord('k', { calls: 0 })]) expect(settleMotes([], [quiet])).toEqual([])
})

test('a switch and a call gone between two frames cross once, even after their chord is gone', () => {
  const events = settleMotes([], [chord('k', { calls: 0, sent: 1, switched: 1 })])
  expect(events.map((m) => [m.kind, m.once])).toEqual([['switch', true], ['out', true]])
  const halfway = moveMotes(settleMotes(events, []), 1)
  expect(halfway).toHaveLength(2)
  expect(moveMotes(halfway, 1.1)).toEqual([])
  const [a, centre, b] = [{ x: 0, y: 0 }, { x: 10, y: 10 }, { x: 20, y: 0 }]
  expect([0, 0.5, 1].map((at) => pointOn(a, centre, b, at))).toEqual([a, { x: 10, y: 5 }, b])
})

test('the pace is not told from less than three seconds', () => {
  expect([perSecond({ ended: 4, window_s: 2 }), perSecond({ ended: 25, window_s: 10 }), perSecond({ ended: 0, window_s: 10 })]).toEqual([null, 2.5, 0])
})
