import type { Transport } from './transport.js'

export interface Runtime {
  now(): number
  random(): number
  after(seconds: number, action: () => void): () => void
  sleep(seconds: number, signal: AbortSignal | undefined): Promise<void>
  warn(message: string): void
  readonly connectSeconds: number
  readonly writeSeconds: number
  readonly adminReadSeconds: number
  wrap?(transport: Transport): Transport
}

export const RUNTIME: unique symbol = Symbol('godwit.runtime')

// EXTERNAL: Node setTimeout overflows 32-bit signed int (>2^31-1 ms) and fires immediately, so clamp timer chunks.
const MAX_TIMER_MS = 2 ** 31 - 1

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
