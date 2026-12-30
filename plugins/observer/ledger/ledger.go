package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const ID = "ledger"

type config struct {
	Dir               string `json:"dir"`
	RetentionDays     int    `json:"retention_days"`
	RetentionMiB      int64  `json:"retention_mib"`
	IndexMaxCalls     int    `json:"index_max_calls"`
	MaxLineMiB        int    `json:"max_line_mib"`
	IndexMaxMiB       int    `json:"index_max_mib"`
	IndexMaxEventsMiB int64  `json:"index_max_events_mib"`

	costs pricingapi.Costs

	eventEncode func(*eventIndex, []tailRow) (*eventBlock, error)
	eventDecode func(*eventBlock) ([]eventRow, error)
}

const (
	defaultMaxLineMiB = 2
	maxLineMiBLimit   = 8
)

func lineLimitBytes(mib int) int64 {
	if mib <= 0 {
		mib = defaultMaxLineMiB
	}
	return int64(mib) << 20
}

func suggestedDetailLimit(mib int) string {
	if mib <= 1 {
		return "64"
	}
	return "96"
}

var shared = struct {
	sync.Mutex
	stores map[string]*store
}{stores: map[string]*store{}}

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"observer"}, Builtin: true, Requires: []string{pricingapi.ServiceCosts}, Provides: []string{ledgerapi.ServiceName}, Apply: apply})
}

func parse(raw json.RawMessage) (config, error) {
	c := config{RetentionDays: 30, IndexMaxCalls: 1150000, MaxLineMiB: defaultMaxLineMiB, IndexMaxEventsMiB: defaultEventMiB}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("ledger: configuration: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return c, errors.New("ledger: trailing configuration data")
	}
	if err := rejectNulls(raw); err != nil {
		return c, err
	}
	if c.Dir == "" || c.RetentionDays <= 0 || c.RetentionMiB < 0 || c.RetentionMiB > math.MaxInt64>>20 || c.IndexMaxCalls <= 0 {
		return c, errors.New("ledger: dir is required; retention_days and index_max_calls must be positive, retention_mib must be a nonnegative MiB count")
	}
	if c.MaxLineMiB < 1 || c.MaxLineMiB > maxLineMiBLimit {
		return c, errors.New("ledger: max_line_mib must be a whole number from 1 to 8")
	}
	if c.IndexMaxMiB < 0 || c.IndexMaxMiB > math.MaxInt>>20 {
		return c, errors.New("ledger: index_max_mib must be a nonnegative MiB count")
	}
	if c.IndexMaxEventsMiB < 1 || c.IndexMaxEventsMiB > math.MaxInt64>>20 {
		return c, errors.New("ledger: index_max_events_mib must be a positive MiB count")
	}
	var err error
	c.Dir, err = filekit.ResolveDir(c.Dir)
	if err == nil {
		c.Dir, err = filekit.CanonicalDir(c.Dir)
	}
	if err != nil {
		return c, fmt.Errorf("ledger: directory: %w", err)
	}
	return c, nil
}

func rejectNulls(raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("ledger: configuration: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return fmt.Errorf("ledger: configuration: %w", err)
		}
		name, ok := key.(string)
		if !ok {
			return errors.New("ledger: configuration keys must be strings")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return fmt.Errorf("ledger: configuration: %w", err)
		}
		if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			continue
		}
		for _, field := range []string{"max_line_mib", "index_max_mib", "index_max_events_mib"} {
			if strings.EqualFold(name, field) {
				return fmt.Errorf("ledger: %s is null; write a whole number or leave the field out", field)
			}
		}
	}
	return nil
}

func apply(ctx contract.Ctx) error {
	c, err := parse(ctx.Config())
	if err != nil {
		return err
	}
	service, _ := ctx.Service(pricingapi.ServiceCosts)
	costs, ok := service.(pricingapi.Costs)
	if !ok {
		return fmt.Errorf("ledger: the host service %s gives no costs", pricingapi.ServiceCosts)
	}
	c.costs = costs
	s, version, err := acquire(c)
	if err != nil {
		return err
	}
	ctx.OnDispose(func() { release(s) })
	if err := ctx.Go("ledger-maintenance", func(ctx context.Context) error {
		s.activate(ctx, c, version)
		s.start(ctx)
		return nil
	}); err != nil {
		return fmt.Errorf("ledger: register maintenance: %w", err)
	}
	if err := ctx.Provide(ledgerapi.ServiceName, s); err != nil {
		return fmt.Errorf("ledger: provide query: %w", err)
	}
	if _, err := ctx.Registry().RecordObserver(ID, s); err != nil {
		return fmt.Errorf("ledger: register observer: %w", err)
	}
	return nil
}

func probe(dir string) error {
	f, err := os.CreateTemp(dir, ".ledger-probe-*")
	if err != nil {
		return fmt.Errorf("ledger: create probe: %w", err)
	}
	_, err = f.Write([]byte("godwit"))
	err = errors.Join(err, f.Close(), os.Remove(f.Name()))
	if err != nil {
		return fmt.Errorf("ledger: write and remove probe: %w", err)
	}
	return nil
}

func acquire(c config) (*store, uint64, error) {
	shared.Lock()
	defer shared.Unlock()
	if err := probe(c.Dir); err != nil {
		return nil, 0, err
	}
	if s := shared.stores[c.Dir]; s != nil {
		s.refs++
		s.nextConfig++
		return s, s.nextConfig, nil
	}
	unlock, err := filekit.Lock(filepath.Join(c.Dir, "ledger"))
	if err != nil {
		return nil, 0, fmt.Errorf("ledger: lock directory: %w", err)
	}
	s, err := openStore(c, unlock)
	if err != nil {
		return nil, 0, errors.Join(err, unlock())
	}
	s.refs, s.nextConfig = 1, 1
	shared.stores[c.Dir] = s
	return s, s.nextConfig, nil
}

func (s *store) activate(ctx context.Context, c config, configVersion uint64) {
	tok, err := s.reserveCommand(ctx)
	if err != nil {
		return
	}
	defer s.releaseToken(tok)
	s.mu.Lock()
	if configVersion <= s.appliedConfig {
		s.mu.Unlock()
		return
	}
	s.appliedConfig = configVersion
	s.cfg = c
	s.maxLine.Store(lineLimitBytes(c.MaxLineMiB))
	accepted := s.submit(tok, &item{kind: itemHot, cfg: c})
	mib := int(s.maxLine.Load() >> 20)
	s.mu.Unlock()
	if !accepted {
		return
	}
	if mib != defaultMaxLineMiB || c.IndexMaxMiB != 0 {
		slog.Info("ledger: line limit in force", "max_line_mib", mib, "detail_limit_max", suggestedDetailLimit(mib))
	}
}

func release(s *store) {
	shared.Lock()
	defer shared.Unlock()
	s.refs--
	if s.refs != 0 {
		return
	}
	s.stop()
	delete(shared.stores, s.dir)
	if err := s.unlock(); err != nil {
		slog.Warn("ledger: unlock failed", "err", err)
	}
}
