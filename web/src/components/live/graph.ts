import type { LiveFlow, MyLiveFlow, WireAccount } from '../../data'
import { bucketOf, type Bucket } from '../../data/views/accounts'

export type Side = 'from' | 'to'

export interface Stages {
  queued: number
  waiting: number
  attempting: number
  streaming: number
  retrying: number
}

export interface Stream extends Stages {
  from: string
  to: string | null
  sent: number
  switched: number
}

export const NO_PROJECT = ''
export const REST = '\0rest'

const byId = (a: string, b: string): number => (a === NO_PROJECT ? 1 : 0) - (b === NO_PROJECT ? 1 : 0) || a.localeCompare(b, 'en', { numeric: true })

export const inFlight = (s: Stages): number => s.waiting + s.attempting
export const awaiting = (s: Stages): number => Math.max(0, s.attempting - s.streaming)
export const callsOf = (s: Stages): number => s.queued + inFlight(s)

export function sum(list: readonly Stages[]): Stages {
  const out: Stages = { queued: 0, waiting: 0, attempting: 0, streaming: 0, retrying: 0 }
  for (const s of list) for (const key of Object.keys(out) as (keyof Stages)[]) out[key] += s[key]
  return out
}

function merge<F extends LiveFlow | MyLiveFlow>(flows: readonly F[], toOf: (flow: F) => string | null): Stream[] {
  const by = new Map<string, Stream>()
  for (const flow of flows) {
    const [from, to] = [flow.project ?? NO_PROJECT, toOf(flow)]
    const key = JSON.stringify([from, to])
    const was = by.get(key)
    by.set(key, { from, to, ...sum(was ? [was, flow] : [flow]), sent: (was?.sent ?? 0) + flow.pulse.released, switched: (was?.switched ?? 0) + flow.pulse.switched })
  }
  return [...by.values()]
}

export const accountStreams = (flows: readonly LiveFlow[]): Stream[] => merge(flows, (f) => f.account)
export const modelStreams = (flows: readonly MyLiveFlow[]): Stream[] => merge(flows, (f) => f.model)

export interface Sighting {
  since: number
  last: number
  load: number
}

export interface Seen {
  at: number
  from: ReadonlyMap<string, Sighting>
  to: ReadonlyMap<string, Sighting>
}

export const NOTHING_SEEN: Seen = { at: 0, from: new Map(), to: new Map() }

const RECENT_MS = 10_000

function sight(before: ReadonlyMap<string, Sighting>, streams: readonly Stream[], side: Side, at: number): Map<string, Sighting> {
  const load = new Map<string, number>()
  for (const s of streams) {
    const id = s[side]
    if (id !== null) load.set(id, (load.get(id) ?? 0) + callsOf(s))
  }
  const out = new Map(before)
  for (const [id, calls] of load) {
    const was = before.get(id)
    out.set(id, was && at - was.last <= RECENT_MS ? { ...was, last: at } : { since: at, last: at, load: calls })
  }
  return out
}

export const look = (seen: Seen, streams: readonly Stream[], at: number): Seen => ({ at, from: sight(seen.from, streams, 'from', at), to: sight(seen.to, streams, 'to', at) })

export const recent = (seen: Seen, side: Side): string[] =>
  [...seen[side]]
    .filter(([, s]) => seen.at - s.last <= RECENT_MS)
    .sort(([a, x], [b, y]) => x.since - y.since || y.load - x.load || byId(a, b))
    .map(([id]) => id)

export interface Kept {
  shown: string[]
  rest: string[]
}

export function keep(ranked: Iterable<string>, room: number): Kept {
  const ids = [...new Set(ranked)]
  const shown = ids.length <= room ? ids : ids.slice(0, room)
  return { shown: shown.sort(byId), rest: ids.slice(shown.length) }
}

type Judged = Pick<WireAccount, 'id' | 'state' | 'needs_person' | 'callable'>

const BUCKETS: readonly Bucket[] = ['normal', 'resting', 'attention']

export function foldAccounts<A extends Judged>(accounts: readonly A[], active: readonly string[], room: number): { shown: A[]; rest: { bucket: Bucket; accounts: A[] }[] } {
  const sorted = [...accounts].sort((a, b) => byId(a.id, b.id))
  if (sorted.length <= room) return { shown: sorted, rest: [] }
  const known = new Set(sorted.map((a) => a.id))
  const named = new Set(active.filter((id) => known.has(id)).slice(0, Math.max(0, room - BUCKETS.length)))
  const hidden = sorted.filter((a) => !named.has(a.id))
  return {
    shown: sorted.filter((a) => named.has(a.id)),
    rest: BUCKETS.map((bucket) => ({ bucket, accounts: hidden.filter((a) => bucketOf(a) === bucket) })).filter((g) => g.accounts.length > 0),
  }
}

export interface Size {
  width: number
  height: number
}

export interface Spot {
  x: number
  y: number
}

const INSET = 12
const LEAST_GAP = 15
const MOST_GAP = 30
const CENTRE = 0.47
const MOUTH = 0.2

export const centreOf = ({ width, height }: Size): Spot => ({ x: width * CENTRE, y: height / 2 })
export const radiusOf = ({ width, height }: Size): number => Math.max(0, Math.min(width * 0.27, height / 2 - INSET))
export const capacityOf = (size: Size): number => Math.floor((2 * radiusOf(size)) / LEAST_GAP) + 1
export const gapOf = (size: Size, count: number): number => (count < 2 ? MOST_GAP : Math.min(MOST_GAP, (2 * radiusOf(size)) / (count - 1)))

