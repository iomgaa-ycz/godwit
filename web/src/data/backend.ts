import type { AdminApi, SessionApi } from './api'
import { backend as http } from './http'

export type Backend = AdminApi & SessionApi

let fake: Promise<Backend> | null = null
let injected: Backend | null = null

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
        fake = null
        throw error
      },
    ))
  }
  return Promise.resolve(http)
}
