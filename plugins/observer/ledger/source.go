package ledger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

const sourcePrefix = ".ledger-source-"

func (d dayFile) pendingSize() int64 {
	if d.sourcePacked {
		return 0
	}
	return d.sourceSize
}

func (s *store) stageDay(ctx context.Context, day string) (dayFile, error) {
	tok, err := s.reserveCommand(ctx)
	if err != nil {
		return dayFile{}, err
	}
	defer s.releaseToken(tok)
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	d := s.days[day]
	if d == nil {
		return dayFile{}, errors.New("ledger: missing compression date")
	}
	if d.source != "" || d.rawSize == 0 {
		return *d, nil
	}
	raw := filepath.Join(s.dir, day+".jsonl")
	info, serr := os.Stat(raw)
	if serr != nil {
		return dayFile{}, fmt.Errorf("ledger: stat compression source: %w", serr)
	}
	if !info.Mode().IsRegular() {
		return dayFile{}, errors.New("ledger: compression source is not a regular file")
	}
	name := sourcePrefix + day + "-a"
	if name == d.lastSource {
		name = sourcePrefix + day + "-b"
	}
	path := filepath.Join(s.dir, name)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return dayFile{}, fmt.Errorf("ledger: compression source already exists: %w", errors.Join(err, os.ErrExist))
	}
	if err := os.Rename(raw, path); err != nil {
		return dayFile{}, fmt.Errorf("ledger: stage compression source: %w", err)
	}
	d.source, d.sourceSize = name, d.rawSize
	d.rawSize = 0
	d.bases = maps.Clone(d.bases)
	d.generation++
	d.bases[d.generation] = d.unpackedSize + d.sourceSize
	if !s.submit(tok, &item{kind: itemDay, day: day, state: d.state()}) {
		return dayFile{}, errPipelineClosed
	}
	return *d, nil
}
