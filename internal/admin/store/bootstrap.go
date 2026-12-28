package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

type bootstrapRecord struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Store) BootstrapTokenPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, BootstrapTokenFile)
}

func (s *Store) EnsureBootstrapToken(now time.Time) (path string, expiresAt time.Time, active bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.users) > 0 {
		s.clearBootstrapLocked()
		return "", time.Time{}, false, nil
	}
	if s.bootstrap != nil && now.Before(s.bootstrap.ExpiresAt) {
		return s.BootstrapTokenPath(), s.bootstrap.ExpiresAt, true, nil
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, false, fmt.Errorf("generate bootstrap token: %w", err)
	}
	rec := &bootstrapRecord{
		Token:     hex.EncodeToString(raw[:]),
		ExpiresAt: now.UTC().Add(BootstrapTTL),
	}
	if s.dir != "" {
		body, err := json.Marshal(rec)
		if err != nil {
			return "", time.Time{}, false, fmt.Errorf("encode bootstrap token: %w", err)
		}
		if err := filekit.WriteFile(s.BootstrapTokenPath(), append(body, '\n'), 0o600); err != nil {
			return "", time.Time{}, false, fmt.Errorf("write bootstrap token: %w", err)
		}
		if err := syncDir(s.dir); err != nil {
			return "", time.Time{}, false, fmt.Errorf("sync bootstrap token directory: %w", err)
		}
	}
	s.bootstrap = rec
	return s.BootstrapTokenPath(), rec.ExpiresAt, true, nil
}

func (s *Store) SetBootstrapTokenForTest(token string, expiresAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bootstrap = &bootstrapRecord{Token: token, ExpiresAt: expiresAt.UTC()}
}

func (s *Store) clearBootstrapLocked() {
	if err := s.removeBootstrapLocked(); err != nil {
		slog.Warn("remove admin bootstrap token failed", "path", s.BootstrapTokenPath(), "err", err)
	}
}

func (s *Store) removeBootstrapLocked() error {
	s.bootstrap = nil
	if s.dir == "" {
		return nil
	}
	err := os.Remove(s.BootstrapTokenPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove bootstrap token: %w", err)
	}
	return nil
}

func ReadBootstrapTokenFile(path string) (token string, expiresAt time.Time, err error) {
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return "", time.Time{}, fmt.Errorf("read bootstrap token: %w", err)
	}
	var rec bootstrapRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return "", time.Time{}, fmt.Errorf("decode bootstrap token: %w", err)
	}
	return rec.Token, rec.ExpiresAt, nil
}
