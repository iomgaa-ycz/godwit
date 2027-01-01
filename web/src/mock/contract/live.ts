import type { EventBytes } from '../../data/api'
import type { AccountRow, LivePulse } from '../../data/contract'
import { nine } from './samples'

export type LiveScene = 'idle' | 'busy' | 'retry' | 'broken' | 'crowd'

const BEAT_MS = 500
const RECENT_BEATS = 20
const SCENES: Record<LiveScene, { calls: number; failing: number }> = {
  idle: { calls: 0, failing: 0 },
  busy: { calls: 36, failing: 0.08 },
  retry: { calls: 28, failing: 0.6 },
  broken: { calls: 0, failing: 0 },
  crowd: { calls: 180, failing: 0.1 },
}
const PLACES = [
  { project: 'beta', key_id: 'key_lin_main' },
  { project: 'beta', key_id: 'key_lin_ci' },
  { project: 'lab/eval', key_id: 'key_lin_main' },
  { project: 'alpha', key_id: null },
  { project: 'eval', key_id: null },
  { project: null, key_id: null },
]
const NO_PULSE: LivePulse = { started: 0, released: 0, switched: 0, ended: 0, recovered: 0, not_recovered: 0 }

type Stage = 'queued' | 'waiting' | 'attempting' | 'streaming'
interface Call {
  project: string | null
  key_id: string | null
  model: string
  account: string | null
  stage: Stage
  failed: boolean
  left: number
}
type Happened = { call: Call; what: keyof LivePulse }
type Pool = () => readonly Pick<AccountRow, 'id' | 'models' | 'callable' | 'state'>[]
interface Link {
  send(text: string): void
  close(): void
  frame(): object
  last: string
}

function randomFrom(seed: number): () => number {
  let state = seed
  return () => (state = (state * 48_271) % 2_147_483_647) / 2_147_483_647
}

function counted(calls: readonly Call[], happened: readonly Happened[]) {
  const on = (...stages: Stage[]): number => calls.filter((c) => stages.includes(c.stage)).length
  const pulse = { ...NO_PULSE }
  for (const { what } of happened) pulse[what]++
  return { queued: on('queued'), waiting: on('waiting'), attempting: on('attempting', 'streaming'), streaming: on('streaming'), retrying: calls.filter((c) => c.failed && c.stage !== 'streaming').length, pulse }
}
const withoutZeros = (counts: object): object => Object.fromEntries(Object.entries(counts).filter(([, n]) => n !== 0))

