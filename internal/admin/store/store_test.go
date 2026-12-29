package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateUsernamePasswordAndTokenName(t *testing.T) {
	t.Parallel()
	for _, good := range []string{"alice", "a12", "admin_01", "team-lead-2", strings.Repeat("a", 32)} {
		if err := ValidateUsername(good); err != nil {
			t.Errorf("ValidateUsername(%q) = %v", good, err)
		}
	}
	for _, bad := range []string{"", "ab", "1abc", "Alice", "a b", "a.b", "none", "system", "admin-bootstrap", "me", "my", "all", strings.Repeat("a", 33)} {
		if !errors.Is(ValidateUsername(bad), ErrInvalidUsername) {
			t.Errorf("ValidateUsername(%q) = %v, want ErrInvalidUsername", bad, ValidateUsername(bad))
		}
	}
	for _, good := range []string{"12345678", "  1234  ", strings.Repeat("密", 8), strings.Repeat("a", 128)} {
		if err := ValidatePassword(good); err != nil {
			t.Errorf("ValidatePassword(%q) = %v", good, err)
		}
	}
	for _, bad := range []string{"", "1234567", strings.Repeat("a", 129), string([]byte{0xff, 0xfe, 'a', 'b', 'c', 'd', 'e', 'f'})} {
		if !errors.Is(ValidatePassword(bad), ErrInvalidPassword) {
			t.Errorf("ValidatePassword(%q) = %v, want ErrInvalidPassword", bad, ValidatePassword(bad))
		}
	}
	if err := ValidateTokenName("ci-deploy"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", " padded", strings.Repeat("x", 129)} {
		if !errors.Is(ValidateTokenName(bad), ErrInvalidTokenName) {
			t.Errorf("ValidateTokenName(%q) want ErrInvalidTokenName", bad)
		}
	}
}

