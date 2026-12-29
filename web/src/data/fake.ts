import { createWorld, worldNow } from '../mock/contract/world'
import { bootstrap, changeMyPassword, probeSession, signIn, signOut } from '../mock/contract/session'
import type { Backend } from './backend'
import { setClock } from './clock'

const loadedAt = Date.now()
setClock({ now: () => worldNow, live: () => worldNow + (Date.now() - loadedAt) })

const world = createWorld()

export const routes = world

export const backend: Backend = { ...world, bootstrap, signIn, changeMyPassword, signOut, probeSession, confirmSession: probeSession }