export function liveWorld(scene: LiveScene = 'idle', every: number | null = null) {
  const random = randomFrom(20_260_217)
  const links = new Set<Link>()
  let playing = scene
  let pool: Pool = () => []
  let calls: Call[] = []
  let beat = 0
  let past: Happened[][] = []
  let timer: ReturnType<typeof setInterval> | undefined

  const oneOf = <T>(list: readonly T[]): T | undefined => list[Math.floor(random() * list.length)]
  const serving = (model?: string) => pool().filter((a) => a.models.length > 0 && (a.callable || a.state === 'half_open') && (model === undefined || a.models.includes(model)))
  const begin = (stage: Stage): Call | null => {
    const account = oneOf(serving())
    const place = oneOf(PLACES)
    return account && place ? { ...place, model: account.models[0], account: stage === 'queued' ? null : account.id, stage, failed: false, left: 1 + Math.floor(random() * 12) } : null
  }
  const step = (call: Call, note: (what: keyof LivePulse) => void): Call | null => {
    if (call.left > 1) return { ...call, left: call.left - 1 }
    const left = 2 + Math.floor(random() * 14)
    if (call.stage === 'streaming') {
      note('ended')
      if (call.failed) note('recovered')
      return null
    }
    if (call.stage === 'queued' || call.stage === 'waiting') return { ...call, stage: 'attempting', account: oneOf(serving(call.model))?.id ?? call.account, left }
    if (random() >= SCENES[playing].failing) {
      note('released')
      return { ...call, stage: 'streaming', left }
    }
    if (call.failed && random() < 0.3) {
      note('ended')
      note('not_recovered')
      return null
    }
    const other = oneOf(serving(call.model).filter((a) => a.id !== call.account))
    if (!other) return { ...call, stage: 'waiting', account: null, failed: true, left }
    note('switched')
    return { ...call, account: other.id, failed: true, left }
  }
  const move = (): void => {
    const happened: Happened[] = []
    calls = calls.flatMap((call) => step(call, (what) => happened.push({ call, what })) ?? [])
    for (let n = calls.length; n < SCENES[playing].calls; n++) {
      const call = begin(random() < 0.1 ? 'queued' : 'attempting')
      if (!call) break
      calls.push(call)
      happened.push({ call, what: 'started' })
    }
    past = [...past, happened].slice(-RECENT_BEATS)
    beat++
  }

  const frameOf = (own: boolean) => (): object => {
    const mine = (c: Call): boolean => !own || c.key_id !== null
    const running = calls.filter(mine)
    const happened = (past.at(-1) ?? []).filter((h) => mine(h.call))
    const { ended, recovered, not_recovered } = counted([], past.flat().filter((h) => mine(h.call))).pulse
    const nameOf = (c: Call) => (own ? { project: c.project, key_id: c.key_id, model: c.model } : { project: c.project, model: c.model, account: c.account })
    const names = new Map([...running, ...happened.map((h) => h.call)].map((c) => [JSON.stringify(nameOf(c)), nameOf(c)]))
    const counts = counted(running, happened)
    const flows = [...names].map(([id, name]) => {
      const same = (c: Call): boolean => JSON.stringify(nameOf(c)) === id
      const { pulse, ...stages } = counted(running.filter(same), happened.filter((h) => same(h.call)))
      const beats = withoutZeros(pulse)
      return { ...name, ...withoutZeros(stages), ...(Object.keys(beats).length > 0 ? { pulse: beats } : {}) }
    })
    return { in_flight: counts.waiting + counts.attempting, ...counts, recent: { window_s: Math.floor((past.length * BEAT_MS) / 1000), ended, recovered, not_recovered }, flows, omitted: { flows: 0, calls: 0 } }
  }
  const beatTo = (link: Link): void => {
    const frame = link.frame()
    const text = JSON.stringify(frame)
    link.send(text === link.last ? ':\n\n' : `event: frame\ndata: ${JSON.stringify({ snapshot_at: nine(beat * BEAT_MS), ...frame })}\n\n`)
    link.last = text
  }
  const leave = (link: Link): void => {
    links.delete(link)
    if (links.size === 0) clearInterval(timer)
  }
  const advance = (beats = 1): void => {
    for (let i = 0; i < beats; i++) {
      move()
      links.forEach(beatTo)
    }
  }
  const settle = (): void => {
    calls = []
    for (let i = 0; i < RECENT_BEATS; i++) move()
  }

  return {
    advance,
    serve(next: Pool) {
      pool = next
      settle()
    },
    play(next: LiveScene) {
      playing = next
      settle()
      if (next !== 'broken') return links.forEach(beatTo)
      for (const link of links) {
        leave(link)
        link.close()
      }
    },
    async open(own: boolean, signal?: AbortSignal): Promise<EventBytes> {
      if (playing === 'broken') throw { code: 'live_unavailable', status: 503, retry_after_s: 5 }
      const encoder = new TextEncoder()
      let link: Link
      return new ReadableStream<Uint8Array>({
        start(to) {
          link = { send: (text) => to.enqueue(encoder.encode(text)), close: () => to.close(), frame: frameOf(own), last: '' }
          links.add(link)
          link.send('retry: 3000\n\n')
          beatTo(link)
          if (every !== null && links.size === 1) timer = setInterval(advance, every)
          signal?.addEventListener('abort', () => {
            if (!links.has(link)) return
            leave(link)
            to.error(signal.reason)
          }, { once: true })
        },
        cancel: () => leave(link),
      })
    },
  }
}

export type LiveWorld = ReturnType<typeof liveWorld>
