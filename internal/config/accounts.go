package config

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const AccountsDir = "accounts"

const accountSuffix = ".json"

var ErrEmptyAccountFile = errors.New("the file is empty")

var ErrNotAccountFile = errors.New("the entry is skipped")

var accountIDRule = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

type accountFile struct {
	Proxy          string            `json:"proxy"`
	Adapter        string            `json:"adapter"`
	Models         []json.RawMessage `json:"models"`
	Credential     string            `json:"credential"`
	Template       bool              `json:"template"`
	Settings       json.RawMessage   `json:"settings"`
	MaxConcurrency *int              `json:"max_concurrency"`
	QueueLimit     *int              `json:"queue_limit"`
	QueueWait      *int              `json:"queue_wait"`
	MaxRPM         *int              `json:"max_rpm"`
	Weight         *int              `json:"weight"`
	Priority       *int              `json:"priority"`
	AutoModels     *bool             `json:"auto_models"`
	ExcludeModels  *[]string         `json:"exclude_models"`
	FirstEventWait json.RawMessage   `json:"first_event_wait"`
	EventGapWait   json.RawMessage   `json:"event_gap_wait"`
	SourceTags     json.RawMessage   `json:"source_tags"`
}

const maxWeight = 1000

const maxStreamWaitSeconds = 3600

var ErrFirstEventWait = errors.New("first_event_wait: invalid")

var ErrEventGapWait = errors.New("event_gap_wait: invalid")

var ErrSourceTags = errors.New("source_tags: invalid")

var ErrSourceTagsOnTemplate = errors.New("source_tags: forbidden for template")

var sourceTagRule = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (f accountFile) weighting(path string) (weight, priority int, err error) {
	if f.Template {
		for _, l := range []struct {
			name string
			v    *int
		}{{"weight", f.Weight}, {"priority", f.Priority}} {
			if l.v != nil {
				return 0, 0, fmt.Errorf("account file %s: %s is written, but a template account is never ordered among candidates", path, l.name)
			}
		}
	}
	if f.Weight != nil {
		if weight = *f.Weight; weight < 0 || weight > maxWeight {
			return 0, 0, fmt.Errorf("account file %s: weight is %d, it must be from 0 (counted as 1) to %d", path, weight, maxWeight)
		}
	}
	if f.Priority != nil {
		priority = *f.Priority
	}
	return weight, priority, nil
}

func (f accountFile) models(path string) ([]string, map[string]string, error) {
	var models []string
	var upstream map[string]string
	aliases, names := map[string]int{}, map[string]int{}
	for i, raw := range f.Models {
		alias, name, err := modelItem(raw)
		if err != nil {
			return nil, nil, fmt.Errorf("account file %s: models[%d]: %w", path, i, err)
		}
		key := modelkey.Key(alias)
		if key == "" {
			return nil, nil, fmt.Errorf("account file %s: models[%d]: %w", path, i, errEmptyCallerName)
		}
		if j, dup := aliases[key]; dup {
			return nil, nil, fmt.Errorf("account file %s: models[%d]: alias %q is written in models[%d] already", path, i, alias, j)
		}
		if j, dup := names[name]; dup {
			return nil, nil, fmt.Errorf("account file %s: models[%d]: name %q is written in models[%d] already", path, i, name, j)
		}
		aliases[key], names[name] = i, i
		models = append(models, alias)
		if name != alias {
			if upstream == nil {
				upstream = map[string]string{}
			}
			upstream[alias] = name
		}
	}
	return models, upstream, nil
}

var errEmptyCallerName = errors.New("the name callers ask for is empty once its surrounding white space is removed")

func modelItem(raw json.RawMessage) (alias, name string, err error) {
	switch {
	case bytes.HasPrefix(raw, []byte(`"`)):
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", "", fmt.Errorf("decode: %w", err)
		}
		if s == "" {
			return "", "", errors.New("the model name is empty")
		}
		return s, s, nil
	case bytes.HasPrefix(raw, []byte(`{`)):

		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return "", "", fmt.Errorf("decode: %w", err)
		}
		for field := range fields {
			if field != "name" && field != "alias" {
				return "", "", fmt.Errorf("decode: unknown field %q", field)
			}
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var o struct {
			Name  string `json:"name"`
			Alias string `json:"alias"`
		}
		if err := dec.Decode(&o); err != nil {
			return "", "", fmt.Errorf("decode: %w", err)
		}
		if o.Name == "" {
			return "", "", errors.New(`"name", the model's name at the upstream, is missing or empty`)
		}
		if o.Alias == "" {
			return "", "", errors.New(`"alias", the name callers ask for, is missing or empty`)
		}
		return o.Alias, o.Name, nil
	}
	return "", "", errors.New(`an item is a model name or an object {"name": ..., "alias": ...}`)
}

