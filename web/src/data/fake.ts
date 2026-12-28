// The development backend: the in-process fake gateway behind the seam. It is
// loaded only when the build says so (import.meta.env.DEV), never in a
// production bundle. Every route answers from a small deterministic world.

import { createWorld, worldNow } from '../mock/contract/world'
import { bootstrap, changeMyPassword, probeSession, signIn, signOut } from '../mock/contract/session'
import type { Backend } from './backend'
import { setClock } from './clock'

const loadedAt = Date.now()
setClock({ now: () => worldNow, live: () => worldNow + (Date.now() - loadedAt) })

const world = createWorld()

export const routes = world

export const backend: Backend = { ...world, bootstrap, signIn, changeMyPassword, signOut, probeSession, confirmSession: probeSession }
