package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const resetManualFile = "codex-resets-manual.json"

type manualReset struct {
	AccountID string    `json:"account_id"`
	At        time.Time `json:"at"`
	Result    string    `json:"result"`
	Windows   int       `json:"windows_reset"`
}

func decodeManual(b []byte) ([]manualReset, error) {
	var records []manualReset
	if json.Unmarshal(b, &records) != nil || records == nil {
		return nil, errors.New("invalid codex manual reset records")
	}
	for _, r := range records {
		valid := false
		switch r.Result {
		case "pending", "reset", "unknown", "canceled", "nothing_to_reset", "no_credit", "already_redeemed", "unrecognized":
			valid = true
		}
		if !valid || r.AccountID == "" || r.At.IsZero() || r.Windows < 0 || r.Result != "reset" && r.Windows != 0 {
			return nil, errors.New("invalid codex manual reset record")
		}
	}
	return records, nil
}
func validManual(b []byte) error { _, err := decodeManual(b); return err }

func (state *resetState) loadManual(dir string) {
	b, err := os.ReadFile(filepath.Join(dir, resetManualFile)) //nolint:gosec
	if errors.Is(err, os.ErrNotExist) {
		state.manual = []manualReset{}
		return
	}
	if err == nil {
		state.manual, err = decodeManual(b)
	}
	if err != nil {
		state.manual = []manualReset{}
		slog.Warn("codex manual reset records unavailable")
		return
	}
	for i := range state.manual {
		if state.manual[i].Result == "pending" {
			state.manual[i].Result = "unknown"
		}
	}
}

func (state *resetState) saveManual(dirs []string) error {
	now := state.now()
	state.manual = slices.DeleteFunc(state.manual, func(r manualReset) bool { return now.Sub(r.At) > 90*24*time.Hour })
	if len(state.manual) > 200 {
		state.manual = state.manual[len(state.manual)-200:]
	}
	if state.manual == nil {
		state.manual = []manualReset{}
	}
	b, err := json.MarshalIndent(state.manual, "", "  ")
	if err != nil {
		return errors.New("encode codex manual reset records failed")
	}
	if len(dirs) == 0 {
		return errors.New("no codex token directory for manual reset records")
	}
	var failures []error
	for _, dir := range dirs {
		path := filepath.Join(dir, resetManualFile)
		if !state.keepResetFile(path, validManual) {
			failures = append(failures, errors.New("preserve codex manual reset records failed"))
			continue
		}
		if filekit.WriteFile(path, append(b, '\n'), 0o600) != nil {
			failures = append(failures, errors.New("write codex manual reset records failed"))
		}
	}
	return errors.Join(failures...)
}

func (state *resetState) prepareManual(dirs []string) error {
	for _, dir := range dirs {
		path := filepath.Join(dir, resetManualFile)
		b, err := os.ReadFile(path) //nolint:gosec
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = validManual(b)
		}
		if err != nil {
			if !state.keepResetFile(path, validManual) {
				return errors.New("preserve codex manual reset records failed")
			}
			state.manual = []manualReset{}
		}
	}
	return nil
}

func (state *resetState) manualResetSince(id string, after time.Time) bool {
	for _, r := range state.manual {
		if r.AccountID == id && r.Result == "reset" && r.At.After(after) {
			return true
		}
	}
	return false
}

func (a *adapter) restoreManual(ctx context.Context, acct contract.UpstreamAccount) (out contract.RestoreResult, err error) {
	if !strings.HasSuffix(acct.Settings.(settings).BaseURL, "/codex") {
		return out, errors.New("codex manual reset requires a /codex base_url")
	}
	state := a.resetState()
	asked := state.now()
	if err = state.mu.lock(ctx); err != nil {
		return out, err
	}
	defer state.mu.Unlock()
	reading, err := a.resetRead(ctx, acct)
	if err != nil {
		return out, err
	}
	success := state.spent[acct.ID]
	recent := success.Result.Restored && success.At.After(asked) || state.manualResetSince(acct.ID, asked)
	for _, r := range state.uses {
		if r.AccountID == acct.ID && r.At.After(asked) {
			recent = true
		}
	}
	if recent {
		return contract.RestoreResult{Restored: true, Quota: &reading.quota}, nil
	}
	now := state.now()
	for _, r := range state.manual {
		if r.AccountID == acct.ID && now.Sub(r.At) < time.Hour && (r.Result == "pending" || r.Result == "unknown") {
			return out, fmt.Errorf("codex manual reset unknown: %w", contract.ErrRestoreUncertain)
		}
	}
	if reading.count <= 0 {
		return out, errors.New("codex manual reset: no_credit")
	}
	credit, err := a.resetFirst(ctx, acct)
	if err != nil {
		return out, err
	}
	if credit.id == "" {
		return out, errors.New("codex manual reset: no_credit")
	}
	dirs := state.dirs()
	if err = state.prepareManual(dirs); err != nil {
		return out, err
	}
	state.manual = append(state.manual, manualReset{AccountID: acct.ID, At: state.now(), Result: "pending"})

	err = state.saveManual(dirs)
	if err != nil {
		state.manual[len(state.manual)-1].Result = "canceled"
		if saveErr := state.saveManual(dirs); saveErr != nil {
			slog.Warn("cancel codex manual pending record failed")
		}
		return out, err
	}
	code, windows := "canceled", 0
	defer func() {
		record := manualReset{AccountID: acct.ID, At: state.now(), Result: code}
		if code == "reset" {
			record.Windows = windows
		}
		state.manual[len(state.manual)-1] = record
		if saveErr := state.saveManual(state.dirs()); saveErr != nil {
			slog.Warn("write codex manual reset result failed")
		}
		attrs := []any{"account_id", acct.ID, "reason", "manual", "code", code, "windows_reset", record.Windows, "count", state.attempts.Add(1)}
		if out.Restored {
			slog.InfoContext(ctx, "codex reset restored", attrs...)
		} else {
			slog.WarnContext(ctx, "codex reset not restored", attrs...)
		}
	}()
	if ctx.Err() != nil {
		return out, fmt.Errorf("codex manual reset canceled: %w", ctx.Err())
	}
	consumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	code, windows, err = a.redeemCredit(consumeCtx, acct, credit, state)
	if err != nil {
		code = "unknown"
		return out, fmt.Errorf("codex manual reset unknown: %w", contract.ErrRestoreUncertain)
	}
	if code != "reset" {
		return out, fmt.Errorf("codex manual reset: %s", code)
	}
	out.Restored = true
	i := len(state.manual) - 1
	state.manual[i].Result = "reset"
	state.manual[i].Windows = windows
	state.manual[i].At = state.now()
	if saveErr := state.saveManual(state.dirs()); saveErr != nil {
		slog.Warn("write confirmed codex manual reset failed")
	}
	reading, err = a.resetRead(consumeCtx, acct)
	if err != nil {
		slog.WarnContext(ctx, "codex reset succeeded but quota reread failed", "account_id", acct.ID, "count", state.rereadFailures.Add(1))
	} else {
		out.Quota = &reading.quota
	}
	return out, nil
}
