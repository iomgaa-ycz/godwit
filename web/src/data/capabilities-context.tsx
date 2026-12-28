import { createContext, useContext } from 'react'
import type { Capabilities } from './contract'
import { useSession, type SessionView } from './session'

/**
 * Optional capability override supplied by `ConsoleRuntimeProvider`, ensuring
 * every data hook (`useRead`, `useCallsStatsQueries`) observes the exact same
 * capability snapshot as `useHasFeature` and `useHasPermission`.
 */
export const CapabilitiesOverrideContext = createContext<Capabilities | null | undefined>(undefined)

export function useEffectiveCapabilities(): {
  phase: SessionView['phase']
  capabilities: Capabilities | null
} {
  const override = useContext(CapabilitiesOverrideContext)
  const session = useSession()
  if (override !== undefined) {
    return { phase: session.phase, capabilities: override }
  }
  return {
    phase: session.phase,
    capabilities: session.phase === 'out' ? null : session.capabilities,
  }
}
