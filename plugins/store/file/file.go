package file

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const ID = "file"

const (
	fileName = "state.json"

	version = 2

	perm fs.FileMode = 0o600
)

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"store"}, Builtin: true, Apply: apply})
}

type config struct {
	Dir string `json:"dir"`
}

type store struct {
	path string
}

func apply(ctx contract.Ctx) error {
	path, err := parse(ctx.Config())
	if err != nil {
		return err
	}
	release, err := filekit.Lock(path)
	if err != nil {
		return lockError(filepath.Dir(path), err)
	}
	ctx.OnDispose(func() {
		if err := release(); err != nil {
			slog.Error("could not let go of the state directory lock", "plugin", ID, "dir", filepath.Dir(path), "err", err)
		}
	})
	if err := probe(filepath.Dir(path)); err != nil {
		return err
	}
	undo, err := ctx.Registry().Store(&store{path: path})
	if err != nil {
		return fmt.Errorf("%s: register store: %w", ID, err)
	}
	ctx.OnDispose(undo)
	return nil
}

func lockError(dir string, err error) error {
	if errors.Is(err, filekit.ErrLocked) {
		return fmt.Errorf("%s: another Godwit process is using the state directory %s: %w", ID, dir, err)
	}
	return fmt.Errorf("%s: lock the state directory %s: %w", ID, dir, err)
}

func probe(dir string) error {
	f, err := os.CreateTemp(dir, "."+fileName+".*")
	if err != nil {
		return fmt.Errorf("%s: write a probe file in %s: create: %w", ID, dir, err)
	}
	step := "write"
	_, err = f.Write([]byte("godwit"))
	if err == nil {
		step, err = "sync", f.Sync()
	}
	if cerr := f.Close(); err == nil && cerr != nil {
		step, err = "close", cerr
	}
	if err != nil {
		err = fmt.Errorf("%s: write a probe file in %s: %s: %w", ID, dir, step, err)
		if rerr := os.Remove(f.Name()); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return err
	}
	if err := os.Remove(f.Name()); err != nil {
		return fmt.Errorf("%s: write a probe file in %s: remove: %w", ID, dir, err)
	}
	return nil
}

func parse(raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", fmt.Errorf("%s: no configuration; it must give dir, the directory for %s", ID, fileName)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c config
	if err := dec.Decode(&c); err != nil {
		return "", fmt.Errorf("%s: decode configuration: %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%s: configuration has data after its JSON object", ID)
	}
	if c.Dir == "" {
		return "", fmt.Errorf("%s: dir is not set; it must name the directory for %s", ID, fileName)
	}
	dir, err := filekit.ResolveDir(c.Dir)
	if err != nil {
		return "", fmt.Errorf("%s: dir %q: %w", ID, c.Dir, err)
	}

	dir, err = filekit.CanonicalDir(dir)
	if err != nil {
		return "", fmt.Errorf("%s: dir %q: %w", ID, c.Dir, err)
	}
	return filepath.Join(dir, fileName), nil
}

func (s *store) Load(ctx context.Context) (contract.State, error) {
	if err := ctx.Err(); err != nil {
		return contract.State{}, fmt.Errorf("load state %s: %w", s.path, err)
	}
	if err := s.checkVersion(); err != nil {
		return contract.State{}, fmt.Errorf("load state: %w", err)
	}
	b, why, err := filekit.Read(s.path, valid)
	if errors.Is(err, fs.ErrNotExist) {
		s.warnNoFile()
		return contract.State{}, nil
	}
	if err != nil {
		return contract.State{}, fmt.Errorf("load state: %w", err)
	}
	if why != "" {
		slog.Warn("state file is not valid; read its backup instead",
			"path", s.path, "backup", filekit.Bak(s.path), "why", why)
	}
	st, err := decode(b)
	if err != nil {
		return contract.State{}, fmt.Errorf("load state %s: %w", s.path, err)
	}
	return st, nil
}

