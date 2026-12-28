import type { Capabilities } from '../../data/contract'
import { CAPABILITIES } from './samples'

let signedIn = true

const later = <T>(v: T, ms: number): Promise<T> => new Promise((ok) => setTimeout(() => ok(v), ms))
const refuse = (status: number): Promise<never> => Promise.reject({ code: 'unauthorized', status })

export function signIn(key: string): Promise<void> {
  if (key.trim().length < 8 || key.includes('wrong')) return refuse(401)
  signedIn = true
  return later(undefined, 300)
}

export function signOut(): Promise<void> {
  signedIn = false
  return later(undefined, 100)
}

export const probeSession = (): Promise<Capabilities> => (signedIn ? Promise.resolve(CAPABILITIES) : refuse(401))
