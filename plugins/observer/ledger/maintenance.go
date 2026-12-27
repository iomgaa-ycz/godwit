package ledger

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type packedSource struct {
	Source string
}

func (s *store) scanPacked(ctx context.Context, d dayFile, limit int64, visit func([]byte, int64)) (offset int64, last packedSource, err error) {
	offset = d.archiveBase
	if d.packedSize == 0 {
		return offset, last, nil
	}
	f, err := os.Open(filepath.Join(s.dir, d.day+".jsonl.gz"))
	if err != nil {
		return 0, last, fmt.Errorf("ledger: open compressed day: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	rd := bufio.NewReader(io.LimitReader(f, d.packedSize))
	for {
		if err := ctx.Err(); err != nil {
			return offset, last, fmt.Errorf("ledger: scan cancelled: %w", err)
		}
		z, err := gzip.NewReader(rd)
		if errors.Is(err, io.EOF) {
			return offset, last, nil
		}
		if err != nil {
			return offset, last, fmt.Errorf("ledger: read compressed member: %w", err)
		}
		z.Multistream(false)
		last = packedSource{}
		if z.Comment != "" {
			if err := json.Unmarshal([]byte(z.Comment), &last); err != nil {
				last = packedSource{}
			}
		}
		offset, err = lines(ctx, z, offset, limit, visit)
		err = errors.Join(err, z.Close())
		if err != nil {
			return offset, last, fmt.Errorf("ledger: scan compressed member: %w", err)
		}
	}
}

func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	var total int64
	buf := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return total, fmt.Errorf("ledger: copy cancelled: %w", err)
		}
		n, rerr := src.Read(buf)
		if err := ctx.Err(); err != nil {
			return total, fmt.Errorf("ledger: copy cancelled: %w", err)
		}
		if n > 0 {
			written, err := dst.Write(buf[:n])
			total += int64(written)
			if err != nil {
				return total, fmt.Errorf("ledger: write copied bytes: %w", err)
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if errors.Is(rerr, io.EOF) {
			return total, nil
		}
		if rerr != nil {
			return total, fmt.Errorf("ledger: read copied bytes: %w", rerr)
		}
	}
}

func copyFile(ctx context.Context, dst io.Writer, path string, offset, size int64) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("ledger: copy cancelled: %w", err)
	}
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		return fmt.Errorf("ledger: open copy source: %w", err)
	}
	_, err = f.Seek(offset, io.SeekStart)
	if err == nil {
		var n int64
		n, err = copyContext(ctx, dst, io.LimitReader(f, size))
		if err == nil && n != size {
			err = io.ErrUnexpectedEOF
		}
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return fmt.Errorf("ledger: copy day file: %w", err)
	}
	return nil
}

func (s *store) compressDay(ctx context.Context, day string) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("ledger: compression cancelled: %w", err)
	}
	d, err := s.stageDay(ctx, day)
	if err != nil || d.source == "" {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".ledger-compress-*")
	if err != nil {
		return fmt.Errorf("ledger: create compressed output: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err := os.Remove(tmpName); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.failure(true)
		}
	}()
	archive := filepath.Join(s.dir, day+".jsonl.gz")
	if d.packedSize > 0 {
		err = copyFile(ctx, tmp, archive, 0, d.packedSize)
	}
	if err == nil && !d.sourcePacked {
		z := gzip.NewWriter(tmp)
		marker, merr := json.Marshal(packedSource{Source: d.source})
		if merr != nil {
			err = merr
		} else {
			z.Comment = string(marker)
			err = copyFile(ctx, z, filepath.Join(s.dir, d.source), 0, d.sourceSize)
		}
		err = errors.Join(err, z.Close())
	}
	info, serr := tmp.Stat()
	err = errors.Join(err, serr, ctx.Err())
	if err == nil {
		err = tmp.Sync()
	}
	err = errors.Join(err, tmp.Close())
	if err != nil {
		return fmt.Errorf("ledger: compress day: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("ledger: publish cancelled: %w", err)
	}
	published, err := publishArchive(tmpName, archive)
	return s.finishPublish(day, d, info.Size(), published, err)
}

func (s *store) finishPublish(day string, d dayFile, packedSize int64, published bool, publishErr error) error {
	if published {
		s.ioMu.Lock()
		current := s.days[day]
		current.packedSize = packedSize
		current.unpackedSize += d.pendingSize()
		current.sourcePacked = true
		current.lastSource = d.source
		s.ioMu.Unlock()
	}
	if publishErr != nil {
		return publishErr
	}
	if err := os.Remove(filepath.Join(s.dir, d.source)); err != nil {
		return fmt.Errorf("ledger: remove packed source: %w", err)
	}
	s.ioMu.Lock()
	current := s.days[day]
	current.source, current.sourceSize, current.sourcePacked = "", 0, false
	s.ioMu.Unlock()
	return nil
}

