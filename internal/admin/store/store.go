package store

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	auditLogFile      = "audit.jsonl"
	snapshotFile      = "snapshot.json"
	lockBaseFile      = "admin.state"
	snapshotInterval  = 64
	maxAuditLineBytes = 4 * 1024 * 1024
	snapshotVersion   = 4
)

type storedToken struct {
	ID          string      `json:"id"`
	Prefix      string      `json:"prefix"`
	Name        string      `json:"name"`
	UserID      string      `json:"user_id"`
	TokenHash   string      `json:"token_hash"`
	Permissions []string    `json:"permissions"`
	CreatedAt   time.Time   `json:"created_at"`
	ExpiresAt   *time.Time  `json:"expires_at"`
	Status      TokenStatus `json:"status"`
}

func (t storedToken) meta(now time.Time) TokenMeta {
	status := t.Status
	if status == TokenActive && t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		status = TokenExpired
	}
	var exp *time.Time
	if t.ExpiresAt != nil {
		v := t.ExpiresAt.UTC()
		exp = &v
	}
	return TokenMeta{
		ID:          t.ID,
		Prefix:      t.Prefix,
		Name:        t.Name,
		UserID:      t.UserID,
		Permissions: slices.Clone(t.Permissions),
		CreatedAt:   t.CreatedAt.UTC(),
		ExpiresAt:   exp,
		Status:      status,
	}
}

type snapshotDoc struct {
	Version int           `json:"version"`
	Seq     uint64        `json:"seq"`
	Users   []User        `json:"users"`
	Tokens  []storedToken `json:"tokens"`

	Groups      []Group      `json:"groups,omitempty"`
	Projects    []Project    `json:"projects,omitempty"`
	Memberships []Membership `json:"memberships,omitempty"`
	Keys        []storedKey  `json:"keys,omitempty"`

	Budgets      []storedBudget       `json:"budgets,omitempty"`
	BudgetResets map[string]time.Time `json:"budget_resets,omitempty"`

	PriceOverrides []pricingapi.Override `json:"price_overrides,omitempty"`
}

type auditEvent struct {
	Seq              uint64       `json:"seq"`
	At               time.Time    `json:"at"`
	Op               string       `json:"op"`
	Actor            AuditActor   `json:"actor"`
	User             *User        `json:"user,omitempty"`
	Token            *storedToken `json:"token,omitempty"`
	RevokeTokenID    string       `json:"revoke_token_id,omitempty"`
	RevokeUserTokens string       `json:"revoke_user_tokens,omitempty"`

	Group            *Group      `json:"group,omitempty"`
	DeleteGroupID    string      `json:"delete_group_id,omitempty"`
	Project          *Project    `json:"project,omitempty"`
	DeleteProject    string      `json:"delete_project,omitempty"`
	Membership       *Membership `json:"membership,omitempty"`
	RemoveMembership *Membership `json:"remove_membership,omitempty"`
	Key              *storedKey  `json:"key,omitempty"`
	DisableKeyID     string      `json:"disable_key_id,omitempty"`
	DisableUserKeys  string      `json:"disable_user_keys,omitempty"`

	Budget         *storedBudget `json:"budget,omitempty"`
	BudgetBefore   *storedBudget `json:"budget_before,omitempty"`
	DeleteBudgetID string        `json:"delete_budget_id,omitempty"`
	ResetBudgetID  string        `json:"reset_budget_id,omitempty"`
	MemberBudget   bool          `json:"member_budget,omitempty"`

	PriceOverride       *pricingapi.Override    `json:"price_override,omitempty"`
	PriceOverrideBefore *pricingapi.Override    `json:"price_override_before,omitempty"`
	DeletePriceOverride *pricingapi.OverrideKey `json:"delete_price_override,omitempty"`
}

type Store struct {
	dir     string
	release func() error

	writeFile    func(*os.File, []byte) (int, error)
	syncFile     func(*os.File) error
	truncateFile func(*os.File, int64) error

	mu            sync.RWMutex
	seq           uint64
	nextSeq       uint64
	writeBlocked  bool
	sinceSnapshot int
	diskVersion   int
	users         map[string]*User
	byUsername    map[string]string
	tokens        map[string]*storedToken
	tokenByHash   map[string]string
	groups        map[string]*Group
	projects      map[string]*Project
	memberships   map[string]map[string]Membership
	keys          map[string]*storedKey
	keyByHash     map[string]string
	budgets       map[string]*storedBudget
	budgetResets  map[string]time.Time
	budgetWrites  map[string][]time.Time
	prices        map[pricingapi.OverrideKey]*pricingapi.Override
	bootstrap     *bootstrapRecord

	auth         atomic.Pointer[AuthSnapshot]
	storedRules  atomic.Pointer[budgetsapi.StoredRules]
	storedPrices atomic.Pointer[pricingapi.Overrides]
}

