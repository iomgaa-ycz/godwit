import { MEMBER_CAPABILITIES } from '../mock/contract/samples'
import { liveWorld, type LiveScene } from '../mock/contract/live'
import { createWorld, worldNow, type WorldScript } from '../mock/contract/world'
import { bootstrap, changeMyPassword, probeSession, signIn, signOut } from '../mock/contract/session'
import type { Backend } from './backend'
import { setClock } from './clock'
import type { Capabilities } from './contract'

const loadedAt = Date.now()
setClock({ now: () => worldNow, live: () => worldNow + (Date.now() - loadedAt) })

const env = import.meta.env
const member = env.VITE_MOCK_ROLE === 'member'
const team = member || env.VITE_MOCK_TEAM === 'on'
const scene = (env.VITE_MOCK_LIVE ?? 'busy') as LiveScene
const world = createWorld({
  pricing: env.VITE_MOCK_PRICING as WorldScript['pricing'],
  rate: env.VITE_MOCK_RATE as WorldScript['rate'],
  budgets: env.VITE_MOCK_BUDGETS as WorldScript['budgets'],
  ledger: env.VITE_MOCK_LEDGER !== 'off',
  live: liveWorld(scene, 500),
  crowd: scene === 'crowd',
})
const probe = async (): Promise<Capabilities> => {
  await probeSession()
  const caps = await world.capabilities()
  return { ...(member ? MEMBER_CAPABILITIES : caps), features: { ...caps.features, team: team || caps.features.team } }
}

export const routes = world

export const backend: Backend = { ...world, bootstrap, signIn, changeMyPassword, signOut, probeSession: probe, confirmSession: probe }