func (s *store) maintain(ctx context.Context, now time.Time) {
	s.ioMu.Lock()
	var days []string
	pending := map[string]bool{}
	for day, d := range s.days {
		days = append(days, day)
		pending[day] = d.deletePending
	}
	s.ioMu.Unlock()
	slices.Sort(days)
	today := now.Local().Format(dayLayout)
	for _, day := range days {
		if ctx.Err() != nil {
			return
		}
		if day < today && !pending[day] {
			if err := s.compressDay(ctx, day); err != nil {
				if ctx.Err() == nil {
					s.failure(true)
				}
			}
		}
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	oldest := now.Local().AddDate(0, 0, -cfg.RetentionDays+1).Format(dayLayout)
	s.ioMu.Lock()
	var total int64
	sizes := map[string]int64{}
	for day, d := range s.days {
		sizes[day] = d.rawSize + d.packedSize + d.sourceSize
		total += sizes[day]
	}
	s.ioMu.Unlock()
	for _, day := range days {
		if ctx.Err() != nil {
			return
		}
		if day >= today || (!pending[day] && day >= oldest && (cfg.RetentionMiB == 0 || total <= cfg.RetentionMiB<<20)) {
			continue
		}
		err := s.deleteDay(ctx, day)
		s.ioMu.Lock()
		var remaining int64
		if d := s.days[day]; d != nil {
			remaining = d.rawSize + d.packedSize + d.sourceSize
		}
		s.ioMu.Unlock()
		total -= sizes[day] - remaining
		if err != nil && ctx.Err() == nil {
			s.failure(true)
		}
	}
}

func (s *store) deleteDay(ctx context.Context, day string) error {
	tok, err := s.reserveCommand(ctx)
	if err != nil {
		return err
	}
	defer s.releaseToken(tok)
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	if err := s.removeArchives(tok, day); err != nil {
		return err
	}
	return s.removeRaw(tok, day)
}

func removeFile(path, what string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ledger: %s: %w", what, err)
	}
	return nil
}

func (s *store) removeArchives(tok *token, day string) error {
	s.ioMu.Lock()
	d := s.days[day]
	var source string
	var sourceSize, unpackedSize int64
	var sourcePacked bool
	if d != nil {
		d.deletePending = true
		source, sourceSize, sourcePacked, unpackedSize = d.source, d.sourceSize, d.sourcePacked, d.unpackedSize
	}
	s.ioMu.Unlock()
	if d == nil {
		if err := removeFile(filepath.Join(s.dir, day+".jsonl.gz"), "delete day"); err != nil {
			return s.abortDelete(tok, day, err)
		}
		return nil
	}
	if sourcePacked {
		if err := removeFile(filepath.Join(s.dir, source), "delete packed source"); err != nil {
			return s.abortDelete(tok, day, err)
		}
		s.ioMu.Lock()
		d.source, d.sourceSize, d.sourcePacked = "", 0, false
		s.ioMu.Unlock()
		source, sourceSize = "", 0
	}
	if err := removeFile(filepath.Join(s.dir, day+".jsonl.gz"), "delete day"); err != nil {
		return s.abortDelete(tok, day, err)
	}
	s.ioMu.Lock()
	d.archiveBase = unpackedSize
	d.packedSize = 0
	s.ioMu.Unlock()
	if source == "" {
		return nil
	}
	if err := removeFile(filepath.Join(s.dir, source), "delete day"); err != nil {
		return s.abortDelete(tok, day, err)
	}
	s.ioMu.Lock()
	d.archiveBase = unpackedSize + sourceSize
	d.unpackedSize = d.archiveBase
	d.source, d.sourceSize = "", 0
	s.ioMu.Unlock()
	return nil
}

func (s *store) abortDelete(tok *token, day string, cause error) error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	s.submit(tok, s.dayCommandLocked(day))
	return cause
}

func (s *store) removeRaw(tok *token, day string) error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if err := os.Remove(filepath.Join(s.dir, day+".jsonl")); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.submit(tok, s.dayCommandLocked(day))
		return fmt.Errorf("ledger: delete day: %w", err)
	}
	delete(s.days, day)
	if !s.submit(tok, &item{kind: itemDay, day: day, drop: true}) {
		return errPipelineClosed
	}
	return nil
}

func (s *store) dayCommandLocked(day string) *item {
	if d := s.days[day]; d != nil {
		return &item{kind: itemDay, day: day, state: d.state()}
	}
	return &item{kind: itemDay, day: day, drop: true}
}