export function spotsOf(size: Size, count: number, side: Side): Spot[] {
  const { x, y } = centreOf(size)
  const r = radiusOf(size)
  const gap = gapOf(size, count)
  return Array.from({ length: count }, (_, i) => {
    const dy = (i - (count - 1) / 2) * gap
    const reach = MOUTH * r + (1 - MOUTH) * Math.sqrt(Math.max(0, r * r - dy * dy))
    return { x: side === 'from' ? x - reach : x + reach, y: y + dy }
  })
}

interface Ends {
  key: string
  from: string
  to: string
}

export interface Chord extends Ends {
  calls: number
  retrying: number
  out: number
  back: number
  sent: number
  switched: number
}

interface Place {
  id: string
  members: readonly string[]
}

const placesOf = (nodes: readonly Place[]): Map<string, string> => new Map(nodes.flatMap((n) => n.members.map((id) => [id, n.id] as const)))

export function chordsOf(streams: readonly Stream[], left: readonly Place[], right: readonly Place[]): Chord[] {
  const [from, to] = [placesOf(left), placesOf(right)]
  const chords = new Map<string, Chord>()
  for (const s of streams) {
    const a = from.get(s.from)
    const b = s.to === null ? undefined : to.get(s.to)
    if (a === undefined || b === undefined || callsOf(s) + s.sent + s.switched === 0) continue
    const key = JSON.stringify([a, b])
    const was = chords.get(key) ?? { key, from: a, to: b, calls: 0, retrying: 0, out: 0, back: 0, sent: 0, switched: 0 }
    chords.set(key, {
      ...was,
      calls: was.calls + callsOf(s),
      retrying: was.retrying + s.retrying,
      out: was.out + awaiting(s),
      back: was.back + s.streaming,
      sent: was.sent + s.sent,
      switched: was.switched + s.switched,
    })
  }
  return [...chords.values()]
}

const THIN = 1
const THICK = 5
export const chordWidth = (calls: number): number => Math.min(THICK, Math.max(THIN, (THIN + Math.sqrt(calls)) / 2))

export type MoteKind = 'out' | 'back' | 'switch'
export interface Mote extends Ends {
  kind: MoteKind
  at: number
  speed: number
  once: boolean
}

export const MOTES_PER_CHORD = 3
export const MOTES = 140
const SLOWEST = 0.5
const GOLDEN = 0.618

const lively = (calls: number): number => (calls === 0 ? 0 : Math.ceil(Math.sqrt(calls) / 1.6))

function wish(chord: Chord, room: number): MoteKind[] {
  const [back, out] = [lively(chord.back), lively(chord.out)]
  const inTurn = Array.from({ length: Math.max(back, out) }, (_, i): MoteKind[] => [...(i < back ? (['back'] as const) : []), ...(i < out ? (['out'] as const) : [])])
  return inTurn.flat().slice(0, room)
}

export function settleMotes(motes: readonly Mote[], chords: readonly Chord[]): Mote[] {
  const along = ({ key, from, to }: Ends, kind: MoteKind, at: number, once: boolean): Mote => ({ key, from, to, kind, at, speed: once ? SLOWEST : SLOWEST + at / 4, once })
  const live = new Set(chords.map((c) => c.key))
  const ending = motes.filter((m) => m.once && !live.has(m.key)).map((m) => [m])
  const going = chords.map((chord, i) => {
    const mine = motes.filter((m) => m.key === chord.key)
    const events = [
      ...mine.filter((m) => m.once),
      ...Array.from({ length: chord.switched }, (_, n) => along(chord, 'switch', -n / MOTES_PER_CHORD, true)),
      ...(chord.sent > 0 && chord.out === 0 ? [along(chord, 'out', 0, true)] : []),
    ].slice(0, MOTES_PER_CHORD)
    const loops = mine.filter((m) => !m.once)
    const steady = wish(chord, MOTES_PER_CHORD - events.length).map((kind, n) => {
      const same = loops.findIndex((m) => m.kind === kind)
      return same >= 0 ? loops.splice(same, 1)[0] : along(chord, kind, (i * GOLDEN + n / MOTES_PER_CHORD) % 1, false)
    })
    return [...events, ...steady]
  })
  const perChord = [...ending, ...going]
  return Array.from({ length: MOTES_PER_CHORD }, (_, n) => perChord.flatMap((list) => list[n] ?? []))
    .flat()
    .slice(0, MOTES)
}

export const moveMotes = (motes: readonly Mote[], seconds: number): Mote[] =>
  motes.map((m) => ({ ...m, at: m.once ? m.at + m.speed * seconds : (m.at + m.speed * seconds) % 1 })).filter((m) => m.at < 1)

export function pointOn(a: Spot, centre: Spot, b: Spot, at: number): Spot {
  const u = 1 - at
  return { x: u * u * a.x + 2 * u * at * centre.x + at * at * b.x, y: u * u * a.y + 2 * u * at * centre.y + at * at * b.y }
}

export function topStreams(streams: readonly Stream[], side: Side, most: number): { id: string | null; calls: number }[] {
  const by = new Map<string | null, number>()
  for (const s of streams) by.set(s[side], (by.get(s[side]) ?? 0) + callsOf(s))
  return [...by]
    .filter(([, calls]) => calls > 0)
    .sort(([a, x], [b, y]) => y - x || byId(a ?? '', b ?? ''))
    .slice(0, most)
    .map(([id, calls]) => ({ id, calls }))
}

const LEAST_WINDOW_S = 3

export const perSecond = ({ ended, window_s: seconds }: { ended: number; window_s: number }): number | null => (seconds < LEAST_WINDOW_S ? null : ended / seconds)