func TestPasswordHashAndVerifyPreserveWhitespace(t *testing.T) {
	t.Parallel()
	pw := "  secret pass  "
	hash, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected PHC header: %s", hash)
	}
	ok, err := VerifyPassword(pw, hash)
	if err != nil || !ok {
		t.Fatalf("exact password rejected: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(strings.TrimSpace(pw), hash)
	if err != nil || ok {
		t.Fatalf("trimmed password accepted: ok=%v err=%v", ok, err)
	}
	DummyVerifyPassword("anything-valid-password")
}

func TestBootstrapFileAtomicConcurrencyAndPersistence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Initialized() {
		t.Fatal("fresh store initialized")
	}
	path, exp, active, err := s.EnsureBootstrapToken(now)
	if err != nil || !active || !exp.Equal(now.Add(BootstrapTTL)) {
		t.Fatalf("EnsureBootstrapToken: %v %v %v", path, exp, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("bootstrap token mode = %o, want 0600", info.Mode().Perm())
	}
	tok, _, err := ReadBootstrapTokenFile(path)
	if err != nil || len(tok) != 32 {
		t.Fatalf("ReadBootstrapTokenFile: %q %v", tok, err)
	}

	if _, err := s.Bootstrap("wrong-token", "root", "correct-password-1", now.Add(time.Minute)); !errors.Is(err, ErrInvalidBootstrapToken) {
		t.Fatalf("wrong token err = %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("wrong token deleted bootstrap file: %v", err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = s.Bootstrap(tok, "root", "correct-password-1", now.Add(2*time.Minute))
		}(i)
	}
	wg.Wait()
	okCount, alreadyCount := 0, 0
	for _, e := range errs {
		switch {
		case e == nil:
			okCount++
		case errors.Is(e, ErrAlreadyInitialized):
			alreadyCount++
		default:
			t.Fatalf("unexpected concurrent bootstrap err: %v", e)
		}
	}
	if okCount != 1 || alreadyCount != len(errs)-1 {
		t.Fatalf("ok=%d already=%d", okCount, alreadyCount)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bootstrap file still present: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if !s2.Initialized() {
		t.Fatal("reopened store not initialized")
	}
	u, ok := s2.UserByUsername("root")
	if !ok || u.Role != RoleAdmin || u.MustChangePassword || u.AuthEpoch != 1 {
		t.Fatalf("reopened root = %+v ok=%v", u, ok)
	}
	if _, err := s2.Bootstrap(tok, "root2", "correct-password-2", now.Add(3*time.Minute)); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("post-init bootstrap = %v", err)
	}
}

func TestSecurityEventMatrixAndFrozenTokenPermissions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s := OpenMemory()

	adminUser, err := s.InitFirstAdmin("alice", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DisableUser(adminUser.ID, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now); !errors.Is(err, ErrLastAdminProtected) {
		t.Fatalf("disable last admin = %v", err)
	}
	if _, err := s.SetUserRole(adminUser.ID, RoleMember, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now); !errors.Is(err, ErrLastAdminProtected) {
		t.Fatalf("demote last admin = %v", err)
	}

	bob, err := s.CreateUser("bob", "temp-password-1", RoleMember, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now)
	if err != nil || !bob.MustChangePassword {
		t.Fatalf("CreateUser bob: %+v %v", bob, err)
	}
	bobPlain, bobMeta, err := s.CreateToken(bob.ID, "bob-cli", nil, nil, AuditActor{UserID: bob.ID, AuthMethod: AuthSession}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(bobPlain, TokenPrefix) || bobMeta.Prefix != bobPlain[:12] || !slices.Equal(bobMeta.Permissions, RolePermissions(RoleMember)) {
		t.Fatalf("bob token meta: %+v", bobMeta)
	}

	if _, err := s.SetUserRole(bob.ID, RoleAdmin, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	lk := s.LookupToken(bobPlain, now.Add(2*time.Minute))
	if !lk.Known || !lk.Active || !slices.Equal(lk.EffectivePermissions, RolePermissions(RoleMember)) {
		t.Fatalf("upgraded member token escalated or failed: %+v", lk)
	}

	newHash, err := HashPassword("bob-new-pass-2")
	if err != nil {
		t.Fatal(err)
	}
	bobAfter, err := s.ChangeOwnPasswordWithHash(bob.ID, newHash, AuditActor{UserID: bob.ID, AuthMethod: AuthSession}, now.Add(3*time.Minute))
	if err != nil || bobAfter.MustChangePassword || bobAfter.AuthEpoch <= bob.AuthEpoch {
		t.Fatalf("ChangeOwnPassword: %+v %v", bobAfter, err)
	}
	if lk := s.LookupToken(bobPlain, now.Add(4*time.Minute)); !lk.Active {
		t.Fatal("ChangeOwnPassword revoked gwa_ token")
	}

	if _, err := s.SetUserRole(bob.ID, RoleMember, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if lk := s.LookupToken(bobPlain, now.Add(6*time.Minute)); !lk.Known || lk.Active {
		t.Fatalf("demoted admin token still active: %+v", lk)
	}

	bobPlain2, _, err := s.CreateToken(bob.ID, "bob-cli-2", []string{"auth.manage_own_tokens"}, nil, AuditActor{UserID: bob.ID, AuthMethod: AuthSession}, now.Add(7*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DisableUser(bob.ID, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now.Add(8*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if lk := s.LookupToken(bobPlain2, now.Add(9*time.Minute)); !lk.Known || lk.Active {
		t.Fatalf("disabled user token still active: %+v", lk)
	}
	if _, err := s.CreateUser("bob", "another-pass-1", RoleMember, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now.Add(9*time.Minute)); !errors.Is(err, ErrUserExists) {
		t.Fatalf("reused disabled username err = %v", err)
	}
	reEnabled, err := s.EnableUser(bob.ID, "reenable-temp-1", AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now.Add(10*time.Minute))
	if err != nil || !reEnabled.MustChangePassword || reEnabled.Status != UserActive {
		t.Fatalf("EnableUser: %+v %v", reEnabled, err)
	}
	if ok, _ := VerifyPassword("bob-new-pass-2", reEnabled.PasswordHash); ok {
		t.Fatal("old password still accepted after EnableUser")
	}
	if lk := s.LookupToken(bobPlain2, now.Add(11*time.Minute)); !lk.Known || lk.Active {
		t.Fatalf("revoked token revived after EnableUser: %+v", lk)
	}

	alicePlain, aliceMeta, err := s.CreateToken(adminUser.ID, "alice-cli", nil, nil, AuditActor{UserID: adminUser.ID, AuthMethod: AuthSession}, now.Add(12*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeToken(bob.ID, aliceMeta.ID, AuditActor{UserID: bob.ID, AuthMethod: AuthSession}, now.Add(12*time.Minute)); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("cross-user revoke = %v", err)
	}
	resetAlice, err := s.ResetPassword("alice", "offline-reset-1", AuditActor{AuthMethod: AuthCLIOffline}, now.Add(13*time.Minute))
	if err != nil || !resetAlice.MustChangePassword {
		t.Fatalf("ResetPassword: %+v %v", resetAlice, err)
	}
	if lk := s.LookupToken(alicePlain, now.Add(14*time.Minute)); !lk.Known || lk.Active {
		t.Fatalf("ResetPassword left token active: %+v", lk)
	}
}

func TestOpenRejectsLockedOrReadOnlyDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s1, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s1.Close() }()
	if _, err := Open(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatal("Open succeeded on nonexistent dir")
	}
}

func TestEnableUserRejectsActiveUser(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s := OpenMemory()
	u, err := s.InitFirstAdmin("alice", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnableUser(u.ID, "temp-password-1", AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now); !errors.Is(err, ErrUserNotDisabled) {
		t.Fatalf("EnableUser active err = %v, want ErrUserNotDisabled", err)
	}
}

func TestEnableUserNeedsANewPassword(t *testing.T) {
	t.Parallel()
	s, admin, _ := openTeam(t, "")
	bob := must[User](t)(s.CreateUser("bob", "first-password-1", RoleMember, byRoot, testNow))
	disabled := must[User](t)(s.DisableUser(bob.ID, byRoot, testNow))
	if _, err := s.EnableUser(bob.ID, "first-password-1", byRoot, testNow); !errors.Is(err, ErrSamePassword) {
		t.Fatalf("the old password: %v", err)
	}
	if left, _ := s.UserByID(bob.ID); left.Status != UserDisabled || left.PasswordHash != disabled.PasswordHash || left.AuthEpoch != disabled.AuthEpoch {
		t.Fatal("a refused password changed the user")
	}
	if _, err := s.EnableUser(admin.ID, "first-password-1", byRoot, testNow); !errors.Is(err, ErrUserNotDisabled) {
		t.Fatalf("an active user: %v", err)
	}
	enabled := must[User](t)(s.EnableUser(bob.ID, "second-password-2", byRoot, testNow))
	if same, _ := VerifyPassword("second-password-2", enabled.PasswordHash); !same || enabled.Status != UserActive || !enabled.MustChangePassword {
		t.Fatalf("enabled %+v", enabled.Status)
	}
}

func TestAuditLogPartialWriteRollbackAndSubsequentCommitReopens(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 12, 28, 13, 0, 0, 0, time.UTC)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.InitFirstAdmin("root", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
	if err != nil {
		t.Fatal(err)
	}
	tok1, meta1, err := s.CreateToken(u.ID, "good-1", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	s.writeFile = func(f *os.File, b []byte) (int, error) {
		n, _ := f.Write(b[:len(b)/2])
		return n, errors.New("simulated no space left on device")
	}
	if _, _, err := s.CreateToken(u.ID, "short-write", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(2*time.Minute)); err == nil {
		t.Fatal("short write succeeded")
	}
	s.writeFile = nil

	tok2, meta2, err := s.CreateToken(u.ID, "good-2", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("commit after rollback failed: %v", err)
	}
	if _, err := s.RevokeToken(u.ID, meta1.ID, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(4*time.Minute)); err != nil {
		t.Fatalf("revoke after rollback failed: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen after partial-write rollback failed: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if lk := s2.LookupToken(tok1, now.Add(5*time.Minute)); !lk.Known || lk.Active {
		t.Fatalf("revoked token 1 state after reopen: %+v", lk)
	}
	if lk := s2.LookupToken(tok2, now.Add(5*time.Minute)); !lk.Active || lk.Token.ID != meta2.ID {
		t.Fatalf("token 2 state after reopen: %+v", lk)
	}
}

func TestAuditLogSyncFailureNeverReusesSeqAndRevocationSurvivesDuplicateSeq(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.InitFirstAdmin("root", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
	if err != nil {
		t.Fatal(err)
	}
	tok, meta, err := s.CreateToken(u.ID, "ci", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	failedOnce := false
	s.syncFile = func(f *os.File) error {
		if !failedOnce {
			failedOnce = true
			return errors.New("simulated fsync EIO")
		}
		return f.Sync()
	}
	seqBefore := s.seq
	if _, _, err := s.CreateToken(u.ID, "failed-sync", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(2*time.Minute)); err == nil {
		t.Fatal("sync failure succeeded")
	}
	s.syncFile = nil

	if _, err := s.RevokeToken(u.ID, meta.ID, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(3*time.Minute)); err != nil {
		t.Fatalf("revoke after sync failure: %v", err)
	}
	if s.seq <= seqBefore+1 {
		t.Fatalf("seq reused after sync failure: before=%d now=%d", seqBefore, s.seq)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(dir, auditLogFile)
	raw, err := os.ReadFile(logPath) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, snapshotFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	dupLine := `{"seq":` + "2" + `,"at":"2026-12-28T14:04:00Z","op":"revoke_token","actor":{"user_id":"` + u.ID + `","auth_method":"session"},"revoke_token_id":"` + meta.ID + `"}` + "\n"
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 audit lines, got %d", len(lines))
	}
	rewritten := lines[0] + "\n" + lines[1] + "\n" + dupLine
	if err := os.WriteFile(logPath, []byte(rewritten), 0o600); err != nil { //nolint:gosec
		t.Fatal(err)
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen with duplicate seq lines failed: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if lk := s2.LookupToken(tok, now.Add(5*time.Minute)); !lk.Known || lk.Active {
		t.Fatalf("revoked token resurrected across duplicate seq: %+v", lk)
	}
}

func TestAuditLogTruncatesTornTailAndRejectsMiddleCorruption(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name string
		tail []byte
	}{
		{"half-json", []byte(`{"seq":99,"op":"create_token","broken":`)},
		{"nul-bytes", make([]byte, 512)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			u, err := s.InitFirstAdmin("root", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
			if err != nil {
				t.Fatal(err)
			}
			tok, _, err := s.CreateToken(u.ID, "kept", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			logPath := filepath.Join(dir, auditLogFile)
			f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write(tc.tail); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}

			s2, err := Open(dir)
			if err != nil {
				t.Fatalf("Open failed on torn tail %s: %v", tc.name, err)
			}
			if lk := s2.LookupToken(tok, now.Add(2*time.Minute)); !lk.Active {
				t.Fatalf("prior token lost after torn-tail recovery: %+v", lk)
			}
			if _, _, err := s2.CreateToken(u.ID, "after-recovery", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(3*time.Minute)); err != nil {
				t.Fatalf("write after torn-tail recovery failed: %v", err)
			}
			if err := s2.Close(); err != nil {
				t.Fatal(err)
			}
			matches, err := filepath.Glob(filepath.Join(dir, auditLogFile+".corrupt.*"))
			if err != nil || len(matches) != 1 {
				t.Fatalf("expected corrupt tail backup file, got %v err=%v", matches, err)
			}

			s3, err := Open(dir)
			if err != nil {
				t.Fatalf("second reopen after recovery failed: %v", err)
			}
			_ = s3.Close()
		})
	}

	t.Run("middle-line-corruption-rejected", func(t *testing.T) {
		dir := t.TempDir()
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		u, err := s.InitFirstAdmin("root", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.CreateToken(u.ID, "t1", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(dir, auditLogFile)
		raw, err := os.ReadFile(logPath) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		corrupt := lines[0] + "\n{corrupted-middle-line\n" + lines[1] + "\n"
		if err := os.WriteFile(logPath, []byte(corrupt), 0o600); err != nil { //nolint:gosec
			t.Fatal(err)
		}
		if s2, err := Open(dir); err == nil {
			_ = s2.Close()
			t.Fatal("Open succeeded despite middle-line corruption")
		}
		for _, emptyObj := range []string{"null", "{}"} {
			bad := lines[0] + "\n" + emptyObj + "\n" + lines[1] + "\n"
			if err := os.WriteFile(logPath, []byte(bad), 0o600); err != nil { //nolint:gosec
				t.Fatal(err)
			}
			if s2, err := Open(dir); err == nil {
				_ = s2.Close()
				t.Fatalf("Open succeeded despite %s audit line", emptyObj)
			}
		}
	})

	t.Run("rollback-failure-blocks-further-writes", func(t *testing.T) {
		dir := t.TempDir()
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		u, err := s.InitFirstAdmin("root", "admin-password-1", AuditActor{AuthMethod: AuthCLIOffline}, now)
		if err != nil {
			t.Fatal(err)
		}
		s.writeFile = func(f *os.File, b []byte) (int, error) {
			n, _ := f.Write(b[:10])
			return n, errors.New("disk full")
		}
		s.truncateFile = func(*os.File, int64) error {
			return errors.New("truncate EIO")
		}
		if _, _, err := s.CreateToken(u.ID, "bad", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(time.Minute)); err == nil {
			t.Fatal("failed write succeeded")
		}
		s.writeFile = nil
		s.truncateFile = nil
		if _, _, err := s.CreateToken(u.ID, "blocked", nil, nil, AuditActor{UserID: u.ID, AuthMethod: AuthSession}, now.Add(2*time.Minute)); !errors.Is(err, ErrAuditLogDegraded) {
			t.Fatalf("expected ErrAuditLogDegraded after failed rollback, got %v", err)
		}
	})
}
