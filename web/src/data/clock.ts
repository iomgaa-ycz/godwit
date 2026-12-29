export interface Clock {
  now(): number
  live(): number
}

let clock: Clock = { now: () => Date.now(), live: () => Date.now() }

export function setClock(next: Clock): void {
  clock = next
}

export const snapshotNow = (): number => clock.now()

export const liveNow = (): number => clock.live()

export function prefersReducedMotion(): boolean {
  try {
    return window.matchMedia('(prefers-reduced-motion: reduce)').matches
  } catch {
    return false
  }
}
