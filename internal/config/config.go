package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const DefaultShutdownWait = 15 * time.Minute

type Config struct {
	Listen string

	Admin *Admin

	DataDir string
	Options engine.Options

	ShutdownWait time.Duration

	Events ledgerapi.EventConfig

	Plugins []pluginrt.Entry

	SourceHash string
}

func sourceHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type rawConfig struct {
	Admin                *Admin               `yaml:"admin"`
	Proxy                string               `yaml:"proxy"`
	Listen               string               `yaml:"listen"`
	DataDir              string               `yaml:"data_dir"`
	AllowDirectKeys      bool                 `yaml:"allow_direct_keys"`
	ExposeAccountHeader  bool                 `yaml:"expose_account_header"`
	ForwardAllHeaders    bool                 `yaml:"forward_all_headers"`
	AllowMemoryOnlyState bool                 `yaml:"allow_memory_only_state"`
	ShutdownWait         *string              `yaml:"shutdown_wait"`
	Records              yaml.Node            `yaml:"records"`
	Events               yaml.Node            `yaml:"events"`
	Projects             yaml.Node            `yaml:"projects"`
	Plugins              []rawPlugin          `yaml:"plugins"`
	Models               map[string]rawModel  `yaml:"models"`
	Policies             map[string]rawPolicy `yaml:"policies"`
}

type rawModel struct {
	Strategy *string   `yaml:"strategy"`
	Affinity *string   `yaml:"affinity"`
	Policy   *string   `yaml:"policy"`
	Policies *[]string `yaml:"policies"`
	Fallback *[]string `yaml:"fallback"`
}

type rawPlugin struct {
	ID     string    `yaml:"id"`
	Config yaml.Node `yaml:"config"`
}

func Load(path string) (Config, error) {
	c, err := load(path, "")
	if err != nil {
		return Config{}, fmt.Errorf("config file %s: %w", path, err)
	}
	return c, nil
}

var ErrRestartRequired = errors.New("listen, data_dir and admin changes require a restart")

func LoadForReload(path, dataDir string) (Config, error) {
	c, err := load(path, dataDir)
	if err != nil {
		return Config{}, fmt.Errorf("config file %s: %w", path, err)
	}
	return c, nil
}