func Open(dir string) (*Store, error) {
	resolved, err := filekit.ResolveDir(dir)
	if err != nil {
		return nil, fmt.Errorf("admin state directory: %w", err)
	}
	canon, err := filekit.CanonicalDir(resolved)
	if err != nil {
		return nil, fmt.Errorf("admin state directory: %w", err)
	}
	release, err := filekit.Lock(filepath.Join(canon, lockBaseFile))
	if err != nil {
		if errors.Is(err, filekit.ErrLocked) {
			return nil, fmt.Errorf("%w (%s)", ErrStateLocked, canon)
		}
		return nil, fmt.Errorf("lock admin state directory %s: %w", canon, err)
	}
	if err := probeDir(canon); err != nil {
		_ = release()
		return nil, err
	}
	s := newEmptyStore(canon, release)
	if err := s.loadFromDisk(); err != nil {
		_ = release()
		return nil, err
	}
	return s, nil
}

func OpenMemory() *Store {
	return newEmptyStore("", nil)
}

func newEmptyStore(dir string, release func() error) *Store {
	s := &Store{
		dir:          dir,
		release:      release,
		users:        make(map[string]*User),
		byUsername:   make(map[string]string),
		tokens:       make(map[string]*storedToken),
		tokenByHash:  make(map[string]string),
		groups:       make(map[string]*Group),
		projects:     make(map[string]*Project),
		memberships:  make(map[string]map[string]Membership),
		keys:         make(map[string]*storedKey),
		keyByHash:    make(map[string]string),
		budgets:      make(map[string]*storedBudget),
		budgetResets: make(map[string]time.Time),
		budgetWrites: make(map[string][]time.Time),
		prices:       make(map[pricingapi.OverrideKey]*pricingapi.Override),
	}
	s.publishAuthLocked()
	s.publishBudgetsLocked()
	s.publishPricesLocked()
	return s
}

