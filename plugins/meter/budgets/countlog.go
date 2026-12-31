package budgets

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

const (
	metaFile      = "meta.json"
	countPrefix   = "count-"
	countSuffix   = ".jsonl"
	storedVersion = 1
	privateAccess = 0o600

	flushEvery    = time.Second
	flushLines    = 256
	batchLines    = 4096
	queueLines    = 65536
	snapshotEvery = time.Minute
)

var currencyCode = regexp.MustCompile(`^([A-Z]{3})?$`)

type metaData struct {
	Version  int    `json:"version"`
	Currency string `json:"currency"`
}

type countLog struct {
	domain   *domain
	recorded bool

	file *os.File
	day  string

	due     bool
	changes uint64
	merges  uint64
	pruned  string
}

func (d *domain) readMeta() error {
	raw, err := d.root.ReadFile(metaFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", metaFile, err)
	}
	var meta metaData
	if err := jsonv2.Unmarshal(raw, &meta, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%s: %w", metaFile, err)
	}
	if meta.Version != storedVersion || !currencyCode.MatchString(meta.Currency) {
		return fmt.Errorf("%s has format version %d and currency %q; this version reads format %d", metaFile, meta.Version, meta.Currency, storedVersion)
	}
	d.log.recorded = true
	d.lockCurrency(meta.Currency)
	return nil
}

func (l *countLog) run() {
	d := l.domain
	defer close(d.written)
	save := d.env.after(snapshotEvery)
	for {
		select {
		case <-d.env.after(flushEvery):
		case <-d.kick:
		case <-save:
			l.due, save = true, d.env.after(snapshotEvery)
		case <-d.stopping:
			<-d.scanned
			l.due = true
			l.turn()
			if err := l.closeFile(); err != nil {
				d.failed(err, false)
			}
			return
		}
		l.turn()
	}
}

func (l *countLog) turn() {
	d := l.domain
	lines, errorsBefore, shot := d.capture(l)
	if err := protect(func() error { return l.flush(lines) }); err != nil {
		d.failed(errors.Join(err, l.closeFile()), true)
		return
	}
	if !d.recovered(errorsBefore) {
		return
	}
	if shot != nil {
		l.due = false
		if err := protect(func() error { return l.save(shot) }); err != nil {
			d.failed(err, false)
		}
	}
	if err := protect(l.prune); err != nil {
		d.failed(err, false)
	}
}

func protect(step func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return step()
}

func (d *domain) failed(err error, stuck bool) {
	d.mu.Lock()
	now := d.tick()
	d.writeErrors++
	d.lastErrorAt = now
	if stuck && d.failingSince.IsZero() {
		d.failingSince = now
	}
	d.mu.Unlock()
	d.failures.raise(d.env.now(), "", "err", err)
}

func (d *domain) recovered(errorsBefore uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.writeErrors != errorsBefore {
		return false
	}
	d.failingSince = time.Time{}
	return true
}

func (l *countLog) flush(lines int) error {
	for lines > 0 {
		batch, day, size := l.domain.batch(lines)
		size, err := l.append(batch, day, size)
		if err != nil {
			return err
		}
		l.domain.persisted(len(batch), day, size)
		lines -= len(batch)
	}
	return nil
}

func (d *domain) batch(lines int) (batch []*countLine, day string, size int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	batch = d.pending[:min(lines, batchLines)]
	day = batch[0].At.Format(time.DateOnly)
	if end := slices.IndexFunc(batch, func(l *countLine) bool { return l.At.Format(time.DateOnly) != day }); end > 0 {
		batch = batch[:end]
	}
	return batch, day, d.sizes[day]
}

func (d *domain) persisted(lines int, day string, size int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sizes[day] = size
	if d.pending = d.pending[lines:]; len(d.pending) == 0 {
		d.pending = nil
	}
}

func (l *countLog) append(batch []*countLine, day string, size int64) (int64, error) {
	data, currency, err := encodeLines(batch)
	if err != nil {
		return 0, err
	}
	if err := l.writeMeta(currency); err != nil {
		return 0, err
	}
	torn, err := l.open(day, size)
	if err != nil {
		return 0, err
	}
	if torn {
		data = slices.Insert(data, 0, '\n')
	}
	if _, err := l.file.WriteAt(data, size); err != nil {
		return 0, fmt.Errorf("append: %w", err)
	}
	if err := l.domain.env.sync(l.file); err != nil {
		return 0, fmt.Errorf("sync: %w", err)
	}
	return size + int64(len(data)), nil
}

func encodeLines(batch []*countLine) (data []byte, currency string, err error) {
	for _, line := range batch {
		raw, err := jsonv2.Marshal(line, jsontext.AllowInvalidUTF8(true))
		if err != nil {
			return nil, "", fmt.Errorf("encode a line: %w", err)
		}
		data = append(append(data, raw...), '\n')
		if currency == "" {
			currency = line.moneyCurrency()
		}
	}
	return data, currency, nil
}

func (l *countLog) writeMeta(seen string) error {
	d := l.domain
	currency := d.currency()
	if currency == "" && seen != "" {
		currency = d.set.Load().owner.currencyToLock(seen)
	}
	if l.recorded && currency == d.currency() {
		return nil
	}
	if err := l.replace(metaFile, metaData{Version: storedVersion, Currency: currency}); err != nil {
		return err
	}
	l.recorded = true
	d.lockCurrency(currency)
	return nil
}

func (l *countLog) replace(name string, content any) error {
	data, err := jsonv2.Marshal(content)
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	if err := filekit.WriteFile(filepath.Join(l.domain.place.dir, name), append(data, '\n'), privateAccess); err != nil {
		return fmt.Errorf("replace %s: %w", name, err)
	}
	return nil
}

func (l *countLog) open(day string, size int64) (torn bool, err error) {
	if l.file != nil && l.day == day {
		return false, nil
	}
	if err := l.closeFile(); err != nil {
		return false, err
	}
	file, err := l.domain.root.OpenFile(countPrefix+day+countSuffix, os.O_CREATE|os.O_RDWR, privateAccess)
	if err != nil {
		return false, fmt.Errorf("open: %w", err)
	}
	l.file, l.day = file, day
	if err := file.Truncate(size); err != nil {
		return false, fmt.Errorf("cut an unfinished batch: %w", err)
	}
	if size == 0 {
		return false, nil
	}
	var last [1]byte
	if _, err := file.ReadAt(last[:], size-1); err != nil {
		return false, fmt.Errorf("read the last byte: %w", err)
	}
	return last[0] != '\n', nil
}

func (l *countLog) closeFile() error {
	if l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	if err := file.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return nil
}

func (l *countLog) prune() error {
	d := l.domain
	d.mu.Lock()
	set, today, sizes := d.set.Load(), d.tick(), maps.Clone(d.sizes)
	ready := !d.anyWaiting() && d.merges == l.merges
	d.mu.Unlock()
	if set == nil || !ready {
		return nil
	}
	oldest := today.AddDate(0, 0, -set.owner.config.retentionDays).Format(time.DateOnly)
	if oldest == l.pruned {
		return nil
	}
	l.pruned = oldest
	var errs []error
	for day := range sizes {
		if day >= oldest {
			continue
		}
		if day == l.day {
			errs = append(errs, l.closeFile())
		}
		if err := d.root.Remove(countPrefix + day + countSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove an expired day: %w", err))
			continue
		}
		d.mu.Lock()
		delete(d.sizes, day)
		d.mu.Unlock()
	}
	return errors.Join(errs...)
}
