package main

import (
	"flag"
	"fmt"
	"strconv"
	"strings"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

func adminFlagBody(op admincontract.Operation, fs *flag.FlagSet, body map[string]any) error {
	supplied := map[string]string{}
	fs.Visit(func(f *flag.Flag) { supplied[f.Name] = f.Value.String() })
	for _, p := range op.CLI.Parameters {
		text, ok := supplied[p.Name]
		if !ok || p.Kind != "flag" || p.RequestField == "" {
			continue
		}
		value, ok := adminFlagValue(p.Format, text)
		if !ok {
			return fmt.Errorf("-%s must be: %s", p.Name, p.Format)
		}
		body[p.RequestField] = value
	}
	return nil
}

func adminFlagValue(format, text string) (any, bool) {
	kind, nullable := strings.CutSuffix(format, " or null")
	if nullable && text == "null" {
		return nil, true
	}
	switch kind {
	case "string", "duration, none":
		return text, true
	case "integer":
		number, err := strconv.ParseInt(text, 10, 64)
		return number, err == nil
	case "name[,name,...]", "id[,id,...]":
		if text == "" {
			return []string{}, true
		}
		return strings.Split(text, ","), true
	case "JSON object":
		object := adminJSONObject([]byte(text))
		return object, object != nil
	}
	return nil, false
}

var (
	teamUsersTable = adminTableShape{list: "users", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "USERNAME", field: "username"},
		{header: "ROLE", field: "role"},
		{header: "STATUS", field: "status"},
		{header: "GROUPS", field: "groups"},
		{header: "PROJECTS", field: "projects"},
		{header: "EXTRA SOURCES", cell: accessCell("extra_sources")},
		{header: "RESTRICT SOURCES", cell: accessCell("restrict_sources")},
		{header: "EXTRA MODELS", cell: accessCell("extra_models")},
		{header: "RESTRICT MODELS", cell: accessCell("restrict_models")},
	}}
	teamGroupsTable = adminTableShape{list: "groups", columns: []adminColumn{
		{header: "NAME", field: "name"},
		{header: "DESCRIPTION", field: "description"},
		{header: "SOURCES", cell: accessCell("source_access")},
		{header: "MODELS", cell: accessCell("model_access")},
		{header: "MEMBERS", cell: membersCell},
	}}
	teamProjectsTable = adminTableShape{list: "projects", columns: []adminColumn{
		{header: "NAME", field: "name"},
		{header: "ORIGIN", field: "origin"},
		{header: "PERSONAL", field: "is_personal"},
		{header: "POLICY", field: "policy"},
		{header: "DEADLINE", field: "deadline"},
		{header: "MODELS", field: "models"},
		{header: "ACCOUNTS", field: "accounts"},
		{header: "CONCURRENCY", field: "max_concurrency"},
		{header: "QUEUE LIMIT", field: "queue_limit"},
		{header: "QUEUE WAIT", field: "queue_wait_s"},
		{header: "MEMBERS", cell: membersCell},
	}}
	teamKeysTable = adminTableShape{list: "keys", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "PREFIX", field: "prefix"},
		{header: "NAME", field: "name"},
		{header: "OWNER", field: "owner_username"},
		{header: "PARENT", field: "parent_id"},
		{header: "BOUND PROJECT", field: "bound_project"},
		{header: "PROJECTS", field: "projects"},
		{header: "NO PROJECT", field: "no_project"},
		{header: "SOURCES", cell: accessCell("source_access")},
		{header: "MODELS", cell: accessCell("model_access")},
		{header: "STATUS", field: "status"},
		{header: "EXPIRES", field: "expires_at"},
	}}
)

func accessCell(field string) func(map[string]any) any {
	return func(row map[string]any) any {
		access, ok := row[field].(map[string]any)
		if !ok {
			return row[field]
		}
		if access["all"] == true {
			return "all"
		}
		grants := map[string]any{}
		for name, value := range access {
			if list, ok := value.([]any); ok && len(list) != 0 {
				grants[name] = list
			}
		}
		return grants
	}
}

func membersCell(row map[string]any) any {
	members, _ := row["members"].([]any)
	names := make([]any, len(members))
	for i, value := range members {
		member, _ := value.(map[string]any)
		names[i] = member["username"]
	}
	return names
}