func probeDir(dir string) error {
	f, err := os.CreateTemp(dir, ".admin-probe.*")
	if err != nil {
		return fmt.Errorf("probe admin state directory %s: create: %w", dir, err)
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
		err = fmt.Errorf("probe admin state directory %s: %s: %w", dir, step, err)
		if rerr := os.Remove(f.Name()); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return err
	}
	if err := os.Remove(f.Name()); err != nil {
		return fmt.Errorf("probe admin state directory %s: remove: %w", dir, err)
	}
	return nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	var err error
	if s.dir != "" && s.sinceSnapshot > 0 && !s.writeBlocked {
		err = s.writeSnapshotLocked()
	}
	release := s.release
	s.release = nil
	s.mu.Unlock()
	if release != nil {
		if rerr := release(); rerr != nil {
			err = errors.Join(err, rerr)
		}
	}
	return err
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) loadFromDisk() error {
	snapPath := filepath.Join(s.dir, snapshotFile)
	if raw, err := os.ReadFile(snapPath); err == nil { //nolint:gosec
		var doc snapshotDoc
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("decode admin snapshot %s: %w", snapPath, err)
		}
		if doc.Version < 1 || doc.Version > snapshotVersion {
			return fmt.Errorf("unsupported admin snapshot version %d", doc.Version)
		}
		s.seq, s.diskVersion = doc.Seq, doc.Version
		for i := range doc.Users {
			u := doc.Users[i]
			cp := u
			s.users[u.ID] = &cp
			s.byUsername[u.Username] = u.ID
		}
		for i := range doc.Tokens {
			t := doc.Tokens[i]
			cp := t
			cp.Permissions = slices.Clone(t.Permissions)
			s.tokens[t.ID] = &cp
			s.tokenByHash[t.TokenHash] = t.ID
		}
		for i := range doc.Groups {
			s.putGroupLocked(doc.Groups[i])
		}
		for i := range doc.Projects {
			s.putProjectLocked(doc.Projects[i])
		}
		for _, m := range doc.Memberships {
			s.putMembershipLocked(m)
		}
		for i := range doc.Keys {
			s.putKeyLocked(doc.Keys[i])
		}
		for _, b := range doc.Budgets {
			s.putBudgetLocked(b)
		}
		maps.Copy(s.budgetResets, doc.BudgetResets)
		for _, o := range doc.PriceOverrides {
			s.prices[o.Key()] = &o
		}
		s.publishAuthLocked()
		s.publishBudgetsLocked()
		s.publishPricesLocked()
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read admin snapshot %s: %w", snapPath, err)
	}

	snapSeq := s.seq
	logPath := filepath.Join(s.dir, auditLogFile)
	f, err := os.Open(logPath) //nolint:gosec
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.nextSeq = s.seq
			return nil
		}
		return fmt.Errorf("open admin audit log %s: %w", logPath, err)
	}

	reader := bufio.NewReaderSize(f, 64*1024)
	var offset int64
	lineNo := 0
	truncateAt := int64(-1)
	var tornTail []byte
	var tornLine int
	needsTrailingNewline := false

	for {
		rawLine, isEOF, rerr := readBoundedLine(reader, maxAuditLineBytes)
		if rerr != nil {
			_ = f.Close()
			return fmt.Errorf("scan admin audit log %s: %w", logPath, rerr)
		}
		if len(rawLine) == 0 && isEOF {
			break
		}
		lineStart := offset
		offset += int64(len(rawLine))
		lineNo++

		hasNewline := len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\n'
		trimmed := bytes.TrimSpace(rawLine)
		if len(trimmed) == 0 {
			continue
		}
		var ev auditEvent
		if err := json.Unmarshal(trimmed, &ev); err != nil {
			if (!hasNewline && isEOF) || isAllNUL(rawLine) && isAtEOF(reader) {
				truncateAt = lineStart
				tornTail = bytes.Clone(rawLine)
				tornLine = lineNo
				break
			}
			_ = f.Close()
			return fmt.Errorf("decode admin audit log %s line %d: %w", logPath, lineNo, err)
		}
		if ev.Seq == 0 || ev.Op == "" {
			_ = f.Close()
			return fmt.Errorf("decode admin audit log %s line %d: invalid event", logPath, lineNo)
		}
		if !hasNewline && isEOF {
			needsTrailingNewline = true
		}
		s.noteMemberBudgetLocked(ev)
		if ev.Seq <= snapSeq {
			continue
		}
		s.applyEventLocked(ev)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close admin audit log %s: %w", logPath, err)
	}
	if truncateAt >= 0 {
		if err := s.truncateTornTailLocked(logPath, truncateAt, tornLine, tornTail); err != nil {
			return err
		}
	} else if needsTrailingNewline {
		if err := s.appendNewlineLocked(logPath); err != nil {
			return err
		}
	}
	s.nextSeq = s.seq
	s.publishAuthLocked()
	s.publishBudgetsLocked()
	s.publishPricesLocked()
	return nil
}

func readBoundedLine(r *bufio.Reader, limit int) (line []byte, eof bool, err error) {
	for {
		frag, rerr := r.ReadSlice('\n')
		if len(line)+len(frag) > limit {
			return nil, false, fmt.Errorf("line exceeds %d bytes", limit)
		}
		line = append(line, frag...)
		if rerr == nil {
			return line, false, nil
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(rerr, io.EOF) {
			return line, true, nil
		}
		return nil, false, fmt.Errorf("read audit log: %w", rerr)
	}
}

func isAllNUL(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		if c != 0 && c != '\n' && c != '\r' {
			return false
		}
	}
	return bytes.IndexByte(b, 0) >= 0
}

func isAtEOF(r *bufio.Reader) bool {
	_, err := r.Peek(1)
	return errors.Is(err, io.EOF)
}

func (s *Store) truncateTornTailLocked(logPath string, size int64, lineNo int, tail []byte) error {
	backupPath := filepath.Join(s.dir, auditLogFile+".corrupt."+strconv.FormatInt(time.Now().UTC().UnixNano(), 10))
	if err := filekit.WriteFile(backupPath, tail, 0o600); err != nil {
		slog.Warn("save corrupt admin audit log tail backup failed", "path", backupPath, "err", err)
		backupPath = ""
	} else if err := syncDir(s.dir); err != nil {
		slog.Warn("sync admin audit log tail backup directory failed", "path", backupPath, "err", err)
	}
	f, err := os.OpenFile(logPath, os.O_RDWR, 0o600) //nolint:gosec
	if err != nil {
		return fmt.Errorf("open admin audit log for truncation %s: %w", logPath, err)
	}
	terr := f.Truncate(size)
	var serr error
	if terr == nil {
		serr = f.Sync()
	}
	cerr := f.Close()
	if err := errors.Join(terr, serr, cerr); err != nil {
		return fmt.Errorf("truncate incomplete admin audit log %s: %w", logPath, err)
	}
	slog.Warn("truncated incomplete trailing admin audit log line", "path", logPath, "line", lineNo, "bytes", len(tail), "backup", backupPath)
	return nil
}