func load(path, dataDir string) (Config, error) {
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return Config{}, fmt.Errorf("read: %w", err)
	}

	if dataDir != "" {
		var deployment struct {
			DataDir yaml.Node `yaml:"data_dir"`
		}
		if err := yaml.Unmarshal(raw, &deployment); err == nil {
			var value string
			err := deployment.DataDir.Decode(&value)
			dir, resolveErr := filekit.ResolveDir(value)
			if err != nil || resolveErr != nil || dir != dataDir {
				return Config{}, ErrRestartRequired
			}
		}
	}

	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var f rawConfig
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, invalidf(reasonNoDocument, 0, "no YAML document (the file is empty or holds only comments)")
		}
		if removedErr := checkAdminSecretEnvRemoved(raw); removedErr != nil {
			return Config{}, removedErr
		}
		return Config{}, decodeFailure("decode", err)
	}

	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return Config{}, invalidf(reasonManyDocuments, 0, "more than one YAML document; the file takes one")
	case !errors.Is(err, io.EOF):
		return Config{}, decodeFailure("decode", err)
	}
	if err := checkPluginEntries(raw); err != nil {
		return Config{}, err
	}
	if err := checkModelListEntries(raw); err != nil {
		return Config{}, err
	}
	if err := checkAdminProxies(raw); err != nil {
		return Config{}, err
	}

	if f.Admin != nil {
		if strings.TrimSpace(f.Admin.StateDir) == "" {
			return Config{}, invalidf(reasonAdminStateDirNeeded, 0, "admin.state_dir is required")
		}
		adminDir, err := filekit.ResolveDir(f.Admin.StateDir)
		if err != nil {
			return Config{}, invalidf(reasonAdminStateDir, 0, "admin.state_dir: %w", err)
		}
		f.Admin.StateDir = adminDir
	}
	if err := account.CheckProxy(f.Proxy); err != nil {
		return Config{}, invalidf(reasonProxy, 0, "config: %w", err)
	}
	if err := checkListen(f.Listen); err != nil {
		return Config{}, invalid(reasonListen, 0, err)
	}
	if f.DataDir == "" {
		return Config{}, invalidf(reasonDataDirNeeded, 0, "data_dir is required; it is where the accounts are")
	}
	dir, err := filekit.ResolveDir(f.DataDir)
	if err != nil {
		return Config{}, invalidf(reasonDataDir, 0, "data_dir: %w", err)
	}
	shutdownWait, err := parseShutdownWait(f.ShutdownWait)
	if err != nil {
		return Config{}, invalid(reasonShutdownWait, 0, err)
	}
	detailLimit, err := parseRecords(f.Records)
	if err != nil {
		return Config{}, err
	}
	events, err := parseEvents(raw, f.Events)
	if err != nil {
		return Config{}, err
	}
	models, err := parseModels(f.Models)
	if err != nil {
		return Config{}, invalid(reasonModelTable, 0, err)
	}
	policies, err := parsePolicies(f.Policies)
	if err != nil {
		return Config{}, invalid(reasonPolicyTable, 0, err)
	}
	projects, projectNames, err := parseProjects(f.Projects)
	if err != nil {
		return Config{}, err
	}
	entries := make([]pluginrt.Entry, 0, len(f.Plugins))
	for i := range f.Plugins {
		p := &f.Plugins[i]
		cfg, err := nodeJSON(&p.Config)
		if err != nil {
			return Config{}, invalidf(reasonPluginConfig, 0, "plugins[%d] (id %q): %w", i, p.ID, err)
		}
		entries = append(entries, pluginrt.Entry{ID: p.ID, Config: cfg})
	}
	return Config{
		Listen:  f.Listen,
		Admin:   f.Admin,
		DataDir: dir,
		Options: engine.Options{
			Proxy:                f.Proxy,
			AllowDirectKeys:      f.AllowDirectKeys,
			ForwardAllHeaders:    f.ForwardAllHeaders,
			ExposeAccountHeader:  f.ExposeAccountHeader,
			AllowMemoryOnlyState: f.AllowMemoryOnlyState,
			DetailLimit:          detailLimit,
			Models:               models,
			Policies:             policies,
			Projects:             projects,
			ProjectNames:         projectNames,
		},
		ShutdownWait: shutdownWait,
		Events:       events,
		Plugins:      entries,
		SourceHash:   sourceHash(raw),
	}, nil
}

var errShutdownWait = errors.New(`shutdown_wait must be a positive duration such as "15m" or "90s"`)

func parseShutdownWait(v *string) (time.Duration, error) {
	if v == nil {
		return DefaultShutdownWait, nil
	}
	d, err := time.ParseDuration(*v)
	if err != nil || d <= 0 {
		return 0, errShutdownWait
	}
	return d, nil
}

