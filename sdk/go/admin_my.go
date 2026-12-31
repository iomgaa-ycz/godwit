package godwit

import "context"

// MySources lists the shared accounts the current user may use.
func (a *Admin) MySources(ctx context.Context) (*MySourcesAnswer, error) {
	return read[MySourcesAnswer](ctx, a, "my_sources", nil)
}

// MyProjects lists the shared projects of the current user and the personal one.
func (a *Admin) MyProjects(ctx context.Context) (*MyProjectsAnswer, error) {
	return read[MyProjectsAnswer](ctx, a, "my_projects", nil)
}

// MyProject returns one project of the current user by name. The name may hold a
// slash.
func (a *Admin) MyProject(ctx context.Context, name string) (*MyProject, error) {
	return readOne[MyProject](ctx, a, "my_project", name)
}

// MyCalls lists calls made with keys of the current user. A nil filter means the
// defaults of the gateway.
func (a *Admin) MyCalls(ctx context.Context, filter *MyCallsParams) (*MyCallsAnswer, error) {
	return read[MyCallsAnswer](ctx, a, "my_calls", filter)
}

// MyCallsStats returns statistics about finished calls made with keys of the current
// user. A nil filter means the defaults of the gateway.
func (a *Admin) MyCallsStats(ctx context.Context, filter *MyCallsStatsParams) (*MyCallsStatsAnswer, error) {
	return read[MyCallsStatsAnswer](ctx, a, "my_calls_stats", filter)
}

// MyCall returns one call of the current user in detail. The id is a call id, alone
// or followed by @ and the start time of the process that made the call.
func (a *Admin) MyCall(ctx context.Context, id string) (*MyCallDetail, error) {
	return readOne[MyCallDetail](ctx, a, "my_call", id)
}

// MyKeys lists the keys of the current user, never the key itself. A nil filter means
// without the disabled keys.
func (a *Admin) MyKeys(ctx context.Context, filter *MyKeysParams) (*MyKeysAnswer, error) {
	return read[MyKeysAnswer](ctx, a, "my_keys", filter)
}

// MyKey returns one key of the current user by ID.
func (a *Admin) MyKey(ctx context.Context, id string) (*MyKey, error) {
	return readOne[MyKey](ctx, a, "my_key", id)
}

// DisableMyKey disables a key of the current user and its child keys at once. It
// cannot be enabled again.
func (a *Admin) DisableMyKey(ctx context.Context, id string) (*DisableKeyResult, error) {
	return write[DisableKeyResult](ctx, a, "disable_my_key", named{"id", id}, nil)
}

// MyBudgets lists the budgets on the current user and the keys of the user, and in
// Shared those on the whole gateway or on a project the user may use, whose amounts
// are totals over everybody who shares them.
func (a *Admin) MyBudgets(ctx context.Context) (*MyBudgetsAnswer, error) {
	return read[MyBudgetsAnswer](ctx, a, "my_budgets", nil)
}