func (s *Store) appendNewlineLocked(logPath string) error {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec
	if err != nil {
		return fmt.Errorf("open admin audit log for newline %s: %w", logPath, err)
	}
	_, werr := f.Write([]byte{'\n'})
	var serr error
	if werr == nil {
		serr = f.Sync()
	}
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return fmt.Errorf("terminate admin audit log %s: %w", logPath, err)
	}
	return nil
}

func (s *Store) applyEventLocked(ev auditEvent) {
	if ev.Seq > s.seq {
		s.seq = ev.Seq
	}
	if ev.User != nil {
		cp := ev.User.clone()
		s.users[cp.ID] = &cp
		s.byUsername[cp.Username] = cp.ID
	}
	if ev.Token != nil {
		cp := *ev.Token
		cp.Permissions = slices.Clone(ev.Token.Permissions)
		s.tokens[cp.ID] = &cp
		s.tokenByHash[cp.TokenHash] = cp.ID
	}
	if ev.RevokeTokenID != "" {
		if tok, ok := s.tokens[ev.RevokeTokenID]; ok {
			tok.Status = TokenRevoked
		}
	}
	if ev.RevokeUserTokens != "" {
		for _, tok := range s.tokens {
			if tok.UserID == ev.RevokeUserTokens && tok.Status == TokenActive {
				tok.Status = TokenRevoked
			}
		}
	}
	s.applyTeamEventLocked(ev)
	s.applyKeyEventLocked(ev)
	s.applyBudgetEventLocked(ev)
	s.applyPriceEventLocked(ev)
}

func (s *Store) verifyActorLocked(userID string, actor AuditActor, now time.Time, check func(User, *TokenMeta) error) error {
	if check == nil {
		return nil
	}
	u, ok := s.users[userID]
	if !ok || u.Status != UserActive {
		return ErrSessionInvalidated
	}
	var caller *TokenMeta
	if tok, exists := s.tokens[actor.TokenID]; exists && tok.UserID == userID {
		m := tok.meta(now)
		caller = &m
	}
	return check(u.clone(), caller)
}

func (s *Store) writeFn() func(*os.File, []byte) (int, error) {
	if s.writeFile != nil {
		return s.writeFile
	}
	return func(f *os.File, b []byte) (int, error) { return f.Write(b) }
}

func (s *Store) syncFn() func(*os.File) error {
	if s.syncFile != nil {
		return s.syncFile
	}
	return func(f *os.File) error { return f.Sync() }
}

func (s *Store) truncateFn() func(*os.File, int64) error {
	if s.truncateFile != nil {
		return s.truncateFile
	}
	return func(f *os.File, size int64) error { return f.Truncate(size) }
}

