package codex

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	resetAutouseFile = "codex-reset-autouse.json"
	resetHistoryFile = "codex-resets-used.json"
)

type resetUse struct {
	AccountID string    `json:"account_id"`
	At        time.Time `json:"at"`
	Reason    string    `json:"reason"`
	Windows   int       `json:"windows_reset"`
}

type resetRecords struct {
	Spent        map[string]resetSpent `json:"accounts"`
	BlockedUntil time.Time             `json:"blocked_until,omitempty"`
}

func decodeResetWeeks(b []byte) (resetRecords, error) {
	var records resetRecords
	if json.Unmarshal(b, &records) != nil || records.Spent == nil {
		return records, errors.New("invalid codex weekly reset records")
	}
	for id, s := range records.Spent {
		if id == "" || s.At.IsZero() || !s.Until.After(s.At) || !s.Result.Restored {
			return resetRecords{}, errors.New("invalid codex weekly reset record")
		}
	}
	return records, nil
}

func decodeResetHistory(b []byte) ([]resetUse, error) {
	var uses []resetUse
	if json.Unmarshal(b, &uses) != nil || uses == nil {
		return nil, errors.New("invalid codex reset history")
	}
	for _, u := range uses {
		if u.AccountID == "" || u.At.IsZero() || u.Windows < 0 || (u.Reason != "week" && u.Reason != "expiring") {
			return nil, errors.New("invalid codex reset history entry")
		}
	}
	return uses, nil
}

func validResetWeeks(b []byte) error   { _, err := decodeResetWeeks(b); return err }
func validResetHistory(b []byte) error { _, err := decodeResetHistory(b); return err }

func (state *resetState) apply(dirs []string) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(dirs) == 0 {
		return
	}
	if !state.loaded {
		state.loaded = true
		state.load(dirs[0])
		state.loadManual(dirs[0])
	}
	state.saveWeeks(dirs)
	state.saveHistory(dirs)
	if err := state.saveManual(dirs); err != nil {
		slog.Warn("write codex manual reset records failed")
	}
}

func (state *resetState) load(dir string) {
	now := state.now()
	history, herr := os.ReadFile(filepath.Join(dir, resetHistoryFile)) //nolint:gosec
	if errors.Is(herr, os.ErrNotExist) {
		herr = nil
		state.uses = []resetUse{}
	} else if herr == nil {
		state.uses, herr = decodeResetHistory(history)
	}
	b, err := os.ReadFile(filepath.Join(dir, resetAutouseFile)) //nolint:gosec
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		var records resetRecords
		records, err = decodeResetWeeks(b)
		if err == nil {
			state.spent, state.blockedUntil = records.Spent, records.BlockedUntil
			return
		}
	}
	slog.Warn("codex weekly reset records unavailable; rebuilding from history")
	if herr != nil {
		state.blockedUntil = now.Add(resetWeek)
		slog.Warn("codex reset history also unavailable; weekly auto reset paused for seven days")
		return
	}
	for _, u := range state.uses {
		if u.Reason != "week" || !u.At.Add(resetWeek).After(now) || state.spent[u.AccountID].At.After(u.At) {
			continue
		}
		state.spent[u.AccountID] = resetSpent{Until: u.At.Add(resetWeek), At: u.At, Result: contract.RestoreResult{Restored: true}}
	}
}

func (state *resetState) keepResetFile(path string, valid filekit.Valid) bool {
	aside, err := filekit.Keep(path, valid, 0o600, state.now())
	if err != nil {
		slog.Warn("preserve codex reset records failed; file left unchanged")
		return false
	}
	if aside.Path != "" {
		slog.Warn("invalid codex reset records saved aside")
	}
	return true
}

func (state *resetState) writeRecords(dirs []string, name string, value any, valid filekit.Valid) {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		slog.Warn("encode codex reset records failed")
		return
	}
	for _, dir := range dirs {
		path := filepath.Join(dir, name)
		if !state.keepResetFile(path, valid) {
			continue
		}
		if filekit.WriteFile(path, append(b, '\n'), 0o600) != nil {
			slog.Warn("write codex reset records failed; retaining in memory")
		}
	}
}

func (state *resetState) saveWeeks(dirs []string) {
	now := state.now()
	for id, s := range state.spent {
		if !s.Until.After(now) {
			delete(state.spent, id)
		}
	}
	state.writeRecords(dirs, resetAutouseFile, resetRecords{state.spent, state.blockedUntil}, validResetWeeks)
}

func (state *resetState) saveHistory(dirs []string) {
	now := state.now()
	state.uses = slices.DeleteFunc(state.uses, func(u resetUse) bool { return now.Sub(u.At) > 90*24*time.Hour })
	if len(state.uses) > 200 {
		state.uses = state.uses[len(state.uses)-200:]
	}
	if state.uses == nil {
		state.uses = []resetUse{}
	}
	state.writeRecords(dirs, resetHistoryFile, state.uses, validResetHistory)
}

func (state *resetState) note(id, reason string, windows int) {
	dirs := state.dirs()
	writable := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		path := filepath.Join(dir, resetHistoryFile)
		b, err := os.ReadFile(path) //nolint:gosec
		if err == nil {
			err = validResetHistory(b)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			if !state.keepResetFile(path, validResetHistory) {
				continue
			}
			state.uses = nil
		}
		writable = append(writable, dir)
	}
	state.uses = append(state.uses, resetUse{id, state.now(), reason, windows})
	state.saveHistory(writable)
}
