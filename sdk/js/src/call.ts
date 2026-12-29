import { Buffer } from 'node:buffer'

import { DEADLINE_HEADER, sendableDeadline } from './controls.js'
import { GodwitTransportError } from './errors.js'
import type { Runtime } from './runtime.js'
import { type CompleteResponse, type Transport, TransportFailure } from './transport.js'

const BACKOFF_BASE = 2
const BACKOFF_MAX = 30
/** How much longer than the deadline the SDK waits for the gateway to report the outcome itself. */
const LOCAL_MARGIN = 30

export interface Call {
  /** Name in the retry warning. */
  readonly operation: string
  readonly method: string
  readonly target: string
  readonly headers: Readonly<Record<string, string>>
  readonly body: Buffer | undefined
  readonly readSeconds: number | undefined
  readonly deadlineSeconds: number | undefined
  readonly maxAttempts: number
  /** Whether the call may be sent again when no complete answer arrived. */
  readonly retryable: boolean
}

export interface Answer {
  readonly response: CompleteResponse
  readonly attempts: number
}

/** Serializes a request body once, so that every attempt sends the same bytes. */
export function encodeBody(value: unknown): Buffer {
  const text = JSON.stringify(value, (key, item: unknown) => {
    if (typeof item === 'number' && !Number.isFinite(item)) throw new TypeError('the request contains a non-finite number')
    if (!key.isWellFormed() || (typeof item === 'string' && !item.isWellFormed())) {
      throw new TypeError('the request contains a lone surrogate')
    }
    return item
  })
  return Buffer.from(text, 'utf8')
}

function backoff(retry: number, random: number): number {
  return Math.min(BACKOFF_BASE ** retry, BACKOFF_MAX) * (0.5 + random)
}

/**
 * Sends a call and resends it while no complete answer arrives. A complete
 * answer is returned whatever its status is. Rejects with the reason of
 * `signal` when the caller aborts, and with a GodwitTransportError otherwise.
 */
export async function perform(
  call: Call,
  transport: Transport,
  runtime: Runtime,
  signal: AbortSignal | undefined,
): Promise<Answer> {
  signal?.throwIfAborted()
  const start = runtime.now()
  const { deadlineSeconds } = call
  const remaining = (): number => (deadlineSeconds ?? Infinity) - (runtime.now() - start)

  const stop = new AbortController()
  const abort = (): void => stop.abort()
  signal?.addEventListener('abort', abort, { once: true })
  const cancelLimit = deadlineSeconds === undefined ? undefined : runtime.after(deadlineSeconds + LOCAL_MARGIN, abort)

  let { headers } = call
  let attempts = 0
  const giveUp = (code: string): GodwitTransportError =>
    new GodwitTransportError(`GodwitTransportError (${code})`, { attempts })
  try {
    for (;;) {
      attempts++
      let failure: TransportFailure
      try {
        return { response: await transport({ ...call, headers }, stop.signal), attempts }
      } catch (error) {
        signal?.throwIfAborted()
        if (!(error instanceof TransportFailure)) throw error
        failure = error
      }
      if (stop.signal.aborted) throw giveUp('LOCAL_DEADLINE')
      if (!call.retryable || !failure.incomplete || attempts >= call.maxAttempts) throw giveUp(failure.code)
      const wait = backoff(attempts, runtime.random())
      if (remaining() - wait <= 0) throw giveUp(failure.code)
      runtime.warn(
        `${call.operation} attempt ${attempts} of ${call.maxAttempts} failed with ${failure.code}; retrying in ${wait.toFixed(3)} s`,
      )
      await runtime.sleep(wait, stop.signal)
      signal?.throwIfAborted()
      if (stop.signal.aborted) throw giveUp('LOCAL_DEADLINE')
      if (deadlineSeconds !== undefined) {
        const left = remaining()
        if (!sendableDeadline(left)) throw giveUp(failure.code)
        headers = { ...headers, [DEADLINE_HEADER]: String(left) }
      }
    }
  } finally {
    cancelLimit?.()
    signal?.removeEventListener('abort', abort)
  }
}
