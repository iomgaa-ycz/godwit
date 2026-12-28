import type { BootstrapBody, Capabilities, ChangePasswordBody, SignInBody } from '../../data/contract'
import { CAPABILITIES } from './samples'

let signedIn = true

const later = <T>(v: T, ms: number): Promise<T> => new Promise((ok) => setTimeout(() => ok(v), ms))
const refuse = (status: number, code = 'unauthorized'): Promise<never> => Promise.reject({ code, status })

/** This gateway has its administrator. */
export const bootstrap: (body: BootstrapBody) => Promise<void> = () => refuse(409, 'already_initialized')

/** Any user, any password long enough; one with `wrong` in it is refused. */
export function signIn({ username, password }: SignInBody): Promise<void> {
  if (username === '' || password.length < 8 || password.includes('wrong')) return refuse(401)
  signedIn = true
  return later(undefined, 300)
}

export function changeMyPassword({ current_password, new_password }: ChangePasswordBody): Promise<void> {
  if (current_password.includes('wrong')) return refuse(401, 'invalid_current_password')
  if (new_password.length < 8 || new_password === current_password) return refuse(400, 'bad_request')
  signedIn = false
  return later(undefined, 300)
}

export function signOut(): Promise<void> {
  signedIn = false
  return later(undefined, 100)
}

export const probeSession = (): Promise<Capabilities> => (signedIn ? Promise.resolve(CAPABILITIES) : refuse(401))
