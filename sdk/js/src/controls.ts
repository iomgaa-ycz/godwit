import { headerBytes, trimSpace } from './encoding.js'

export interface ControlOptions {
  project?: string | undefined
  policy?: string | undefined
  deadlineSeconds?: number | undefined
}

export interface Controls {
  readonly project: string | undefined
  readonly policy: string | undefined
  readonly deadlineSeconds: number | undefined
}

export const DEADLINE_HEADER = 'X-Godwit-Deadline'

function hasControlCharacter(value: string): boolean {
  for (let index = 0; index < value.length; index++) {
    const code = value.charCodeAt(index)
    if ((code < 0x20 && code !== 0x09) || code === 0x7f) return true
  }
  return false
}

function headerValue(name: string, value: unknown): string | undefined {
  if (value === undefined || value === null) return undefined
  const text = typeof value === 'string' ? trimSpace(value) : ''
  if (!text || hasControlCharacter(text)) throw new TypeError(`${name} must be a nonempty HTTP header value`)
  if (!text.isWellFormed()) throw new TypeError(`${name} must not contain lone surrogates`)
  return text
}

/** Whether the gateway can hold this many seconds in a nonzero int64 of nanoseconds. */
export function sendableDeadline(seconds: number): boolean {
  const nanoseconds = seconds * 1e9
  return nanoseconds >= 1 && nanoseconds < 2 ** 63
}

function deadline(value: unknown): number | undefined {
  if (value === undefined || value === null) return undefined
  if (typeof value !== 'number' || !sendableDeadline(value)) {
    throw new TypeError('deadlineSeconds must be a finite number of seconds from 1e-9 to about 9.2e9')
  }
  return value
}

/** Validates the controls of one call; a control the call leaves out comes from the client. */
export function resolveControls(options: ControlOptions, defaults?: Controls): Controls {
  return {
    project: headerValue('project', options.project) ?? defaults?.project,
    policy: headerValue('policy', options.policy) ?? defaults?.policy,
    deadlineSeconds: deadline(options.deadlineSeconds) ?? defaults?.deadlineSeconds,
  }
}

export function controlHeaders(controls: Controls): Record<string, string> {
  const headers: Record<string, string> = {}
  if (controls.project !== undefined) headers['X-Godwit-Project'] = headerBytes(controls.project)
  if (controls.policy !== undefined) headers['X-Godwit-Policy'] = headerBytes(controls.policy)
  if (controls.deadlineSeconds !== undefined) headers[DEADLINE_HEADER] = String(controls.deadlineSeconds)
  return headers
}