func (s *Store) commitLocked(ev auditEvent, forceSnapshot bool) error {
	if s.writeBlocked {
		return ErrAuditLogDegraded
	}
	if err := s.verifyActorLocked(ev.Actor.UserID, ev.Actor, ev.At, ev.Actor.Recheck); err != nil {
		return err
	}
	if s.nextSeq < s.seq {
		s.nextSeq = s.seq
	}
	s.nextSeq++
	ev.Seq = s.nextSeq
	if s.dir != "" {
		line, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("encode admin audit event: %w", err)
		}
		payload := append(line, '\n')
		if len(payload) > maxAuditLineBytes {
			return ErrAuditEventTooLarge
		}
		if ev.changesPrices() && s.diskVersion < snapshotVersion {
			if err := s.writeSnapshotLocked(); err != nil {
				return fmt.Errorf("raise the admin snapshot to version %d: %w", snapshotVersion, err)
			}
		}
		logPath := filepath.Join(s.dir, auditLogFile)
		_, statErr := os.Stat(logPath)
		existed := statErr == nil
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("stat admin audit log: %w", statErr)
		}
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec
		if err != nil {
			return fmt.Errorf("open admin audit log: %w", err)
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return fmt.Errorf("stat open admin audit log: %w", err)
		}
		origSize := info.Size()
		if _, err := f.Seek(origSize, io.SeekStart); err != nil {
			_ = f.Close()
			return fmt.Errorf("seek admin audit log: %w", err)
		}
		n, werr := s.writeFn()(f, payload)
		if werr == nil && n != len(payload) {
			werr = io.ErrShortWrite
		}
		var serr, derr error
		if werr == nil {
			serr = s.syncFn()(f)
		}
		if werr == nil && serr == nil && !existed {
			derr = syncDir(s.dir)
		}
		if persistErr := errors.Join(werr, serr, derr); persistErr != nil {
			terr := s.truncateFn()(f, origSize)
			var tserr error
			if terr == nil {
				tserr = s.syncFn()(f)
			}
			cerr := f.Close()
			if rbErr := errors.Join(terr, tserr, cerr); rbErr != nil {
				s.writeBlocked = true
				slog.Error("admin audit log rollback failed; refusing further writes", "path", logPath, "err", rbErr)
			}
			return fmt.Errorf("persist admin audit event: %w", persistErr)
		}
		if cerr := f.Close(); cerr != nil {
			return fmt.Errorf("persist admin audit event: %w", cerr)
		}
	}
	s.applyEventLocked(ev)
	s.noteMemberBudgetLocked(ev)
	switch {
	case ev.changesBudgets():
		s.publishBudgetsLocked()
	case ev.changesPrices():
		s.publishPricesLocked()
	case ev.Token == nil && ev.RevokeTokenID == "":
		s.publishAuthLocked()
	}
	s.sinceSnapshot++
	if s.dir != "" && (forceSnapshot || s.sinceSnapshot >= snapshotInterval) {
		if err := s.writeSnapshotLocked(); err != nil {
			slog.Warn("admin state snapshot write failed; audit log persisted", "err", err)
		}
	}
	return nil
}

func (s *Store) writeSnapshotLocked() error {
	users := make([]User, 0, len(s.users))
	for _, u := range s.users {
		users = append(users, *u)
	}
	slices.SortFunc(users, func(a, b User) int { return strings.Compare(a.ID, b.ID) })

	tokens := make([]storedToken, 0, len(s.tokens))
	for _, t := range s.tokens {
		cp := *t
		cp.Permissions = slices.Clone(t.Permissions)
		tokens = append(tokens, cp)
	}
	slices.SortFunc(tokens, func(a, b storedToken) int { return strings.Compare(a.ID, b.ID) })

	doc := snapshotDoc{
		Version:     snapshotVersion,
		Seq:         s.seq,
		Users:       users,
		Tokens:      tokens,
		Groups:      sortedValues(s.groups),
		Projects:    sortedValues(s.projects),
		Memberships: s.membershipsLocked(),
		Keys:        sortedValues(s.keys),

		Budgets:      sortedValues(s.budgets),
		BudgetResets: s.budgetResets,

		PriceOverrides: s.PriceOverrides().All(),
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("encode admin snapshot: %w", err)
	}
	if err := filekit.WriteFile(filepath.Join(s.dir, snapshotFile), append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("write admin snapshot: %w", err)
	}
	if err := syncDir(s.dir); err != nil {
		return fmt.Errorf("sync admin snapshot directory: %w", err)
	}
	s.sinceSnapshot, s.diskVersion = 0, snapshotVersion
	return nil
}

func (s *Store) Initialized() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.users) > 0
}

func (s *Store) activeAdminsLocked() int {
	n := 0
	for _, u := range s.users {
		if u.Role == RoleAdmin && u.Status == UserActive {
			n++
		}
	}
	return n
}

func randomID(prefix string) (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}

func hashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CheckBootstrap(token string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkBootstrapLocked(token, now)
}

func (s *Store) checkBootstrapLocked(token string, now time.Time) error {
	if len(s.users) > 0 {
		return ErrAlreadyInitialized
	}
	if s.bootstrap == nil {
		return ErrBootstrapExpired
	}
	if !now.Before(s.bootstrap.ExpiresAt) {
		s.clearBootstrapLocked()
		return ErrBootstrapExpired
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.bootstrap.Token)) != 1 {
		return ErrInvalidBootstrapToken
	}
	return nil
}

func (s *Store) BootstrapWithHash(token, username, passwordHash string, now time.Time) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkBootstrapLocked(token, now); err != nil {
		return User{}, err
	}
	uid, err := randomID("usr_")
	if err != nil {
		return User{}, err
	}
	ts := now.UTC()
	u := User{
		ID:                 uid,
		Username:           username,
		Role:               RoleAdmin,
		Status:             UserActive,
		PasswordHash:       passwordHash,
		MustChangePassword: false,
		AuthEpoch:          1,
		CreatedAt:          ts,
		UpdatedAt:          ts,
	}
	ev := auditEvent{
		At:    ts,
		Op:    "bootstrap",
		Actor: AuditActor{UserID: uid, AuthMethod: AuthBootstrap},
		User:  &u,
	}
	if err := s.commitLocked(ev, true); err != nil {
		return User{}, err
	}
	s.clearBootstrapLocked()
	return u, nil
}

