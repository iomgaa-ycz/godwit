// Code generated from api/admin/openapi.yaml by make -C sdk/go gen; DO NOT EDIT.

package godwit

import "encoding/json"

// Account is an object of the management API.
//
//   - Admission: Account-level admission figures: active is the number of calls holding an
//     admission slot of this account now, queued is the length of its admission queue. A call
//     that waits on several accounts of the same model at once is in the queue of each of them
//     but takes a queue_limit place on one of them only, so queued can be larger than
//     queue_limit and the queued figures of the accounts can add up to more than the calls
//     waiting. They are counted per account and not by call stage, so they cannot be added to
//     or compared with the stage figures of status.
//   - AutoModels: The auto_models field of the account file.
//   - Callable: Whether the account can serve at least one model now: not locked, account and
//     model cooldowns over, and the breaker not shut. Quota and balance windows do not change
//     it.
//   - CanRestoreQuota: Whether the adapter implements quota restoration.
//   - ConfiguredModels: Written caller names in account file order. Runtime state; do not write
//     it back as the models patch of accounts/update.
//   - Discovery: null when the adapter cannot list models.
//   - ExcludeModels: The exclude_models field of the account file; empty when it is not
//     written.
//   - Limits: Effective limits; 0 means the limit is not applied.
//   - Models: The set served now: written caller names, then names from the discovered list.
//     Runtime state without aliases; do not write it back as the models patch of
//     accounts/update.
//   - NeedsPerson: Locked, balance exhausted, or balance low.
//   - Preset: The preset whose adapter equals the account adapter and whose settings are a
//     subset of the account settings, or null when none or more than one matches.
//   - ProxySet: True exactly when the account's own proxy field is not empty, the literal
//     direct included; a proxy inherited from the global setting is not counted, and the
//     address is never given. The proxy in effect is the account's own value when it is set,
//     otherwise the global value.
//   - RecoversAt: When the state is expected to end; null when unknown or not applicable. For
//     breaker_open it is the breaker's open_until, which is later than snapshot_at; a breaker
//     whose open_until is not later than snapshot_at is reported as half_open with null.
//   - SourceTags: The source_tags field of the account file, in ascending order; empty when it
//     is not written and for a template account.
//   - State: The first that holds, in this order: locked, balance_exhausted, quota_exhausted,
//     breaker_open, half_open, cooling, low_balance, quota_tight, normal. An open breaker whose
//     open_until is not later than snapshot_at counts as half_open; the breaker object still
//     gives the stored record (state open and the original open_until). One of locked,
//     balance_exhausted, quota_exhausted, breaker_open, half_open, cooling, low_balance,
//     quota_tight, normal.
//   - StateReason: Why the account is in state; null in state normal. The cooling reasons
//     rate_limit, quota, source_dead, translation and model_unserved are the account cooldown
//     reason words, any other word is other. One of rate_limit, quota, source_dead,
//     translation, model_unserved, other, credential_locked, breaker, balance_low,
//     balance_exhausted, quota_tight, quota_window.
//   - Weight: Effective weight; an omitted or 0 weight is 1.
type Account struct {
	Adapter          string                 `json:"adapter"`
	Admission        AccountAdmission       `json:"admission"`
	AutoModels       bool                   `json:"auto_models"`
	Breaker          Breaker                `json:"breaker"`
	Callable         bool                   `json:"callable"`
	CanRestoreQuota  bool                   `json:"can_restore_quota"`
	ConfiguredModels []string               `json:"configured_models"`
	CooldownUntil    *string                `json:"cooldown_until"`
	CredentialLocked bool                   `json:"credential_locked"`
	Discovery        *Discovery             `json:"discovery"`
	ExcludeModels    []string               `json:"exclude_models"`
	Generation       int64                  `json:"generation"`
	ID               string                 `json:"id"`
	Limits           AccountLimits          `json:"limits"`
	ModelCooldowns   []AccountModelCooldown `json:"model_cooldowns"`
	Models           []string               `json:"models"`
	NeedsPerson      bool                   `json:"needs_person"`
	Preset           *string                `json:"preset"`
	Priority         int64                  `json:"priority"`
	ProxySet         bool                   `json:"proxy_set"`
	Quota            *Quota                 `json:"quota"`
	RecoversAt       *string                `json:"recovers_at"`
	SourceTags       []string               `json:"source_tags"`
	State            string                 `json:"state"`
	StateReason      *string                `json:"state_reason"`
	Weight           int64                  `json:"weight"`
}

// AccountAdmission Account-level admission figures: active is the number of calls holding an
// admission slot of this account now, queued is the length of its admission queue. A call that
// waits on several accounts of the same model at once is in the queue of each of them but takes
// a queue_limit place on one of them only, so queued can be larger than queue_limit and the
// queued figures of the accounts can add up to more than the calls waiting. They are counted
// per account and not by call stage, so they cannot be added to or compared with the stage
// figures of status.
type AccountAdmission struct {
	Active int64 `json:"active"`
	Queued int64 `json:"queued"`
}

// AccountDetail is an object of the management API.
//
//   - Admission: Account-level admission figures: active is the number of calls holding an
//     admission slot of this account now, queued is the length of its admission queue. A call
//     that waits on several accounts of the same model at once is in the queue of each of them
//     but takes a queue_limit place on one of them only, so queued can be larger than
//     queue_limit and the queued figures of the accounts can add up to more than the calls
//     waiting. They are counted per account and not by call stage, so they cannot be added to
//     or compared with the stage figures of status.
//   - AutoModels: The auto_models field of the account file.
//   - Callable: Whether the account can serve at least one model now: not locked, account and
//     model cooldowns over, and the breaker not shut. Quota and balance windows do not change
//     it.
//   - CanRestoreQuota: Whether the adapter implements quota restoration.
//   - ConfiguredModels: Written caller names in account file order. Runtime state; do not write
//     it back as the models patch of accounts/update.
//   - Discovery: null when the adapter cannot list models.
//   - ExcludeModels: The exclude_models field of the account file; empty when it is not
//     written.
//   - File: The account file object without credential and proxy, present when file_status is
//     current or changed. The settings key is absent, an object or null exactly as written in
//     the file.
//   - FileStatus: current: the file is the version in force. changed: the file differs from the
//     version in force or is not registered. missing: no such file. unreadable: the read
//     failed. invalid: the file fails validation. One of current, changed, missing, unreadable,
//     invalid.
//   - Limits: Effective limits; 0 means the limit is not applied.
//   - Models: The set served now: written caller names, then names from the discovered list.
//     Runtime state without aliases; do not write it back as the models patch of
//     accounts/update.
//   - NeedsPerson: Locked, balance exhausted, or balance low.
//   - Preset: The preset whose adapter equals the account adapter and whose settings are a
//     subset of the account settings, or null when none or more than one matches.
//   - ProxySet: True exactly when the account's own proxy field is not empty, the literal
//     direct included; a proxy inherited from the global setting is not counted, and the
//     address is never given. The proxy in effect is the account's own value when it is set,
//     otherwise the global value.
//   - RecoversAt: When the state is expected to end; null when unknown or not applicable. For
//     breaker_open it is the breaker's open_until, which is later than snapshot_at; a breaker
//     whose open_until is not later than snapshot_at is reported as half_open with null.
//   - SourceTags: The source_tags field of the account file, in ascending order; empty when it
//     is not written and for a template account.
//   - State: The first that holds, in this order: locked, balance_exhausted, quota_exhausted,
//     breaker_open, half_open, cooling, low_balance, quota_tight, normal. An open breaker whose
//     open_until is not later than snapshot_at counts as half_open; the breaker object still
//     gives the stored record (state open and the original open_until). One of locked,
//     balance_exhausted, quota_exhausted, breaker_open, half_open, cooling, low_balance,
//     quota_tight, normal.
//   - StateReason: Why the account is in state; null in state normal. The cooling reasons
//     rate_limit, quota, source_dead, translation and model_unserved are the account cooldown
//     reason words, any other word is other. One of rate_limit, quota, source_dead,
//     translation, model_unserved, other, credential_locked, breaker, balance_low,
//     balance_exhausted, quota_tight, quota_window.
//   - Weight: Effective weight; an omitted or 0 weight is 1.
type AccountDetail struct {
	Adapter          string                 `json:"adapter"`
	Admission        AccountAdmission       `json:"admission"`
	AutoModels       bool                   `json:"auto_models"`
	Breaker          Breaker                `json:"breaker"`
	Callable         bool                   `json:"callable"`
	CanRestoreQuota  bool                   `json:"can_restore_quota"`
	ConfiguredModels []string               `json:"configured_models"`
	CooldownUntil    *string                `json:"cooldown_until"`
	CredentialLocked bool                   `json:"credential_locked"`
	Discovery        *Discovery             `json:"discovery"`
	ExcludeModels    []string               `json:"exclude_models"`
	File             *AccountFile           `json:"file"`
	FileStatus       string                 `json:"file_status"`
	Generation       int64                  `json:"generation"`
	ID               string                 `json:"id"`
	Limits           AccountLimits          `json:"limits"`
	ModelCooldowns   []AccountModelCooldown `json:"model_cooldowns"`
	Models           []string               `json:"models"`
	NeedsPerson      bool                   `json:"needs_person"`
	Preset           *string                `json:"preset"`
	Priority         int64                  `json:"priority"`
	ProxySet         bool                   `json:"proxy_set"`
	Quota            *Quota                 `json:"quota"`
	RecoversAt       *string                `json:"recovers_at"`
	SnapshotAt       string                 `json:"snapshot_at"`
	SourceTags       []string               `json:"source_tags"`
	State            string                 `json:"state"`
	StateReason      *string                `json:"state_reason"`
	Weight           int64                  `json:"weight"`

	Raw json.RawMessage `json:"-"`
}

// AccountFile is an object of the management API.
//
//   - SourceTags: As written in the file; absent when it is not written.
type AccountFile struct {
	Adapter    string         `json:"adapter"`
	Settings   map[string]any `json:"settings,omitzero"`
	SourceTags []string       `json:"source_tags,omitzero"`

	Raw json.RawMessage `json:"-"`
}

// AccountLimits Effective limits; 0 means the limit is not applied.
type AccountLimits struct {
	MaxConcurrency   int64 `json:"max_concurrency"`
	MaxRPM           int64 `json:"max_rpm"`
	QueueLimit       int64 `json:"queue_limit"`
	QueueWaitSeconds int64 `json:"queue_wait_seconds"`
}

// AccountModelCooldown is an object of the management API.
type AccountModelCooldown struct {
	Model string  `json:"model"`
	Until *string `json:"until"`
}

// AccountRate is an object of the management API.
//
//   - Origin: config for the configuration file, store for the console. One of config, store.
//   - PriceRate: What the official prices are multiplied by for this account, a plain decimal
//     without trailing zeros and without a currency.
type AccountRate struct {
	Account   string `json:"account"`
	Origin    string `json:"origin"`
	PriceRate string `json:"price_rate"`
}

// Accounts is an object of the management API.
//
//   - DiscoveryStorage: file when the discovery directory was canonicalized at start-up, memory
//     when model lists are discovered again after a restart. One of file, memory.
type Accounts struct {
	Accounts         []Account `json:"accounts"`
	DiscoveryStorage string    `json:"discovery_storage"`
	SnapshotAt       string    `json:"snapshot_at"`

	Raw json.RawMessage `json:"-"`
}