func (f accountFile) limits(path string) (lim admission.Limits, err error) {
	for _, l := range []struct {
		name    string
		v       *int
		ceiling int
		set     func(int)
	}{
		{"max_concurrency", f.MaxConcurrency, admission.CeilingConcurrency, func(n int) { lim.MaxConcurrency = n }},
		{"queue_limit", f.QueueLimit, admission.CeilingQueueLimit, func(n int) { lim.QueueLimit = n }},

		{"queue_wait", f.QueueWait, int(admission.CeilingQueueWait / time.Second), func(n int) { lim.QueueWait = time.Duration(n) * time.Second }},
		{"max_rpm", f.MaxRPM, admission.CeilingRPM, func(n int) { lim.MaxRPM = n }},
	} {
		switch {
		case l.v == nil:
			continue
		case f.Template:
			return admission.Limits{}, fmt.Errorf("account file %s: %s is written, but a template account has no admission limits", path, l.name)
		case *l.v < 0 || *l.v > l.ceiling:
			return admission.Limits{}, fmt.Errorf("account file %s: %s is %d, it must be from 0 (no limit) to %d", path, l.name, *l.v, l.ceiling)
		}
		l.set(*l.v)
	}
	return lim, nil
}

func (f accountFile) streamWaits(path string) (waits account.WatchdogWaits, err error) {
	for _, w := range []struct {
		name string
		raw  json.RawMessage
		set  func(time.Duration)
		err  error
	}{
		{"first_event_wait", f.FirstEventWait, func(d time.Duration) { waits.FirstEvent = d }, ErrFirstEventWait},
		{"event_gap_wait", f.EventGapWait, func(d time.Duration) { waits.EventGap = d }, ErrEventGapWait},
	} {
		if len(w.raw) == 0 || bytes.Equal(bytes.TrimSpace(w.raw), []byte("null")) {
			continue
		}
		var seconds int
		if json.Unmarshal(w.raw, &seconds) != nil || seconds < 1 || seconds > maxStreamWaitSeconds {
			return account.WatchdogWaits{}, fmt.Errorf("account file %s: %s must be a whole number of seconds from 1 to %d: %w",
				path, w.name, maxStreamWaitSeconds, w.err)
		}
		w.set(time.Duration(seconds) * time.Second)
	}
	return waits, nil
}

func (f accountFile) sourceTags(path string) ([]string, error) {
	if len(f.SourceTags) == 0 {
		return nil, nil
	}
	var tags []string
	if json.Unmarshal(f.SourceTags, &tags) != nil {
		return nil, fmt.Errorf("account file %s: source_tags must be a list of strings: %w", path, ErrSourceTags)
	}
	if len(tags) == 0 {
		return nil, nil
	}
	if f.Template {
		return nil, fmt.Errorf("account file %s: source_tags is written, but a template account is not in the shared pool: %w", path, ErrSourceTagsOnTemplate)
	}
	seen := make(map[string]struct{}, len(tags))
	for i, tag := range tags {
		if !sourceTagRule.MatchString(tag) {
			return nil, fmt.Errorf("account file %s: source_tags[%d] is %q, it must match %s: %w", path, i, tag, sourceTagRule, ErrSourceTags)
		}
		if _, dup := seen[tag]; dup {
			return nil, fmt.Errorf("account file %s: source_tags[%d]: %q is written already: %w", path, i, tag, ErrSourceTags)
		}
		seen[tag] = struct{}{}
	}
	return tags, nil
}

func AccountPath(dataDir, id string) string {
	return filepath.Join(dataDir, AccountsDir, id+accountSuffix)
}

func LoadAccounts(dataDir string, log *slog.Logger) (accts []account.Account, hashes map[string]string, err error) {
	dir := filepath.Join(dataDir, AccountsDir)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("read accounts directory: %w", err)
	}
	hashes = map[string]string{}
	for _, e := range entries {
		name := e.Name()
		a, hash, reason, readErr := readEntry(filepath.Join(dir, name))
		if readErr != nil {
			return nil, nil, readErr
		}
		if reason != "" {
			log.Info("skipping an entry of the accounts directory", "dir", dir, "name", name, "reason", reason)
			continue
		}
		accts = append(accts, a)
		hashes[a.ID] = hash
	}
	if len(accts) == 0 {
		log.Warn("no accounts loaded", "dir", dir)
	}
	return accts, hashes, nil
}

