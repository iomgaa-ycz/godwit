// The seam every page reads through. One interface, two implementations: the
// development fake backend (src/data/fake.ts) and the production HTTP backend
// (src/data/http.ts). Which one answers is decided at build time, so the fake
// backend never reaches a production bundle. The HTTP backend comes with the
// console: every visit needs it, and a file of its own would cost each of them
// one more round trip.

import type { AdminApi, SessionApi } from './api'
import { backend as http } from './http'

export type Backend = AdminApi & SessionApi

let fake: Promise<Backend> | null = null
let injected: Backend | null = null

/** Replace the backend a test runs against; pass null to restore the build's own. */
export function injectBackend(backend: Backend | null): void {
  injected = backend
  fake = null
}

export function loadBackend(): Promise<Backend> {
  if (injected) return Promise.resolve(injected)
  if (import.meta.env.DEV) {
    return (fake ??= import('./fake').then(
      (m) => m.backend,
      (error: unknown) => {
        // A file that could not be read is asked for again by the next call.
        fake = null
        throw error
      },
    ))
  }
  return Promise.resolve(http)
}
