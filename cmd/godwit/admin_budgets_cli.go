package main

import "slices"

var (
	budgetColumns = []adminColumn{
		{header: "ID", field: "id"},
		{header: "ORIGIN", field: "origin"},
		{header: "MANAGED BY", field: "managed_by"},
		{header: "PROJECT", field: "project"},
		{header: "USER", field: "username"},
		{header: "KEY", field: "key_id"},
		{header: "MODEL PATTERN", field: "model_pattern"},
		{header: "METRIC", field: "metric"},
		{header: "USED", field: "used"},
		{header: "RESERVED", field: "reserved"},
		{header: "ESTIMATED", field: "estimated"},
		{header: "CAP", field: "cap"},
		{header: "CAP CURRENCY", field: "cap_currency"},
		{header: "CYCLE", field: "cycle"},
		{header: "CYCLE HOURS", field: "cycle_hours"},
		{header: "CYCLE END", field: "cycle_end"},
		{header: "ENFORCE", field: "enforce"},
		{header: "CAP REACHED", field: "cap_reached"},
		{header: "PROBLEM", field: "problem"},
		{header: "MATCHED COUNT", field: "matched_model_count"},
		{header: "MATCHED MODELS", field: "matched_models"},
	}
	budgetTail = []string{
		"token_weights", "timezone", "unpriced",
		"currency", "display_currency", "display_rate", "display_rate_source", "display_rate_at", "display_rate_stale",
	}

	budgetsTable = adminTableShape{
		list: "rules", columns: budgetColumns, tail: slices.Concat(budgetTail, []string{"count_log", "unpriced_models"}),
	}
	myBudgetsTable = adminTableShape{
		list: "own", second: "shared", tail: budgetTail,
		columns: slices.Concat([]adminColumn{{header: "GROUP", field: "group"}}, slices.DeleteFunc(slices.Clone(budgetColumns), func(column adminColumn) bool {
			return column.field == "username"
		})),
	}
)
