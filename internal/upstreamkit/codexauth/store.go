package codexauth

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type entry struct {
	record    *Record
	permanent *RefreshError
	flight    *flight
	dirty     bool
}

type state struct {
	mu      sync.Mutex
	records map[string]*entry
	dirs    map[string]*Store
}

var process = newState()

func newState() *state { return &state{records: map[string]*entry{}, dirs: map[string]*Store{}} }

type Store struct {
	dir     string
	state   *state
	client  *Client
	release func() error
	closed  bool
	pending sync.WaitGroup
}

func Open(dir string) (*Store, error) { return open(dir, process, NewClient()) }

func ActiveDirs() []string { return process.activeDirs() }

func (g *state) activeDirs() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	dirs := make([]string, 0, len(g.dirs))
	for dir := range g.dirs {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	return dirs
}

func CachedTokens(seed []byte) []contract.Credential {
	process.mu.Lock()
	defer process.mu.Unlock()
	e := process.records[Fingerprint(seed)]
	if e == nil || e.record == nil {
		return nil
	}
	r := e.record
	return []contract.Credential{r.AccessToken, r.RefreshToken, r.IDToken}
}

func open(dir string, group *state, client *Client) (*Store, error) {
	resolved, err := filekit.ResolveDir(dir)
	if err != nil {
		return nil, fmt.Errorf("codex token directory: %w", err)
	}
	resolved, err = filekit.CanonicalDir(resolved)
	if err != nil {
		return nil, fmt.Errorf("codex token directory: %w", err)
	}
	group.mu.Lock()
	defer group.mu.Unlock()
	if group.dirs[resolved] != nil {
		return nil, errors.New("codex token directory is already open")
	}
	release, err := filekit.Lock(filepath.Join(resolved, "tokens"))
	if err != nil {
		return nil, fmt.Errorf("codex token directory lock: %w", err)
	}
	s := &Store{dir: resolved, state: group, client: client, release: release}
	var unloaded map[string]*Record
	if err = probe(resolved); err == nil {
		unloaded, err = group.unloadedRecords()
	}
	if err == nil {
		for key, e := range group.records {
			if e.record != nil {
				if err = s.write(key, *e.record); err != nil {
					break
				}
			}
		}
	}
	if err == nil {
		for key, r := range unloaded {
			if err = s.write(key, *r); err != nil {
				break
			}
		}
	}
	if err != nil {
		return nil, errors.Join(err, release())
	}
	for key, r := range unloaded {
		e := group.records[key]
		if e == nil {
			e = &entry{}
			group.records[key] = e
		}
		e.record, e.dirty = r, true
	}

	group.persist("")
	group.dirs[resolved] = s
	return s, nil
}

func (g *state) unloadedRecords() (map[string]*Record, error) {
	records := map[string]*Record{}
	for _, s := range g.dirs {
		files, err := os.ReadDir(s.dir)
		if err != nil {
			return nil, errors.New("read active codex token directory failed")
		}
		for _, f := range files {
			name := strings.TrimSuffix(f.Name(), ".bak")
			key, ok := strings.CutSuffix(name, ".token")
			if !ok || len(key) != 64 {
				continue
			}
			if _, err := hex.DecodeString(key); err != nil {
				continue
			}
			if e := g.records[key]; e != nil && (e.record != nil || e.permanent != nil || e.flight != nil) {
				continue
			}
			if records[key] != nil {
				continue
			}
			r, err := readCopyRecord(filepath.Join(s.dir, key+".token"))
			if err != nil {
				return nil, err
			}
			if r != nil {
				records[key] = r
			}
		}
	}
	return records, nil
}

func readCopyRecord(path string) (*Record, error) {
	for _, candidate := range []string{path, filekit.Bak(path)} {
		b, err := os.ReadFile(candidate) //nolint:gosec
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errors.New("read active codex token record failed")
		}
		if r, err := decodeRecord(b); err == nil {
			return &r, nil
		}
	}
	return nil, nil
}

func probe(dir string) error {
	f, err := os.CreateTemp(dir, ".codex-probe-*")
	if err != nil {
		return fmt.Errorf("probe codex token directory: %w", err)
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

func (s *Store) Close() error {
	s.state.mu.Lock()
	if s.closed {
		s.state.mu.Unlock()
		return nil
	}
	s.closed = true
	s.state.mu.Unlock()
	s.pending.Wait()
	s.client.http.CloseIdleConnections()
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	delete(s.state.dirs, s.dir)
	if err := s.release(); err != nil {
		return fmt.Errorf("close codex token directory: %w", err)
	}
	return nil
}

func (s *Store) read(key string) (*Record, error) {
	path := filepath.Join(s.dir, key+".token")
	valid := func(b []byte) error { _, err := decodeRecord(b); return err }
	b, why, err := filekit.Read(path, valid)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		slog.Error("codex token record unavailable", "fingerprint", key)

		var readErr *os.PathError
		if errors.Is(err, filekit.ErrUnreadable) && !errors.As(err, &readErr) {
			return nil, nil
		}
		return nil, errors.New("read codex token record failed")
	}
	if why != "" {
		slog.Warn("codex token record recovered from backup", "fingerprint", key)
	}
	r, err := decodeRecord(b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) write(key string, r Record) error {
	b, err := r.AuthJSON()
	if err != nil {
		return err
	}
	path := filepath.Join(s.dir, key+".token")
	valid := func(b []byte) error { _, err := decodeRecord(b); return err }
	aside, err := filekit.Keep(path, valid, 0o600, time.Now())
	if err != nil {
		return errors.New("preserve codex token record failed")
	}
	if aside.Path != "" {
		slog.Warn("invalid codex token record saved aside", "fingerprint", key)
	}
	if filekit.WriteFile(path, b, 0o600) != nil {
		return errors.New("write codex token record failed")
	}
	return nil
}

func (g *state) persist(accountID string) {
	for key, e := range g.records {
		if !e.dirty || e.record == nil {
			continue
		}
		failed := false
		for _, s := range g.dirs {
			if s.write(key, *e.record) != nil {
				failed = true
				slog.Error("write codex token record failed; retaining current tokens in memory", "account_id", accountID, "fingerprint", key)
			}
		}
		e.dirty = failed
	}
}
