// The console's clocks. `snapshotNow` is the time the data on screen belongs
// to; `liveNow` runs on from it for countdowns. A backend installs its own
// pair when it loads; until then both read the browser clock.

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