func (s *Store) Bootstrap(token, username, password string, now time.Time) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	if err := s.CheckBootstrap(token, now); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	return s.BootstrapWithHash(token, username, hash, now)
}

func (s *Store) InitFirstAdmin(username, password string, actor AuditActor, now time.Time) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	if s.Initialized() {
		return User{}, ErrAlreadyInitialized
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	return s.InitFirstAdminWithHash(username, hash, actor, now)
}

func (s *Store) InitFirstAdminWithHash(username, passwordHash string, actor AuditActor, now time.Time) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.users) > 0 {
		return User{}, ErrAlreadyInitialized
	}
	uid, err := randomID("usr_")
	if err != nil {
		return User{}, err
	}
	if actor.UserID == "" {
		actor.UserID = uid
	}
	ts := now.UTC()
	u := User{
		ID:                 uid,
		Username:           username,
		Role:               RoleAdmin,
		Status:             UserActive,
		PasswordHash:       passwordHash,
		MustChangePassword: false,
		AuthEpoch:          1,
		CreatedAt:          ts,
		UpdatedAt:          ts,
	}
	ev := auditEvent{
		At:    ts,
		Op:    "init_first_admin",
		Actor: actor,
		User:  &u,
	}
	if err := s.commitLocked(ev, true); err != nil {
		return User{}, err
	}
	s.clearBootstrapLocked()
	return u, nil
}

func (s *Store) CreateUser(username, password string, role Role, actor AuditActor, now time.Time) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	if err := ValidateRole(role); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byUsername[username]; exists {
		return User{}, ErrUserExists
	}
	uid, err := randomID("usr_")
	if err != nil {
		return User{}, err
	}
	ts := now.UTC()
	u := User{
		ID:                 uid,
		Username:           username,
		Role:               role,
		Status:             UserActive,
		PasswordHash:       hash,
		MustChangePassword: true,
		AuthEpoch:          1,
		CreatedAt:          ts,
		UpdatedAt:          ts,
	}
	ev := auditEvent{
		At:    ts,
		Op:    "create_user",
		Actor: actor,
		User:  &u,
	}
	if err := s.commitLocked(ev, false); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *Store) UserByUsername(username string) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	uid, ok := s.byUsername[username]
	if !ok {
		return User{}, false
	}
	u, ok := s.users[uid]
	if !ok {
		return User{}, false
	}
	return u.clone(), true
}

func (s *Store) UserByID(userID string) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[userID]
	if !ok {
		return User{}, false
	}
	return u.clone(), true
}

func (s *Store) ChangeOwnPasswordWithHash(userID, newHash string, actor AuditActor, now time.Time) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.users[userID]
	if !ok || cur.Status != UserActive {
		return User{}, ErrUserNotFound
	}
	next := cur.clone()
	next.PasswordHash = newHash
	next.MustChangePassword = false
	next.AuthEpoch++
	next.UpdatedAt = now.UTC()
	ev := auditEvent{
		At:    now.UTC(),
		Op:    "change_own_password",
		Actor: actor,
		User:  &next,
	}
	if err := s.commitLocked(ev, false); err != nil {
		return User{}, err
	}
	return next, nil
}

func (s *Store) ListUsers() []User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]User, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u.clone())
	}
	slices.SortFunc(out, func(a, b User) int { return strings.Compare(a.Username, b.Username) })
	return out
}

func (s *Store) ResetPassword(username, newPassword string, actor AuditActor, now time.Time) (User, error) {
	hash, err := HashPassword(newPassword)
	if err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resetPasswordLocked(s.byUsername[username], hash, "reset_password", true, actor, now)
}

func (s *Store) ResetUserPassword(userID, tempPassword string, actor AuditActor, now time.Time) (User, error) {
	hash, err := HashPassword(tempPassword)
	if err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resetPasswordLocked(userID, hash, "reset_user_password", false, actor, now)
}