func ReadAccount(path string) (account.Account, string, error) {
	a, hash, reason, err := readEntry(path)
	if err != nil {
		return account.Account{}, "", err
	}
	if reason != "" {
		return account.Account{}, "", fmt.Errorf("%s: %w: %s", path, ErrNotAccountFile, reason)
	}
	return a, hash, nil
}

func readEntry(path string) (a account.Account, hash, reason string, err error) {
	name := filepath.Base(path)
	reason, err = accountSkipReason(name, path)
	if err != nil || reason != "" {
		return account.Account{}, "", reason, err
	}
	a, hash, err = readAccount(path, strings.TrimSuffix(name, accountSuffix))
	return a, hash, "", markAccountFile(path, err)
}

func AccountID(name string) (id string, ok bool) {
	if nameSkipReason(name) != "" {
		return "", false
	}
	return strings.TrimSuffix(name, accountSuffix), true
}

func nameSkipReason(name string) string {
	if strings.HasPrefix(name, ".") {
		return "hidden file: the name starts with a dot"
	}
	if !strings.HasSuffix(name, accountSuffix) {
		return "not an account file: the name does not end with " + accountSuffix + " in lower case"
	}
	return ""
}

func accountSkipReason(name, path string) (string, error) {
	if reason := nameSkipReason(name); reason != "" {
		return reason, nil
	}

	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat account file: %w", err)
	}
	if info.IsDir() {
		return "directory: accounts are not read from subdirectories", nil
	}
	return "", nil
}

func readAccount(path, id string) (account.Account, string, error) {
	if !accountIDRule.MatchString(id) {
		return account.Account{}, "", fmt.Errorf("account file %s: the ID %q (the file name without %s) must match %s",
			path, id, accountSuffix, accountIDRule)
	}
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return account.Account{}, "", fmt.Errorf("read account file: %w", err)
	}
	return parseAccountData(path, id, raw)
}

func parseAccountData(path, id string, raw []byte) (account.Account, string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f accountFile
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return account.Account{}, "", fmt.Errorf("account file %s: %w", path, ErrEmptyAccountFile)
		}

		if te := (*json.UnmarshalTypeError)(nil); errors.As(err, &te) && te.Field == "models" {
			return account.Account{}, "", fmt.Errorf(`account file %s: models must be a list, each item a model name or an object {"name": ..., "alias": ...}`, path)
		}
		return account.Account{}, "", fmt.Errorf("account file %s: %w", path, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return account.Account{}, "", fmt.Errorf("account file %s has data after its JSON object", path)
	}

	dups := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowInvalidUTF8(true))
	for {
		if _, err := dups.ReadToken(); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return account.Account{}, "", fmt.Errorf("account file %s: %w", path, err)
		}
	}

	if strings.TrimSpace(f.Credential) != f.Credential {
		return account.Account{}, "", fmt.Errorf("account file %s: credential has white space around it; remove it", path)
	}
	lim, err := f.limits(path)
	if err != nil {
		return account.Account{}, "", err
	}
	weight, priority, err := f.weighting(path)
	if err != nil {
		return account.Account{}, "", err
	}
	models, upstream, err := f.models(path)
	if err != nil {
		return account.Account{}, "", err
	}
	waits, err := f.streamWaits(path)
	if err != nil {
		return account.Account{}, "", err
	}
	sourceTags, err := f.sourceTags(path)
	if err != nil {
		return account.Account{}, "", err
	}
	a := account.Account{
		ID:            id,
		Proxy:         f.Proxy,
		Adapter:       f.Adapter,
		Models:        models,
		UpstreamNames: upstream,
		Settings:      f.Settings,
		Template:      f.Template,
		Limits:        lim,
		Watchdog:      waits,
		Weight:        weight,
		Priority:      priority,
		SourceTags:    sourceTags,
	}
	if f.Credential != "" {
		a.Credential = contract.NewCredential([]byte(f.Credential))
	}
	if f.AutoModels != nil {
		a.AutoModels, a.AutoModelsSet = *f.AutoModels, true
	}
	if f.ExcludeModels != nil {
		a.ExcludeModels, a.ExcludeModelsSet = *f.ExcludeModels, true
	}
	return a, sourceHash(raw), nil
}
