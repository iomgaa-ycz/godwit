package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"gopkg.in/yaml.v3"
)

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

func checkProjectName(name string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("projects: project name %q is empty or has white space around it", name)
	}
	if err := contract.ValidateTags(map[string]string{contract.TagProject: name}); err != nil {
		return fmt.Errorf("projects: project name %q: %w", name, err)
	}
	if strings.HasPrefix(name, "~") {
		return fmt.Errorf("projects: %q: names starting with \"~\" are reserved for personal projects", name)
	}
	return nil
}

func parseProjects(node yaml.Node) (projects map[string]engine.Project, names []string, err error) {
	bad := func(line int, format string, args ...any) error {
		return invalidf(reasonProjects, line, format, args...)
	}
	if node.Kind == 0 {
		return nil, nil, nil
	}
	if isNull(&node) {
		return nil, nil, bad(node.Line, "projects (line %d) is empty; write projects: {} or delete the line", node.Line)
	}
	if node.Kind != yaml.MappingNode {
		return nil, nil, bad(node.Line, "projects (line %d) must be a mapping", node.Line)
	}
	out := map[string]engine.Project{}
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
			return nil, nil, bad(key.Line, "projects (line %d): a project name must be a string; quote it", key.Line)
		}
		if seen[key.Value] {
			return nil, nil, bad(key.Line, "projects: project %q is written twice (line %d)", key.Value, key.Line)
		}
		seen[key.Value] = true
		names = append(names, key.Value)
		if err := checkProjectName(key.Value); err != nil {
			return nil, nil, invalid(reasonProjects, key.Line, err)
		}
		project, err := parseProject(key.Value, value, bad)
		if err != nil {
			return nil, nil, err
		}
		if project.Policy != "" || project.Deadline != nil || project.Models != nil || project.Accounts != nil || project.Written != (engine.LimitFields{}) {
			out[key.Value] = project
		}
	}
	if len(out) == 0 {
		return nil, names, nil
	}
	return out, names, nil
}

func parseProject(name string, node *yaml.Node, bad func(int, string, ...any) error) (engine.Project, error) {
	var project engine.Project
	path := "projects." + name
	if isNull(node) {
		return project, bad(node.Line, "%s (line %d) is empty; write %s: {} or delete the line", path, node.Line, name)
	}
	if node.Kind != yaml.MappingNode {
		return project, bad(node.Line, "%s (line %d) must be a mapping", path, node.Line)
	}
	seen := map[string]bool{}
	var queued *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode {
			return project, bad(key.Line, "%s (line %d): a field name must be a string", path, key.Line)
		}
		field := key.Value
		ceiling, isLimit := projectLimitCeilings[field]
		if field != "policy" && field != "deadline" && field != "models" && field != "accounts" && !isLimit {
			return project, bad(key.Line, "%s: unknown field %q (line %d)", path, field, key.Line)
		}
		if seen[field] {
			return project, bad(key.Line, "%s: %s is written twice (line %d)", path, field, key.Line)
		}
		seen[field] = true
		if isNull(value) {
			return project, bad(value.Line, "%s.%s (line %d) is empty; delete the line to leave it unset", path, field, value.Line)
		}
		if field == "models" {
			models, err := parseProjectModels(path, value, bad)
			if err != nil {
				return project, err
			}
			project.Models = models
			continue
		}
		if field == "accounts" {
			accounts, err := parseProjectAccounts(path, value, bad)
			if err != nil {
				return project, err
			}
			project.Accounts = accounts
			continue
		}
		if isLimit {
			var n int
			if value.ShortTag() != "!!int" || value.Decode(&n) != nil {
				return project, bad(value.Line, "%s.%s (line %d) must be a whole number", path, field, value.Line)
			}
			if n < 0 || n > ceiling {
				return project, bad(value.Line, "%s: %s is %d, it must be from 0 (no limit) to %d", path, field, n, ceiling)
			}
			switch field {
			case "max_concurrency":
				project.Limits.MaxConcurrency, project.Written.MaxConcurrency = n, true
			case "queue_limit":
				project.Limits.QueueLimit, project.Written.QueueLimit = n, true
			default:
				project.Limits.QueueWait, project.Written.QueueWait = time.Duration(n)*time.Second, true
			}
			if n != 0 && field != "max_concurrency" && queued == nil {
				queued = key
			}
			continue
		}
		if value.Kind != yaml.ScalarNode {
			return project, bad(value.Line, "%s.%s (line %d) must be a string", path, field, value.Line)
		}
		if field == "policy" {
			if value.Value == "" {
				return project, bad(value.Line, "%s: policy is empty", path)
			}
			project.Policy = value.Value
			continue
		}
		deadline, err := parseDeadline(value.Value)
		if err != nil {
			return project, bad(value.Line, "%s: deadline: %w", path, err)
		}
		project.Deadline = deadline
	}
	if queued != nil && project.Limits.MaxConcurrency == 0 {
		return project, bad(queued.Line, "%s: %s needs max_concurrency above 0", path, queued.Value)
	}
	return project, nil
}

func parseProjectModels(path string, node *yaml.Node, bad func(int, string, ...any) error) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, bad(node.Line, "%s.models (line %d) must be a list of strings", path, node.Line)
	}
	if len(node.Content) == 0 {
		return nil, bad(node.Line, "%s: models is empty", path)
	}
	models := make([]string, 0, len(node.Content))
	seen := map[string]string{}
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode {
			return nil, bad(item.Line, "%s.models (line %d) must be a list of strings", path, item.Line)
		}
		key := modelkey.Key(item.Value)
		if isNull(item) || key == "" {
			return nil, bad(item.Line, "%s: models has an empty name", path)
		}
		if first, dup := seen[key]; dup {
			return nil, bad(item.Line, "%s: models: %q and %q are the same model", path, first, item.Value)
		}
		seen[key] = item.Value
		models = append(models, item.Value)
	}
	return models, nil
}

func parseProjectAccounts(path string, node *yaml.Node, bad func(int, string, ...any) error) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, bad(node.Line, "%s.accounts (line %d) must be a list of strings", path, node.Line)
	}
	if len(node.Content) == 0 {
		return nil, bad(node.Line, "%s: accounts is empty", path)
	}
	accounts := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode {
			return nil, bad(item.Line, "%s.accounts (line %d) must be a list of strings", path, item.Line)
		}
		if isNull(item) || item.Value == "" {
			return nil, bad(item.Line, "%s: accounts has an empty ID", path)
		}
		if slices.Contains(accounts, item.Value) {
			return nil, bad(item.Line, "%s: accounts lists %q twice", path, item.Value)
		}
		accounts = append(accounts, item.Value)
	}
	return accounts, nil
}

var projectLimitCeilings = map[string]int{
	"max_concurrency": admission.CeilingConcurrency,
	"queue_limit":     admission.CeilingQueueLimit,
	"queue_wait":      int(admission.CeilingQueueWait / time.Second),
}