func (s *Store) resetPasswordLocked(userID, hash, op string, forceSnapshot bool, actor AuditActor, now time.Time) (User, error) {
	cur, ok := s.users[userID]
	if !ok {
		return User{}, ErrUserNotFound
	}
	next := cur.clone()
	next.PasswordHash = hash
	next.MustChangePassword = true
	next.AuthEpoch++
	next.UpdatedAt = now.UTC()
	ev := auditEvent{
		At:               now.UTC(),
		Op:               op,
		Actor:            actor,
		User:             &next,
		RevokeUserTokens: cur.ID,
	}
	if err := s.commitLocked(ev, forceSnapshot); err != nil {
		return User{}, err
	}
	return next, nil
}

func (s *Store) DisableUser(userID string, actor AuditActor, now time.Time) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.users[userID]
	if !ok {
		return User{}, ErrUserNotFound
	}
	if cur.Status == UserDisabled {
		return cur.clone(), nil
	}
	if cur.Role == RoleAdmin && s.activeAdminsLocked() <= 1 {
		return User{}, ErrLastAdminProtected
	}
	next := cur.clone()
	next.Status = UserDisabled
	next.AuthEpoch++
	next.UpdatedAt = now.UTC()
	ev := auditEvent{
		At:               now.UTC(),
		Op:               "disable_user",
		Actor:            actor,
		User:             &next,
		RevokeUserTokens: cur.ID,
		DisableUserKeys:  cur.ID,
	}
	if err := s.commitLocked(ev, false); err != nil {
		return User{}, err
	}
	return next, nil
}

func (s *Store) EnableUser(userID, tempPassword string, actor AuditActor, now time.Time) (User, error) {
	if err := ValidatePassword(tempPassword); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	cur, ok := s.users[userID]
	if !ok {
		s.mu.Unlock()
		return User{}, ErrUserNotFound
	}
	if cur.Status != UserDisabled {
		s.mu.Unlock()
		return User{}, ErrUserNotDisabled
	}
	oldHash := cur.PasswordHash
	s.mu.Unlock()
	if same, _ := VerifyPassword(tempPassword, oldHash); same {
		return User{}, ErrSamePassword
	}
	hash, err := HashPassword(tempPassword)
	if err != nil {
		return User{}, err
	}
	for {
		s.mu.Lock()
		cur, ok = s.users[userID]
		if !ok {
			s.mu.Unlock()
			return User{}, ErrUserNotFound
		}
		if cur.Status != UserDisabled {
			s.mu.Unlock()
			return User{}, ErrUserNotDisabled
		}
		if cur.PasswordHash != oldHash {
			oldHash = cur.PasswordHash
			s.mu.Unlock()
			if same, _ := VerifyPassword(tempPassword, oldHash); same {
				return User{}, ErrSamePassword
			}
			continue
		}
		next := cur.clone()
		next.Status = UserActive
		next.PasswordHash = hash
		next.MustChangePassword = true
		next.AuthEpoch++
		next.UpdatedAt = now.UTC()
		ev := auditEvent{
			At:               now.UTC(),
			Op:               "enable_user",
			Actor:            actor,
			User:             &next,
			RevokeUserTokens: cur.ID,
		}
		err = s.commitLocked(ev, false)
		s.mu.Unlock()
		if err != nil {
			return User{}, err
		}
		return next, nil
	}
}

func (s *Store) SetUserRole(userID string, role Role, actor AuditActor, now time.Time) (User, error) {
	if err := ValidateRole(role); err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.users[userID]
	if !ok {
		return User{}, ErrUserNotFound
	}
	if cur.Role == role {
		return cur.clone(), nil
	}
	if cur.Role == RoleAdmin && role != RoleAdmin && cur.Status == UserActive && s.activeAdminsLocked() <= 1 {
		return User{}, ErrLastAdminProtected
	}
	demoted := cur.Role == RoleAdmin && role == RoleMember
	next := cur.clone()
	next.Role = role
	if role == RoleAdmin {
		next.ExtraSources = nil
		next.ExtraModels = nil
	}
	next.AuthEpoch++
	next.UpdatedAt = now.UTC()
	ev := auditEvent{
		At:    now.UTC(),
		Op:    "set_user_role",
		Actor: actor,
		User:  &next,
	}
	if demoted {
		ev.RevokeUserTokens = cur.ID
	}
	if err := s.commitLocked(ev, false); err != nil {
		return User{}, err
	}
	return next, nil
}

func (s *Store) CreateToken(userID, name string, requestedPerms []string, expiresAt *time.Time, actor AuditActor, now time.Time) (plaintext string, meta TokenMeta, err error) {
	return s.CreateTokenChecked(userID, name, requestedPerms, expiresAt, actor, now, nil)
}