func (s *store) warnNoFile() {
	bak := filekit.Bak(s.path)
	_, err := os.Stat(bak)
	switch {
	case err == nil:
		slog.Warn("state file is not there but its backup is: treated as a first start and did not read the backup; "+
			"if this is not the first start, the state file may have been removed by mistake",
			"path", s.path, "backup", bak)
	case !errors.Is(err, fs.ErrNotExist):
		slog.Warn("state file is not there and its backup could not be looked for: treated as a first start",
			"path", s.path, "backup", bak, "err", err)
	}
}

func (s *store) Save(ctx context.Context, st contract.State) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("save state %s: %w", s.path, err)
	}
	b, err := encode(st)
	if err != nil {
		return fmt.Errorf("save state %s: %w", s.path, err)
	}
	if err := s.checkVersion(); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	aside, err := filekit.Keep(s.path, valid, perm, time.Now())
	if aside.Path != "" {
		slog.Warn("state file was not valid; kept a copy of it before writing over it",
			"path", s.path, "copy", aside.Path, "why", aside.Why)
	}
	if err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	if err := filekit.WriteFile(s.path, b, perm); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}

func (s *store) checkVersion() error {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read state: %w", err)
	}

	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(b, &header); err == nil && header.Version != 0 && header.Version != version {
		ve := &versionError{version: header.Version}
		return fmt.Errorf("%s: %w: %w", s.path, filekit.ErrUnreadable, ve)
	}
	_, err = decode(b)
	var ve *versionError
	if errors.As(err, &ve) && ve.version != 0 {
		return fmt.Errorf("%s: %w: %w", s.path, filekit.ErrUnreadable, ve)
	}

	return nil
}

type versionError struct{ version int }

func (e *versionError) Error() string {
	return fmt.Sprintf("decode state: version %d, but this build reads version %d only", e.version, version)
}

type fileState struct {
	Version    int            `json:"version"`
	Cooldowns  []fileCooldown `json:"cooldowns"`
	Quotas     []fileQuota    `json:"quotas"`
	Affinities []fileAffinity `json:"affinities"`
}

type fileCooldown struct {
	AccountID             string    `json:"account_id"`
	Model                 string    `json:"model"`
	UpstreamModel         string    `json:"upstream_model"`
	Until                 time.Time `json:"until"`
	UntilCredentialChange bool      `json:"until_credential_change"`
	CredentialVersion     string    `json:"credential_version"`
	RateLimit             bool      `json:"rate_limit"`
	RateCount             int       `json:"rate_count"`
	AuthFailure           bool      `json:"auth_failure"`
}

type fileQuota struct {
	AccountID  string        `json:"account_id"`
	Windows    []fileWindow  `json:"windows"`
	Balances   []fileBalance `json:"balances,omitempty"`
	ObservedAt time.Time     `json:"observed_at"`
}

type fileBalance struct {
	Currency string `json:"currency"`
	Total    string `json:"total"`
	Granted  string `json:"granted"`
	ToppedUp string `json:"topped_up"`
}

type fileWindow struct {
	Name   string    `json:"name"`
	Used   float64   `json:"used"`
	Resets time.Time `json:"resets"`
	SpanNS int64     `json:"span_ns"`
}

type fileAffinity struct {
	Session    string    `json:"session"`
	AccountID  string    `json:"account_id"`
	Model      string    `json:"model"`
	Turn       int       `json:"turn"`
	CacheRead  int64     `json:"cache_read"`
	CacheWrite int64     `json:"cache_write"`
	At         time.Time `json:"at"`
}

