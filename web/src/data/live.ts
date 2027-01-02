import { useEffect, useSyncExternalStore } from 'react'
import type { EventBytes, ReadOptions } from './api'
import { loadBackend, type Backend } from './backend'
import { useEffectiveCapabilities } from './capabilities-context'
import { capsHasPermission, readLiveFrame, readMyLiveFrame, type CapabilityPermission, type LiveFrame, type MyLiveFrame } from './contract'
import { asFailure } from './errors'
import { useHold } from './hooks'
import { isPermanent, useSession } from './session'

export interface LiveView<F> {
  link: 'connecting' | 'open' | 'broken' | 'refused'
  frame: F | null
}

const FIRST_FRAME_MS = 5_000
const SILENCE_MS = 25_000
const RETRY_MS = [1_000, 2_000, 5_000, 15_000, 30_000]
const JITTER = 0.2
const MAX_DELAY_MS = 2_147_483_647

interface ServerEvent {
  event: string
  data: string
}

async function* serverEvents(bytes: EventBytes): AsyncGenerator<ServerEvent[]> {
  const reader = bytes.getReader()
  const decoder = new TextDecoder()
  let rest = ''
  let event = ''
  let data: string[] = []
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      const lines = (rest + decoder.decode(value, { stream: true })).split('\n')
      rest = lines.pop() ?? ''
      const complete: ServerEvent[] = []
      for (const line of lines.map((l) => l.replace(/\r$/, ''))) {
        const [, field, text] = /^([^:]*)(?:: ?(.*))?$/s.exec(line) ?? []
        if (line === '') {
          if (data.length > 0) complete.push({ event, data: data.join('\n') })
          event = ''
          data = []
        } else if (field === 'event') event = text ?? ''
        else if (field === 'data') data.push(text ?? '')
      }
      yield complete
    }
  } finally {
    void reader.cancel().catch(() => undefined)
  }
}

interface Feed<F> {
  join(sessionEpoch: number): () => void
  subscribe(listener: () => void): () => void
  view(): LiveView<F>
}

function createFeed<F>(open: (backend: Backend, options: ReadOptions) => Promise<EventBytes>, read: (answer: unknown) => F): Feed<F> {
  const idle: LiveView<F> = { link: 'connecting', frame: null }
  const listeners = new Set<() => void>()
  let view = idle
  let joined = 0
  let attempt: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let failures = 0
  let notBefore = 0
  let lastEpoch: number | null = null

  const show = (next: LiveView<F>): void => {
    if (next.link === view.link && next.frame === view.frame) return
    view = next
    listeners.forEach((l) => l())
  }
  const after = (ms: number, run: () => void): void => {
    clearTimeout(timer)
    timer = setTimeout(run, Math.min(Math.max(0, ms), MAX_DELAY_MS))
  }
  const stop = (): void => {
    clearTimeout(timer)
    attempt?.abort()
    attempt = null
  }
  const connect = (): void => {
    const mine = new AbortController()
    const broke = (why: unknown): void => {
      if (attempt === mine) retry(why)
    }
    attempt = mine
    after(FIRST_FRAME_MS, () => broke(null))
    follow(mine).then(() => broke(null), broke)
  }
  const follow = async (mine: AbortController): Promise<void> => {
    const bytes = await open(await loadBackend(), { signal: mine.signal })
    let first = true
    for await (const events of serverEvents(bytes)) {
      if (attempt !== mine) return
      for (const { event, data } of events) {
        if (event === 'bye') return
        if (event !== 'frame') continue
        show({ link: 'open', frame: read(JSON.parse(data)) })
        first = false
        failures = 0
      }
      if (attempt === mine && !first) {
        after(SILENCE_MS, () => {
          if (attempt === mine) retry(null)
        })
      }
    }
  }
  const retry = (why: unknown): void => {
    stop()
    if (isPermanent(why)) return
    const failure = asFailure(why)
    if (failure?.status === 403) return show({ link: 'refused', frame: null })
    const step = RETRY_MS[Math.min(failures, RETRY_MS.length - 1)]
    failures++
    if (failure?.retry_after_s !== undefined) notBefore = performance.now() + failure.retry_after_s * 1000
    show({ link: 'broken', frame: null })
    after(Math.max(step * (1 - JITTER + Math.random() * 2 * JITTER), notBefore - performance.now()), connect)
  }
  const wake = (): void => {
    if (view.link === 'refused') return
    stop()
    if (document.visibilityState === 'hidden') return show(idle)
    const wait = notBefore - performance.now()
    if (wait > 0) {
      show({ link: 'broken', frame: null })
      after(wait, connect)
      return
    }
    show(idle)
    connect()
  }

  return {
    join(sessionEpoch) {
      if (lastEpoch !== null && lastEpoch !== sessionEpoch) notBefore = 0
      lastEpoch = sessionEpoch
      if (joined++ === 0) {
        document.addEventListener('visibilitychange', wake)
        wake()
      }
      return () => {
        if (--joined > 0) return
        document.removeEventListener('visibilitychange', wake)
        stop()
        failures = 0
        show(idle)
      }
    },
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    view: () => view,
  }
}

const allCalls = createFeed<LiveFrame>((b, o) => b.liveStream(o), readLiveFrame)
const ownCalls = createFeed<MyLiveFrame>((b, o) => b.myLiveStream(o), readMyLiveFrame)

function useFeed<F>(feed: Feed<F>, permission: CapabilityPermission): LiveView<F> {
  const { phase, capabilities } = useEffectiveCapabilities()
  const { epoch, signingOut } = useSession()
  const held = useHold() !== null
  const on = phase === 'in' && !signingOut && !held && capsHasPermission(capabilities, permission)
  useEffect(() => (on ? feed.join(epoch) : undefined), [feed, on, epoch])
  return useSyncExternalStore(feed.subscribe, feed.view)
}

export const useLive = (): LiveView<LiveFrame> => useFeed(allCalls, 'calls.read_all')
export const useMyLive = (): LiveView<MyLiveFrame> => useFeed(ownCalls, 'calls.read_own')
