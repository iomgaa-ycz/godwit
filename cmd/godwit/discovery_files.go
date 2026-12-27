package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

const (
	discoveryDirName = "discovery"
	listFileSuffix   = ".json"
	listFileVersion  = 1
	listFilePerm     = 0o600
)

var listFileIDRule = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

type listFile struct {
	Version   int      `json:"version"`
	Account   string   `json:"account"`
	Identity  string   `json:"identity"`
	FetchedAt string   `json:"fetched_at"`
	Models    []string `json:"models"`
}

type discoveryFiles struct {
	dir   string
	log   *slog.Logger
	count func(string)

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func openDiscoveryFiles(dataDir string, log *slog.Logger, count func(string)) *discoveryFiles {
	f := &discoveryFiles{log: log, count: count, locks: map[string]*sync.Mutex{}}
	dir := filepath.Join(dataDir, discoveryDirName)
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		log.Info("the discovery directory does not exist; model lists are kept in memory only and are discovered again after a restart",
			"dir", dir)
		return f
	case err != nil:
		f.warn("the discovery directory cannot be examined; model lists are kept in memory only", "dir", dir, "err", err)
		return f
	case !info.IsDir() && info.Mode()&os.ModeSymlink == 0:
		f.warn("the discovery directory is not a directory; model lists are kept in memory only", "dir", dir)
		return f
	}
	canonical, err := filekit.CanonicalDir(dir)
	if err != nil {
		f.warn("the discovery directory cannot be canonicalized; model lists are kept in memory only", "dir", dir, "err", err)
		return f
	}
	info, err = os.Stat(canonical)
	if err != nil || !info.IsDir() {
		f.warn("the canonical discovery path is not a usable directory; model lists are kept in memory only", "dir", canonical, "err", err)
		return f
	}
	f.dir = canonical
	return f
}

func (f *discoveryFiles) enabled() bool { return f.dir != "" }

func (f *discoveryFiles) warn(msg string, args ...any) {
	f.count("model_discovery_file_failed")
	f.log.Warn(msg, args...)
}

func (f *discoveryFiles) lock(id string) *sync.Mutex {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.locks[id]
	if m == nil {
		m = &sync.Mutex{}
		f.locks[id] = m
	}
	return m
}

func validListID(id string) bool {
	return id != "" && !strings.HasPrefix(id, ".") && listFileIDRule.MatchString(id)
}

func (f *discoveryFiles) path(id string) string {
	if !validListID(id) {
		return ""
	}
	return filepath.Join(f.dir, id+listFileSuffix)
}

func (f *discoveryFiles) load(table *account.Table, lists func(adapter string) bool) {
	if !f.enabled() {
		return
	}
	views := map[string]account.DiscoveryAccount{}
	for _, v := range table.DiscoveryAccounts() {
		views[v.Account.ID] = v
	}
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		f.warn("the discovery directory cannot be read; existing model list files were not loaded", "dir", f.dir, "err", err)
		return
	}
	keep := map[string]struct{}{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, listFileSuffix) || strings.HasPrefix(name, ".") {
			continue
		}
		id := strings.TrimSuffix(name, listFileSuffix)
		if !listFileIDRule.MatchString(id) {
			continue
		}
		v, known := views[id]
		if !known {
			continue
		}
		keep[id] = struct{}{}
		f.loadOne(table, v, lists)
	}
	if len(table.Accounts()) == 0 {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, listFileSuffix) || strings.HasPrefix(name, ".") {
			continue
		}
		id := strings.TrimSuffix(name, listFileSuffix)
		if !listFileIDRule.MatchString(id) {
			continue
		}
		if _, kept := keep[id]; kept {
			continue
		}
		f.remove(id)
	}
}

func (f *discoveryFiles) loadOne(table *account.Table, v account.DiscoveryAccount, lists func(adapter string) bool) (loaded bool) {
	defer func() {
		if !loaded {
			f.count("model_discovery_invalid")
		}
	}()
	id := v.Account.ID
	p := f.path(id)
	if p == "" {
		f.log.Info("a model list file name is not a valid account ID; it is not loaded and not deleted", "account", id)
		return
	}
	raw, err := os.ReadFile(p) //nolint:gosec
	if err != nil {
		f.log.Info("a model list file cannot be read; it is not loaded and not deleted", "account", id, "err", err)
		return
	}
	lf, err := decodeListFile(raw)
	if err != nil {
		f.log.Info("a model list file is not valid; it is not loaded and not deleted", "account", id, "err", err)
		return
	}
	switch {
	case lf.Version != listFileVersion:
		f.log.Info("a model list file has an unknown version; it is not loaded and not deleted", "account", id, "version", lf.Version)
		return
	case lf.Account != id:
		f.log.Info("a model list file names another account; it is not loaded and not deleted", "account", id, "named", lf.Account)
		return
	case !lists(v.Account.Adapter):
		f.log.Info("the adapter of an account cannot list models; its model list file is not loaded and not deleted", "account", id, "adapter", v.Account.Adapter)
		return
	case lf.Identity != v.Identity:
		f.log.Info("a model list file belongs to another list identity; it is not loaded and not deleted", "account", id)
		return
	case len(lf.Models) == 0 || len(lf.Models) > account.MaxListedNames:
		f.log.Info("a model list file has no usable number of models; it is not loaded and not deleted", "account", id, "models", len(lf.Models))
		return
	}
	kept, dropped := account.ValidateNames(lf.Models)
	if dropped > 0 || len(kept) == 0 {
		f.log.Info("a model list file has names that do not pass validation; it is not loaded and not deleted", "account", id)
		return
	}
	at, err := time.Parse(time.RFC3339, lf.FetchedAt)
	if err != nil {
		f.log.Info("a model list file has no valid fetch time; it is not loaded and not deleted", "account", id)
		return
	}
	if err := table.LoadModelList(id, v.Identity, kept, at.UTC()); err != nil {
		f.log.Info("a model list file cannot be applied; it is not loaded and not deleted", "account", id, "err", err)
		return
	}
	loaded = true
	return loaded
}

func decodeListFile(raw []byte) (listFile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var lf listFile
	if err := dec.Decode(&lf); err != nil {
		return listFile{}, fmt.Errorf("decode the model list file: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return listFile{}, errors.New("the model list file has data after its JSON object")
	}
	return lf, nil
}

func (f *discoveryFiles) sink() account.ListSink {
	return func(id, identity string, names []string, fetchedAt time.Time) {
		if !f.enabled() {
			return
		}
		if names == nil {
			f.remove(id)
			return
		}
		f.write(id, identity, names, fetchedAt)
	}
}

func (f *discoveryFiles) write(id, identity string, names []string, fetchedAt time.Time) {
	p := f.path(id)
	if p == "" {
		return
	}
	m := f.lock(id)
	m.Lock()
	defer m.Unlock()
	body, err := json.Marshal(listFile{
		Version:   listFileVersion,
		Account:   id,
		Identity:  identity,
		FetchedAt: fetchedAt.UTC().Format(time.RFC3339),
		Models:    names,
	})
	if err != nil {
		f.warn("a model list file cannot be encoded; the list stays in memory", "account", id, "err", err)
		return
	}
	if err := filekit.WriteFile(p, body, listFilePerm); err != nil {
		f.warn("a model list file cannot be written; the list stays in memory", "account", id, "err", err)
	}
}

func (f *discoveryFiles) remove(id string) {
	if !f.enabled() {
		return
	}
	p := f.path(id)
	if p == "" {
		return
	}
	m := f.lock(id)
	m.Lock()
	defer m.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		f.warn("a model list file cannot be deleted", "account", id, "err", err)
	}
}
