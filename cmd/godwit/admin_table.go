package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
)

type adminColumn struct {
	header, field string
	cell          func(row map[string]any) any
}

type adminTableShape struct {
	list, second string
	tail         []string
	columns      []adminColumn
	expand       func(entries []any) []any
}

type emptyCell struct{}

var adminTables = map[string]adminTableShape{
	"accounts": {list: "accounts", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "ADAPTER", field: "adapter"},
		{header: "SOURCE TAGS", field: "source_tags"},
		{header: "MODELS", field: "models"},
		{header: "COOLDOWN", field: "cooldown_until"},
		{header: "LOCKED", field: "credential_locked"},
		{header: "BREAKER", field: "breaker"},
		{header: "ADMISSION ACTIVE", field: "admission.active"},
		{header: "ADMISSION QUEUED", field: "admission.queued"},
		{header: "BALANCES", cell: balancesCell},
	}},
	"calls": {list: "rows", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "STARTED", field: "started_at"},
		{header: "PROJECT", field: "project"},
		{header: "MODEL", field: "model"},
		{header: "OUTCOME", cell: outcomeCell},
		{header: "SEGMENT", field: "segment"},
		{header: "ATTEMPTS", field: "attempts"},
		{header: "DURATION", field: "duration_ms"},
		{header: "PRICING", field: "pricing_status"},
		{header: "COST MICROS", field: "cost_micros"},
		{header: "LIST COST MICROS", field: "list_cost_micros"},
	}},
	"events": {list: "events", tail: []string{"partial"}, columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "KIND", field: "kind"},
		{header: "STARTED", field: "started_at"},
		{header: "ENDED", field: "ended_at"},
		{header: "ACCOUNTS", field: "accounts"},
		{header: "MODELS", field: "models"},
		{header: "CALLS", field: "affected_calls"},
		{header: "RECOVERY", field: "recovery"},
	}},
	"counters": {list: "counters", columns: []adminColumn{
		{header: "SLOT", field: "slot"},
		{header: "PLUGIN", field: "plugin"},
		{header: "EVENT", field: "event"},
		{header: "COUNT", field: "count"},
	}},
	"plugins": {list: "slots", expand: pluginRows, columns: []adminColumn{
		{header: "SLOT", field: "slot"},
		{header: "ON_PATH", field: "on_path"},
		{header: "PLUGIN", field: "id"},
		{header: "BUILTIN", field: "builtin"},
		{header: "ENABLED", field: "enabled"},
	}},
	"pricing": pricingTable,
	"my_tokens": {list: "tokens", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "PREFIX", field: "prefix"},
		{header: "NAME", field: "name"},
		{header: "PERMISSIONS", field: "permissions"},
		{header: "CREATED", field: "created_at"},
		{header: "EXPIRES", field: "expires_at"},
		{header: "STATUS", field: "status"},
	}},
	"reload": {list: "results", tail: []string{"watch_errors"}, columns: []adminColumn{
		{header: "SOURCE", field: "source"},
		{header: "RESULT", field: "result"},
		{header: "REASON", field: "reason"},
	}},
	"budgets":       budgetsTable,
	"team_users":    teamUsersTable,
	"team_groups":   teamGroupsTable,
	"team_projects": teamProjectsTable,
	"team_keys":     teamKeysTable,
	"my_sources":    mySourcesTable,
	"my_projects":   myProjectsTable,
	"my_calls":      myCallsTable,
	"my_keys":       myKeysTable,
	"my_budgets":    myBudgetsTable,
}

func adminTable(out io.Writer, operation string, data []byte) error {
	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return fmt.Errorf("decode management table: %w", err)
	}
	shape, listed := adminTables[operation]
	if _, failed := body["error"]; failed || !listed {
		shape, body = fieldTable(body)
	}
	entries, _ := body[shape.list].([]any)
	if shape.second != "" {
		entries = groupedRows(body, shape.list, shape.second)
	}
	if shape.expand != nil {
		entries = shape.expand(entries)
	}
	headers := make([]string, len(shape.columns))
	for i, column := range shape.columns {
		headers[i] = column.header
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	lines := []string{strings.Join(headers, "\t")}
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		cells := make([]string, len(shape.columns))
		for i, column := range shape.columns {
			text, err := column.text(row)
			if err != nil {
				return err
			}
			cells[i] = text
		}
		lines = append(lines, strings.Join(cells, "\t"))
	}
	for _, field := range shape.tail {
		encoded, err := json.Marshal(body[field])
		if err != nil {
			return fmt.Errorf("encode %s: %w", field, err)
		}
		lines = append(lines, field+"\t"+string(encoded))
	}
	for _, line := range lines {
		if _, err := fmt.Fprintf(w, "%s\n", line); err != nil {
			return fmt.Errorf("write table row: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flush management table: %w", err)
	}
	return nil
}

func (c adminColumn) text(row map[string]any) (string, error) {
	value := row[c.field]
	if group, name, nested := strings.Cut(c.field, "."); nested {
		inner, _ := row[group].(map[string]any)
		value = inner[name]
	}
	if c.cell != nil {
		value = c.cell(row)
	}
	if _, empty := value.(emptyCell); empty {
		return "", nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode table cell: %w", err)
	}
	return string(encoded), nil
}

func fieldTable(body map[string]any) (adminTableShape, map[string]any) {
	keys := make([]string, 0, len(body))
	for key := range body {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	entries := make([]any, len(keys))
	for i, key := range keys {
		entries[i] = map[string]any{"field": key, "value": body[key]}
	}
	return adminTableShape{list: "fields", columns: []adminColumn{{header: "FIELD", field: "field"}, {header: "VALUE", field: "value"}}}, map[string]any{"fields": entries}
}

func groupedRows(body map[string]any, lists ...string) []any {
	var rows []any
	for _, name := range lists {
		list, _ := body[name].([]any)
		for _, item := range list {
			if row, ok := item.(map[string]any); ok {
				row["group"] = name
				rows = append(rows, row)
			}
		}
	}
	return rows
}

func pluginRows(slots []any) []any {
	var rows []any
	for _, value := range slots {
		slot, _ := value.(map[string]any)
		list, _ := slot["plugins"].([]any)
		for _, item := range list {
			if row, ok := item.(map[string]any); ok {
				row["slot"], row["on_path"] = slot["slot"], slot["on_path"]
				rows = append(rows, row)
			}
		}
	}
	return rows
}

func balancesCell(row map[string]any) any {
	var amounts []string
	quota, _ := row["quota"].(map[string]any)
	balances, _ := quota["balances"].([]any)
	for _, value := range balances {
		b, _ := value.(map[string]any)
		currency, _ := b["currency"].(string)
		total, _ := b["total"].(string)
		amounts = append(amounts, currency+" "+total)
	}
	return strings.Join(amounts, ", ")
}

func outcomeCell(row map[string]any) any {
	if row["outcome"] == nil {
		return emptyCell{}
	}
	return row["outcome"]
}