func parseRecords(node yaml.Node) (int, error) {
	bad := func(line int, format string, args ...any) error {
		return invalidf(reasonRecords, line, format, args...)
	}
	if node.Kind == 0 {
		return engine.DefaultDetailLimit, nil
	}
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null" {
		return 0, bad(node.Line, "records (line %d) is empty; write records: {} or delete the line", node.Line)
	}
	if node.Kind != yaml.MappingNode {
		return 0, bad(node.Line, "records (line %d) must be a mapping", node.Line)
	}
	var value *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, item := node.Content[i], node.Content[i+1]
		if key.Value != "detail_limit" {
			return 0, bad(key.Line, "records: unknown field %q (line %d)", key.Value, key.Line)
		}
		if value != nil {
			return 0, bad(item.Line, "records: detail_limit is written twice (line %d)", item.Line)
		}
		value = item
	}
	if value == nil {
		return engine.DefaultDetailLimit, nil
	}
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!int" {
		return 0, bad(value.Line, "records.detail_limit (line %d) must be a whole number", value.Line)
	}
	n, err := strconv.Atoi(value.Value)
	if err != nil || strconv.Itoa(n) != value.Value {
		return 0, bad(value.Line, "records.detail_limit (line %d) must be a whole number", value.Line)
	}
	if n < engine.MinDetailLimit || n > engine.MaxDetailLimit || n%2 != 0 {
		return 0, bad(value.Line, "records.detail_limit (line %d) must be an even number from %d to %d", value.Line, engine.MinDetailLimit, engine.MaxDetailLimit)
	}
	return n, nil
}

func parseModels(raw map[string]rawModel) (map[string]engine.ModelPolicy, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]engine.ModelPolicy, len(raw))
	keys := make(map[string]string, len(raw))
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		key := modelkey.Key(name)
		if key == "" {
			return nil, errors.New("models: a model name is empty")
		}
		if other, dup := keys[key]; dup {
			return nil, fmt.Errorf("models: %q and %q are the same model", other, name)
		}
		keys[key] = name
		m := raw[name]
		p := engine.ModelPolicy{}
		if m.Strategy != nil {
			if *m.Strategy == "" {
				return nil, fmt.Errorf("models: %q: strategy is empty", name)
			}
			p.Strategy = *m.Strategy
		}

		if m.Policy != nil {
			if *m.Policy == "" {
				return nil, fmt.Errorf("models: %q: policy is empty", name)
			}
			p.Policy = *m.Policy
		}
		for field, list := range map[string]*[]string{"policies": m.Policies, "fallback": m.Fallback} {
			if list == nil {
				continue
			}
			if len(*list) == 0 {
				return nil, fmt.Errorf("models: %q: %s is empty", name, field)
			}
			seen := map[string]bool{key: true}
			for _, item := range *list {
				if item == "" || field == "fallback" && modelkey.Key(item) == "" {
					return nil, fmt.Errorf("models: %q: %s has an empty name", name, field)
				}
				if field == "fallback" {
					itemKey := modelkey.Key(item)
					if seen[itemKey] {
						return nil, fmt.Errorf("models: %q: duplicate or self fallback %q", name, item)
					}
					seen[itemKey] = true
				}
			}
			if field == "policies" {
				p.Policies = slices.Clone(*list)
			} else {
				p.Fallback = slices.Clone(*list)
			}
		}
		if m.Affinity == nil {
			out[name] = p
			continue
		}
		switch *m.Affinity {
		case "":
			return nil, fmt.Errorf("models: %q: affinity is empty", name)
		case "auto":
			p.Affinity = engine.AffinityAuto
		case "session":
			p.Affinity = engine.AffinitySession
		case "turn":
			p.Affinity = engine.AffinityTurn
		case "off":
			p.Affinity = engine.AffinityOff
		default:
			return nil, fmt.Errorf("models: %q: affinity must be one of auto, session, turn, off", name)
		}
		out[name] = p
	}
	return out, nil
}

func checkPluginEntries(raw []byte) error {
	var f struct {
		Plugins []yaml.Node `yaml:"plugins"`
	}
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return decodeFailure("decode plugins", err)
	}
	for i := range f.Plugins {
		if n := &f.Plugins[i]; n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
			return invalidf(reasonPluginEntry, n.Line, "plugins[%d] (line %d) is empty; write %q, or delete the line", i, n.Line, "- id: <plugin id>")
		}
	}
	return nil
}

func checkListen(addr string) error {
	if addr == "" {
		return errors.New(`listen is required; write host:port, ":8317" being every interface`)
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("listen %q: the port is empty", addr)
	}
	return nil
}