func encode(st contract.State) ([]byte, error) {
	f := fileState{
		Version:    version,
		Cooldowns:  make([]fileCooldown, 0, len(st.Cooldowns)),
		Quotas:     make([]fileQuota, 0, len(st.Quotas)),
		Affinities: make([]fileAffinity, 0, len(st.Affinities)),
	}
	for _, c := range st.Cooldowns {
		if (c.Model == "") != (c.UpstreamModel == "") {
			return nil, errors.New("encode state: cooldown model and upstream_model must both be set or both be empty")
		}
		f.Cooldowns = append(f.Cooldowns, fileCooldown{
			AccountID:             c.AccountID,
			Model:                 c.Model,
			UpstreamModel:         c.UpstreamModel,
			Until:                 c.Until.UTC(),
			UntilCredentialChange: c.UntilCredentialChange,
			CredentialVersion:     string(c.CredentialVersion),
			RateLimit:             c.RateLimit,
			RateCount:             c.RateCount,
			AuthFailure:           c.AuthFailure,
		})
	}
	for _, q := range st.Quotas {
		fq := fileQuota{
			AccountID:  q.AccountID,
			Windows:    make([]fileWindow, 0, len(q.Windows)),
			ObservedAt: q.ObservedAt.UTC(),
		}
		for _, w := range q.Windows {
			fq.Windows = append(fq.Windows, fileWindow{
				Name:   w.Name,
				Used:   w.Used,
				Resets: w.Resets.UTC(),
				SpanNS: int64(w.Span),
			})
		}
		for _, b := range q.Balances {
			fq.Balances = append(fq.Balances, fileBalance{b.Currency, b.Total, b.Granted, b.ToppedUp})
		}
		f.Quotas = append(f.Quotas, fq)
	}
	for _, a := range st.Affinities {
		f.Affinities = append(f.Affinities, fileAffinity{
			Session:    a.Session,
			AccountID:  a.AccountID,
			Model:      a.Model,
			Turn:       a.Turn,
			CacheRead:  a.CacheRead,
			CacheWrite: a.CacheWrite,
			At:         a.At.UTC(),
		})
	}
	b, err := json.Marshal(f)
	if err != nil {
		return nil, fmt.Errorf("encode state: %w", err)
	}
	return b, nil
}

func decode(b []byte) (contract.State, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var f fileState
	if err := dec.Decode(&f); err != nil {
		return contract.State{}, fmt.Errorf("decode state: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return contract.State{}, errors.New("decode state: data after the JSON object")
	}
	if f.Version != version {
		return contract.State{}, &versionError{version: f.Version}
	}
	var st contract.State
	for _, c := range f.Cooldowns {
		if (c.Model == "") != (c.UpstreamModel == "") {
			return contract.State{}, errors.New("decode state: cooldown model and upstream_model must both be set or both be empty")
		}
		st.Cooldowns = append(st.Cooldowns, contract.CooldownRecord{
			AccountID:             c.AccountID,
			Model:                 c.Model,
			UpstreamModel:         c.UpstreamModel,
			Until:                 c.Until,
			UntilCredentialChange: c.UntilCredentialChange,
			CredentialVersion:     contract.CredentialVersion(c.CredentialVersion),
			RateLimit:             c.RateLimit,
			RateCount:             c.RateCount,
			AuthFailure:           c.AuthFailure,
		})
	}
	for _, q := range f.Quotas {
		rec := contract.QuotaRecord{AccountID: q.AccountID, ObservedAt: q.ObservedAt}
		for _, w := range q.Windows {
			rec.Windows = append(rec.Windows, contract.QuotaWindow{
				Name:   w.Name,
				Used:   w.Used,
				Resets: w.Resets,
				Span:   time.Duration(w.SpanNS),
			})
		}
		for _, b := range q.Balances {
			rec.Balances = append(rec.Balances, contract.QuotaBalance{Currency: b.Currency, Total: b.Total, Granted: b.Granted, ToppedUp: b.ToppedUp})
		}
		st.Quotas = append(st.Quotas, rec)
	}
	for _, a := range f.Affinities {
		st.Affinities = append(st.Affinities, contract.AffinityRecord{
			Session:    a.Session,
			AccountID:  a.AccountID,
			Model:      a.Model,
			Turn:       a.Turn,
			CacheRead:  a.CacheRead,
			CacheWrite: a.CacheWrite,
			At:         a.At,
		})
	}
	return st, nil
}

func valid(b []byte) error {
	_, err := decode(b)
	return err
}