// AdminTokenItem is an object of the management API.
//
//   - Status: One of active, revoked, expired.
type AdminTokenItem struct {
	CreatedAt   string   `json:"created_at"`
	ExpiresAt   *string  `json:"expires_at"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	Prefix      string   `json:"prefix"`
	Status      string   `json:"status"`
}

// Breaker is an object of the management API.
//
//   - State: One of closed, open, half_open.
type Breaker struct {
	ConsecutiveFailures int64    `json:"consecutive_failures"`
	Failures            int64    `json:"failures"`
	Health              *float64 `json:"health"`
	OpenUntil           *string  `json:"open_until"`
	Samples             int64    `json:"samples"`
	State               string   `json:"state"`
}

// Budget A budget and its count. A call is let through only when every budget with enforce true
// that covers it has room.
//
//   - Backfilling: Whether earlier usage is still being read from the count log, so that used
//     is still too low.
//   - Cap: The most the budget allows in one cycle, in the unit given by metric: micros of
//     cap_currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses
//     every call.
//   - CapCurrency: The currency of cap, used, reserved and estimated when metric is list_cost,
//     fixed when the budget was made; null for the other metrics. When it differs from currency
//     the display rate does not apply to this budget.
//   - CapReached: Whether used and reserved together have reached cap, as judged by the server;
//     new calls are then refused when enforce is true.
//   - CountedSince: The instant the count began: cycle_start, or the latest reset when that is
//     later.
//   - CreatedAt: When the budget was created; null for a budget from the configuration file.
//   - Cycle: How long one count lasts. hours are periods of cycle_hours since
//     1970-01-01T00:00:00Z; day, week from Monday and month follow timezone; total never starts
//     again. Tokens and cost count in the cycle in which the attempt ends, a call in the cycle
//     in which it ends. One of hours, day, week, month, total.
//   - CycleEnd: The end of the current cycle, when the count starts again; null when cycle is
//     total.
//   - CycleHours: The length of a period when cycle is hours; null otherwise.
//   - CycleStart: The start of the current cycle.
//   - Enforce: false counts as usual without refusing calls.
//   - Estimated: The part of used that is an estimate, because calls succeeded without
//     reporting usage.
//   - ID: The id written in the configuration file, or bud_ and random characters for a stored
//     budget. It also names the budget in the message of a refused call.
//   - KeyID: The key the calls must use, its child keys included; null when the budget is not
//     limited to a key.
//   - ManagedBy: Who the budget belongs to, given by the route that created it and never
//     changed later; admin for a budget from the configuration file. One of admin, member.
//   - MatchedModelCount: How many models matched_models has without its limit of 20; null when
//     it is null.
//   - MatchedModels: At most 20 of the model names in service now that the budget covers, one
//     spelling per model, ordered by name without regard to letter case. [] when it covers none
//     now; null when model_pattern is null. Names that only template accounts serve are left
//     out.
//   - Metric: What is counted. list_cost adds up the list_cost_micros of the attempts, the same
//     amount as in GET /admin/v1/calls, and never what an account was charged. tokens adds up
//     standard tokens, see token_weights, and not the plain token totals of calls. requests
//     counts calls that succeeded or used tokens. A cache hit counts as one call without tokens
//     and cost. Calls with an upstream key of the caller do not count in list_cost. One of
//     list_cost, tokens, requests.
//   - ModelPattern: Which model names the budget covers, compared in any letter case with the
//     whole name the caller uses: null for every model, a plain name for that model, a name
//     with * where each * stands for any characters, or re: and an RE2 expression. A name that
//     is only an alias of a covered model is not covered. uncovered_aliases shows such names.
//   - Note: At most 200 bytes, empty when there is none.
//   - Origin: config for a budget from the configuration file, which only an edit of that file
//     changes, store for one created through this API. One of config, store.
//   - Problem: Why a budget in list_cost cannot count cost now: pricing is not enabled, or
//     currency is no longer cap_currency. Calls it covers are then refused as unpriced says
//     when enforce is true. null when it counts. One of pricing_unavailable, currency_changed.
//   - Project: The project the calls must name; null when the budget is not limited to a
//     project.
//   - Reserved: What calls in progress are expected to use, in the unit of cap; it goes away
//     when they end.
//   - TargetMissing: Whether the project, user or key was deleted or is disabled, so that the
//     budget covers no calls.
//   - UncoveredAliases: At most 20 model names in service now that the budget does not cover
//     although an account serves them with an upstream model whose name fits model_pattern;
//     calls to them do not count here. Ordered as matched_models; null when model_pattern is
//     null.
//   - UnpricedAttempts: Attempts counted as 0 because they had no list cost in cap_currency;
//     always 0 unless metric is list_cost.
//   - UpdatedAt: When the budget was last changed; null for a budget from the configuration
//     file.
//   - Used: What was counted since counted_since, in the unit of cap, estimated included. For
//     list_cost it may differ from list_cost_micros in GET /admin/v1/calls/stats, which selects
//     calls by their start and holds no estimates.
//   - UserID: The owner of the keys the calls must use; null when the budget is not limited to
//     a user.
//   - Username: The name of that user; null when user_id is null.
//   - WouldRejectCalls: Calls let through since counted_since that the budget would have
//     refused if enforce were true.
type Budget struct {
	Backfilling       bool     `json:"backfilling"`
	Cap               int64    `json:"cap"`
	CapCurrency       *string  `json:"cap_currency"`
	CapReached        bool     `json:"cap_reached"`
	CountedSince      string   `json:"counted_since"`
	CreatedAt         *string  `json:"created_at"`
	Cycle             string   `json:"cycle"`
	CycleEnd          *string  `json:"cycle_end"`
	CycleHours        *int64   `json:"cycle_hours"`
	CycleStart        string   `json:"cycle_start"`
	Enforce           bool     `json:"enforce"`
	Estimated         int64    `json:"estimated"`
	ID                string   `json:"id"`
	KeyID             *string  `json:"key_id"`
	ManagedBy         string   `json:"managed_by"`
	MatchedModelCount *int64   `json:"matched_model_count"`
	MatchedModels     []string `json:"matched_models" nullable:"true"`
	Metric            string   `json:"metric"`
	ModelPattern      *string  `json:"model_pattern"`
	Note              string   `json:"note"`
	Origin            string   `json:"origin"`
	Problem           *string  `json:"problem"`
	Project           *string  `json:"project"`
	Reserved          int64    `json:"reserved"`
	TargetMissing     bool     `json:"target_missing"`
	UncoveredAliases  []string `json:"uncovered_aliases" nullable:"true"`
	UnpricedAttempts  int64    `json:"unpriced_attempts"`
	UpdatedAt         *string  `json:"updated_at"`
	Used              int64    `json:"used"`
	UserID            *string  `json:"user_id"`
	Username          *string  `json:"username"`
	WouldRejectCalls  int64    `json:"would_reject_calls"`
}

// BudgetCountLog The state of the count log, from which counts are restored after a start.
//
//   - FailingSince: When the writes began to fail; null while they succeed.
//   - LastErrorAt: The latest failed write; null without one.
//   - Storage: memory keeps no count log; every count starts at zero when the program starts.
//     One of file, memory.
//   - WriteErrors: Failed writes and lines given up because the queue was full.
type BudgetCountLog struct {
	FailingSince *string `json:"failing_since"`
	LastErrorAt  *string `json:"last_error_at"`
	Storage      string  `json:"storage"`
	WriteErrors  int64   `json:"write_errors"`
}

// BudgetsAnswer is an object of the management API.
//
//   - CountLog: The state of the count log, from which counts are restored after a start.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - Rules: Every budget, those from the configuration file first, then by scope in the order
//     of everybody, project, user, user in a project and key, then ascending by id.
//   - Timezone: The IANA name of the time zone that gives the borders of days, weeks and
//     months; Local when the zone of the server applies.
//   - TokenWeights: What one token of each kind is worth in standard tokens, as plain decimals
//     without an exponent or trailing zeros. The quantities of an attempt are rounded to whole
//     tokens, multiplied by their weights and added up, and the sum is rounded once, half away
//     from zero. New weights apply to attempts that end after they came into force; earlier
//     counts stay.
//   - Unpriced: What happens to a call to a model without a list price when an enforced budget
//     in list_cost covers it: deny refuses it, allow lets it through and counts 0. One of deny,
//     allow.
//   - UnpricedModels: Models that a budget in list_cost covers, whatever its scope and mode,
//     and that at least one account serves with an upstream model without a list price. Budgets
//     with target_missing true do not count. A listed model is refused only when none of its
//     upstream models has a list price. Ordered as matched_models; [] when there are none and
//     when pricing is not enabled.
type BudgetsAnswer struct {
	CountLog          BudgetCountLog  `json:"count_log"`
	Currency          *string         `json:"currency"`
	DisplayCurrency   *string         `json:"display_currency"`
	DisplayRate       *string         `json:"display_rate"`
	DisplayRateAt     *string         `json:"display_rate_at"`
	DisplayRateSource *string         `json:"display_rate_source"`
	DisplayRateStale  *bool           `json:"display_rate_stale"`
	Rules             []Budget        `json:"rules"`
	SnapshotAt        string          `json:"snapshot_at"`
	Timezone          string          `json:"timezone"`
	TokenWeights      TokenWeights    `json:"token_weights"`
	Unpriced          string          `json:"unpriced"`
	UnpricedModels    []UnpricedModel `json:"unpriced_models"`

	Raw json.RawMessage `json:"-"`
}

// CallAttemptRecord is an object of the management API.
//
//   - Admission: One of immediate, queued, rpm, none.
//   - Breaker: One of opened, closed, probe_returned.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - CostMicros: The first that holds, from the top. null when the list_unpriced of the call
//     is null; the cost when the attempt has a price; null when it is metered without one; 0
//     when it has no usage.
//   - End: One of success, failure, stopped, internal_error, unsupported.
//   - Error: The redacted, truncated error text of the attempt as recorded; null for a call in
//     flight.
//   - ListCostMicros: The cost at the list price, judged on its own by the same steps.
//   - Next: One of answered, sub_attempt, continued, next_candidate, new_round, ended.
//   - PriceSource: Where the price came from. account_model is written for this account and
//     model, account_default for every model of this account, model_default for this model on
//     every account, catalog is the published price times the rate of the account, and
//     highest_known is the highest price written for this model on another account. null when
//     cost_micros is null and for an attempt without usage. One of account_model,
//     account_default, model_default, catalog, highest_known.
//   - RequestID: The upstream request id of the attempt as recorded; null for a call in flight.
type CallAttemptRecord struct {
	Account         *string               `json:"account"`
	Adapter         *string               `json:"adapter"`
	Admission       *string               `json:"admission"`
	AdmissionWaitMs int64                 `json:"admission_wait_ms"`
	Breaker         *string               `json:"breaker"`
	Category        *string               `json:"category"`
	Continues       int64                 `json:"continues"`
	Cooled          *CallCooldown         `json:"cooled"`
	CostMicros      *int64                `json:"cost_micros"`
	End             *string               `json:"end"`
	Error           *string               `json:"error"`
	FirstEventMs    *int64                `json:"first_event_ms"`
	GenerationMs    int64                 `json:"generation_ms"`
	Judge           *string               `json:"judge"`
	ListCostMicros  *int64                `json:"list_cost_micros"`
	Marks           []string              `json:"marks"`
	Model           *string               `json:"model"`
	Next            *string               `json:"next"`
	PriceSource     *string               `json:"price_source"`
	Probe           bool                  `json:"probe"`
	Reasks          int64                 `json:"reasks"`
	RequestID       *string               `json:"request_id"`
	Round           int64                 `json:"round"`
	Sent            bool                  `json:"sent"`
	Seq             int64                 `json:"seq"`
	Start           *string               `json:"start"`
	Status          *int64                `json:"status"`
	StopReason      *string               `json:"stop_reason"`
	Sub             bool                  `json:"sub"`
	UpstreamModel   *string               `json:"upstream_model"`
	Usage           map[string]UsageValue `json:"usage"`
}

// CallCooldown reason is the closed cooldown reason vocabulary shared with
// accounts[].state_reason: the five reason words rate_limit, quota, source_dead, translation
// and model_unserved, any other recorded word is other.
//
//   - Reason: One of rate_limit, quota, source_dead, translation, model_unserved, other.
//   - Scope: One of account, model, until_credential_change.
type CallCooldown struct {
	Model  *string `json:"model"`
	Reason string  `json:"reason"`
	Scope  string  `json:"scope"`
	Until  *string `json:"until"`
}

// CallDetail is an object of the management API.
//
//   - AttemptPath: null only for a call in flight without detail (no observer plugin).
//   - BlockedCostMicros: What the failures cost that the gateway absorbed. null when
//     pricing_status is null or exempt; otherwise failed_cost_micros when outcome is success
//     and 0 for every other outcome. It is a part of failed_cost_micros, which is a part of
//     cost_micros; the three are never to be added up.
//   - BlockedFailures: Failed attempts of a successful call that the gateway absorbed; 0 for
//     other finished outcomes, null in flight.
//   - CostMicros: What all attempts of the call cost, an estimate from configured or published
//     prices and not a bill. The cost of a set of attempts is 0 when no attempt of the set is
//     metered; null when metered attempts exist and none of them has a price; otherwise the sum
//     of the known costs, a lower bound when some metered attempt of the set has no price. null
//     when pricing_status is null or exempt, 0 for no_usage. Never above 9007199254740991.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DeadlineSource: One of header, policy, kind, project.
//   - DetailAvailable: Always true for a finished call; false for a call in flight without an
//     observer plugin, when the three lists and three omitted counts are null.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - EndedAt: null for a call in flight.
//   - Events: The pool events this call belongs to, each with its impact. Computed only by GET
//     /admin/v1/calls/{id} and by GET /admin/v1/calls with event or event_impact; elsewhere
//     null, meaning not computed. [] means the call belongs to no event. In a computed answer
//     null means it cannot be determined, for a call in flight without detail, for a call in
//     flight while events.running is false or the ledger is not enabled or not ready, and for a
//     finished call recorded without a failure mode.
//   - FailedCostMicros: The part of cost_micros that failed attempts cost, by the same rule. An
//     attempt is failed when it has a failure category, as in failed_attempts; attempts that
//     were not retained count as failed. An attempt that ended in internal_error or was stopped
//     without a failure category is not failed, so its cost is in cost_micros only. 0 when no
//     failed attempt is metered; null when pricing_status is null or exempt.
//   - ListCostMicros: The cost of all attempts at list prices, by the same rule. The list price
//     is the hand-written price of the model if there is one and the catalog price otherwise,
//     without account prices and account rates. null when pricing_status is null or exempt.
//     Whether it is complete is told by list_unpriced alone, not by pricing_status.
//   - ListUnpriced: Whether a metered attempt has no list price; list_cost_micros is then null
//     or a lower bound. null when pricing_status is null or exempt. An account price without a
//     list price gives priced with list_unpriced true.
//   - Message: The error text returned to the caller as recorded, redacted by the recorder;
//     null for a call in flight or when empty.
//   - Model: The requested model as written by the caller.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Phase: Only for calls in flight. One of queued, waiting, attempting.
//   - PolicySource: One of header, model, standard, project.
//   - PriceVersion: The price table in force when the call began; one call uses one table for
//     all its attempts. null without a usable cost record and when pricing_status is no_usage
//     or exempt.
//   - PricingStatus: The first that holds, from the top. null for a call in flight or while
//     pricing is not enabled; exempt for a cache hit or a direct key; no_usage without any
//     metered usage; null with usage but without a usable cost record, that is when pricing was
//     not enabled then, when the record or the cost of a retained metered attempt was lost, or
//     when its currency is not the present ledger currency; unpriced when at least one metered
//     attempt has no price; priced otherwise. One of priced, unpriced, no_usage, exempt.
//   - ProcessStart: The start instant of the process that made the call, nine fractional
//     digits; id@process_start addresses the same record in calls/{id}.
//   - Reason: One of retry_exhausted, no_sources.
//   - Segment: first_try, recovered, not_recovered, other or undetermined for a finished call;
//     null for a call in flight. One of first_try, recovered, not_recovered, other,
//     undetermined.
//   - SentHeaders: The X-Godwit- response headers written for the call; {} when none, null in
//     flight.
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
type CallDetail struct {
	Account           *string               `json:"account"`
	AttemptPath       []CallPathItem        `json:"attempt_path" nullable:"true"`
	AttemptRecords    []CallAttemptRecord   `json:"attempt_records" nullable:"true"`
	Attempts          int64                 `json:"attempts"`
	BlockedCostMicros *int64                `json:"blocked_cost_micros"`
	BlockedFailures   *int64                `json:"blocked_failures"`
	CacheHit          bool                  `json:"cache_hit"`
	CallKind          *string               `json:"call_kind"`
	Code              *string               `json:"code"`
	CostMicros        *int64                `json:"cost_micros"`
	Currency          *string               `json:"currency"`
	DeadlineS         *int64                `json:"deadline_s"`
	DeadlineSource    *string               `json:"deadline_source"`
	DeclaredProject   *string               `json:"declared_project"`
	DetailAvailable   bool                  `json:"detail_available"`
	DirectKey         bool                  `json:"direct_key"`
	DisplayCurrency   *string               `json:"display_currency"`
	DisplayRate       *string               `json:"display_rate"`
	DisplayRateAt     *string               `json:"display_rate_at"`
	DisplayRateSource *string               `json:"display_rate_source"`
	DisplayRateStale  *bool                 `json:"display_rate_stale"`
	DurationMs        int64                 `json:"duration_ms"`
	EndedAt           *string               `json:"ended_at"`
	Events            []CallEvent           `json:"events" nullable:"true"`
	FailedAttempts    int64                 `json:"failed_attempts"`
	FailedCostMicros  *int64                `json:"failed_cost_micros"`
	ID                string                `json:"id"`
	Ingress           *string               `json:"ingress"`
	Keepalives        *int64                `json:"keepalives"`
	KeyID             *string               `json:"key_id"`
	LastFailure       *CallLastFailure      `json:"last_failure"`
	ListCostMicros    *int64                `json:"list_cost_micros"`
	ListUnpriced      *bool                 `json:"list_unpriced"`
	Message           *string               `json:"message"`
	Model             *string               `json:"model"`
	NextAttemptAt     *string               `json:"next_attempt_at"`
	OmittedAttempts   *int64                `json:"omitted_attempts"`
	OmittedSkips      *int64                `json:"omitted_skips"`
	OmittedWaits      *int64                `json:"omitted_waits"`
	Outcome           *string               `json:"outcome"`
	Phase             *string               `json:"phase"`
	PhaseMs           *int64                `json:"phase_ms"`
	Policy            *string               `json:"policy"`
	PolicySource      *string               `json:"policy_source"`
	PriceVersion      *string               `json:"price_version"`
	PricingStatus     *string               `json:"pricing_status"`
	ProcessStart      string                `json:"process_start"`
	Project           *string               `json:"project"`
	Protocol          *string               `json:"protocol"`
	QueuedMs          int64                 `json:"queued_ms"`
	Reason            *string               `json:"reason"`
	ReleasedAt        *string               `json:"released_at"`
	RetryAfterS       *int64                `json:"retry_after_s"`
	Segment           *string               `json:"segment"`
	SentHeaders       map[string]string     `json:"sent_headers" nullable:"true"`
	ServedModel       *string               `json:"served_model"`
	Session           *string               `json:"session"`
	Skips             []CallSkipRecord      `json:"skips" nullable:"true"`
	SnapshotAt        string                `json:"snapshot_at"`
	Stage             *string               `json:"stage"`
	StartedAt         string                `json:"started_at"`
	Stats             *CallStats            `json:"stats"`
	Status            *int64                `json:"status"`
	Stop              *string               `json:"stop"`
	Stream            bool                  `json:"stream"`
	Summaries         *CallSummaries        `json:"summaries"`
	Switches          int64                 `json:"switches"`
	UpstreamErrorBody *bool                 `json:"upstream_error_body"`
	Usage             map[string]UsageValue `json:"usage"`
	WaitedMs          int64                 `json:"waited_ms"`
	Waits             []CallWaitRecord      `json:"waits" nullable:"true"`

	Raw json.RawMessage `json:"-"`
}

// CallEffect is an object of the management API.
//
//   - Breaker: One of opened, closed, probe_returned.
type CallEffect struct {
	Breaker  *string       `json:"breaker"`
	Cooldown *CallCooldown `json:"cooldown"`
}

// CallEvent is an object of the management API.
type CallEvent struct {
	ID     string `json:"id"`
	Impact string `json:"impact"`
}

// CallLastFailure is an object of the management API.
//
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
type CallLastFailure struct {
	Account  *string  `json:"account"`
	At       *string  `json:"at"`
	Category *string  `json:"category"`
	Marks    []string `json:"marks"`
	Model    *string  `json:"model"`
	Status   *int64   `json:"status"`
}

// CallPathAttempt Adjacent retained attempts merge when account, candidate model, upstream
// status, category, mark set, effect kind and next step all agree and their sequence numbers
// are consecutive. from is the start of the first and to the start of the last merged attempt;
// to is not a completion time. An unfinished attempt has null status, category and next and is
// never merged.
//
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - Kind: One of attempt.
//   - Next: One of answered, sub_attempt, continued, next_candidate, new_round, ended.
type CallPathAttempt struct {
	Account  *string     `json:"account"`
	Category *string     `json:"category"`
	Count    int64       `json:"count"`
	Effect   *CallEffect `json:"effect"`
	From     string      `json:"from"`
	Kind     string      `json:"kind"`
	Marks    []string    `json:"marks"`
	Model    *string     `json:"model"`
	Next     *string     `json:"next"`
	Status   *int64      `json:"status"`
	To       string      `json:"to"`
}

// CallPathSkip is an object of the management API.
//
//   - Kind: One of skip.
//   - Reason: One of cooling, model_cooling, credential_locked, breaker_open, breaker_probing,
//     adapter_skipped, adapter_missing, adapter_failed, translator_missing, queue_full,
//     queue_wait, rpm, removed, unusable, breaker_gate.
type CallPathSkip struct {
	Accounts []string `json:"accounts"`
	Cause    *string  `json:"cause"`
	Count    int64    `json:"count"`
	Kind     string   `json:"kind"`
	Reason   string   `json:"reason"`
	Round    int64    `json:"round"`
	Until    *string  `json:"until"`
}

// CallPathWait is an object of the management API.
//
//   - Kind: One of wait.
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
type CallPathWait struct {
	Account    *string `json:"account"`
	DurationMs *int64  `json:"duration_ms"`
	Kind       string  `json:"kind"`
	Stage      string  `json:"stage"`
	Start      string  `json:"start"`
}

// CallRow is an object of the management API.
//
//   - AttemptPath: null only for a call in flight without detail (no observer plugin).
//   - BlockedCostMicros: What the failures cost that the gateway absorbed. null when
//     pricing_status is null or exempt; otherwise failed_cost_micros when outcome is success
//     and 0 for every other outcome. It is a part of failed_cost_micros, which is a part of
//     cost_micros; the three are never to be added up.
//   - BlockedFailures: Failed attempts of a successful call that the gateway absorbed; 0 for
//     other finished outcomes, null in flight.
//   - CostMicros: What all attempts of the call cost, an estimate from configured or published
//     prices and not a bill. The cost of a set of attempts is 0 when no attempt of the set is
//     metered; null when metered attempts exist and none of them has a price; otherwise the sum
//     of the known costs, a lower bound when some metered attempt of the set has no price. null
//     when pricing_status is null or exempt, 0 for no_usage. Never above 9007199254740991.
//   - DeadlineSource: One of header, policy, kind, project.
//   - EndedAt: null for a call in flight.
//   - Events: The pool events this call belongs to, each with its impact. Computed only by GET
//     /admin/v1/calls/{id} and by GET /admin/v1/calls with event or event_impact; elsewhere
//     null, meaning not computed. [] means the call belongs to no event. In a computed answer
//     null means it cannot be determined, for a call in flight without detail, for a call in
//     flight while events.running is false or the ledger is not enabled or not ready, and for a
//     finished call recorded without a failure mode.
//   - FailedCostMicros: The part of cost_micros that failed attempts cost, by the same rule. An
//     attempt is failed when it has a failure category, as in failed_attempts; attempts that
//     were not retained count as failed. An attempt that ended in internal_error or was stopped
//     without a failure category is not failed, so its cost is in cost_micros only. 0 when no
//     failed attempt is metered; null when pricing_status is null or exempt.
//   - ListCostMicros: The cost of all attempts at list prices, by the same rule. The list price
//     is the hand-written price of the model if there is one and the catalog price otherwise,
//     without account prices and account rates. null when pricing_status is null or exempt.
//     Whether it is complete is told by list_unpriced alone, not by pricing_status.
//   - ListUnpriced: Whether a metered attempt has no list price; list_cost_micros is then null
//     or a lower bound. null when pricing_status is null or exempt. An account price without a
//     list price gives priced with list_unpriced true.
//   - Model: The requested model as written by the caller.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Phase: Only for calls in flight. One of queued, waiting, attempting.
//   - PolicySource: One of header, model, standard, project.
//   - PricingStatus: The first that holds, from the top. null for a call in flight or while
//     pricing is not enabled; exempt for a cache hit or a direct key; no_usage without any
//     metered usage; null with usage but without a usable cost record, that is when pricing was
//     not enabled then, when the record or the cost of a retained metered attempt was lost, or
//     when its currency is not the present ledger currency; unpriced when at least one metered
//     attempt has no price; priced otherwise. One of priced, unpriced, no_usage, exempt.
//   - ProcessStart: The start instant of the process that made the call, nine fractional
//     digits; id@process_start addresses the same record in calls/{id}.
//   - Reason: One of retry_exhausted, no_sources.
//   - Segment: first_try, recovered, not_recovered, other or undetermined for a finished call;
//     null for a call in flight. One of first_try, recovered, not_recovered, other,
//     undetermined.
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
type CallRow struct {
	Account           *string               `json:"account"`
	AttemptPath       []CallPathItem        `json:"attempt_path" nullable:"true"`
	Attempts          int64                 `json:"attempts"`
	BlockedCostMicros *int64                `json:"blocked_cost_micros"`
	BlockedFailures   *int64                `json:"blocked_failures"`
	CacheHit          bool                  `json:"cache_hit"`
	CallKind          *string               `json:"call_kind"`
	Code              *string               `json:"code"`
	CostMicros        *int64                `json:"cost_micros"`
	DeadlineS         *int64                `json:"deadline_s"`
	DeadlineSource    *string               `json:"deadline_source"`
	DeclaredProject   *string               `json:"declared_project"`
	DirectKey         bool                  `json:"direct_key"`
	DurationMs        int64                 `json:"duration_ms"`
	EndedAt           *string               `json:"ended_at"`
	Events            []CallEvent           `json:"events" nullable:"true"`
	FailedAttempts    int64                 `json:"failed_attempts"`
	FailedCostMicros  *int64                `json:"failed_cost_micros"`
	ID                string                `json:"id"`
	Ingress           *string               `json:"ingress"`
	KeyID             *string               `json:"key_id"`
	LastFailure       *CallLastFailure      `json:"last_failure"`
	ListCostMicros    *int64                `json:"list_cost_micros"`
	ListUnpriced      *bool                 `json:"list_unpriced"`
	Model             *string               `json:"model"`
	NextAttemptAt     *string               `json:"next_attempt_at"`
	Outcome           *string               `json:"outcome"`
	Phase             *string               `json:"phase"`
	PhaseMs           *int64                `json:"phase_ms"`
	Policy            *string               `json:"policy"`
	PolicySource      *string               `json:"policy_source"`
	PricingStatus     *string               `json:"pricing_status"`
	ProcessStart      string                `json:"process_start"`
	Project           *string               `json:"project"`
	Protocol          *string               `json:"protocol"`
	QueuedMs          int64                 `json:"queued_ms"`
	Reason            *string               `json:"reason"`
	Segment           *string               `json:"segment"`
	ServedModel       *string               `json:"served_model"`
	Session           *string               `json:"session"`
	Stage             *string               `json:"stage"`
	StartedAt         string                `json:"started_at"`
	Status            *int64                `json:"status"`
	Stop              *string               `json:"stop"`
	Stream            bool                  `json:"stream"`
	Switches          int64                 `json:"switches"`
	Usage             map[string]UsageValue `json:"usage"`
	WaitedMs          int64                 `json:"waited_ms"`
}

// CallSkipRecord is an object of the management API.
//
//   - Reason: One of cooling, model_cooling, credential_locked, breaker_open, breaker_probing,
//     adapter_skipped, adapter_missing, adapter_failed, translator_missing, queue_full,
//     queue_wait, rpm, removed, unusable, breaker_gate.
type CallSkipRecord struct {
	Account *string `json:"account"`
	Cause   *string `json:"cause"`
	Model   *string `json:"model"`
	Reason  *string `json:"reason"`
	Round   int64   `json:"round"`
	Until   *string `json:"until"`
}

// CallStats The same five values as the row fields of the same name. blocked_failures is null
// for a call in flight.
type CallStats struct {
	BlockedFailures *int64 `json:"blocked_failures"`
	FailedAttempts  int64  `json:"failed_attempts"`
	QueuedMs        int64  `json:"queued_ms"`
	Switches        int64  `json:"switches"`
	WaitedMs        int64  `json:"waited_ms"`
}

// CallSummaries Lightweight digest of the attempts, skips and waits that were not retained as
// records. null for a finished call without omitted items, for a call recorded before digests
// existed, and for a call in flight without detail.
type CallSummaries struct {
	Attempts CallSummariesAttempts `json:"attempts"`
	Skips    CallSummariesSkips    `json:"skips"`
	Waits    CallSummariesWaits    `json:"waits"`
}

// CallSummariesAttempts is an object of the management API.
type CallSummariesAttempts struct {
	Buckets             []CallSummariesAttemptsBucket   `json:"buckets"`
	Overflow            CallSummariesAttemptsOverflow   `json:"overflow"`
	Slowest             []CallSummariesAttemptsSlowest  `json:"slowest"`
	SlowestDroppedMaxNs int64                           `json:"slowest_dropped_max_ns"`
	SlowestOverflow     int64                           `json:"slowest_overflow"`
	TriggerOverflow     int64                           `json:"trigger_overflow"`
	Triggers            []CallSummariesAttemptsTrigger  `json:"triggers"`
	Watchdog            []CallSummariesAttemptsWatchdog `json:"watchdog"`
	WatchdogOverflow    int64                           `json:"watchdog_overflow"`
}

// CallSummariesAttemptsBucket is an object of the management API.
//
//   - Admission: One of immediate, queued, rpm, none.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - End: One of success, failure, stopped, internal_error, unsupported.
type CallSummariesAttemptsBucket struct {
	Account    *string  `json:"account"`
	Adapter    *string  `json:"adapter"`
	Admission  *string  `json:"admission"`
	Category   *string  `json:"category"`
	Count      int64    `json:"count"`
	End        *string  `json:"end"`
	FirstAt    *string  `json:"first_at"`
	FirstSeq   int64    `json:"first_seq"`
	LastAt     *string  `json:"last_at"`
	LastSeq    int64    `json:"last_seq"`
	Marks      []string `json:"marks"`
	Model      *string  `json:"model"`
	Status     *int64   `json:"status"`
	StopReason *string  `json:"stop_reason"`
	Truncated  bool     `json:"truncated"`
}

// CallSummariesAttemptsOverflow is an object of the management API.
type CallSummariesAttemptsOverflow struct {
	Count   int64   `json:"count"`
	Failed  int64   `json:"failed"`
	FirstAt *string `json:"first_at"`
	LastAt  *string `json:"last_at"`
}

// CallSummariesAttemptsSlowest is an object of the management API.
//
//   - End: One of success, failure, stopped, internal_error, unsupported.
type CallSummariesAttemptsSlowest struct {
	Account      *string `json:"account"`
	End          *string `json:"end"`
	FirstEventNs int64   `json:"first_event_ns"`
	Model        *string `json:"model"`
	Seq          int64   `json:"seq"`
	Start        *string `json:"start"`
	StopReason   *string `json:"stop_reason"`
	Truncated    bool    `json:"truncated"`
}

// CallSummariesAttemptsTrigger is an object of the management API.
type CallSummariesAttemptsTrigger struct {
	Account   *string `json:"account"`
	Model     *string `json:"model"`
	Seq       int64   `json:"seq"`
	Start     *string `json:"start"`
	Truncated bool    `json:"truncated"`
}

// CallSummariesAttemptsWatchdog is an object of the management API.
//
//   - End: One of success, failure, stopped, internal_error, unsupported.
type CallSummariesAttemptsWatchdog struct {
	Account      *string `json:"account"`
	End          *string `json:"end"`
	FirstEventNs int64   `json:"first_event_ns"`
	Model        *string `json:"model"`
	Seq          int64   `json:"seq"`
	Start        *string `json:"start"`
	StopReason   *string `json:"stop_reason"`
	Truncated    bool    `json:"truncated"`
}

// CallSummariesSkips is an object of the management API.
type CallSummariesSkips struct {
	Buckets  []CallSummariesSkipsBucket `json:"buckets"`
	Overflow CallSummariesSkipsOverflow `json:"overflow"`
}

// CallSummariesSkipsBucket is an object of the management API.
//
//   - Reason: One of cooling, model_cooling, credential_locked, breaker_open, breaker_probing,
//     adapter_skipped, adapter_missing, adapter_failed, translator_missing, queue_full,
//     queue_wait, rpm, removed, unusable, breaker_gate.
type CallSummariesSkipsBucket struct {
	Account   *string `json:"account"`
	Cause     *string `json:"cause"`
	Count     int64   `json:"count"`
	Reason    *string `json:"reason"`
	Round     int64   `json:"round"`
	Truncated bool    `json:"truncated"`
	UntilMax  *string `json:"until_max"`
	UntilMin  *string `json:"until_min"`
}

// CallSummariesSkipsOverflow is an object of the management API.
type CallSummariesSkipsOverflow struct {
	Count    int64   `json:"count"`
	UntilMax *string `json:"until_max"`
	UntilMin *string `json:"until_min"`
}

// CallSummariesWaits is an object of the management API.
type CallSummariesWaits struct {
	Buckets  []CallSummariesWaitsBucket `json:"buckets"`
	Overflow CallSummariesWaitsOverflow `json:"overflow"`
}

// CallSummariesWaitsBucket is an object of the management API.
//
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
type CallSummariesWaitsBucket struct {
	Account   *string `json:"account"`
	Count     int64   `json:"count"`
	FirstAt   *string `json:"first_at"`
	LastAt    *string `json:"last_at"`
	MaxNs     int64   `json:"max_ns"`
	Stage     string  `json:"stage"`
	TotalNs   int64   `json:"total_ns"`
	Truncated bool    `json:"truncated"`
}

// CallSummariesWaitsOverflow is an object of the management API.
type CallSummariesWaitsOverflow struct {
	Stages []CallSummariesWaitsOverflowStage `json:"stages"`
}

// CallSummariesWaitsOverflowStage is an object of the management API.
//
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
type CallSummariesWaitsOverflowStage struct {
	Count   int64  `json:"count"`
	MaxNs   int64  `json:"max_ns"`
	Stage   string `json:"stage"`
	TotalNs int64  `json:"total_ns"`
}

// CallWaitRecord duration_ms is null for the wait the call is in right now; its seq is 0. For
// an admission wait, account is the account that let the call through. While the call waits, or
// when no account let it through, account is the account waited on if the call waited on one
// account, and null if it waited on several accounts of the same model at once.
//
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
type CallWaitRecord struct {
	Account    *string `json:"account"`
	DurationMs *int64  `json:"duration_ms"`
	Seq        int64   `json:"seq"`
	Stage      string  `json:"stage"`
	Start      *string `json:"start"`
}

// CallsAnswer is an object of the management API.
//
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - Window: The window actually used, left-closed and right-open. from and to keep nanosecond
//     precision and are not rounded; a window entirely before the coverage of the ledger has
//     from later than to and clipped true. requested_from is null when no time parameter was
//     given or period is all; without time parameters the seven-day default start still counts
//     as the requested start for clipped. For segment=running both ends are the answer instant,
//     period and requested_from are null and clipped is false.
type CallsAnswer struct {
	Currency          *string     `json:"currency"`
	DisplayCurrency   *string     `json:"display_currency"`
	DisplayRate       *string     `json:"display_rate"`
	DisplayRateAt     *string     `json:"display_rate_at"`
	DisplayRateSource *string     `json:"display_rate_source"`
	DisplayRateStale  *bool       `json:"display_rate_stale"`
	Limit             int64       `json:"limit"`
	Offset            int64       `json:"offset"`
	Rows              []CallRow   `json:"rows"`
	SnapshotAt        string      `json:"snapshot_at"`
	Total             int64       `json:"total"`
	Window            CallsWindow `json:"window"`

	Raw json.RawMessage `json:"-"`
}

// CallsStatsAnswer is an object of the management API.
//
//   - BucketMs: The width of a time bucket, chosen by the server from the length of the window.
//   - Buckets: Only buckets that hold calls, ascending by from.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - Groups: Only when dimension is given; null group first, then ascending by key. [] when
//     nothing matched.
//   - Window: The window actually used, left-closed and right-open. from and to keep nanosecond
//     precision and are not rounded; a window entirely before the coverage of the ledger has
//     from later than to and clipped true. requested_from is null when no time parameter was
//     given or period is all; without time parameters the seven-day default start still counts
//     as the requested start for clipped. For segment=running both ends are the answer instant,
//     period and requested_from are null and clipped is false.
type CallsStatsAnswer struct {
	BucketMs          int64         `json:"bucket_ms"`
	Buckets           []StatsBucket `json:"buckets"`
	Currency          *string       `json:"currency"`
	DisplayCurrency   *string       `json:"display_currency"`
	DisplayRate       *string       `json:"display_rate"`
	DisplayRateAt     *string       `json:"display_rate_at"`
	DisplayRateSource *string       `json:"display_rate_source"`
	DisplayRateStale  *bool         `json:"display_rate_stale"`
	Groups            []StatsGroup  `json:"groups,omitzero"`
	SnapshotAt        string        `json:"snapshot_at"`
	Total             StatsTotal    `json:"total"`
	Window            CallsWindow   `json:"window"`

	Raw json.RawMessage `json:"-"`
}

// CallsWindow The window actually used, left-closed and right-open. from and to keep nanosecond
// precision and are not rounded; a window entirely before the coverage of the ledger has from
// later than to and clipped true. requested_from is null when no time parameter was given or
// period is all; without time parameters the seven-day default start still counts as the
// requested start for clipped. For segment=running both ends are the answer instant, period and
// requested_from are null and clipped is false.
type CallsWindow struct {
	Clipped       bool    `json:"clipped"`
	From          string  `json:"from"`
	Period        *string `json:"period"`
	RequestedFrom *string `json:"requested_from"`
	To            string  `json:"to"`
}

// CapabilitiesActor is an object of the management API.
//
//   - Role: One of admin, member.
type CapabilitiesActor struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	Username string `json:"username"`
}

// CapabilitiesFeatures Read-only feature availability derived from the same projections as
// plugins and config.
type CapabilitiesFeatures struct {
	Budgets bool `json:"budgets"`
	Events  bool `json:"events"`
	Ledger  bool `json:"ledger"`
	Pricing bool `json:"pricing"`
	Team    bool `json:"team"`
}

// ClearCooldown is an object of the management API.
type ClearCooldown struct {
	Account   string                 `json:"account"`
	Cleared   ClearCooldownCleared   `json:"cleared"`
	Remaining ClearCooldownRemaining `json:"remaining"`

	Raw json.RawMessage `json:"-"`
}

// ClearCooldownCleared is an object of the management API.
type ClearCooldownCleared struct {
	AccountCooldown bool  `json:"account_cooldown"`
	ModelCooldowns  int64 `json:"model_cooldowns"`
}

// ClearCooldownRemaining is an object of the management API.
//
//   - Breaker: One of closed, open, half_open.
type ClearCooldownRemaining struct {
	Breaker          string  `json:"breaker"`
	BreakerOpenUntil *string `json:"breaker_open_until"`
	CredentialLocked bool    `json:"credential_locked"`
}

// CodexLoginRequest models may be omitted; the server then writes auto_models true when the
// request has neither a non-empty models nor auto_models. An explicit null auto_models or
// exclude_models is accepted as omitted and does not trigger that default.
type CodexLoginRequest struct {
	Account       string            `json:"account"`
	AutoModels    *bool             `json:"auto_models,omitzero"`
	ExcludeModels []string          `json:"exclude_models,omitzero"`
	Models        []CodexLoginModel `json:"models,omitzero"`
	Proxy         *string           `json:"proxy,omitzero"`
	Settings      map[string]any    `json:"settings,omitzero"`
}

// CodexLoginStarted is an object of the management API.
type CodexLoginStarted struct {
	ExpiresAt       string `json:"expires_at"`
	Session         string `json:"session"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`

	Raw json.RawMessage `json:"-"`
}

// CodexLoginStatus is an object of the management API.
//
//   - Error: One of denied, token_exchange_failed, upstream_failed, account_exists,
//     account_changed, account_refused, invalid_account, adapter_unavailable,
//     account_write_failed, write_uncertain, internal_error, account_mismatch.
//   - Status: One of pending, writing, done, failed, expired, cancelled.
type CodexLoginStatus struct {
	Account  string  `json:"account"`
	Error    *string `json:"error,omitzero"`
	PlanType *string `json:"plan_type,omitzero"`
	Session  string  `json:"session"`
	Status   string  `json:"status"`

	Raw json.RawMessage `json:"-"`
}

// Config is an object of the management API.
//
//   - AuthPlugins: The enabled authentication plugins, in ascending order.
//   - BYOK: Whether callers may bring their own upstream key at all; a key also needs its own
//     byok in keys.
//   - Events: The event settings in force, durations in the Go notation.
//   - Keys: The caller keys that the authentication plugins list, by id in ascending order,
//     equal ids in the order given. Never the key value. byok is the authorization of that key
//     alone; it takes effect only when the global byok is also true. source is the plugin that
//     lists it. origin is config for a key of the configuration file and store for a stored
//     key. no_project is the effective setting for a call that names no project, personal for
//     the personal project of the owner; null when the plugin does not report it.
//   - KeysComplete: True when every enabled authentication plugin lists its keys; false when a
//     list is missing or could not be read.
//   - KeysError: no_service: no plugin lists keys. interface_mismatch: the listing service has
//     an unexpected form. failed: reading the list failed; no partial list is used. Null when
//     keys_listed is true. One of no_service, interface_mismatch, failed.
//   - KeysListed: True when a key list was read. When false, keys is empty and keys_error says
//     why.
//   - Models: Per model, by name in ascending order. strategy is the selection strategy plugin,
//     null when none is configured. fallback is the ordered fallback models, empty when none.
//     policy is the default failure mode, standard when unset. policies is the allowed failure
//     modes, null when unrestricted. The keys are those of the models section of the
//     configuration file.
//   - Policies: Every failure mode by name in ascending order. base is the mode a custom mode
//     derives from, null for standard and for modes that a plugin provides. plugin is the
//     plugin that provides the mode, null for standard and custom modes. builtin is true for
//     standard and for modes of built-in plugins, false for custom modes. Names are those of
//     the policies section of the configuration file and of the X-Godwit-Policy header.
//   - Projects: Settings of the projects in force, by name in byte order. A project of the
//     configuration file that sets none of its fields is not listed. origin is config for a
//     project of the configuration file and store for a stored project. policy, deadline and
//     models are null when not written; deadline none means the project explicitly sets no
//     deadline. models is the list of models the project may use, as written and in the order
//     written, compared by model key, case-insensitively; null means every model.
//     max_concurrency, queue_limit and queue_wait_s (seconds) are null when not written and 0
//     when written as 0 (no limit). accounts is the list of account ids the project may use,
//     compared byte for byte and case-sensitively, as written and in the order written, ids
//     that name no account included; null means every account.
//   - ProxySet: True exactly when the global proxy setting is not empty, the literal direct
//     included, as for proxy_set of an account. The address is never given.
type Config struct {
	AccountsDir          string          `json:"accounts_dir"`
	AuthPlugins          []string        `json:"auth_plugins"`
	BYOK                 bool            `json:"byok"`
	ConfigPath           string          `json:"config_path"`
	Events               EventsConfig    `json:"events"`
	ExposeAccountHeaders bool            `json:"expose_account_headers"`
	ForwardAllHeaders    bool            `json:"forward_all_headers"`
	Keys                 []ConfigKey     `json:"keys"`
	KeysComplete         bool            `json:"keys_complete"`
	KeysError            *string         `json:"keys_error"`
	KeysListed           bool            `json:"keys_listed"`
	Listen               string          `json:"listen"`
	Models               []ConfigModel   `json:"models"`
	Policies             []ConfigPolicy  `json:"policies"`
	Projects             []ConfigProject `json:"projects"`
	ProxySet             bool            `json:"proxy_set"`
	Records              ConfigRecords   `json:"records"`

	Raw json.RawMessage `json:"-"`
}

// ConfigKey is an object of the management API.
//
//   - NoProject: One of allow, reject, personal.
//   - Origin: One of config, store.
//   - Projects: The projects the key may act for, in ascending order.
type ConfigKey struct {
	BYOK      bool     `json:"byok"`
	ID        string   `json:"id"`
	NoProject *string  `json:"no_project"`
	Origin    string   `json:"origin"`
	Projects  []string `json:"projects"`
	Source    string   `json:"source"`
}

// ConfigModel is an object of the management API.
type ConfigModel struct {
	Fallback []string `json:"fallback"`
	Model    string   `json:"model"`
	Policies []string `json:"policies" nullable:"true"`
	Policy   string   `json:"policy"`
	Strategy *string  `json:"strategy"`
}

// ConfigPolicy is an object of the management API.
//
//   - Table: The static parameters of a failure mode after one level of inheritance, written as
//     in the policies section of the configuration file. A field the mode leaves unset is null;
//     an explicit zero is given as written. Calls take the values they do not set from the call
//     kind.
type ConfigPolicy struct {
	Base    *string     `json:"base"`
	Builtin bool        `json:"builtin"`
	Name    string      `json:"name"`
	Plugin  *string     `json:"plugin"`
	Table   PolicyTable `json:"table"`
}

// ConfigProject is an object of the management API.
//
//   - Origin: One of config, store.
type ConfigProject struct {
	Accounts       []string `json:"accounts" nullable:"true"`
	Deadline       *string  `json:"deadline"`
	MaxConcurrency *int64   `json:"max_concurrency"`
	Models         []string `json:"models" nullable:"true"`
	Name           string   `json:"name"`
	Origin         string   `json:"origin"`
	Policy         *string  `json:"policy"`
	QueueLimit     *int64   `json:"queue_limit"`
	QueueWaitS     *int64   `json:"queue_wait_s"`
}

// ConfigRecords is an object of the management API.
//
//   - DetailLimit: The detail retention limit of a call record in force.
type ConfigRecords struct {
	DetailLimit int64 `json:"detail_limit"`
}

// Counter is an object of the management API.
//
//   - Slot: A plugin slot name as in plugins: ingress, kind, auth, transform, cache, meter,
//     strategy, upstream, translator, policy, observer, sink, store or api; runtime for plugin
//     set application; or the name of a host component such as engine or watcher.
type Counter struct {
	Count  int64  `json:"count"`
	Event  string `json:"event"`
	Plugin string `json:"plugin"`
	Slot   string `json:"slot"`
}

// Counters is an object of the management API.
type Counters struct {
	Counters []Counter `json:"counters"`

	Raw json.RawMessage `json:"-"`
}

// CreateAccountRequest is an object of the management API.
//
//   - Definition: The account file as an open object. Optional top-level first_event_wait and
//     event_gap_wait are whole seconds from 1 to 3600 (stream watchdog waits before the first
//     progress event and between progress events); null means unset, and template accounts may
//     write them. An invalid value is refused with 400 invalid_account and message
//     "first_event_wait: invalid" or "event_gap_wait: invalid"; when both are invalid the
//     message names first_event_wait. Optional source_tags is a list of different tags, each 1
//     to 64 lowercase letters, digits, _ or - and starting with a letter or digit; an invalid
//     list is refused with 400 invalid_account and message "source_tags: invalid", a non-empty
//     list on a template account with "source_tags: forbidden for template".
type CreateAccountRequest struct {
	Account    string         `json:"account"`
	Definition map[string]any `json:"definition"`
	Preset     *string        `json:"preset,omitzero"`
}

// CreateGroupRequest is an object of the management API.
//
//   - Members: User IDs.
//   - ModelAccess: Which models are allowed. A member left out of a request is false or empty;
//     an answer gives both.
//   - SourceAccess: Which shared accounts are allowed: an account is allowed when all is true,
//     when it has one of the source tags, or when its ID is listed. A member left out of a
//     request is false or empty; an answer gives all three.
type CreateGroupRequest struct {
	Description  *string       `json:"description,omitzero"`
	Members      []string      `json:"members,omitzero"`
	ModelAccess  *ModelAccess  `json:"model_access,omitzero"`
	Name         string        `json:"name"`
	SourceAccess *SourceAccess `json:"source_access,omitzero"`
}

// DeleteGroupResult is an object of the management API.
//
//   - Result: One of deleted.
type DeleteGroupResult struct {
	Name   string `json:"name"`
	Result string `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// DeleteProjectResult is an object of the management API.
//
//   - Result: One of deleted.
type DeleteProjectResult struct {
	Name   string `json:"name"`
	Result string `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// DisableKeyResult is an object of the management API.
//
//   - Result: One of disabled.
type DisableKeyResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// Discovery is an object of the management API.
//
//   - LastError: The category of the latest failed discovery; null after a success or before
//     the first discovery. No error text is given. One of timeout, internal, connection,
//     redirect, http_status, invalid_response, empty, no_valid_names.
//   - Models: The good list in upstream spelling and order; null when there is none under the
//     current list identity.
type Discovery struct {
	AttemptedAt     *string  `json:"attempted_at"`
	FetchedAt       *string  `json:"fetched_at"`
	LastError       *string  `json:"last_error"`
	LastErrorStatus *int64   `json:"last_error_status"`
	Models          []string `json:"models" nullable:"true"`
}

// EventAccountSpan The time one account spent in one channel during an event. ended_at is null
// while the span is open.
//
//   - Channel: One of cooldown, breaker, credential.
type EventAccountSpan struct {
	Account   string  `json:"account"`
	Channel   string  `json:"channel"`
	EndedAt   *string `json:"ended_at"`
	StartedAt string  `json:"started_at"`
}

// EventDetail is an object of the management API.
//
//   - EventsConfig: The event settings in force, durations in the Go notation.
//   - Window: The window actually used, left-closed and right-open. from and to keep nanosecond
//     precision and are not rounded; a window entirely before the coverage of the ledger has
//     from later than to and clipped true. requested_from is null when no time parameter was
//     given or period is all; without time parameters the seven-day default start still counts
//     as the requested start for clipped. For segment=running both ends are the answer instant,
//     period and requested_from are null and clipped is false.
type EventDetail struct {
	Event        PoolEvent          `json:"event"`
	EventsConfig EventsConfig       `json:"events_config"`
	Impacts      []EventImpactGroup `json:"impacts"`
	Partial      bool               `json:"partial"`
	SnapshotAt   string             `json:"snapshot_at"`
	Totals       EventTotals        `json:"totals"`
	Window       CallsWindow        `json:"window"`

	Raw json.RawMessage `json:"-"`
}

// EventImpactFilter Query parameter names and values, as text, that select the calls of this
// group in GET /admin/v1/calls.
//
//   - CodeMissing: One of true.
//   - EventImpact: One of absorbed, waited, unsaved, other, moved, still_waiting.
//   - Period: One of all.
//   - Segment: One of running.
type EventImpactFilter struct {
	Code        *string `json:"code,omitzero"`
	CodeMissing *string `json:"code_missing,omitzero"`
	Event       string  `json:"event"`
	EventImpact string  `json:"event_impact"`
	Period      *string `json:"period,omitzero"`
	Policy      string  `json:"policy"`
	Project     string  `json:"project"`
	Segment     *string `json:"segment,omitzero"`
}

// EventImpactGroup is an object of the management API.
//
//   - Filter: Query parameter names and values, as text, that select the calls of this group in
//     GET /admin/v1/calls.
//   - Impact: One of absorbed, waited, unsaved, other, moved, still_waiting.
//   - Project: none for calls without a project.
type EventImpactGroup struct {
	Calls   int64             `json:"calls"`
	Code    *string           `json:"code"`
	Filter  EventImpactFilter `json:"filter"`
	Impact  string            `json:"impact"`
	Policy  string            `json:"policy"`
	Project string            `json:"project"`
}

// EventTotals is an object of the management API.
type EventTotals struct {
	Absorbed      int64 `json:"absorbed"`
	AffectedCalls int64 `json:"affected_calls"`
	Moved         int64 `json:"moved"`
	Other         int64 `json:"other"`
	StillWaiting  int64 `json:"still_waiting"`
	Unsaved       int64 `json:"unsaved"`
	Waited        int64 `json:"waited"`
}

// EventsAnswer is an object of the management API.
//
//   - EventsConfig: The event settings in force, durations in the Go notation.
//   - Window: The window actually used, left-closed and right-open. from and to keep nanosecond
//     precision and are not rounded; a window entirely before the coverage of the ledger has
//     from later than to and clipped true. requested_from is null when no time parameter was
//     given or period is all; without time parameters the seven-day default start still counts
//     as the requested start for clipped. For segment=running both ends are the answer instant,
//     period and requested_from are null and clipped is false.
type EventsAnswer struct {
	Events       []PoolEvent  `json:"events"`
	EventsConfig EventsConfig `json:"events_config"`
	Limit        int64        `json:"limit"`
	Offset       int64        `json:"offset"`
	Partial      bool         `json:"partial"`
	SnapshotAt   string       `json:"snapshot_at"`
	Total        int64        `json:"total"`
	Window       CallsWindow  `json:"window"`

	Raw json.RawMessage `json:"-"`
}

// EventsConfig The event settings in force, durations in the Go notation.
//
//   - Running: Whether events cover calls that have not ended.
type EventsConfig struct {
	Budget         EventsConfigBudget         `json:"budget"`
	MergeGap       string                     `json:"merge_gap"`
	Running        bool                       `json:"running"`
	SlowFirstToken EventsConfigSlowFirstToken `json:"slow_first_token"`
}

// EventsConfigBudget is an object of the management API.
type EventsConfigBudget struct {
	Associations int64 `json:"associations"`
	DetailItems  int64 `json:"detail_items"`
	Edges        int64 `json:"edges"`
	Fragments    int64 `json:"fragments"`
	Groups       int64 `json:"groups"`
	Hits         int64 `json:"hits"`
	Inflight     int64 `json:"inflight"`
	OutputBytes  int64 `json:"output_bytes"`
	Records      int64 `json:"records"`
	Summaries    int64 `json:"summaries"`
}

// EventsConfigSlowFirstToken is an object of the management API.
type EventsConfigSlowFirstToken struct {
	Enabled   bool   `json:"enabled"`
	Threshold string `json:"threshold"`
}

// FailureRule is an object of the management API.
//
//   - MaxFailures: unlimited or a non-negative integer written as a string.
type FailureRule struct {
	Count       bool   `json:"count"`
	MaxFailures string `json:"max_failures"`
	Retry       bool   `json:"retry"`
}

// GrantMemberResult is an object of the management API.
//
//   - Result: One of granted.
type GrantMemberResult struct {
	Project string `json:"project"`
	Result  string `json:"result"`
	UserID  string `json:"user_id"`

	Raw json.RawMessage `json:"-"`
}

// LastReload is an object of the management API.
type LastReload struct {
	At          string         `json:"at"`
	Results     []ReloadSource `json:"results"`
	WatchErrors []string       `json:"watch_errors"`
}

// ModelAccess Which models are allowed. A member left out of a request is false or empty; an
// answer gives both.
//
//   - All: true for every model; models is then empty.
//   - Models: Compared by model key, case-insensitively.
type ModelAccess struct {
	All    *bool    `json:"all,omitzero"`
	Models []string `json:"models,omitzero"`
}

// MyBudgetsAnswer is an object of the management API.
//
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - Own: Budgets on the current user, also those limited to a project as well, and on the
//     keys of the current user, disabled keys included. Ordered as the rules of GET
//     /admin/v1/budgets.
//   - Shared: Budgets on every call of the gateway or on every call of a project the current
//     user may use. Ordered as own.
//   - Timezone: The IANA name of the time zone that gives the borders of days, weeks and
//     months; Local when the zone of the server applies.
//   - TokenWeights: What one token of each kind is worth in standard tokens, as plain decimals
//     without an exponent or trailing zeros. The quantities of an attempt are rounded to whole
//     tokens, multiplied by their weights and added up, and the sum is rounded once, half away
//     from zero. New weights apply to attempts that end after they came into force; earlier
//     counts stay.
//   - Unpriced: What happens to a call to a model without a list price when an enforced budget
//     in list_cost covers it: deny refuses it, allow lets it through and counts 0. One of deny,
//     allow.
type MyBudgetsAnswer struct {
	Currency          *string          `json:"currency"`
	DisplayCurrency   *string          `json:"display_currency"`
	DisplayRate       *string          `json:"display_rate"`
	DisplayRateAt     *string          `json:"display_rate_at"`
	DisplayRateSource *string          `json:"display_rate_source"`
	DisplayRateStale  *bool            `json:"display_rate_stale"`
	Own               []MyOwnBudget    `json:"own"`
	Shared            []MySharedBudget `json:"shared"`
	SnapshotAt        string           `json:"snapshot_at"`
	Timezone          string           `json:"timezone"`
	TokenWeights      TokenWeights     `json:"token_weights"`
	Unpriced          string           `json:"unpriced"`

	Raw json.RawMessage `json:"-"`
}

// MyCallAttempt is an object of the management API.
//
//   - Account: null also for an account the current user may no longer use.
//   - Admission: One of immediate, queued, rpm, none.
//   - Breaker: One of opened, closed, probe_returned.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - End: One of success, failure, stopped, internal_error, unsupported.
//   - ListCostMicros: The first that holds, from the top. null when the list_unpriced of the
//     call is null; the cost when the attempt has a list price; null when it is metered without
//     one; 0 when it has no usage.
//   - Next: One of answered, sub_attempt, continued, next_candidate, new_round, ended.
type MyCallAttempt struct {
	Account         *string                 `json:"account"`
	Admission       *string                 `json:"admission"`
	AdmissionWaitMs int64                   `json:"admission_wait_ms"`
	Breaker         *string                 `json:"breaker"`
	Category        *string                 `json:"category"`
	Continues       int64                   `json:"continues"`
	Cooled          *MyCallCooldown         `json:"cooled"`
	End             *string                 `json:"end"`
	FirstEventMs    *int64                  `json:"first_event_ms"`
	GenerationMs    int64                   `json:"generation_ms"`
	Judge           *string                 `json:"judge"`
	ListCostMicros  *int64                  `json:"list_cost_micros"`
	Marks           []string                `json:"marks"`
	Model           *string                 `json:"model"`
	Next            *string                 `json:"next"`
	Probe           bool                    `json:"probe"`
	Reasks          int64                   `json:"reasks"`
	Round           int64                   `json:"round"`
	Sent            bool                    `json:"sent"`
	Seq             int64                   `json:"seq"`
	Start           *string                 `json:"start"`
	Status          *int64                  `json:"status"`
	StopReason      *string                 `json:"stop_reason"`
	Sub             bool                    `json:"sub"`
	UpstreamModel   *string                 `json:"upstream_model"`
	Usage           map[string]MyUsageValue `json:"usage"`
}

// MyCallCooldown reason is the closed cooldown reason vocabulary shared with
// accounts[].state_reason: the five reason words rate_limit, quota, source_dead, translation
// and model_unserved, any other recorded word is other.
//
//   - Reason: One of rate_limit, quota, source_dead, translation, model_unserved, other.
//   - Scope: One of account, model, until_credential_change.
type MyCallCooldown struct {
	Model  *string `json:"model"`
	Reason string  `json:"reason"`
	Scope  string  `json:"scope"`
	Until  *string `json:"until"`
}

// MyCallDetail is an object of the management API.
//
//   - Account: null also for an account the current user may no longer use.
//   - BlockedFailures: Failed attempts of a successful call that the gateway absorbed; 0 for
//     other finished outcomes, null in flight.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DeadlineSource: One of header, policy, kind, project.
//   - DetailAvailable: Always true for a finished call; false for a call in flight without an
//     observer plugin, when both lists and both omitted counts are null.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - EndedAt: null for a call in flight.
//   - ListCostMicros: What the usage of the call would cost at list prices, in millionths of
//     currency, an estimate and not a bill. The list price depends on the upstream model alone.
//     0 without metered usage; null when metered attempts exist and none of them has a list
//     price; otherwise the sum of the known costs, a lower bound when list_unpriced is true.
//     Also null for a call in flight, a cache hit, a direct key, a call with usage but without
//     a usable cost record, and while pricing is not enabled. Never above 9007199254740991.
//   - ListUnpriced: Whether a metered attempt has no list price; list_cost_micros is then null
//     or a lower bound. null for a call in flight, a cache hit, a direct key, a call with usage
//     but without a usable cost record, and while pricing is not enabled.
//   - Model: The requested model as written by the caller.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Phase: Only for calls in flight. One of queued, waiting, attempting.
//   - PolicySource: One of header, model, standard, project.
//   - ProcessStart: The start instant of the process that made the call, nine fractional
//     digits; id@process_start addresses the same record in calls/{id}.
//   - Reason: One of retry_exhausted, no_sources.
//   - Segment: first_try, recovered, not_recovered, other or undetermined for a finished call;
//     null for a call in flight. One of first_try, recovered, not_recovered, other,
//     undetermined.
//   - SentHeaders: The listed response headers that were written for the call; {} when none,
//     null in flight. X-Godwit-Account is left out for an account the current user may no
//     longer use.
//   - SnapshotAt: The instant of this read.
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
type MyCallDetail struct {
	Account           *string                 `json:"account"`
	AttemptRecords    []MyCallAttempt         `json:"attempt_records" nullable:"true"`
	Attempts          int64                   `json:"attempts"`
	BlockedFailures   *int64                  `json:"blocked_failures"`
	CacheHit          bool                    `json:"cache_hit"`
	CallKind          *string                 `json:"call_kind"`
	Code              *string                 `json:"code"`
	Currency          *string                 `json:"currency"`
	DeadlineS         *int64                  `json:"deadline_s"`
	DeadlineSource    *string                 `json:"deadline_source"`
	DeclaredProject   *string                 `json:"declared_project"`
	DetailAvailable   bool                    `json:"detail_available"`
	DirectKey         bool                    `json:"direct_key"`
	DisplayCurrency   *string                 `json:"display_currency"`
	DisplayRate       *string                 `json:"display_rate"`
	DisplayRateAt     *string                 `json:"display_rate_at"`
	DisplayRateSource *string                 `json:"display_rate_source"`
	DisplayRateStale  *bool                   `json:"display_rate_stale"`
	DurationMs        int64                   `json:"duration_ms"`
	EndedAt           *string                 `json:"ended_at"`
	FailedAttempts    int64                   `json:"failed_attempts"`
	ID                string                  `json:"id"`
	Ingress           *string                 `json:"ingress"`
	Keepalives        *int64                  `json:"keepalives"`
	KeyID             *string                 `json:"key_id"`
	LastFailure       *MyCallLastFailure      `json:"last_failure"`
	ListCostMicros    *int64                  `json:"list_cost_micros"`
	ListUnpriced      *bool                   `json:"list_unpriced"`
	Model             *string                 `json:"model"`
	NextAttemptAt     *string                 `json:"next_attempt_at"`
	OmittedAttempts   *int64                  `json:"omitted_attempts"`
	OmittedWaits      *int64                  `json:"omitted_waits"`
	Outcome           *string                 `json:"outcome"`
	Phase             *string                 `json:"phase"`
	PhaseMs           *int64                  `json:"phase_ms"`
	Policy            *string                 `json:"policy"`
	PolicySource      *string                 `json:"policy_source"`
	ProcessStart      string                  `json:"process_start"`
	Project           *string                 `json:"project"`
	Protocol          *string                 `json:"protocol"`
	QueuedMs          int64                   `json:"queued_ms"`
	Reason            *string                 `json:"reason"`
	ReleasedAt        *string                 `json:"released_at"`
	RetryAfterS       *int64                  `json:"retry_after_s"`
	Segment           *string                 `json:"segment"`
	SentHeaders       map[string]string       `json:"sent_headers" nullable:"true"`
	ServedModel       *string                 `json:"served_model"`
	Session           *string                 `json:"session"`
	SnapshotAt        string                  `json:"snapshot_at"`
	Stage             *string                 `json:"stage"`
	StartedAt         string                  `json:"started_at"`
	Stats             *MyCallStats            `json:"stats"`
	Status            *int64                  `json:"status"`
	Stop              *string                 `json:"stop"`
	Stream            bool                    `json:"stream"`
	Switches          int64                   `json:"switches"`
	Usage             map[string]MyUsageValue `json:"usage"`
	WaitedMs          int64                   `json:"waited_ms"`
	Waits             []MyCallWait            `json:"waits" nullable:"true"`

	Raw json.RawMessage `json:"-"`
}

// MyCallLastFailure is an object of the management API.
//
//   - Account: null also for an account the current user may no longer use.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
type MyCallLastFailure struct {
	Account  *string  `json:"account"`
	At       *string  `json:"at"`
	Category *string  `json:"category"`
	Marks    []string `json:"marks"`
	Model    *string  `json:"model"`
	Status   *int64   `json:"status"`
}

// MyCallRow is an object of the management API.
//
//   - Account: null also for an account the current user may no longer use.
//   - BlockedFailures: Failed attempts of a successful call that the gateway absorbed; 0 for
//     other finished outcomes, null in flight.
//   - DeadlineSource: One of header, policy, kind, project.
//   - EndedAt: null for a call in flight.
//   - ListCostMicros: What the usage of the call would cost at list prices, in millionths of
//     currency, an estimate and not a bill. The list price depends on the upstream model alone.
//     0 without metered usage; null when metered attempts exist and none of them has a list
//     price; otherwise the sum of the known costs, a lower bound when list_unpriced is true.
//     Also null for a call in flight, a cache hit, a direct key, a call with usage but without
//     a usable cost record, and while pricing is not enabled. Never above 9007199254740991.
//   - ListUnpriced: Whether a metered attempt has no list price; list_cost_micros is then null
//     or a lower bound. null for a call in flight, a cache hit, a direct key, a call with usage
//     but without a usable cost record, and while pricing is not enabled.
//   - Model: The requested model as written by the caller.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Phase: Only for calls in flight. One of queued, waiting, attempting.
//   - PolicySource: One of header, model, standard, project.
//   - ProcessStart: The start instant of the process that made the call, nine fractional
//     digits; id@process_start addresses the same record in calls/{id}.
//   - Reason: One of retry_exhausted, no_sources.
//   - Segment: first_try, recovered, not_recovered, other or undetermined for a finished call;
//     null for a call in flight. One of first_try, recovered, not_recovered, other,
//     undetermined.
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
type MyCallRow struct {
	Account         *string                 `json:"account"`
	Attempts        int64                   `json:"attempts"`
	BlockedFailures *int64                  `json:"blocked_failures"`
	CacheHit        bool                    `json:"cache_hit"`
	CallKind        *string                 `json:"call_kind"`
	Code            *string                 `json:"code"`
	DeadlineS       *int64                  `json:"deadline_s"`
	DeadlineSource  *string                 `json:"deadline_source"`
	DeclaredProject *string                 `json:"declared_project"`
	DirectKey       bool                    `json:"direct_key"`
	DurationMs      int64                   `json:"duration_ms"`
	EndedAt         *string                 `json:"ended_at"`
	FailedAttempts  int64                   `json:"failed_attempts"`
	ID              string                  `json:"id"`
	Ingress         *string                 `json:"ingress"`
	KeyID           *string                 `json:"key_id"`
	LastFailure     *MyCallLastFailure      `json:"last_failure"`
	ListCostMicros  *int64                  `json:"list_cost_micros"`
	ListUnpriced    *bool                   `json:"list_unpriced"`
	Model           *string                 `json:"model"`
	NextAttemptAt   *string                 `json:"next_attempt_at"`
	Outcome         *string                 `json:"outcome"`
	Phase           *string                 `json:"phase"`
	PhaseMs         *int64                  `json:"phase_ms"`
	Policy          *string                 `json:"policy"`
	PolicySource    *string                 `json:"policy_source"`
	ProcessStart    string                  `json:"process_start"`
	Project         *string                 `json:"project"`
	Protocol        *string                 `json:"protocol"`
	QueuedMs        int64                   `json:"queued_ms"`
	Reason          *string                 `json:"reason"`
	Segment         *string                 `json:"segment"`
	ServedModel     *string                 `json:"served_model"`
	Session         *string                 `json:"session"`
	Stage           *string                 `json:"stage"`
	StartedAt       string                  `json:"started_at"`
	Status          *int64                  `json:"status"`
	Stop            *string                 `json:"stop"`
	Stream          bool                    `json:"stream"`
	Switches        int64                   `json:"switches"`
	Usage           map[string]MyUsageValue `json:"usage"`
	WaitedMs        int64                   `json:"waited_ms"`
}

// MyCallStats The same five values as the row fields of the same name. blocked_failures is null
// for a call in flight.
type MyCallStats struct {
	BlockedFailures *int64 `json:"blocked_failures"`
	FailedAttempts  int64  `json:"failed_attempts"`
	QueuedMs        int64  `json:"queued_ms"`
	Switches        int64  `json:"switches"`
	WaitedMs        int64  `json:"waited_ms"`
}

// MyCallWait duration_ms is null for the wait the call is in right now; its seq is 0. For an
// admission wait, account is the account that let the call through. While the call waits, or
// when no account let it through, account is the account waited on if the call waited on one
// account, and null if it waited on several accounts of the same model at once. An account the
// current user may no longer use is null.
//
//   - Stage: One of admission, rpm, round, quota_restore, continuation, project.
type MyCallWait struct {
	Account    *string `json:"account"`
	DurationMs *int64  `json:"duration_ms"`
	Seq        int64   `json:"seq"`
	Stage      string  `json:"stage"`
	Start      *string `json:"start"`
}

// MyCallsAnswer is an object of the management API.
//
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - SnapshotAt: The instant of this read.
//   - Window: The window actually used, left-closed and right-open. from and to keep nanosecond
//     precision and are not rounded; a window entirely before the coverage of the ledger has
//     from later than to and clipped true. requested_from is null when no time parameter was
//     given or period is all; without time parameters the seven-day default start still counts
//     as the requested start for clipped. For segment=running both ends are the answer instant,
//     period and requested_from are null and clipped is false.
type MyCallsAnswer struct {
	Currency          *string       `json:"currency"`
	DisplayCurrency   *string       `json:"display_currency"`
	DisplayRate       *string       `json:"display_rate"`
	DisplayRateAt     *string       `json:"display_rate_at"`
	DisplayRateSource *string       `json:"display_rate_source"`
	DisplayRateStale  *bool         `json:"display_rate_stale"`
	Limit             int64         `json:"limit"`
	Offset            int64         `json:"offset"`
	Rows              []MyCallRow   `json:"rows"`
	SnapshotAt        string        `json:"snapshot_at"`
	Total             int64         `json:"total"`
	Window            MyCallsWindow `json:"window"`

	Raw json.RawMessage `json:"-"`
}

// MyCallsStatsAnswer is an object of the management API.
//
//   - BucketMs: The width of a time bucket, chosen by the server from the length of the window.
//   - Buckets: Only buckets that hold calls, ascending by from.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - Groups: Only when dimension is given; null group first, then ascending by key. [] when
//     nothing matched.
//   - SnapshotAt: The instant of this read.
//   - Window: The window actually used, left-closed and right-open. from and to keep nanosecond
//     precision and are not rounded; a window entirely before the coverage of the ledger has
//     from later than to and clipped true. requested_from is null when no time parameter was
//     given or period is all; without time parameters the seven-day default start still counts
//     as the requested start for clipped. For segment=running both ends are the answer instant,
//     period and requested_from are null and clipped is false.
type MyCallsStatsAnswer struct {
	BucketMs          int64           `json:"bucket_ms"`
	Buckets           []MyStatsBucket `json:"buckets"`
	Currency          *string         `json:"currency"`
	DisplayCurrency   *string         `json:"display_currency"`
	DisplayRate       *string         `json:"display_rate"`
	DisplayRateAt     *string         `json:"display_rate_at"`
	DisplayRateSource *string         `json:"display_rate_source"`
	DisplayRateStale  *bool           `json:"display_rate_stale"`
	Groups            []MyStatsGroup  `json:"groups,omitzero"`
	SnapshotAt        string          `json:"snapshot_at"`
	Total             MyStatsTotal    `json:"total"`
	Window            MyCallsWindow   `json:"window"`

	Raw json.RawMessage `json:"-"`
}

// MyCallsWindow The window actually used, left-closed and right-open. from and to keep
// nanosecond precision and are not rounded; a window entirely before the coverage of the ledger
// has from later than to and clipped true. requested_from is null when no time parameter was
// given or period is all; without time parameters the seven-day default start still counts as
// the requested start for clipped. For segment=running both ends are the answer instant, period
// and requested_from are null and clipped is false.
type MyCallsWindow struct {
	Clipped       bool    `json:"clipped"`
	From          string  `json:"from"`
	Period        *string `json:"period"`
	RequestedFrom *string `json:"requested_from"`
	To            string  `json:"to"`
}

// MyKey is an object of the management API.
//
//   - AllowedCIDRs: IP addresses or CIDR ranges a caller may come from; empty for every
//     address. They are matched against the direct TCP peer, which is the proxy when the
//     gateway is behind a reverse proxy.
//   - BoundProject: The one project every call of the key uses; not together with projects or
//     no_project. null when not bound.
//   - HasRevokedEntries: true when model_access or source_access names something the current
//     user may no longer use; those entries are left out.
//   - ModelAccess: null when the key does not narrow the models of its owner.
//   - NoProject: What happens to a call that names no project: allow counts it without a
//     project, reject refuses it, personal counts it in the personal project of the owner. null
//     for a bound key; a new key without a value gets reject. One of allow, reject, personal.
//   - Origin: One of store.
//   - Projects: The projects a call may name.
//   - SourceAccess: null when the key does not narrow the sources of its owner.
//   - Status: One of active, disabled, expired.
type MyKey struct {
	AllowedCIDRs      []string      `json:"allowed_cidrs"`
	ArchivedAt        *string       `json:"archived_at"`
	BoundProject      *string       `json:"bound_project"`
	CreatedAt         string        `json:"created_at"`
	ExpiresAt         *string       `json:"expires_at"`
	HasRevokedEntries bool          `json:"has_revoked_entries"`
	ID                string        `json:"id"`
	ModelAccess       *ModelAccess  `json:"model_access"`
	Name              string        `json:"name"`
	NoProject         *string       `json:"no_project"`
	Origin            string        `json:"origin"`
	OwnerID           string        `json:"owner_id"`
	ParentID          *string       `json:"parent_id"`
	Projects          []string      `json:"projects"`
	SourceAccess      *SourceAccess `json:"source_access"`
	Status            string        `json:"status"`

	Raw json.RawMessage `json:"-"`
}

// MyKeysAnswer is an object of the management API.
type MyKeysAnswer struct {
	Keys []MyKey `json:"keys"`

	Raw json.RawMessage `json:"-"`
}

// MyOwnBudget A budget on the current user or on one of their keys, and its count.
//
//   - Backfilling: Whether earlier usage is still being read from the count log, so that used
//     is still too low.
//   - Cap: The most the budget allows in one cycle, in the unit given by metric: micros of
//     cap_currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses
//     every call.
//   - CapCurrency: The currency of cap, used, reserved and estimated when metric is list_cost,
//     fixed when the budget was made; null for the other metrics. When it differs from currency
//     the display rate does not apply to this budget.
//   - CapReached: Whether used and reserved together have reached cap, as judged by the server;
//     new calls are then refused when enforce is true.
//   - CountedSince: The instant the count began: cycle_start, or the latest reset when that is
//     later.
//   - CreatedAt: When the budget was created; null for a budget from the configuration file.
//   - Cycle: How long one count lasts. hours are periods of cycle_hours since
//     1970-01-01T00:00:00Z; day, week from Monday and month follow timezone; total never starts
//     again. Tokens and cost count in the cycle in which the attempt ends, a call in the cycle
//     in which it ends. One of hours, day, week, month, total.
//   - CycleEnd: The end of the current cycle, when the count starts again; null when cycle is
//     total.
//   - CycleHours: The length of a period when cycle is hours; null otherwise.
//   - CycleStart: The start of the current cycle.
//   - Editable: Whether the current user may change, reset and delete the budget; true exactly
//     when managed_by is member.
//   - Enforce: false counts as usual without refusing calls.
//   - Estimated: The part of used that is an estimate, because calls succeeded without
//     reporting usage.
//   - ID: The id written in the configuration file, or bud_ and random characters for a stored
//     budget. It also names the budget in the message of a refused call.
//   - KeyID: The key the calls must use, its child keys included; null when the budget is not
//     limited to a key.
//   - ManagedBy: Who the budget belongs to, given by the route that created it and never
//     changed later; admin for a budget from the configuration file. One of admin, member.
//   - MatchedModelCount: How many models matched_models has without its limit of 20; null when
//     it is null.
//   - MatchedModels: At most 20 of the model names in service now that the budget covers, one
//     spelling per model, ordered by name without regard to letter case. Only models the
//     current user may use. [] when it covers none of them; null when it covers every model.
//   - Metric: What is counted. list_cost adds up the list_cost_micros of the attempts, the same
//     amount as in GET /admin/v1/my/calls, and never what an account was charged. tokens adds
//     up standard tokens, see token_weights, and not the plain token totals of calls. requests
//     counts calls that succeeded or used tokens. A cache hit counts as one call without tokens
//     and cost. Calls with an upstream key of the caller do not count in list_cost. One of
//     list_cost, tokens, requests.
//   - ModelPattern: Which model names the budget covers, compared in any letter case with the
//     whole name the caller uses: null for every model, a plain name for that model, a name
//     with * where each * stands for any characters, or re: and an RE2 expression. A name that
//     is only an alias of a covered model is not covered. Also null for an re: expression an
//     administrator wrote; matched_models then still tells the models.
//   - Note: At most 200 bytes, empty when there is none; null when managed_by is admin.
//   - Origin: config for a budget from the configuration file, which only an edit of that file
//     changes, store for one created through this API. One of config, store.
//   - Problem: Why a budget in list_cost cannot count cost now: pricing is not enabled, or
//     currency is no longer cap_currency. Calls it covers are then refused as unpriced says
//     when enforce is true. null when it counts. One of pricing_unavailable, currency_changed.
//   - Project: The project the calls must name; null when the budget is not limited to a
//     project.
//   - Reserved: What calls in progress are expected to use, in the unit of cap; it goes away
//     when they end.
//   - TargetMissing: Whether the project, user or key was deleted or is disabled, so that the
//     budget covers no calls.
//   - UnpricedAttempts: Attempts counted as 0 because they had no list cost in cap_currency;
//     always 0 unless metric is list_cost.
//   - UpdatedAt: When the budget was last changed; null for a budget from the configuration
//     file.
//   - Used: What was counted since counted_since, in the unit of cap, estimated included. For
//     list_cost it may differ from list_cost_micros in GET /admin/v1/my/calls/stats, which
//     selects calls by their start and holds no estimates.
//   - WouldRejectCalls: Calls let through since counted_since that the budget would have
//     refused if enforce were true.
type MyOwnBudget struct {
	Backfilling       bool     `json:"backfilling"`
	Cap               int64    `json:"cap"`
	CapCurrency       *string  `json:"cap_currency"`
	CapReached        bool     `json:"cap_reached"`
	CountedSince      string   `json:"counted_since"`
	CreatedAt         *string  `json:"created_at"`
	Cycle             string   `json:"cycle"`
	CycleEnd          *string  `json:"cycle_end"`
	CycleHours        *int64   `json:"cycle_hours"`
	CycleStart        string   `json:"cycle_start"`
	Editable          bool     `json:"editable"`
	Enforce           bool     `json:"enforce"`
	Estimated         int64    `json:"estimated"`
	ID                string   `json:"id"`
	KeyID             *string  `json:"key_id"`
	ManagedBy         string   `json:"managed_by"`
	MatchedModelCount *int64   `json:"matched_model_count"`
	MatchedModels     []string `json:"matched_models" nullable:"true"`
	Metric            string   `json:"metric"`
	ModelPattern      *string  `json:"model_pattern"`
	Note              *string  `json:"note"`
	Origin            string   `json:"origin"`
	Problem           *string  `json:"problem"`
	Project           *string  `json:"project"`
	Reserved          int64    `json:"reserved"`
	TargetMissing     bool     `json:"target_missing"`
	UnpricedAttempts  int64    `json:"unpriced_attempts"`
	UpdatedAt         *string  `json:"updated_at"`
	Used              int64    `json:"used"`
	WouldRejectCalls  int64    `json:"would_reject_calls"`
}

// MyProject is an object of the management API.
//
//   - Models: The models of the project the current user may use, in ascending order; null when
//     neither limits them.
//   - Origin: One of config, store.
//   - OwnSummary: Counts of the calls the current user made in this project with own keys in
//     the last seven days; null when the ledger is not enabled, not ready or failed.
type MyProject struct {
	Deadline       *string              `json:"deadline"`
	IsPersonal     bool                 `json:"is_personal"`
	MaxConcurrency *int64               `json:"max_concurrency"`
	Models         []string             `json:"models" nullable:"true"`
	Name           string               `json:"name"`
	Origin         string               `json:"origin"`
	OwnSummary     *MyProjectOwnSummary `json:"own_summary"`
	Policy         *string              `json:"policy"`
	QueueLimit     *int64               `json:"queue_limit"`
	QueueWaitS     *int64               `json:"queue_wait_s"`

	Raw json.RawMessage `json:"-"`
}

// MyProjectOwnSummary Counts of the calls the current user made in this project with own keys
// in the last seven days; null when the ledger is not enabled, not ready or failed.
//
//   - CostMissingCalls: Calls that cost_missing=true finds, with usage but without a usable
//     cost record; null when pricing is not enabled.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; null when
//     pricing is not enabled.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off or
//     pricing is not enabled.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off or pricing is not enabled.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off or pricing is not enabled.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off or
//     pricing is not enabled. One of config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off or pricing is not enabled.
//   - ListCostMicros: The sum of list_cost_micros over these calls, leaving out null. null when
//     no call has one; 0 when no call has metered usage. A lower bound when list_unpriced_calls
//     is above 0, and without the calls counted in cost_missing_calls.
//   - ListUnpricedCalls: Calls that list_unpriced=true finds; null when pricing is not enabled.
type MyProjectOwnSummary struct {
	Calls             int64                   `json:"calls"`
	CostMissingCalls  *int64                  `json:"cost_missing_calls"`
	Currency          *string                 `json:"currency"`
	DisplayCurrency   *string                 `json:"display_currency"`
	DisplayRate       *string                 `json:"display_rate"`
	DisplayRateAt     *string                 `json:"display_rate_at"`
	DisplayRateSource *string                 `json:"display_rate_source"`
	DisplayRateStale  *bool                   `json:"display_rate_stale"`
	From              string                  `json:"from"`
	ListCostMicros    *int64                  `json:"list_cost_micros"`
	ListUnpricedCalls *int64                  `json:"list_unpriced_calls"`
	NotRecovered      int64                   `json:"not_recovered"`
	Recovered         int64                   `json:"recovered"`
	To                string                  `json:"to"`
	Usage             map[string]MyUsageValue `json:"usage"`
}

// MyProjectsAnswer is an object of the management API.
type MyProjectsAnswer struct {
	Projects []MyProject `json:"projects"`

	Raw json.RawMessage `json:"-"`
}

// MySharedBudget A budget the current user shares with others, and its total count over all of
// them.
//
//   - Cap: The most the budget allows in one cycle, in the unit given by metric: micros of
//     cap_currency for list_cost, standard tokens for tokens and calls for requests. 0 refuses
//     every call.
//   - CapCurrency: The currency of cap, used, reserved and estimated when metric is list_cost,
//     fixed when the budget was made; null for the other metrics. When it differs from currency
//     the display rate does not apply to this budget.
//   - CapReached: Whether used and reserved together have reached cap, as judged by the server;
//     new calls are then refused when enforce is true.
//   - CountedSince: The instant the count began: cycle_start, or the latest reset when that is
//     later.
//   - Cycle: How long one count lasts. hours are periods of cycle_hours since
//     1970-01-01T00:00:00Z; day, week from Monday and month follow timezone; total never starts
//     again. Tokens and cost count in the cycle in which the attempt ends, a call in the cycle
//     in which it ends. One of hours, day, week, month, total.
//   - CycleEnd: The end of the current cycle, when the count starts again; null when cycle is
//     total.
//   - CycleHours: The length of a period when cycle is hours; null otherwise.
//   - CycleStart: The start of the current cycle.
//   - Editable: A shared budget is never changed by a member.
//   - Enforce: false counts as usual without refusing calls.
//   - Estimated: The part of used that is an estimate, because calls succeeded without
//     reporting usage.
//   - ID: The id written in the configuration file, or bud_ and random characters for a stored
//     budget. It also names the budget in the message of a refused call.
//   - ManagedBy: Who the budget belongs to, given by the route that created it and never
//     changed later; admin for a budget from the configuration file. One of admin, member.
//   - MatchedModelCount: How many models matched_models has without its limit of 20; null when
//     it is null.
//   - MatchedModels: At most 20 of the model names in service now that the budget covers, one
//     spelling per model, ordered by name without regard to letter case. Only models the
//     current user may use. [] when it covers none of them; null when it covers every model.
//   - Metric: What is counted. list_cost adds up the list_cost_micros of the attempts, the same
//     amount as in GET /admin/v1/my/calls, and never what an account was charged. tokens adds
//     up standard tokens, see token_weights, and not the plain token totals of calls. requests
//     counts calls that succeeded or used tokens. A cache hit counts as one call without tokens
//     and cost. Calls with an upstream key of the caller do not count in list_cost. One of
//     list_cost, tokens, requests.
//   - ModelPattern: Which model names the budget covers, compared in any letter case with the
//     whole name the caller uses: null for every model, a plain name for that model, a name
//     with * where each * stands for any characters, or re: and an RE2 expression. A name that
//     is only an alias of a covered model is not covered. Also null for an re: expression an
//     administrator wrote; matched_models then still tells the models.
//   - Origin: config for a budget from the configuration file, which only an edit of that file
//     changes, store for one created through this API. One of config, store.
//   - Problem: Why a budget in list_cost cannot count cost now: pricing is not enabled, or
//     currency is no longer cap_currency. Calls it covers are then refused as unpriced says
//     when enforce is true. null when it counts. One of pricing_unavailable, currency_changed.
//   - Project: The project the calls must name; null for a budget on every call of the gateway.
//   - Reserved: What calls in progress are expected to use, in the unit of cap; it goes away
//     when they end.
//   - Used: What was counted since counted_since, in the unit of cap, estimated included. For
//     list_cost it may differ from list_cost_micros in GET /admin/v1/my/calls/stats, which
//     selects calls by their start and holds no estimates. This and the other amounts are
//     totals over everybody who shares the budget and are not split by user, key or call.
type MySharedBudget struct {
	Cap               int64    `json:"cap"`
	CapCurrency       *string  `json:"cap_currency"`
	CapReached        bool     `json:"cap_reached"`
	CountedSince      string   `json:"counted_since"`
	Cycle             string   `json:"cycle"`
	CycleEnd          *string  `json:"cycle_end"`
	CycleHours        *int64   `json:"cycle_hours"`
	CycleStart        string   `json:"cycle_start"`
	Editable          bool     `json:"editable"`
	Enforce           bool     `json:"enforce"`
	Estimated         int64    `json:"estimated"`
	ID                string   `json:"id"`
	ManagedBy         string   `json:"managed_by"`
	MatchedModelCount *int64   `json:"matched_model_count"`
	MatchedModels     []string `json:"matched_models" nullable:"true"`
	Metric            string   `json:"metric"`
	ModelPattern      *string  `json:"model_pattern"`
	Origin            string   `json:"origin"`
	Problem           *string  `json:"problem"`
	Project           *string  `json:"project"`
	Reserved          int64    `json:"reserved"`
	Used              int64    `json:"used"`
}

// MySource is an object of the management API.
//
//   - BreakerState: One of closed, open, half_open.
//   - MatchedSourceTags: The tags of the account that grant it to the current user, in
//     ascending order: all of them when every account is granted, none when the account is
//     granted by its ID alone.
//   - Models: The models of the account the current user may use, in ascending order.
//   - ScopedCallable: Whether the account can serve at least one of models now.
//   - State: The same word as state in accounts. One of locked, balance_exhausted,
//     quota_exhausted, breaker_open, half_open, cooling, low_balance, quota_tight, normal.
type MySource struct {
	Admission         MySourceAdmission       `json:"admission"`
	BreakerState      string                  `json:"breaker_state"`
	CooldownUntil     *string                 `json:"cooldown_until"`
	ID                string                  `json:"id"`
	MatchedSourceTags []string                `json:"matched_source_tags"`
	ModelCooldowns    []MySourceModelCooldown `json:"model_cooldowns"`
	Models            []string                `json:"models"`
	Preset            *string                 `json:"preset"`
	ScopedCallable    bool                    `json:"scoped_callable"`
	State             string                  `json:"state"`
}

// MySourceAdmission is an object of the management API.
type MySourceAdmission struct {
	Active int64 `json:"active"`
	Queued int64 `json:"queued"`
}

// MySourceModelCooldown is an object of the management API.
type MySourceModelCooldown struct {
	Model string `json:"model"`
	Until string `json:"until"`
}

// MySourcesAnswer is an object of the management API.
//
//   - SnapshotAt: The instant of this read.
type MySourcesAnswer struct {
	SnapshotAt string                 `json:"snapshot_at"`
	Sources    []MySource             `json:"sources"`
	Summary    MySourcesAnswerSummary `json:"summary"`

	Raw json.RawMessage `json:"-"`
}

// MySourcesAnswerSummary is an object of the management API.
type MySourcesAnswerSummary struct {
	ScopedCallable int64 `json:"scoped_callable"`
	Total          int64 `json:"total"`
}

// MyStatsBucket The calls that ended in [from, to); to is from plus bucket_ms. The first and
// last bucket may reach beyond the window.
//
//   - ListCostMicros: The sum over the calls of the bucket, as in the object that carries the
//     bucket. A bucket has no counts; the counts of that object tell whether its sums are
//     complete.
//   - Segments: The five result segments; their sum is the number of calls of the object that
//     carries them.
type MyStatsBucket struct {
	Calls          int64           `json:"calls"`
	From           string          `json:"from"`
	ListCostMicros *int64          `json:"list_cost_micros"`
	Segments       MyStatsSegments `json:"segments"`
	To             string          `json:"to"`
}

// MyStatsCounts is an object of the management API.
type MyStatsCounts map[string]int64

// MyStatsGroup is an object of the management API.
//
//   - BlockedByCategory: Failed attempts of successful calls per failure category.
//   - CallHours: Hours the calls ran inside the window, summed over the calls.
//   - Codes: Calls per reason code; calls without a code are not counted.
//   - CostMissingCalls: Calls that cost_missing=true finds, with usage but without a usable
//     cost record; list_cost_micros does not include them. null when pricing is not enabled.
//   - Key: The value grouped by. null is the group of calls without a value, apart from the
//     real string none; project and declared_project name the missing value none instead. A
//     model is shown as the byte-wise smallest spelling in the group.
//   - LastCallAt: The end of the latest call of the object; null without calls.
//   - ListCostMicros: The sum of list_cost_micros over the calls, leaving out null. null when
//     no call has one; 0 when no call has metered usage. A lower bound when list_unpriced_calls
//     is above 0, and without the calls counted in cost_missing_calls. In a group by category
//     only the matching attempts count, and attempts that were not retained belong to no
//     category group.
//   - ListUnpricedCalls: Calls that list_unpriced=true finds; null when pricing is not enabled.
//     In a group by category a call counts by its matching attempts only, so the filter
//     together with the group may find more. The same holds for cost_missing_calls.
//   - Outcomes: Calls per outcome; an outcome nobody had is absent.
//   - Segments: The five result segments; their sum is the number of calls of the object that
//     carries them.
//   - Waits: Absent stages did not wait. The key is absent from category groups, because a wait
//     names no failure category.
//   - WaitsPartial: True when some waits of the object were not kept, so median_ms and p95_ms
//     rest on fewer samples than count. With while_full it is instead true in the cases the
//     while_full parameter describes; count and the quantiles then cover the same samples.
type MyStatsGroup struct {
	Attempts          int64                        `json:"attempts"`
	BlockedByCategory MyStatsCounts                `json:"blocked_by_category"`
	BlockedFailures   int64                        `json:"blocked_failures"`
	Buckets           []MyStatsBucket              `json:"buckets"`
	CallHours         float64                      `json:"call_hours"`
	Calls             int64                        `json:"calls"`
	Codes             MyStatsCounts                `json:"codes"`
	CostMissingCalls  *int64                       `json:"cost_missing_calls"`
	FailedAttempts    int64                        `json:"failed_attempts"`
	Key               *string                      `json:"key"`
	LastCallAt        *string                      `json:"last_call_at"`
	ListCostMicros    *int64                       `json:"list_cost_micros"`
	ListUnpricedCalls *int64                       `json:"list_unpriced_calls"`
	Outcomes          MyStatsCounts                `json:"outcomes"`
	QueuedCalls       int64                        `json:"queued_calls"`
	Segments          MyStatsSegments              `json:"segments"`
	Sessions          int64                        `json:"sessions"`
	SwitchedCalls     int64                        `json:"switched_calls"`
	Switches          int64                        `json:"switches"`
	Usage             map[string]MyStatsUsageValue `json:"usage"`
	WaitedCalls       int64                        `json:"waited_calls"`
	Waits             MyStatsWaits                 `json:"waits,omitzero"`
	WaitsPartial      bool                         `json:"waits_partial"`
}

// MyStatsSegments The five result segments; their sum is the number of calls of the object that
// carries them.
type MyStatsSegments struct {
	FirstTry     int64 `json:"first_try"`
	NotRecovered int64 `json:"not_recovered"`
	Other        int64 `json:"other"`
	Recovered    int64 `json:"recovered"`
	Undetermined int64 `json:"undetermined"`
}

// MyStatsTotal is an object of the management API.
//
//   - BlockedByCategory: Failed attempts of successful calls per failure category.
//   - CallHours: Hours the calls ran inside the window, summed over the calls.
//   - Codes: Calls per reason code; calls without a code are not counted.
//   - CostMissingCalls: Calls that cost_missing=true finds, with usage but without a usable
//     cost record; list_cost_micros does not include them. null when pricing is not enabled.
//   - LastCallAt: The end of the latest call of the object; null without calls.
//   - ListCostMicros: The sum of list_cost_micros over the calls, leaving out null. null when
//     no call has one; 0 when no call has metered usage. A lower bound when list_unpriced_calls
//     is above 0, and without the calls counted in cost_missing_calls. In a group by category
//     only the matching attempts count, and attempts that were not retained belong to no
//     category group.
//   - ListUnpricedCalls: Calls that list_unpriced=true finds; null when pricing is not enabled.
//     In a group by category a call counts by its matching attempts only, so the filter
//     together with the group may find more. The same holds for cost_missing_calls.
//   - Outcomes: Calls per outcome; an outcome nobody had is absent.
//   - Segments: The five result segments; their sum is the number of calls of the object that
//     carries them.
//   - Waits: Absent stages did not wait. The key is absent from category groups, because a wait
//     names no failure category.
//   - WaitsPartial: True when some waits of the object were not kept, so median_ms and p95_ms
//     rest on fewer samples than count. With while_full it is instead true in the cases the
//     while_full parameter describes; count and the quantiles then cover the same samples.
type MyStatsTotal struct {
	Attempts          int64                        `json:"attempts"`
	BlockedByCategory MyStatsCounts                `json:"blocked_by_category"`
	BlockedFailures   int64                        `json:"blocked_failures"`
	CallHours         float64                      `json:"call_hours"`
	Calls             int64                        `json:"calls"`
	Codes             MyStatsCounts                `json:"codes"`
	CostMissingCalls  *int64                       `json:"cost_missing_calls"`
	FailedAttempts    int64                        `json:"failed_attempts"`
	LastCallAt        *string                      `json:"last_call_at"`
	ListCostMicros    *int64                       `json:"list_cost_micros"`
	ListUnpricedCalls *int64                       `json:"list_unpriced_calls"`
	Outcomes          MyStatsCounts                `json:"outcomes"`
	QueuedCalls       int64                        `json:"queued_calls"`
	Segments          MyStatsSegments              `json:"segments"`
	Sessions          int64                        `json:"sessions"`
	SwitchedCalls     int64                        `json:"switched_calls"`
	Switches          int64                        `json:"switches"`
	Usage             map[string]MyStatsUsageValue `json:"usage"`
	WaitedCalls       int64                        `json:"waited_calls"`
	Waits             MyStatsWaits                 `json:"waits"`
	WaitsPartial      bool                         `json:"waits_partial"`
}

// MyStatsUsageValue value is the sum over the calls of the group. unit is the unit that the
// call kind of each call contributing to this measure declares for the measure name, as the
// call list does; null when a contributing call kind no longer declares it or the contributing
// call kinds disagree. source is estimated if any addend is estimated, otherwise measured if
// any is measured, otherwise unavailable.
//
//   - Source: One of measured, estimated, unavailable.
type MyStatsUsageValue struct {
	Source string  `json:"source"`
	Unit   *string `json:"unit"`
	Value  float64 `json:"value"`
}

// MyStatsWait count, total_ms and max_ms cover every wait of the stage, kept or summarised.
// median_ms and p95_ms come from the kept waits only and are null when none of them was kept.
type MyStatsWait struct {
	Count    int64  `json:"count"`
	MaxMs    int64  `json:"max_ms"`
	MedianMs *int64 `json:"median_ms"`
	P95Ms    *int64 `json:"p95_ms"`
	TotalMs  int64  `json:"total_ms"`
}

// MyStatsWaits Waits per stage; a stage nothing waited in is absent.
type MyStatsWaits map[string]MyStatsWait

// MyTokensAnswer is an object of the management API.
type MyTokensAnswer struct {
	Tokens []AdminTokenItem `json:"tokens"`

	Raw json.RawMessage `json:"-"`
}

// MyUsageValue is an object of the management API.
//
//   - Source: One of measured, estimated, unavailable.
type MyUsageValue struct {
	Source string  `json:"source"`
	Unit   *string `json:"unit"`
	Value  float64 `json:"value"`
}

// Plugins is an object of the management API.
//
//   - Slots: The nine slots on the call path in path order, then the five slots beside it. A
//     plugin that declares several slots appears in each. enabled tells whether the plugin is
//     in the set in force.
type Plugins struct {
	Slots []PluginsSlot `json:"slots"`

	Raw json.RawMessage `json:"-"`
}

// PluginsSlot is an object of the management API.
//
//   - Plugins: The plugins of this slot, by id in ascending order.
//   - Slot: One of ingress, kind, auth, transform, cache, meter, strategy, upstream,
//     translator, policy, observer, sink, store, api.
type PluginsSlot struct {
	OnPath  bool                `json:"on_path"`
	Plugins []PluginsSlotPlugin `json:"plugins"`
	Slot    string              `json:"slot"`
}

// PluginsSlotPlugin is an object of the management API.
type PluginsSlotPlugin struct {
	Builtin bool   `json:"builtin"`
	Enabled bool   `json:"enabled"`
	ID      string `json:"id"`
}

// PolicyTable The static parameters of a failure mode after one level of inheritance, written
// as in the policies section of the configuration file. A field the mode leaves unset is null;
// an explicit zero is given as written. Calls take the values they do not set from the call
// kind.
//
//   - Deadline: none, meaning no deadline, or a duration.
//   - OnFull: end or wait. One of end, wait.
//   - RoundWaitMax: stall, meaning the stall window, or a duration.
type PolicyTable struct {
	BackoffBase     *string      `json:"backoff_base"`
	BackoffMax      *string      `json:"backoff_max"`
	Deadline        *string      `json:"deadline"`
	Fallback        *bool        `json:"fallback"`
	MaxRounds       *string      `json:"max_rounds"`
	OnFull          *string      `json:"on_full"`
	Pushback        *FailureRule `json:"pushback"`
	RequestRejected *FailureRule `json:"request_rejected"`
	RetryBudget     *string      `json:"retry_budget"`
	RoundWaitMax    *string      `json:"round_wait_max"`
	SourceDead      *FailureRule `json:"source_dead"`
	Stall           *string      `json:"stall"`
	Transient       *FailureRule `json:"transient"`
	Unreached       *FailureRule `json:"unreached"`
}

// PoolEvent is an object of the management API.
//
//   - AccountSpans: Empty for slow_first_token.
//   - EndedAt: null while the event is in progress.
//   - Kind: One of quota_exhausted, rate_limited, upstream_down, credential_locked,
//     slow_first_token.
//   - Projects: Project names of the affected calls; calls without a project are not listed
//     here.
//   - RecoversAt: Only when recovery is open.
//   - Recovery: One of over, open, person.
type PoolEvent struct {
	AccountSpans  []EventAccountSpan `json:"account_spans"`
	Accounts      []string           `json:"accounts"`
	AffectedCalls int64              `json:"affected_calls"`
	EndedAt       *string            `json:"ended_at"`
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	Models        []string           `json:"models"`
	Policies      []string           `json:"policies"`
	Projects      []string           `json:"projects"`
	RecoversAt    *string            `json:"recovers_at"`
	Recovery      string             `json:"recovery"`
	StartedAt     string             `json:"started_at"`
}

// Preset is an object of the management API.
//
//   - Auth: key means an API key is stored, device_code means a device-code login. One of key,
//     device_code.
//   - Group: plan means a subscription plan, payg means pay as you go, login means a login
//     flow. One of plan, payg, login.
//   - LowBalance: Threshold below which the account counts as low on balance.
//   - Metering: quota means the account reports quota windows, balance means it reports a money
//     balance, none means it reports neither. One of quota, balance, none.
//   - SuggestedModels: Model names the console may prefill; presets carry no models.
type Preset struct {
	Adapter         string            `json:"adapter"`
	Auth            string            `json:"auth"`
	Description     string            `json:"description"`
	Group           string            `json:"group"`
	ID              string            `json:"id"`
	LowBalance      *PresetLowBalance `json:"low_balance"`
	Metering        string            `json:"metering"`
	Settings        map[string]any    `json:"settings"`
	SuggestedModels []string          `json:"suggested_models"`
	TopUpURL        *string           `json:"top_up_url"`
}

// PresetLowBalance Threshold below which the account counts as low on balance.
type PresetLowBalance struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// Presets Public presets include qwen (DashScope international), qwen-cn (China),
// qwen-token-plan (token-plan.maas.qianwenaiapi.com), and bailian-token-plan
// (token-plan.cn-beijing.maas.aliyuncs.com). All four use openai-compat with
// /compatible-mode/v1 under HTTPS and no quota plan setting. Token Plan behavior is aligned
// with the reference implementation, not live-tested.
type Presets struct {
	Presets []Preset `json:"presets"`

	Raw json.RawMessage `json:"-"`
}

// Price Prices per million tokens, in millionths of the ledger currency. A written 0 is a
// price; a missing price is null and never 0.
//
//   - CacheWrite: Cache writes that the upstream does not report as kept for one hour.
//   - CacheWrite1H: Cache writes kept for one hour.
//   - Tiers: Prices for larger requests, ascending by above; [] without tiers.
type Price struct {
	CacheRead    int64       `json:"cache_read"`
	CacheWrite   int64       `json:"cache_write"`
	CacheWrite1H int64       `json:"cache_write_1h"`
	Input        int64       `json:"input"`
	Output       int64       `json:"output"`
	Tiers        []PriceTier `json:"tiers"`
}

// PriceOverride One setting made in the console.
//
//   - Account: Null for a price of all accounts.
//   - Price: Prices per million tokens as they were saved, in millionths of currency and not of
//     the ledger currency; null for a price rate.
//   - PriceRate: What the official prices are multiplied by for this account, a plain decimal
//     without trailing zeros and without a currency; null for a price.
//   - Problem: not_convertible when the price cannot be converted to the ledger currency now
//     and so is not in force; null otherwise. One of not_convertible.
//   - Revision: Send it back as expected_revision. Every change gives a new one that was never
//     used before.
//   - UpstreamModel: The model name as it was written, "*" for every model of the account; null
//     for a price rate.
type PriceOverride struct {
	Account       *string             `json:"account"`
	Price         *PriceOverridePrice `json:"price"`
	PriceRate     *string             `json:"price_rate"`
	Problem       *string             `json:"problem"`
	Revision      int64               `json:"revision"`
	UpdatedAt     string              `json:"updated_at"`
	UpstreamModel *string             `json:"upstream_model"`
}

// PriceOverridePrice Prices per million tokens as they were saved, in millionths of currency
// and not of the ledger currency; null for a price rate.
//
//   - Currency: The currency of every amount in this object.
type PriceOverridePrice struct {
	CacheRead    int64       `json:"cache_read"`
	CacheWrite   int64       `json:"cache_write"`
	CacheWrite1H int64       `json:"cache_write_1h"`
	Currency     string      `json:"currency"`
	Input        int64       `json:"input"`
	Output       int64       `json:"output"`
	Tiers        []PriceTier `json:"tiers"`
}

// PriceTier is an object of the management API.
//
//   - Above: The tier prices the whole request when its input, cache read and cache write
//     tokens together exceed this number; the highest such tier applies.
//   - CacheWrite: Cache writes that the upstream does not report as kept for one hour.
//   - CacheWrite1H: Cache writes kept for one hour.
type PriceTier struct {
	Above        int64 `json:"above"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1H int64 `json:"cache_write_1h"`
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
}

// Pricing is an object of the management API.
//
//   - AccountRates: The accounts whose official price rate is not 1 or was set in the console,
//     in ascending order; [] when the pricing plugin takes no settings.
//   - CatalogFetchedAt: When the catalog was fetched; for builtin, when the shipped copy was.
//   - CatalogLastErrorAt: The latest failed fetch of the catalog; null without one.
//   - CatalogSource: live for a catalog fetched online, its cache included, and builtin for the
//     one shipped with the program. One of live, builtin.
//   - CatalogStale: True for builtin and more than 48 hours after the last successful fetch.
//   - CatalogVersion: Names the content of the catalog of published prices.
//   - ConversionRates: The exchange rates that went into the prices of this table, ascending by
//     currency; [] when none was needed. They stay as they were when the table was built, while
//     display_rate is the rate of this answer. No other rate is given.
//   - CostLog: The state of the cost log, a file kept for checking bills. No route reads costs
//     from it.
//   - Currency: The ledger currency; every amount in micros counts millionths of it; never null
//     here.
//   - DisplayCurrency: The currency to show amounts in; null when display conversion is off.
//   - DisplayRate: What one unit of currency is worth in display_currency at the instant of
//     this answer, not at the time of the calls, so the same past cost can convert to another
//     amount on another day while its micros never change. A plain decimal, rounded half away
//     from zero to 12 significant digits, without an exponent or trailing zeros; null when
//     display conversion is off.
//   - DisplayRateAt: UTC midnight (YYYY-MM-DDT00:00:00.000Z) of the European Central Bank
//     publication date, the earlier date of two rates; it is not an exact publication instant,
//     and displays should extract the UTC date; null for config, and null when display
//     conversion is off.
//   - DisplayRateSource: config for a hand-written rate, live for a rate fetched online, its
//     cache included, and builtin for the rate shipped with the program. The live and builtin
//     rates are converted from the euro reference rates of the European Central Bank. When
//     neither currency is USD the rate is divided out of two rates, and the first of builtin,
//     live and config among their sources is given; null when display conversion is off. One of
//     config, live, builtin.
//   - DisplayRateStale: Whether the rate may be out of date. True for builtin and more than 24
//     hours after the last successful fetch, false for config, true when either of two rates
//     is; null when display conversion is off.
//   - FxLastErrorAt: The latest failed fetch of the exchange rates; null without one.
//   - Models: Every model that accounts other than templates serve now, discovered ones
//     included, by upstream model name in ascending order.
//   - Overrides: Every setting made in the console, as it was saved, by account and then model
//     with the settings for all accounts first; [] without any; null when the pricing plugin
//     takes no settings.
//   - PriceVersion: The table new calls are priced with. It changes only with the ledger
//     currency, the prices or the exchange rates that went into them, not with display_rate or
//     a refetch of the same data.
//   - UnmatchedAccounts: Accounts that the pricing configuration or a setting made in the
//     console names and that do not exist now, in ascending order.
type Pricing struct {
	AccountRates       []AccountRate   `json:"account_rates"`
	CatalogFetchedAt   string          `json:"catalog_fetched_at"`
	CatalogLastErrorAt *string         `json:"catalog_last_error_at"`
	CatalogSource      string          `json:"catalog_source"`
	CatalogStale       bool            `json:"catalog_stale"`
	CatalogVersion     string          `json:"catalog_version"`
	ConversionRates    []PricingRate   `json:"conversion_rates"`
	CostLog            PricingCostLog  `json:"cost_log"`
	Currency           string          `json:"currency"`
	DisplayCurrency    *string         `json:"display_currency"`
	DisplayRate        *string         `json:"display_rate"`
	DisplayRateAt      *string         `json:"display_rate_at"`
	DisplayRateSource  *string         `json:"display_rate_source"`
	DisplayRateStale   *bool           `json:"display_rate_stale"`
	FxLastErrorAt      *string         `json:"fx_last_error_at"`
	Models             []PricingModel  `json:"models"`
	Overrides          []PriceOverride `json:"overrides" nullable:"true"`
	PriceVersion       string          `json:"price_version"`
	SnapshotAt         string          `json:"snapshot_at"`
	UnmatchedAccounts  []string        `json:"unmatched_accounts"`

	Raw json.RawMessage `json:"-"`
}

// PricingAccount is an object of the management API.
//
//   - Discovered: Whether the account serves the model by discovery and not by its
//     configuration.
//   - Price: The price behind cost_micros on this account, in millionths of the ledger currency
//     per million tokens; null without one.
//   - PriceOrigin: Where the price is written when price_source is account_model,
//     account_default or model_default, config for the configuration file and store for the
//     console. Null when price_source is catalog, highest_known or null, and when the pricing
//     plugin takes no settings; a catalog price stays null under a rate set in the console,
//     whose origin is in account_rates. One of config, store.
//   - PriceSource: As price_source of an attempt; null exactly when price is null. One of
//     account_model, account_default, model_default, catalog, highest_known.
type PricingAccount struct {
	Account     string  `json:"account"`
	Discovered  bool    `json:"discovered"`
	Price       *Price  `json:"price"`
	PriceOrigin *string `json:"price_origin"`
	PriceSource *string `json:"price_source"`
}

// PricingCostLog The state of the cost log, a file kept for checking bills. No route reads
// costs from it.
//
//   - Dropped: Lines given up because the queue was full.
//   - LastErrorAt: The latest failed write; null without one.
//   - Storage: memory keeps no cost log; the amounts of calls do not depend on it. One of file,
//     memory.
type PricingCostLog struct {
	Dropped     int64   `json:"dropped"`
	LastErrorAt *string `json:"last_error_at"`
	Storage     string  `json:"storage"`
	WriteErrors int64   `json:"write_errors"`
}

// PricingModel is an object of the management API.
//
//   - Accounts: The accounts that serve the model, in ascending order.
//   - ListPrice: The price behind list_cost_micros, in millionths of the ledger currency per
//     million tokens; null without one.
//   - ListPriceOrigin: Where a model_default list price is written, config for the
//     configuration file and store for the console; null when list_price_source is catalog or
//     null. One of config, store.
//   - ListPriceSource: model_default for a price written for all accounts, catalog for the
//     official catalog; null when list_price is null or the pricing plugin takes no settings.
//     One of model_default, catalog.
type PricingModel struct {
	Accounts        []PricingAccount `json:"accounts"`
	ListPrice       *Price           `json:"list_price"`
	ListPriceOrigin *string          `json:"list_price_origin"`
	ListPriceSource *string          `json:"list_price_source"`
	UpstreamModel   string           `json:"upstream_model"`
}

// PricingRate is an object of the management API.
//
//   - Rate: What one USD is worth in this currency, a plain decimal without an exponent or
//     trailing zeros.
//   - RateAt: As display_rate_at; null for config.
//   - RateSource: As display_rate_source, the live and builtin rates converted from the euro
//     reference rates of the European Central Bank. One of config, live, builtin.
type PricingRate struct {
	Currency   string  `json:"currency"`
	Rate       string  `json:"rate"`
	RateAt     *string `json:"rate_at"`
	RateSource string  `json:"rate_source"`
}

// ProjectMemberRequest is an object of the management API.
type ProjectMemberRequest struct {
	Project string `json:"project"`
	UserID  string `json:"user_id"`
}

// ProjectSettingsRequest is an object of the management API.
//
//   - Accounts: The accounts the project may use; null for every account.
//   - Deadline: A duration in the Go duration notation, none for explicitly no deadline, null
//     when not set.
//   - Models: The models the project may use; null for every model.
//   - Policy: null when not set.
type ProjectSettingsRequest struct {
	Accounts       []string `json:"accounts,omitzero"`
	Deadline       *string  `json:"deadline,omitzero"`
	MaxConcurrency *int64   `json:"max_concurrency,omitzero"`
	Models         []string `json:"models,omitzero"`
	Name           string   `json:"name"`
	Policy         *string  `json:"policy,omitzero"`
	QueueLimit     *int64   `json:"queue_limit,omitzero"`
	QueueWaitS     *int64   `json:"queue_wait_s,omitzero"`
}

// Quota is an object of the management API.
type Quota struct {
	Balances   []QuotaBalance `json:"balances,omitzero"`
	ObservedAt *string        `json:"observed_at"`
	Windows    []QuotaWindow  `json:"windows"`
}

// QuotaBalance is an object of the management API.
type QuotaBalance struct {
	Currency string `json:"currency"`
	Granted  string `json:"granted"`
	ToppedUp string `json:"topped_up"`
	Total    string `json:"total"`
}

// QuotaWindow is an object of the management API.
type QuotaWindow struct {
	Name        string   `json:"name"`
	ResetsAt    *string  `json:"resets_at"`
	SpanSeconds *float64 `json:"span_seconds"`
	UsedPercent float64  `json:"used_percent"`
}

// RefreshModels is an object of the management API.
//
//   - Result: One of succeeded, failed.
type RefreshModels struct {
	Account   string    `json:"account"`
	Discovery Discovery `json:"discovery"`
	Result    string    `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// Reload is an object of the management API.
type Reload struct {
	Results     []ReloadSource `json:"results"`
	WatchErrors []string       `json:"watch_errors"`

	Raw json.RawMessage `json:"-"`
}

// ReloadSource is an object of the management API.
//
//   - Reason: Null unless result is invalid. For an invalid account file it is `account file is
//     invalid`. For the configuration file it is one phrase of the closed list at the end of
//     this text, followed by ` (line N)` when the file has an offending line the phrase can
//     carry; N is a line number of the file, counted from 1 the way the YAML reader counts, so
//     that besides LF, CR LF and CR the characters NEL, LS and PS also end a line. Nothing the
//     file says, no path and no directory name ever appears in it; the file the reason belongs
//     to is the source field. A change of `listen`, `data_dir` or `admin` is `listen, data_dir
//     and admin changes require a restart`. The closed list is `no YAML document`, `more than
//     one YAML document`, `YAML syntax error` (no line), `unknown field` (line), `wrong value
//     type` (line), `duplicate key` (line), `plugin entry is empty` (line), `plugin config is
//     invalid`, `model list entry is empty`, `model table is invalid`, `policy table is
//     invalid`, `records is invalid` (line when the error names one), `events is invalid` (line
//     when the error names one), `projects is invalid` (line), `admin.trusted_proxies is
//     invalid` (line when the error names one), `admin.secret_env has been removed`,
//     `admin.state_dir is required`, `admin.state_dir is invalid`, `proxy is invalid`, `listen
//     is invalid`, `data_dir is required`, `data_dir is invalid`, `shutdown_wait is invalid`,
//     `project name is already used by a stored project`, `static key id is already used by a
//     stored key`, and, for an error none of them covers, `configuration file is invalid`.
//   - Result: One of applied, invalid, refused, skipped, failed.
type ReloadSource struct {
	Reason *string `json:"reason"`
	Result string  `json:"result"`
	Source string  `json:"source"`
}

// ResetBreaker is an object of the management API.
//
//   - Breaker: The breaker after the operation, as in the list of accounts; still open when
//     reset is true.
//   - Reset: True exactly when the breaker was open; the next call given to the account then
//     tries it. It does not say that the account has recovered.
type ResetBreaker struct {
	Account string  `json:"account"`
	Breaker Breaker `json:"breaker"`
	Reset   bool    `json:"reset"`

	Raw json.RawMessage `json:"-"`
}

// Restore is an object of the management API.
//
//   - Quota: The quota reading after a restoration, normalized at the instant the answer is
//     built: a window whose resets_at is not later than that instant has used_percent 0 and
//     resets_at null, the same rule as the quota of accounts at its snapshot_at. Null unless
//     result is restored.
//   - Result: One of restored, not_restored, discarded, uncertain, adapter_error, panic,
//     timeout.
type Restore struct {
	Account string `json:"account"`
	Quota   *Quota `json:"quota"`
	Result  string `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// RevokeMemberResult is an object of the management API.
//
//   - Result: One of revoked.
type RevokeMemberResult struct {
	Project string `json:"project"`
	Result  string `json:"result"`
	UserID  string `json:"user_id"`

	Raw json.RawMessage `json:"-"`
}

// RevokeMyTokenResult is an object of the management API.
//
//   - Result: One of revoked.
type RevokeMyTokenResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// SourceAccess Which shared accounts are allowed: an account is allowed when all is true, when
// it has one of the source tags, or when its ID is listed. A member left out of a request is
// false or empty; an answer gives all three.
//
//   - Accounts: Account IDs, compared byte for byte.
//   - All: true for every shared account; source_tags and accounts are then empty.
type SourceAccess struct {
	Accounts   []string `json:"accounts,omitzero"`
	All        *bool    `json:"all,omitzero"`
	SourceTags []string `json:"source_tags,omitzero"`
}

// StatsBucket The calls that ended in [from, to); to is from plus bucket_ms. The first and last
// bucket may reach beyond the window.
//
//   - CostMicros: The sum over the calls of the bucket, as in the object that carries the
//     bucket. A bucket has no counts; the counts of that object tell whether its sums are
//     complete.
//   - ListCostMicros: The same sum of list_cost_micros.
//   - Segments: The five result segments; their sum is the number of calls of the object that
//     carries them.
type StatsBucket struct {
	Calls          int64         `json:"calls"`
	CostMicros     *int64        `json:"cost_micros"`
	From           string        `json:"from"`
	ListCostMicros *int64        `json:"list_cost_micros"`
	Segments       StatsSegments `json:"segments"`
	To             string        `json:"to"`
}

// StatsCounts is an object of the management API.
type StatsCounts map[string]int64

// StatsGroup is an object of the management API.
//
//   - BlockedByCategory: Failed attempts of successful calls per failure category.
//   - BlockedCostMicros: The same sum of blocked_cost_micros, a part of failed_cost_micros; a
//     lower bound when unpriced_calls is above 0.
//   - CallHours: Hours the calls ran inside the window, summed over the calls.
//   - Codes: Calls per reason code; calls without a code are not counted.
//   - CostMicros: The sum of cost_micros over the calls, leaving out null. null when no call
//     has one, that is without calls, when none is priced and when all are exempt; 0 when every
//     call is no_usage. A lower bound when unpriced_calls is above 0, and without the calls
//     counted in cost_missing_calls. In a group by account, adapter or category only the
//     matching attempts count, so the account groups add up to the total; the cost of attempts
//     that were not retained goes to the groups of their account and adapter and to no category
//     group.
//   - CostMissingCalls: Calls that cost_missing=true finds, with usage but without a usable
//     cost record; no amount here includes them. null when pricing is not enabled.
//   - FailedCostMicros: The same sum of failed_cost_micros, a part of cost_micros; a lower
//     bound when unpriced_calls is above 0.
//   - Key: The value grouped by. null is the group of calls without a value, apart from the
//     real string none; project and declared_project name the missing value none instead. A
//     model is shown as the byte-wise smallest spelling in the group.
//   - LastCallAt: The end of the latest call of the object; null without calls.
//   - ListCostMicros: The same sum of list_cost_micros; a lower bound when list_unpriced_calls
//     is above 0.
//   - ListUnpricedCalls: Calls that list_unpriced=true finds; null when pricing is not enabled.
//   - Outcomes: Calls per outcome; an outcome nobody had is absent.
//   - Segments: The five result segments; their sum is the number of calls of the object that
//     carries them.
//   - UnpricedCalls: Calls that pricing_status=unpriced finds; null when pricing is not
//     enabled. In a group by account, adapter or category a call counts by its matching
//     attempts only, so the filter together with the group finds every counted call and
//     possibly more; elsewhere the numbers are equal. The same holds for the next two counts.
//   - Waits: Absent stages did not wait. The key is absent from adapter and category groups,
//     because a wait names no adapter and no failure category; the total and every other group
//     carry it, {} when nothing waited.
//   - WaitsPartial: True when some waits of the object were not kept, so median_ms and p95_ms
//     rest on fewer samples than count. With while_full it is instead true in the cases the
//     while_full parameter describes; count and the quantiles then cover the same samples.
type StatsGroup struct {
	Attempts          int64                      `json:"attempts"`
	BlockedByCategory StatsCounts                `json:"blocked_by_category"`
	BlockedCostMicros *int64                     `json:"blocked_cost_micros"`
	BlockedFailures   int64                      `json:"blocked_failures"`
	Buckets           []StatsBucket              `json:"buckets"`
	CallHours         float64                    `json:"call_hours"`
	Calls             int64                      `json:"calls"`
	Codes             StatsCounts                `json:"codes"`
	CostMicros        *int64                     `json:"cost_micros"`
	CostMissingCalls  *int64                     `json:"cost_missing_calls"`
	FailedAttempts    int64                      `json:"failed_attempts"`
	FailedCostMicros  *int64                     `json:"failed_cost_micros"`
	Key               *string                    `json:"key"`
	LastCallAt        *string                    `json:"last_call_at"`
	ListCostMicros    *int64                     `json:"list_cost_micros"`
	ListUnpricedCalls *int64                     `json:"list_unpriced_calls"`
	Outcomes          StatsCounts                `json:"outcomes"`
	QueuedCalls       int64                      `json:"queued_calls"`
	Segments          StatsSegments              `json:"segments"`
	Sessions          int64                      `json:"sessions"`
	SwitchedCalls     int64                      `json:"switched_calls"`
	Switches          int64                      `json:"switches"`
	UnpricedCalls     *int64                     `json:"unpriced_calls"`
	Usage             map[string]StatsUsageValue `json:"usage"`
	WaitedCalls       int64                      `json:"waited_calls"`
	Waits             StatsWaits                 `json:"waits,omitzero"`
	WaitsPartial      bool                       `json:"waits_partial"`
}

// StatsSegments The five result segments; their sum is the number of calls of the object that
// carries them.
type StatsSegments struct {
	FirstTry     int64 `json:"first_try"`
	NotRecovered int64 `json:"not_recovered"`
	Other        int64 `json:"other"`
	Recovered    int64 `json:"recovered"`
	Undetermined int64 `json:"undetermined"`
}

// StatsTotal is an object of the management API.
//
//   - BlockedByCategory: Failed attempts of successful calls per failure category.
//   - BlockedCostMicros: The same sum of blocked_cost_micros, a part of failed_cost_micros; a
//     lower bound when unpriced_calls is above 0.
//   - CallHours: Hours the calls ran inside the window, summed over the calls.
//   - Codes: Calls per reason code; calls without a code are not counted.
//   - CostMicros: The sum of cost_micros over the calls, leaving out null. null when no call
//     has one, that is without calls, when none is priced and when all are exempt; 0 when every
//     call is no_usage. A lower bound when unpriced_calls is above 0, and without the calls
//     counted in cost_missing_calls. In a group by account, adapter or category only the
//     matching attempts count, so the account groups add up to the total; the cost of attempts
//     that were not retained goes to the groups of their account and adapter and to no category
//     group.
//   - CostMissingCalls: Calls that cost_missing=true finds, with usage but without a usable
//     cost record; no amount here includes them. null when pricing is not enabled.
//   - FailedCostMicros: The same sum of failed_cost_micros, a part of cost_micros; a lower
//     bound when unpriced_calls is above 0.
//   - LastCallAt: The end of the latest call of the object; null without calls.
//   - ListCostMicros: The same sum of list_cost_micros; a lower bound when list_unpriced_calls
//     is above 0.
//   - ListUnpricedCalls: Calls that list_unpriced=true finds; null when pricing is not enabled.
//   - Outcomes: Calls per outcome; an outcome nobody had is absent.
//   - Segments: The five result segments; their sum is the number of calls of the object that
//     carries them.
//   - UnpricedCalls: Calls that pricing_status=unpriced finds; null when pricing is not
//     enabled. In a group by account, adapter or category a call counts by its matching
//     attempts only, so the filter together with the group finds every counted call and
//     possibly more; elsewhere the numbers are equal. The same holds for the next two counts.
//   - Waits: Absent stages did not wait. The key is absent from adapter and category groups,
//     because a wait names no adapter and no failure category; the total and every other group
//     carry it, {} when nothing waited.
//   - WaitsPartial: True when some waits of the object were not kept, so median_ms and p95_ms
//     rest on fewer samples than count. With while_full it is instead true in the cases the
//     while_full parameter describes; count and the quantiles then cover the same samples.
type StatsTotal struct {
	Attempts          int64                      `json:"attempts"`
	BlockedByCategory StatsCounts                `json:"blocked_by_category"`
	BlockedCostMicros *int64                     `json:"blocked_cost_micros"`
	BlockedFailures   int64                      `json:"blocked_failures"`
	CallHours         float64                    `json:"call_hours"`
	Calls             int64                      `json:"calls"`
	Codes             StatsCounts                `json:"codes"`
	CostMicros        *int64                     `json:"cost_micros"`
	CostMissingCalls  *int64                     `json:"cost_missing_calls"`
	FailedAttempts    int64                      `json:"failed_attempts"`
	FailedCostMicros  *int64                     `json:"failed_cost_micros"`
	LastCallAt        *string                    `json:"last_call_at"`
	ListCostMicros    *int64                     `json:"list_cost_micros"`
	ListUnpricedCalls *int64                     `json:"list_unpriced_calls"`
	Outcomes          StatsCounts                `json:"outcomes"`
	QueuedCalls       int64                      `json:"queued_calls"`
	Segments          StatsSegments              `json:"segments"`
	Sessions          int64                      `json:"sessions"`
	SwitchedCalls     int64                      `json:"switched_calls"`
	Switches          int64                      `json:"switches"`
	UnpricedCalls     *int64                     `json:"unpriced_calls"`
	Usage             map[string]StatsUsageValue `json:"usage"`
	WaitedCalls       int64                      `json:"waited_calls"`
	Waits             StatsWaits                 `json:"waits"`
	WaitsPartial      bool                       `json:"waits_partial"`
}

// StatsUsageValue value is the sum over the calls of the group. unit is the unit that the call
// kind of each call contributing to this measure declares for the measure name, as the call
// list does; null when a contributing call kind no longer declares it or the contributing call
// kinds disagree. source is estimated if any addend is estimated, otherwise measured if any is
// measured, otherwise unavailable.
//
//   - Source: One of measured, estimated, unavailable.
type StatsUsageValue struct {
	Source string  `json:"source"`
	Unit   *string `json:"unit"`
	Value  float64 `json:"value"`
}

// StatsWait count, total_ms and max_ms cover every wait of the stage, kept or summarised.
// median_ms and p95_ms come from the kept waits only and are null when none of them was kept.
type StatsWait struct {
	Count    int64  `json:"count"`
	MaxMs    int64  `json:"max_ms"`
	MedianMs *int64 `json:"median_ms"`
	P95Ms    *int64 `json:"p95_ms"`
	TotalMs  int64  `json:"total_ms"`
}

// StatsWaits Waits per stage; a stage nothing waited in is absent.
type StatsWaits map[string]StatsWait

// Status is an object of the management API.
//
//   - Accounts: Counts from the same projection as the accounts route at snapshot_at: total is
//     the number of accounts that are not templates, callable how many of them are callable,
//     needs_person the ids of those whose needs_person is true, in ascending order.
//   - InFlight: Calls that have started and not ended and are not queued: those whose phase is
//     waiting (between rounds, waiting for a quota to be restored, or paused while a
//     continuation is pending) and those whose phase is attempting (a call in no wait stage,
//     including the time before the first attempt and between attempts). The detail behind this
//     number is GET /admin/v1/calls?segment=running without any other filter: the rows whose
//     phase is waiting or attempting, read across all pages (each page is a separate read, so
//     rows can repeat or be missed between pages while calls change; the total is the count
//     before paging). At one instant and for one set of registrations, in_flight plus queued
//     equals the total of that list before paging, and the total of the same request with
//     phase=in_flight equals in_flight. The two requests are separate reads: calls may end,
//     start or change phase between them, so a difference across them is not a counting error.
//     Counted by call stage, not by the admission figures of accounts (accounts[].admission);
//     the two are not added or compared.
//   - LastReload: The result of the latest reload request, that is the latest POST
//     /admin/v1/reload, and the instant its catch-up finished; not the latest catch-up.
//     Catch-ups that account writes trigger and the automatic ones at start, on event overflow
//     and on a lost directory do not change it. A request that timed out still updates it when
//     its catch-up finishes. Null when no reload request has run. The instant is a record time
//     with exactly three fractional digits.
//   - ModelsWithoutCallable: Models that no callable account serves now, in the spelling that
//     the model list uses, in ascending order. The set differs from the model list: it includes
//     models of accounts that cannot be reached by the chat protocol or are not callable, and
//     it is not narrowed by caller; the two are not compared item by item.
//   - ProcessStart: The identity of this process run, the same value as the process_start of
//     the call records it writes. It is not the start of a call.
//   - Queued: Calls that have started and not ended and are waiting for an admission slot, a
//     request-rate reservation or a slot under the concurrency limit of their project, that is,
//     the calls whose phase is queued. The detail behind this number is the rows of GET
//     /admin/v1/calls?segment=running without any other filter whose phase is queued, read
//     across all pages. At one instant and for one set of registrations the number of those
//     rows equals queued, the total of the same request with phase=queued equals queued, and
//     queued plus in_flight equals the total before paging. The two requests are separate
//     reads, so a difference across them is not a counting error. Counted by call stage, not by
//     account admission (accounts[].admission); the two are not added or compared.
//   - RunningProjects: The non-empty project labels of the callers that have a call in flight
//     now in any phase, each once, in ascending UTF-8 byte order; calls whose caller has no
//     project add nothing. The detail behind this list is rows[].project of GET
//     /admin/v1/calls?segment=running without any other filter, read across all pages: at one
//     instant and for one set of registrations the distinct non-empty values, sorted, are this
//     list. The two requests are separate reads, so a difference across them is not a counting
//     error.
//   - SnapshotAt: The instant of this read, taken once per request. The call counts, the
//     account counts and models_without_callable are all evaluated at it.
//   - Version: The binary version, as printed by godwit version.
type Status struct {
	Accounts              StatusAccounts `json:"accounts"`
	InFlight              int64          `json:"in_flight"`
	LastReload            *LastReload    `json:"last_reload"`
	ModelsWithoutCallable []string       `json:"models_without_callable"`
	ProcessStart          string         `json:"process_start"`
	Queued                int64          `json:"queued"`
	RunningProjects       []string       `json:"running_projects"`
	SnapshotAt            string         `json:"snapshot_at"`
	Version               string         `json:"version"`

	Raw json.RawMessage `json:"-"`
}

// StatusAccounts Counts from the same projection as the accounts route at snapshot_at: total is
// the number of accounts that are not templates, callable how many of them are callable,
// needs_person the ids of those whose needs_person is true, in ascending order.
type StatusAccounts struct {
	Callable    int64    `json:"callable"`
	NeedsPerson []string `json:"needs_person"`
	Total       int64    `json:"total"`
}

// TeamGroup is an object of the management API.
//
//   - Members: In ascending order of user ID.
//   - ModelAccess: Which models are allowed. A member left out of a request is false or empty;
//     an answer gives both.
//   - SourceAccess: Which shared accounts are allowed: an account is allowed when all is true,
//     when it has one of the source tags, or when its ID is listed. A member left out of a
//     request is false or empty; an answer gives all three.
type TeamGroup struct {
	CreatedAt    string            `json:"created_at"`
	Description  string            `json:"description"`
	Members      []TeamGroupMember `json:"members"`
	ModelAccess  ModelAccess       `json:"model_access"`
	Name         string            `json:"name"`
	SourceAccess SourceAccess      `json:"source_access"`
	UpdatedAt    string            `json:"updated_at"`

	Raw json.RawMessage `json:"-"`
}

// TeamGroupMember is an object of the management API.
type TeamGroupMember struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
}

// TeamGroups is an object of the management API.
type TeamGroups struct {
	Groups []TeamGroup `json:"groups"`

	Raw json.RawMessage `json:"-"`
}

// TeamKey is an object of the management API.
//
//   - AllowedCIDRs: IP addresses or CIDR ranges a caller may come from; empty for every
//     address. They are matched against the direct TCP peer, which is the proxy when the
//     gateway is behind a reverse proxy.
//   - ArchivedAt: When the key was disabled; null for an active key.
//   - BoundProject: The one project every call of the key uses; not together with projects or
//     no_project. null when not bound.
//   - ModelAccess: null when the key does not narrow the models of its owner.
//   - NoProject: What happens to a call that names no project: allow counts it without a
//     project, reject refuses it, personal counts it in the personal project of the owner. null
//     for a bound key; a new key without a value gets reject. One of allow, reject, personal.
//   - Origin: One of store.
//   - ParentID: The key this one was derived from; null for a top-level key.
//   - Prefix: The first characters of the key.
//   - Projects: The projects a call may name.
//   - SourceAccess: null when the key does not narrow the sources of its owner.
//   - Status: One of active, disabled, expired.
type TeamKey struct {
	AllowedCIDRs  []string      `json:"allowed_cidrs"`
	ArchivedAt    *string       `json:"archived_at"`
	BoundProject  *string       `json:"bound_project"`
	CreatedAt     string        `json:"created_at"`
	ExpiresAt     *string       `json:"expires_at"`
	ID            string        `json:"id"`
	ModelAccess   *ModelAccess  `json:"model_access"`
	Name          string        `json:"name"`
	NoProject     *string       `json:"no_project"`
	Origin        string        `json:"origin"`
	OwnerID       string        `json:"owner_id"`
	OwnerUsername string        `json:"owner_username"`
	ParentID      *string       `json:"parent_id"`
	Prefix        string        `json:"prefix"`
	Projects      []string      `json:"projects"`
	SourceAccess  *SourceAccess `json:"source_access"`
	Status        string        `json:"status"`
	UpdatedAt     string        `json:"updated_at"`

	Raw json.RawMessage `json:"-"`
}

// TeamKeys is an object of the management API.
type TeamKeys struct {
	Keys []TeamKey `json:"keys"`

	Raw json.RawMessage `json:"-"`
}

// TeamProject is an object of the management API.
//
//   - Accounts: The accounts the project may use; null for every account.
//   - CreatedAt: null for a project of the configuration file.
//   - Deadline: A duration in the Go duration notation, none for explicitly no deadline, null
//     when not set.
//   - Members: The users granted this shared project; empty for a personal project.
//   - Models: The models the project may use; null for every model.
//   - Origin: config for a project of the configuration file, which is read-only here; store
//     for a stored one. One of config, store.
//   - Policy: null when not set.
//   - UpdatedAt: null for a project of the configuration file.
type TeamProject struct {
	Accounts       []string            `json:"accounts" nullable:"true"`
	CreatedAt      *string             `json:"created_at"`
	Deadline       *string             `json:"deadline"`
	IsPersonal     bool                `json:"is_personal"`
	MaxConcurrency *int64              `json:"max_concurrency"`
	Members        []TeamProjectMember `json:"members"`
	Models         []string            `json:"models" nullable:"true"`
	Name           string              `json:"name"`
	Origin         string              `json:"origin"`
	Policy         *string             `json:"policy"`
	QueueLimit     *int64              `json:"queue_limit"`
	QueueWaitS     *int64              `json:"queue_wait_s"`
	UpdatedAt      *string             `json:"updated_at"`

	Raw json.RawMessage `json:"-"`
}

// TeamProjectMember is an object of the management API.
type TeamProjectMember struct {
	GrantedAt *string `json:"granted_at"`
	UserID    string  `json:"user_id"`
	Username  string  `json:"username"`
}

// TeamProjects is an object of the management API.
type TeamProjects struct {
	Projects []TeamProject `json:"projects"`

	Raw json.RawMessage `json:"-"`
}

// TeamUser is an object of the management API.
//
//   - ExtraModels: Models granted on top of the groups; null when not set. Only for members.
//   - ExtraSources: Sources granted on top of the groups; null when not set. Only for members.
//   - Groups: Names of the groups of the user, in ascending order.
//   - Projects: Names of the shared projects the user is a member of, in ascending order; the
//     personal project is not listed.
//   - RestrictModels: Limit on the models; null when not set.
//   - RestrictSources: Limit on the sources the groups and extra_sources grant; null when not
//     set.
//   - Role: One of admin, member.
//   - Status: One of active, disabled.
type TeamUser struct {
	CreatedAt          string        `json:"created_at"`
	ExtraModels        *ModelAccess  `json:"extra_models"`
	ExtraSources       *SourceAccess `json:"extra_sources"`
	Groups             []string      `json:"groups"`
	ID                 string        `json:"id"`
	MustChangePassword bool          `json:"must_change_password"`
	Projects           []string      `json:"projects"`
	RestrictModels     *ModelAccess  `json:"restrict_models"`
	RestrictSources    *SourceAccess `json:"restrict_sources"`
	Role               string        `json:"role"`
	Status             string        `json:"status"`
	UpdatedAt          string        `json:"updated_at"`
	Username           string        `json:"username"`

	Raw json.RawMessage `json:"-"`
}

// TeamUsers is an object of the management API.
type TeamUsers struct {
	Users []TeamUser `json:"users"`

	Raw json.RawMessage `json:"-"`
}

// TokenWeights What one token of each kind is worth in standard tokens, as plain decimals
// without an exponent or trailing zeros. The quantities of an attempt are rounded to whole
// tokens, multiplied by their weights and added up, and the sum is rounded once, half away from
// zero. New weights apply to attempts that end after they came into force; earlier counts stay.
//
//   - CacheRead: The weight of cache_read_tokens.
//   - CacheWrite: The weight of cache_write_tokens without the part in cache_write_1h_tokens.
//   - CacheWrite1H: The weight of cache_write_1h_tokens, of which at most cache_write_tokens
//     count.
//   - Input: The weight of input_tokens.
//   - Output: The weight of output_tokens.
type TokenWeights struct {
	CacheRead    string `json:"cache_read"`
	CacheWrite   string `json:"cache_write"`
	CacheWrite1H string `json:"cache_write_1h"`
	Input        string `json:"input"`
	Output       string `json:"output"`
}

// UnpricedModel is an object of the management API.
//
//   - Model: The model name callers use.
//   - UpstreamModels: Only the names without a list price, ascending; a price in the
//     configuration file is written under this name.
type UnpricedModel struct {
	Model          string   `json:"model"`
	UpstreamModels []string `json:"upstream_models"`
}

// UpdateAccountRequest is an object of the management API.
//
//   - Patch: A merge patch over the stored account file. Setting first_event_wait or
//     event_gap_wait (whole seconds from 1 to 3600) changes that stream watchdog wait; null
//     removes the written value so the call kind default applies again. An invalid value is
//     refused with 400 invalid_account and message "first_event_wait: invalid" or
//     "event_gap_wait: invalid". source_tags replaces the whole list and null removes it; the
//     rules and messages are those of accounts/create.
type UpdateAccountRequest struct {
	Account string         `json:"account"`
	Patch   map[string]any `json:"patch"`
}

// UpdateGroupRequest is an object of the management API.
//
//   - Members: User IDs.
//   - ModelAccess: Which models are allowed. A member left out of a request is false or empty;
//     an answer gives both.
//   - SourceAccess: Which shared accounts are allowed: an account is allowed when all is true,
//     when it has one of the source tags, or when its ID is listed. A member left out of a
//     request is false or empty; an answer gives all three.
type UpdateGroupRequest struct {
	Description  *string       `json:"description,omitzero"`
	Members      []string      `json:"members,omitzero"`
	ModelAccess  *ModelAccess  `json:"model_access,omitzero"`
	Name         string        `json:"name"`
	NewName      *string       `json:"new_name,omitzero"`
	SourceAccess *SourceAccess `json:"source_access,omitzero"`
}

// UpdateProjectRequest is an object of the management API.
//
//   - Accounts: The accounts the project may use; null for every account.
//   - Deadline: A duration in the Go duration notation, none for explicitly no deadline, null
//     when not set.
//   - Models: The models the project may use; null for every model.
//   - Policy: null when not set.
type UpdateProjectRequest struct {
	Accounts       Optional[[]string] `json:"accounts,omitzero"`
	Deadline       Optional[string]   `json:"deadline,omitzero"`
	MaxConcurrency Optional[int64]    `json:"max_concurrency,omitzero"`
	Models         Optional[[]string] `json:"models,omitzero"`
	Name           string             `json:"name"`
	Policy         Optional[string]   `json:"policy,omitzero"`
	QueueLimit     Optional[int64]    `json:"queue_limit,omitzero"`
	QueueWaitS     Optional[int64]    `json:"queue_wait_s,omitzero"`
}

// UsageValue unit is looked up by call_kind among the measures declared by the plugins in force
// at answer time, null when none matches.
//
//   - Source: One of measured, estimated, unavailable.
type UsageValue struct {
	Source string  `json:"source"`
	Unit   *string `json:"unit"`
	Value  float64 `json:"value"`
}

// UserAccessRequest is an object of the management API.
type UserAccessRequest struct {
	ExtraModels     Optional[ModelAccess]  `json:"extra_models,omitzero"`
	ExtraSources    Optional[SourceAccess] `json:"extra_sources,omitzero"`
	ID              string                 `json:"id"`
	RestrictModels  Optional[ModelAccess]  `json:"restrict_models,omitzero"`
	RestrictSources Optional[SourceAccess] `json:"restrict_sources,omitzero"`
}

// WriteResult is an object of the management API.
//
//   - Result: One of applied.
type WriteResult struct {
	Account string `json:"account"`
	Reload  Reload `json:"reload"`
	Result  string `json:"result"`

	Raw json.RawMessage `json:"-"`
}

// CallsParams defines parameters for Calls.
//
//   - Period: today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over
//     start_time and end_time. Default window 7d.
//   - StartTime: RFC 3339 instant with a date, a time with two-digit fields, zero to nine
//     fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even
//     when period is given, and a start later than the answer instant is rejected.
//   - EndTime: RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it
//     must lie after the default window start of seven days before the answer instant. It is
//     validated even when period is given.
//   - CallID: Digits only, at most 32; no process start instant.
//   - Project: A project name, or none for calls without a project.
//   - DeclaredProject: The project a refused call declared, or none.
//   - PolicySource: One of header, model, standard, project.
//   - DeadlineSource: One of header, policy, kind, project.
//   - Model: Compared by model key, case-insensitively.
//   - CandidateModel: Matches a candidate model of any attempt.
//   - Account: Matches an attempt account; for calls in flight also the account currently in
//     use or the last failed one.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Reason: One of retry_exhausted, no_sources.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - Mark: One of pushback, unreached, skip_adapter, empty_reply, refused.
//   - Admission: One of immediate, queued, rpm, none.
//   - SkipReason: One of cooling, model_cooling, credential_locked, breaker_open,
//     breaker_probing, adapter_skipped, adapter_missing, adapter_failed, translator_missing,
//     queue_full, queue_wait, rpm, removed, unusable, breaker_gate.
//   - Segment: running selects the calls in flight, ignores the time window and rejects every
//     time parameter. One of first_try, recovered, not_recovered, other, undetermined, running.
//   - Phase: Only with segment=running; in_flight is waiting or attempting. One of queued,
//     waiting, attempting, in_flight.
//   - Status: The status returned to the caller.
//   - UpstreamStatus: The upstream status of an attempt; attempt filters must hold on the same
//     attempt.
//   - Queued: queued_ms greater than 0.
//   - Waited: waited_ms greater than 0.
//   - Failed: failed_attempts greater than 0.
//   - Switched: switches greater than 0.
//   - CodeMissing: true matches calls without a code; not with code.
//   - PricingStatus: Finished calls with this pricing_status. One of priced, unpriced,
//     no_usage, exempt.
//   - CostMissing: true matches finished calls with usage but without a usable cost record,
//     false every other finished call.
//   - ListUnpriced: Matches calls whose list_unpriced equals the value; a call whose
//     list_unpriced is null matches neither value.
//   - Event: An event ID from GET /admin/v1/events selects the calls that belong to that event;
//     none selects the calls that belong to no event. A well-formed ID that matches no event
//     gives an empty list. Calls whose events cannot be determined never match. Not none
//     together with event_impact.
//   - EventImpact: Selects the calls with this impact in an event; together with event, in that
//     same event. moved and still_waiting describe calls in flight and need segment=running to
//     match. One of absorbed, waited, unsaved, other, moved, still_waiting.
//   - Measure: The measure to sort by; only with sort_by=usage.
//   - SortBy: Default start. For segment=running only start, duration, attempts, project and
//     model. cost sorts by cost_micros and list_cost by list_cost_micros. null comes last in
//     both orders, a lower bound compares by its value, and equal values are ordered by
//     process_start and id in the same direction. One of start, end, duration, attempts,
//     status, project, model, usage, cost, list_cost.
//   - Order: Default desc. One of asc, desc.
//   - Limit: Default 100.
type CallsParams struct {
	Period          *string `json:"period,omitzero"`
	StartTime       *string `json:"start_time,omitzero"`
	EndTime         *string `json:"end_time,omitzero"`
	CallID          *string `json:"call_id,omitzero"`
	Project         *string `json:"project,omitzero"`
	DeclaredProject *string `json:"declared_project,omitzero"`
	KeyID           *string `json:"key_id,omitzero"`
	Session         *string `json:"session,omitzero"`
	CallKind        *string `json:"call_kind,omitzero"`
	Protocol        *string `json:"protocol,omitzero"`
	Ingress         *string `json:"ingress,omitzero"`
	Policy          *string `json:"policy,omitzero"`
	PolicySource    *string `json:"policy_source,omitzero"`
	DeadlineSource  *string `json:"deadline_source,omitzero"`
	Model           *string `json:"model,omitzero"`
	CandidateModel  *string `json:"candidate_model,omitzero"`
	Account         *string `json:"account,omitzero"`
	Adapter         *string `json:"adapter,omitzero"`
	Outcome         *string `json:"outcome,omitzero"`
	Reason          *string `json:"reason,omitzero"`
	Code            *string `json:"code,omitzero"`
	Stop            *string `json:"stop,omitzero"`
	Category        *string `json:"category,omitzero"`
	Mark            *string `json:"mark,omitzero"`
	Admission       *string `json:"admission,omitzero"`
	SkipReason      *string `json:"skip_reason,omitzero"`
	Segment         *string `json:"segment,omitzero"`
	Phase           *string `json:"phase,omitzero"`
	Status          *int64  `json:"status,omitzero"`
	UpstreamStatus  *int64  `json:"upstream_status,omitzero"`
	Stream          *bool   `json:"stream,omitzero"`
	CacheHit        *bool   `json:"cache_hit,omitzero"`
	DirectKey       *bool   `json:"direct_key,omitzero"`
	Queued          *bool   `json:"queued,omitzero"`
	Waited          *bool   `json:"waited,omitzero"`
	Failed          *bool   `json:"failed,omitzero"`
	Switched        *bool   `json:"switched,omitzero"`
	CodeMissing     *bool   `json:"code_missing,omitzero"`
	PricingStatus   *string `json:"pricing_status,omitzero"`
	CostMissing     *bool   `json:"cost_missing,omitzero"`
	ListUnpriced    *bool   `json:"list_unpriced,omitzero"`
	Event           *string `json:"event,omitzero"`
	EventImpact     *string `json:"event_impact,omitzero"`
	Measure         *string `json:"measure,omitzero"`
	SortBy          *string `json:"sort_by,omitzero"`
	Order           *string `json:"order,omitzero"`
	Offset          *int64  `json:"offset,omitzero"`
	Limit           *int64  `json:"limit,omitzero"`
}

// CallsStatsParams defines parameters for CallsStats.
//
//   - Period: today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over
//     start_time and end_time. Default window 7d.
//   - StartTime: RFC 3339 instant with a date, a time with two-digit fields, zero to nine
//     fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even
//     when period is given, and a start later than the answer instant is rejected.
//   - EndTime: RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it
//     must lie after the default window start of seven days before the answer instant. It is
//     validated even when period is given.
//   - CallID: Digits only, at most 32; no process start instant.
//   - Project: A project name, or none for calls without a project.
//   - DeclaredProject: The project a refused call declared, or none.
//   - PolicySource: One of header, model, standard, project.
//   - DeadlineSource: One of header, policy, kind, project.
//   - Model: Compared by model key, case-insensitively.
//   - CandidateModel: Matches a candidate model of any attempt.
//   - Account: Matches an attempt account.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Reason: One of retry_exhausted, no_sources.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - Mark: One of pushback, unreached, skip_adapter, empty_reply, refused.
//   - Admission: One of immediate, queued, rpm, none.
//   - SkipReason: One of cooling, model_cooling, credential_locked, breaker_open,
//     breaker_probing, adapter_skipped, adapter_missing, adapter_failed, translator_missing,
//     queue_full, queue_wait, rpm, removed, unusable, breaker_gate.
//   - Segment: Only finished calls; segment=running and phase are rejected by this route. One
//     of first_try, recovered, not_recovered, other, undetermined.
//   - Status: The status returned to the caller.
//   - UpstreamStatus: The upstream status of an attempt; attempt filters must hold on the same
//     attempt.
//   - Queued: queued_ms greater than 0.
//   - Waited: waited_ms greater than 0.
//   - Failed: failed_attempts greater than 0.
//   - Switched: switches greater than 0.
//   - CodeMissing: true matches calls without a code; not with code.
//   - PricingStatus: Finished calls with this pricing_status. One of priced, unpriced,
//     no_usage, exempt.
//   - CostMissing: true matches finished calls with usage but without a usable cost record,
//     false every other finished call.
//   - ListUnpriced: Matches calls whose list_unpriced equals the value; a call whose
//     list_unpriced is null matches neither value.
//   - Event: An event ID from GET /admin/v1/events selects the calls that belong to that event;
//     none selects the calls that belong to no event. A well-formed ID that matches no event
//     gives an empty list. Calls whose events cannot be determined never match. Not none
//     together with event_impact.
//   - EventImpact: Selects the calls with this impact in an event; together with event, in that
//     same event. moved and still_waiting describe calls in flight and match no finished call.
//     One of absorbed, waited, unsaved, other, moved, still_waiting.
//   - Dimension: Groups the answer; without it the answer has no groups. A call with attempts
//     on several accounts, adapters or failure categories is counted in each of them. One of
//     project, declared_project, model, key_id, policy, policy_source, outcome, code, account,
//     adapter, category.
//   - WhileFull: A project name, compared byte for byte; none is rejected. Answers how long the
//     calls of other projects (and calls naming no project) waited in account admission while
//     this project was at its concurrency limit. Keeps the calls not of this project that have
//     a kept admission or rpm wait that began while it was full, and counts only those waits,
//     without wait buckets, so count, total_ms and max_ms cover the same samples as the
//     quantiles. waits_partial is true when a call not of this project, before narrowing, has
//     omitted waits, wait buckets, or a kept admission or rpm wait whose list of full projects
//     was cut short without this project; an account group looks only at its own waits and
//     buckets. With no sample, calls is 0, waits is {}, last_call_at is null and buckets is [].
//     Not accepted by GET /admin/v1/calls.
type CallsStatsParams struct {
	Period          *string `json:"period,omitzero"`
	StartTime       *string `json:"start_time,omitzero"`
	EndTime         *string `json:"end_time,omitzero"`
	CallID          *string `json:"call_id,omitzero"`
	Project         *string `json:"project,omitzero"`
	DeclaredProject *string `json:"declared_project,omitzero"`
	KeyID           *string `json:"key_id,omitzero"`
	Session         *string `json:"session,omitzero"`
	CallKind        *string `json:"call_kind,omitzero"`
	Protocol        *string `json:"protocol,omitzero"`
	Ingress         *string `json:"ingress,omitzero"`
	Policy          *string `json:"policy,omitzero"`
	PolicySource    *string `json:"policy_source,omitzero"`
	DeadlineSource  *string `json:"deadline_source,omitzero"`
	Model           *string `json:"model,omitzero"`
	CandidateModel  *string `json:"candidate_model,omitzero"`
	Account         *string `json:"account,omitzero"`
	Adapter         *string `json:"adapter,omitzero"`
	Outcome         *string `json:"outcome,omitzero"`
	Reason          *string `json:"reason,omitzero"`
	Code            *string `json:"code,omitzero"`
	Stop            *string `json:"stop,omitzero"`
	Category        *string `json:"category,omitzero"`
	Mark            *string `json:"mark,omitzero"`
	Admission       *string `json:"admission,omitzero"`
	SkipReason      *string `json:"skip_reason,omitzero"`
	Segment         *string `json:"segment,omitzero"`
	Status          *int64  `json:"status,omitzero"`
	UpstreamStatus  *int64  `json:"upstream_status,omitzero"`
	Stream          *bool   `json:"stream,omitzero"`
	CacheHit        *bool   `json:"cache_hit,omitzero"`
	DirectKey       *bool   `json:"direct_key,omitzero"`
	Queued          *bool   `json:"queued,omitzero"`
	Waited          *bool   `json:"waited,omitzero"`
	Failed          *bool   `json:"failed,omitzero"`
	Switched        *bool   `json:"switched,omitzero"`
	CodeMissing     *bool   `json:"code_missing,omitzero"`
	PricingStatus   *string `json:"pricing_status,omitzero"`
	CostMissing     *bool   `json:"cost_missing,omitzero"`
	ListUnpriced    *bool   `json:"list_unpriced,omitzero"`
	Event           *string `json:"event,omitzero"`
	EventImpact     *string `json:"event_impact,omitzero"`
	Dimension       *string `json:"dimension,omitzero"`
	WhileFull       *string `json:"while_full,omitzero"`
}

// EventsParams defines parameters for Events.
//
//   - Account: Only events that involve this account.
//   - Model: Only events that involve this model; the comparison ignores case.
//   - Project: A project name, or none for events that affected calls without a project.
//   - Ongoing: true for events in progress, false for finished ones.
//   - Kind: One value of comma-separated event kinds, at most five items, each one of
//     quota_exhausted, rate_limited, upstream_down, credential_locked and slow_first_token.
//     Empty items and spaces are rejected.
//   - Period: today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over
//     start_time and end_time. Default window 7d.
//   - StartTime: RFC 3339 instant with a date, a time with two-digit fields, zero to nine
//     fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even
//     when period is given, and a start later than the answer instant is rejected.
//   - EndTime: RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it
//     must lie after the default window start of seven days before the answer instant. It is
//     validated even when period is given.
//   - SortBy: Default start. An event in progress sorts as ending at the answer instant. One of
//     start, end.
//   - Order: Default desc. One of asc, desc.
//   - Limit: Default 100.
type EventsParams struct {
	Account   *string `json:"account,omitzero"`
	Model     *string `json:"model,omitzero"`
	Project   *string `json:"project,omitzero"`
	Ongoing   *bool   `json:"ongoing,omitzero"`
	Kind      *string `json:"kind,omitzero"`
	Period    *string `json:"period,omitzero"`
	StartTime *string `json:"start_time,omitzero"`
	EndTime   *string `json:"end_time,omitzero"`
	SortBy    *string `json:"sort_by,omitzero"`
	Order     *string `json:"order,omitzero"`
	Offset    *int64  `json:"offset,omitzero"`
	Limit     *int64  `json:"limit,omitzero"`
}

// TeamKeysParams defines parameters for TeamKeys.
//
//   - Owner: A user ID; only the keys of this user. An unknown ID gives an empty list.
//   - IncludeArchived: true also lists disabled keys. Default false.
type TeamKeysParams struct {
	Owner           *string `json:"owner,omitzero"`
	IncludeArchived *bool   `json:"include_archived,omitzero"`
}

// MyCallsParams defines parameters for MyCalls.
//
//   - Period: today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over
//     start_time and end_time. Default window 7d.
//   - StartTime: RFC 3339 instant with a date, a time with two-digit fields, zero to nine
//     fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even
//     when period is given, and a start later than the answer instant is rejected.
//   - EndTime: RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it
//     must lie after the default window start of seven days before the answer instant. It is
//     validated even when period is given.
//   - CallID: Digits only, at most 32; no process start instant.
//   - Project: none for calls without a project, a project of the current user, or a former one
//     named by a call of the current user.
//   - DeclaredProject: The project a refused call declared, or none.
//   - KeyID: A key of the current user, active or archived.
//   - PolicySource: One of header, model, standard, project.
//   - DeadlineSource: One of header, policy, kind, project.
//   - Model: Compared by model key, case-insensitively.
//   - CandidateModel: Matches a candidate model of any attempt.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Reason: One of retry_exhausted, no_sources.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - Mark: One of pushback, unreached, skip_adapter, empty_reply, refused.
//   - Admission: One of immediate, queued, rpm, none.
//   - Segment: running selects the calls in flight, ignores the time window and rejects every
//     time parameter. One of first_try, recovered, not_recovered, other, undetermined, running.
//   - Phase: Only with segment=running; in_flight is waiting or attempting. One of queued,
//     waiting, attempting, in_flight.
//   - Status: The status returned to the caller.
//   - UpstreamStatus: The upstream status of an attempt; attempt filters must hold on the same
//     attempt.
//   - Queued: queued_ms greater than 0.
//   - Waited: waited_ms greater than 0.
//   - Failed: failed_attempts greater than 0.
//   - Switched: switches greater than 0.
//   - CodeMissing: true matches calls without a code; not with code.
//   - CostMissing: true matches finished calls with usage but without a usable cost record,
//     false every other finished call.
//   - ListUnpriced: Matches calls whose list_unpriced equals the value; a call whose
//     list_unpriced is null matches neither value.
//   - Measure: The measure to sort by; only with sort_by=usage.
//   - SortBy: Default start. For segment=running only start, duration, attempts, project and
//     model. list_cost sorts by list_cost_micros. null comes last in both orders, a lower bound
//     compares by its value, and equal values are ordered by process_start and id in the same
//     direction. One of start, end, duration, attempts, status, project, model, usage,
//     list_cost.
//   - Order: Default desc. One of asc, desc.
//   - Limit: Default 100.
type MyCallsParams struct {
	Period          *string `json:"period,omitzero"`
	StartTime       *string `json:"start_time,omitzero"`
	EndTime         *string `json:"end_time,omitzero"`
	CallID          *string `json:"call_id,omitzero"`
	Project         *string `json:"project,omitzero"`
	DeclaredProject *string `json:"declared_project,omitzero"`
	KeyID           *string `json:"key_id,omitzero"`
	Session         *string `json:"session,omitzero"`
	CallKind        *string `json:"call_kind,omitzero"`
	Protocol        *string `json:"protocol,omitzero"`
	Ingress         *string `json:"ingress,omitzero"`
	Policy          *string `json:"policy,omitzero"`
	PolicySource    *string `json:"policy_source,omitzero"`
	DeadlineSource  *string `json:"deadline_source,omitzero"`
	Model           *string `json:"model,omitzero"`
	CandidateModel  *string `json:"candidate_model,omitzero"`
	Outcome         *string `json:"outcome,omitzero"`
	Reason          *string `json:"reason,omitzero"`
	Code            *string `json:"code,omitzero"`
	Stop            *string `json:"stop,omitzero"`
	Category        *string `json:"category,omitzero"`
	Mark            *string `json:"mark,omitzero"`
	Admission       *string `json:"admission,omitzero"`
	Segment         *string `json:"segment,omitzero"`
	Phase           *string `json:"phase,omitzero"`
	Status          *int64  `json:"status,omitzero"`
	UpstreamStatus  *int64  `json:"upstream_status,omitzero"`
	Stream          *bool   `json:"stream,omitzero"`
	CacheHit        *bool   `json:"cache_hit,omitzero"`
	DirectKey       *bool   `json:"direct_key,omitzero"`
	Queued          *bool   `json:"queued,omitzero"`
	Waited          *bool   `json:"waited,omitzero"`
	Failed          *bool   `json:"failed,omitzero"`
	Switched        *bool   `json:"switched,omitzero"`
	CodeMissing     *bool   `json:"code_missing,omitzero"`
	CostMissing     *bool   `json:"cost_missing,omitzero"`
	ListUnpriced    *bool   `json:"list_unpriced,omitzero"`
	Measure         *string `json:"measure,omitzero"`
	SortBy          *string `json:"sort_by,omitzero"`
	Order           *string `json:"order,omitzero"`
	Offset          *int64  `json:"offset,omitzero"`
	Limit           *int64  `json:"limit,omitzero"`
}

// MyCallsStatsParams defines parameters for MyCallsStats.
//
//   - Period: today, 7d, 30d, all, last:<n><s|m|h|d> or YYYY-MM-DD..YYYY-MM-DD; wins over
//     start_time and end_time. Default window 7d.
//   - StartTime: RFC 3339 instant with a date, a time with two-digit fields, zero to nine
//     fractional digits with a dot, and Z or a numeric offset, inclusive. It is validated even
//     when period is given, and a start later than the answer instant is rejected.
//   - EndTime: RFC 3339 instant in the same literal form as start_time, exclusive. Alone, it
//     must lie after the default window start of seven days before the answer instant. It is
//     validated even when period is given.
//   - CallID: Digits only, at most 32; no process start instant.
//   - Project: none for calls without a project, a project of the current user, or a former one
//     named by a call of the current user.
//   - DeclaredProject: The project a refused call declared, or none.
//   - KeyID: A key of the current user, active or archived.
//   - PolicySource: One of header, model, standard, project.
//   - DeadlineSource: One of header, policy, kind, project.
//   - Model: Compared by model key, case-insensitively.
//   - CandidateModel: Matches a candidate model of any attempt.
//   - Outcome: One of success, request_rejected, refused, result_invalid, exhausted,
//     deadline_exceeded, stalled, internal_error, canceled.
//   - Reason: One of retry_exhausted, no_sources.
//   - Stop: One of answered, cache_hit, refused, final_failure, failure_limit, retry_budget,
//     round_limit, admission_full, adapter_full, wait_too_long, no_candidates, unsupported,
//     deadline, stalled, caller_gone, internal_error.
//   - Category: One of transient, source_dead, request_rejected, result_invalid.
//   - Mark: One of pushback, unreached, skip_adapter, empty_reply, refused.
//   - Admission: One of immediate, queued, rpm, none.
//   - Segment: Only finished calls; segment=running and phase are rejected by this route. One
//     of first_try, recovered, not_recovered, other, undetermined.
//   - Status: The status returned to the caller.
//   - UpstreamStatus: The upstream status of an attempt; attempt filters must hold on the same
//     attempt.
//   - Queued: queued_ms greater than 0.
//   - Waited: waited_ms greater than 0.
//   - Failed: failed_attempts greater than 0.
//   - Switched: switches greater than 0.
//   - CodeMissing: true matches calls without a code; not with code.
//   - CostMissing: true matches finished calls with usage but without a usable cost record,
//     false every other finished call.
//   - ListUnpriced: Matches calls whose list_unpriced equals the value; a call whose
//     list_unpriced is null matches neither value.
//   - Dimension: Groups the answer; without it the answer has no groups. A call with attempts
//     of several failure categories is counted in each of them. One of project,
//     declared_project, model, key_id, policy, policy_source, outcome, code, category.
type MyCallsStatsParams struct {
	Period          *string `json:"period,omitzero"`
	StartTime       *string `json:"start_time,omitzero"`
	EndTime         *string `json:"end_time,omitzero"`
	CallID          *string `json:"call_id,omitzero"`
	Project         *string `json:"project,omitzero"`
	DeclaredProject *string `json:"declared_project,omitzero"`
	KeyID           *string `json:"key_id,omitzero"`
	Session         *string `json:"session,omitzero"`
	CallKind        *string `json:"call_kind,omitzero"`
	Protocol        *string `json:"protocol,omitzero"`
	Ingress         *string `json:"ingress,omitzero"`
	Policy          *string `json:"policy,omitzero"`
	PolicySource    *string `json:"policy_source,omitzero"`
	DeadlineSource  *string `json:"deadline_source,omitzero"`
	Model           *string `json:"model,omitzero"`
	CandidateModel  *string `json:"candidate_model,omitzero"`
	Outcome         *string `json:"outcome,omitzero"`
	Reason          *string `json:"reason,omitzero"`
	Code            *string `json:"code,omitzero"`
	Stop            *string `json:"stop,omitzero"`
	Category        *string `json:"category,omitzero"`
	Mark            *string `json:"mark,omitzero"`
	Admission       *string `json:"admission,omitzero"`
	Segment         *string `json:"segment,omitzero"`
	Status          *int64  `json:"status,omitzero"`
	UpstreamStatus  *int64  `json:"upstream_status,omitzero"`
	Stream          *bool   `json:"stream,omitzero"`
	CacheHit        *bool   `json:"cache_hit,omitzero"`
	DirectKey       *bool   `json:"direct_key,omitzero"`
	Queued          *bool   `json:"queued,omitzero"`
	Waited          *bool   `json:"waited,omitzero"`
	Failed          *bool   `json:"failed,omitzero"`
	Switched        *bool   `json:"switched,omitzero"`
	CodeMissing     *bool   `json:"code_missing,omitzero"`
	CostMissing     *bool   `json:"cost_missing,omitzero"`
	ListUnpriced    *bool   `json:"list_unpriced,omitzero"`
	Dimension       *string `json:"dimension,omitzero"`
}

// MyKeysParams defines parameters for MyKeys.
//
//   - IncludeArchived: true also lists disabled keys. Default false.
type MyKeysParams struct {
	IncludeArchived *bool `json:"include_archived,omitzero"`
}
