// The console's data shapes: the contract's types under the names the pages
// read. Type-only; nothing of it reaches a bundle.

export type { CallDetail, CallsQuery, StatsQuery } from './api'

export type {
  CallEvent,
  EventAccountSpan,
  EventDetail,
  EventImpact,
  EventImpactFilter,
  EventImpactGroup,
  EventKind,
  EventsAnswer,
  EventsConfig,
  EventsQuery,
  EventTotals,
  PoolEvent,
  SpanChannel,
  CallAttemptRecord,
  CallPathItem,
  CallRow,
  CallsAnswer,
  CallsWindow,
  CallSkipRecord,
  CallSummaries,
  CallWaitRecord,
  StatsBucket,
  StatsGroup,
  StatsMetrics,
  StatsTotalView,
  AccountBucket,
  Period,
} from './contract'

// The contract's own shapes, under names that do not meet the older ones.
export type {
  AccountDetailView as WireAccountDetail,
  AccountRow as WireAccount,
  AccountsAnswer as WireAccounts,
  AccountState as WireState,
  CallsStatsView as WireCallsStats,
  CodexLoginStarted as WireLoginStarted,
  CodexLoginStatus as WireLoginStatus,
  Config as WireConfig,
  Discovery as WireDiscovery,
  LoginError as WireLoginError,
  LoginState as WireLoginState,
  Plugins as WirePlugins,
  PolicyTable as WirePolicyTable,
  PresetView as WirePreset,
  PresetsView as WirePresets,
  Quota as WireQuota,
  Reload as WireReload,
  ReloadSource as WireReloadSource,
  RestoreResult as WireRestoreResult,
  Status as WireStatus,
  StateReason as WireStateReason,
} from './contract'
