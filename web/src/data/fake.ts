import { withPricing } from '../mock/contract/samples'
import { createWorld, worldNow, type WorldScript } from '../mock/contract/world'
import { bootstrap, changeMyPassword, probeSession, signIn, signOut } from '../mock/contract/session'
import type { Backend } from './backend'
import { setClock } from './clock'

const loadedAt = Date.now()
setClock({ now: () => worldNow, live: () => worldNow + (Date.now() - loadedAt) })

const pricing = import.meta.env.VITE_MOCK_PRICING as WorldScript['pricing']
const world = createWorld({ pricing, rate: import.meta.env.VITE_MOCK_RATE as WorldScript['rate'] })
const probe = async () => (pricing === undefined || pricing === 'off' ? probeSession() : withPricing(await probeSession()))

export const routes = world

export const backend: Backend = { ...world, bootstrap, signIn, changeMyPassword, signOut, probeSession: probe, confirmSession: probe }
