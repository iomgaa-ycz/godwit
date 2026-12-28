import type { Transport } from './transport.js'

/** Everything the client takes from its surroundings, so that the tests can replace it. */
export interface Runtime {
  /** Monotonic seconds. */
  now(): number
  /** Uniform in [0, 1). */
  random(): number
  /** Runs `action` once after `seconds`; the returned function cancels it. */
  after(seconds: number, action: () => void): () => void
  /** Resolves after `seconds`, or as soon as `signal` aborts. */
  sleep(seconds: number, signal: AbortSignal | undefined): Promise<void>
  warn(message: string): void
  readonly connectSeconds: number
  readonly writeSeconds: number
  readonly adminReadSeconds: number
  /** Wraps the transport the client would use. */
  wrap?(transport: Transport): Transport
}

/** Constructor option that replaces the runtime. Not reachable through the package exports. */
export const RUNTIME: unique symbol = Symbol('godwit.runtime')

const MAX_TIMER_MS = 2 ** 31 - 1

// setTimeout fires at once when the delay does not fit in 31 bits.
function after(seconds: number, action: () => void): () => void {
  let timer: NodeJS.Timeout
  const arm = (remaining: number): void => {
    timer =
      remaining > MAX_TIMER_MS
        ? setTimeout(() => arm(remaining - MAX_TIMER_MS), MAX_TIMER_MS)
        : setTimeout(action, remaining)
  }
  arm(seconds * 1000)
  return () => clearTimeout(timer)
}

function sleep(seconds: number, signal: AbortSignal | undefined): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) {
      resolve()
      return
    }
    const finish = (): void => {
      cancel()
      signal?.removeEventListener('abort', finish)
      resolve()
    }
    const cancel = after(seconds, finish)
    signal?.addEventListener('abort', finish, { once: true })
  })
}

export const systemRuntime: Runtime = {
  now: () => performance.now() / 1000,
  random: Math.random,
  after,
  sleep,
  warn: (message) => process.emitWarning(message, { type: 'GodwitRetryWarning', code: 'GODWIT_RETRY' }),
  connectSeconds: 10,
  writeSeconds: 10,
  adminReadSeconds: 150,
}
