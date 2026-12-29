export {
  CapabilitiesService,
  createConsoleContext,
  registerSlot,
  satisfiesGate,
  SlotRegistry,
  whenCapability,
  type CapabilityGate,
  type ConsolePlugin,
  type NavGroupId,
  type NavSlotItem,
  type OverviewSlotProps,
  type PageActionSlotItem,
  type RenderSlotItem,
  type SettingsSectionSlotItem,
  type SlotMap,
  type SlotName,
} from './context'
export { KEYS_GATE, MY_CALLS_GATE, MY_KEYS_GATE, MY_PROJECTS_GATE, TEAM_GATE } from './gates'
export { isMemberActor } from '../data/contract'
export {
  ConsoleRuntimeProvider,
  PageActionsOutlet,
  SlotErrorBoundary,
  SlotOutlet,
  useCapabilityState,
  useGate,
  useHasFeature,
  useHasPermission,
  useIsMember,
  useOptionalRuntime,
  useRuntime,
  useSlotItems,
} from './react'