func (s *Store) CreateTokenChecked(userID, name string, requestedPerms []string, expiresAt *time.Time, actor AuditActor, now time.Time, check func(User) error) (plaintext string, meta TokenMeta, err error) {
	if err := ValidateTokenName(name); err != nil {
		return "", TokenMeta{}, err
	}
	if expiresAt != nil && !expiresAt.After(now) {
		return "", TokenMeta{}, ErrInvalidExpiry
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", TokenMeta{}, fmt.Errorf("generate admin token: %w", err)
	}
	plaintext = TokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:])
	tid, err := randomID("tok_")
	if err != nil {
		return "", TokenMeta{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok || u.Status != UserActive {
		return "", TokenMeta{}, ErrUserNotFound
	}
	if check != nil {
		if err := check(*u); err != nil {
			return "", TokenMeta{}, err
		}
	}
	perms, err := ResolveIssuedPermissions(requestedPerms, u.Role)
	if err != nil {
		return "", TokenMeta{}, err
	}
	var exp *time.Time
	if expiresAt != nil {
		v := expiresAt.UTC()
		exp = &v
	}
	ts := now.UTC()
	tok := storedToken{
		ID:          tid,
		Prefix:      plaintext[:12],
		Name:        name,
		UserID:      userID,
		TokenHash:   hashToken(plaintext),
		Permissions: perms,
		CreatedAt:   ts,
		ExpiresAt:   exp,
		Status:      TokenActive,
	}
	ev := auditEvent{
		At:    ts,
		Op:    "create_token",
		Actor: actor,
		Token: &tok,
	}
	if err := s.commitLocked(ev, false); err != nil {
		return "", TokenMeta{}, err
	}
	return plaintext, tok.meta(now), nil
}

func (s *Store) ListTokens(userID string, now time.Time) []TokenMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TokenMeta, 0)
	for _, tok := range s.tokens {
		if tok.UserID == userID {
			out = append(out, tok.meta(now))
		}
	}
	slices.SortFunc(out, func(a, b TokenMeta) int {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			if a.CreatedAt.After(b.CreatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (s *Store) RevokeToken(userID, tokenID string, actor AuditActor, now time.Time) (TokenMeta, error) {
	return s.RevokeTokenChecked(userID, tokenID, actor, now, nil)
}

func (s *Store) RevokeTokenChecked(userID, tokenID string, actor AuditActor, now time.Time, check func(User, *TokenMeta) error) (TokenMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.verifyActorLocked(userID, actor, now, check); err != nil {
		return TokenMeta{}, err
	}
	tok, ok := s.tokens[tokenID]
	if !ok || tok.UserID != userID {
		return TokenMeta{}, ErrTokenNotFound
	}
	if tok.Status == TokenRevoked {
		return tok.meta(now), nil
	}
	ev := auditEvent{
		At:            now.UTC(),
		Op:            "revoke_token",
		Actor:         actor,
		RevokeTokenID: tokenID,
	}
	if err := s.commitLocked(ev, false); err != nil {
		return TokenMeta{}, err
	}
	return s.tokens[tokenID].meta(now), nil
}

func (s *Store) TokenByID(tokenID string, now time.Time) TokenLookup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tok, ok := s.tokens[tokenID]
	if !ok {
		return TokenLookup{}
	}
	u, ok := s.users[tok.UserID]
	if !ok {
		return TokenLookup{Known: true}
	}
	meta := tok.meta(now)
	active := meta.Status == TokenActive && u.Status == UserActive
	return TokenLookup{
		Known:                true,
		Active:               active,
		User:                 u.clone(),
		Token:                meta,
		EffectivePermissions: EffectivePermissions(tok.Permissions, u.Role),
	}
}

func (s *Store) LookupToken(plaintext string, now time.Time) TokenLookup {
	if !strings.HasPrefix(plaintext, TokenPrefix) || len(plaintext) <= len(TokenPrefix) {
		return TokenLookup{}
	}
	digest := hashToken(plaintext)
	s.mu.RLock()
	defer s.mu.RUnlock()
	tid, ok := s.tokenByHash[digest]
	if !ok {
		return TokenLookup{}
	}
	tok := s.tokens[tid]
	u, ok := s.users[tok.UserID]
	if !ok {
		return TokenLookup{Known: true}
	}
	meta := tok.meta(now)
	active := meta.Status == TokenActive && u.Status == UserActive
	return TokenLookup{
		Known:                true,
		Active:               active,
		User:                 u.clone(),
		Token:                meta,
		EffectivePermissions: EffectivePermissions(tok.Permissions, u.Role),
	}
}
