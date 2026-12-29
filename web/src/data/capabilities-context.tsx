import { createContext, useContext } from 'react'
import type { Capabilities } from './contract'
import { useSession, type SessionView } from './session'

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
