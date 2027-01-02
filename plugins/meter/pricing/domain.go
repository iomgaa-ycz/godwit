package pricing

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const metaLimit = 1 << 10

type registry struct {
	mu       sync.Mutex
	sequence uint64
	domains  map[string]*domain
	leaders  map[pricingapi.CostsWriter]*instance
}

func newRegistry() *registry {
	return &registry{domains: map[string]*domain{}, leaders: map[pricingapi.CostsWriter]*instance{}}
}

type domain struct {
	dir      string
	refs     int
	currency string
	recorded bool
	root     *os.Root
	unlock   func() error
	log      *costLog
	catalogs feedSet[Catalog]
	rates    feedSet[ExchangeRates]
}

func (r *registry) join(p *instance) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sequence++
	p.sequence = r.sequence
	d := r.domains[p.config.dir]
	if d == nil {
		var err error
		if d, err = openDomain(p.env, p.config.dir); err != nil {
			return err
		}
	}
	if err := d.admit(p.config.currency); err != nil {
		if d.refs == 0 {
			err = errors.Join(err, d.close())
		}
		return err
	}
	r.domains[d.dir] = d
	d.refs++
	p.domain = d
	if p.config.catalogSync {
		p.catalogFeed = d.catalogs.join(p.config.catalogURL, p.updated)
	}
	return nil
}

func (r *registry) joinRates(p *instance) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.left {
		return
	}
	rates := &p.domain.rates
	f := rates.join(p.config.ratesURL, p.updated)
	p.ratesFeed.Store(f)
	if p.leading.Load() {
		rates.hold(f)
		f.refreshStale(p.env.now())
	}
}

func (r *registry) lead(p *instance) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := p.domain
	if d.log != nil {
		var meta *metaData
		if !d.recorded {
			meta = &metaData{Version: storedVersion, Currency: d.currency}
		}
		d.log.start(meta)
	}
	before := r.leaders[p.costs]
	if before != nil && before.sequence > p.sequence {
		return false
	}
	if before != nil {
		before.leading.Store(false)
		close(before.superseded)
	}
	r.leaders[p.costs] = p
	p.leading.Store(true)
	if d.log != nil {
		d.log.configure(logSettings{sequence: p.sequence, retention: p.config.retentionDays})
	}
	d.catalogs.hold(p.catalogFeed)
	d.rates.hold(p.ratesFeed.Load())
	return true
}

func (r *registry) leave(p *instance) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.leaders[p.costs] == p {
		delete(r.leaders, p.costs)
	}
	p.leading.Store(false)
	p.left = true
	d := p.domain
	d.catalogs.leave(p.catalogFeed, p.updated)
	d.rates.leave(p.ratesFeed.Load(), p.updated)
	if d.refs--; d.refs > 0 {
		return
	}
	delete(r.domains, d.dir)
	if err := d.close(); err != nil {
		slog.Warn(ID+": releasing the directory failed", "err", err)
	}
}

func openDomain(env *environment, dir string) (*domain, error) {
	d := &domain{dir: dir, unlock: func() error { return nil }}
	if dir != "" {
		var err error
		if d.unlock, err = filekit.Lock(filepath.Join(dir, ID)); err != nil {
			return nil, fmt.Errorf("lock the directory: %w", err)
		}
		if d.root, err = os.OpenRoot(dir); err != nil {
			return nil, errors.Join(fmt.Errorf("open the directory: %w", err), d.unlock())
		}
		if err := d.readMeta(); err != nil {
			return nil, errors.Join(err, d.close())
		}
		d.log = newCostLog(env, dir, d.root)
	}
	d.catalogs = feedSet[Catalog]{
		env: env, name: "catalog", file: "models.json", rules: env.catalog, parse: ParseCatalog, restore: ParseCatalog,
		dir: dir, root: d.root, feeds: map[string]*feed[Catalog]{},
	}
	d.rates = feedSet[ExchangeRates]{
		env: env, name: "exchange rates", file: "fxrate.json", rules: env.rates, parse: ParseReferenceRates, restore: parseStoredRates,
		dir: dir, root: d.root, feeds: map[string]*feed[ExchangeRates]{},
	}
	return d, nil
}

func (d *domain) readMeta() error {
	file, err := d.root.Open(metaFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", metaFile, err)
	}
	raw, err := readLimited(file, metaLimit)
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("%s: %w", metaFile, err)
	}
	var meta metaData
	if err := decodeStrict(raw, &meta); err != nil {
		return fmt.Errorf("%s: %w", metaFile, err)
	}
	if meta.Version != storedVersion || !currencyCode.MatchString(meta.Currency) {
		return fmt.Errorf("%s has format version %d and currency %q; this version writes format %d", metaFile, meta.Version, meta.Currency, storedVersion)
	}
	d.currency, d.recorded = meta.Currency, true
	return nil
}

func (d *domain) admit(currency string) error {
	if d.root == nil {
		return nil
	}
	if d.currency == "" {
		d.currency = currency
	}
	if d.currency != currency {
		return fmt.Errorf("the directory keeps costs in %s, not %s; use another directory for another currency", d.currency, currency)
	}
	file, err := os.CreateTemp(d.dir, "."+ID+"-probe-*")
	if err != nil {
		return fmt.Errorf("create a probe file: %w", err)
	}
	_, err = file.WriteString(ID)
	if err := errors.Join(err, file.Close(), os.Remove(file.Name())); err != nil {
		return fmt.Errorf("write and remove a probe file: %w", err)
	}
	return nil
}

func (d *domain) close() error {
	if d.log != nil {
		d.log.stop()
	}
	var err error
	if d.root != nil {
		err = d.root.Close()
	}
	return errors.Join(err, d.unlock())
}
