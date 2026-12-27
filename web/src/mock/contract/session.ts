// The development gateway's session: any key of eight characters or more signs
// in, unless it contains "wrong"; the probe answers 401 once signed out.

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

export const probeSession = (): Promise<void> => (signedIn ? Promise.resolve() : refuse(401))
