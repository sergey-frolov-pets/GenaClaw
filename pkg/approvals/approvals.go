// Package approvals implements the one-shot, user-driven approval flow used by
// the shell safety guard for command classes that are neither blocked nor
// allowed outright ("ask" classes).
//
// A command that falls into an ask class is not executed: the exec tool returns
// an approval ID, the user replies `/approve <id>` in chat, and the exact same
// command may then run once, within a short window. The model itself can never
// approve a command — approval requires an explicit user message.
package approvals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultTTL bounds both a pending request and an approved-but-unused command.
	DefaultTTL = 10 * time.Minute

	// expiryGrace is how long an expired request stays on disk after its window
	// closed. The audit log has the full trail, so the file only needs enough
	// history to explain a fresh "expired" answer.
	expiryGrace = 24 * time.Hour

	// DefaultCleanupInterval is how often the background janitor rewrites the
	// file without finished and long-expired entries.
	DefaultCleanupInterval = time.Hour

	// maxEntries keeps the store file small; oldest finished entries are dropped.
	maxEntries = 200

	// auditMaxBytes is the size at which approvals.log is rotated. One file
	// holds roughly 4k records at the truncated command length.
	auditMaxBytes = 1 << 20

	// auditKeepFiles is how many rotated generations are kept (.1 .. .N).
	auditKeepFiles = 2

	storeFileName = "approvals.json"
	auditFileName = "approvals.log"
)

// State describes the lifecycle of an approval entry.
type State string

const (
	StatePending  State = "pending"
	StateApproved State = "approved"
	StateDenied   State = "denied"
	StateUsed     State = "used"
)

// Errors returned by the store. Callers usually only show them to the user.
var (
	ErrNotFound = errors.New("approval request not found")
	ErrExpired  = errors.New("approval request expired")
	ErrState    = errors.New("approval request is not pending")
)

// Entry is a single approval request.
type Entry struct {
	ID      string    `json:"id"`
	Command string    `json:"command"`
	Class   string    `json:"class"`
	State   State     `json:"state"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
}

// Done reports whether the entry can no longer change state.
func (e Entry) Done() bool {
	return e.State == StateUsed || e.State == StateDenied
}

type fileData struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Store persists approval entries in a single JSON file and appends an audit
// trail next to it. It is safe for concurrent use inside one process.
type Store struct {
	mu      sync.Mutex
	path    string
	logPath string
	now     func() time.Time
	grace   time.Duration

	// auditMax overrides auditMaxBytes; zero means the default.
	auditMax int64

	stop      chan struct{}
	startOnce sync.Once
	stopOnce  sync.Once
}

// New returns a store backed by path. The audit log lives next to it.
func New(path string) *Store {
	return &Store{
		path:    path,
		logPath: filepath.Join(filepath.Dir(path), auditFileName),
		now:     time.Now,
		grace:   expiryGrace,
		stop:    make(chan struct{}),
	}
}

var (
	defaultStoresMu sync.Mutex
	defaultStores   = map[string]*Store{}
)

// DefaultStore returns the store at ~/.picoclaw/approvals.json. The
// PICOCLAW_APPROVALS_PATH environment variable overrides the location (tests).
//
// One store instance per path is shared by the whole process: the exec tool and
// the cleanup janitor must not load-modify-save the same file under different
// mutexes, or a concurrent cleanup could drop a freshly added request.
func DefaultStore() *Store {
	path := strings.TrimSpace(os.Getenv("PICOCLAW_APPROVALS_PATH"))
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			home = "."
		}
		path = filepath.Join(home, ".picoclaw", storeFileName)
	}

	defaultStoresMu.Lock()
	defer defaultStoresMu.Unlock()
	if s, ok := defaultStores[path]; ok {
		return s
	}
	s := New(path)
	defaultStores[path] = s
	return s
}

var defaultJanitorOnce sync.Once

// StartDefaultJanitor cleans the default store once and then keeps it clean in
// the background. Safe to call from every startup path: only the first call
// does work.
func StartDefaultJanitor() {
	defaultJanitorOnce.Do(func() {
		s := DefaultStore()
		_, _ = s.CleanExpired()
		s.Start(DefaultCleanupInterval)
	})
}

// ID derives the short, stable identifier of a command. The same command always
// maps to the same ID, so a repeated request is idempotent.
func ID(command string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(command)))
	return hex.EncodeToString(sum[:4])
}

// Request records a pending approval for command and returns its ID. An existing
// pending or approved entry for the same command is reused.
func (s *Store) Request(command, class string, ttl time.Duration) (string, error) {
	if s == nil {
		return "", errors.New("approval store is nil")
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("empty command")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	entries := s.loadLocked()
	now := s.now()
	id := ID(command)

	for i := range entries {
		e := &entries[i]
		if e.ID != id {
			continue
		}
		if e.Done() || now.After(e.Expires) {
			continue
		}
		// Pending or approved: reuse, refresh the window so the user is not
		// chasing an entry that expires while they read the message.
		e.Expires = now.Add(ttl)
		e.Class = class
		if err := s.saveLocked(entries); err != nil {
			return "", err
		}
		// Dedupe keeps the entry list clean, but the audit trail must show every
		// attempt — otherwise a retry loop looks like a single request.
		s.auditLocked("request-reuse", id, class, command)
		return e.ID, nil
	}

	entries = append(entries, Entry{
		ID:      id,
		Command: command,
		Class:   class,
		State:   StatePending,
		Created: now,
		Expires: now.Add(ttl),
	})
	// The ID is derived from the command, so a retry after an expired window
	// appends another record with the same ID. Keep only the freshest live one:
	// otherwise Approve/Deny may hit an older, already expired duplicate.
	entries = pruneID(entries, id, now)
	if err := s.saveLocked(entries); err != nil {
		return "", err
	}
	s.auditLocked("request", id, class, command)
	return id, nil
}

// Approve marks a pending entry as approved. The approval window restarts now.
func (s *Store) Approve(id string) (Entry, error) {
	return s.setState(id, StateApproved, "approve")
}

// Deny marks a pending entry as denied for good.
func (s *Store) Deny(id string) (Entry, error) {
	return s.setState(id, StateDenied, "deny")
}

func (s *Store) setState(id string, target State, action string) (Entry, error) {
	if s == nil {
		return Entry{}, errors.New("approval store is nil")
	}
	id = normalizeID(id)

	s.mu.Lock()
	defer s.mu.Unlock()

	entries := s.loadLocked()
	now := s.now()
	// Pick the freshest live entry: a command may have several records with the
	// same ID left over from earlier requests, and an old expired one must not
	// shadow a newer pending one.
	idx := -1
	matched := false
	for i := range entries {
		if entries[i].ID != id {
			continue
		}
		matched = true
		if entries[i].Done() || now.After(entries[i].Expires) {
			continue
		}
		idx = i
	}
	if idx < 0 {
		if matched {
			return Entry{}, ErrExpired
		}
		return Entry{}, ErrNotFound
	}
	e := &entries[idx]
	if e.State != StatePending {
		return *e, ErrState
	}
	e.State = target
	e.Expires = now.Add(DefaultTTL)
	entries = pruneID(entries, id, now)
	if err := s.saveLocked(entries); err != nil {
		return Entry{}, err
	}
	s.auditLocked(action, id, e.Class, e.Command)
	return *e, nil
}

// pruneID drops every record for id except the freshest live one.
func pruneID(entries []Entry, id string, now time.Time) []Entry {
	keep := -1
	for i := range entries {
		if entries[i].ID == id && !entries[i].Done() && !now.After(entries[i].Expires) {
			keep = i
		}
	}
	if keep < 0 {
		return entries
	}
	out := entries[:0]
	for i, e := range entries {
		if e.ID == id && i != keep {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Consume returns true once if command has a live approval, and burns it.
func (s *Store) Consume(command string) bool {
	if s == nil {
		return false
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	entries := s.loadLocked()
	now := s.now()
	id := ID(command)
	for i := range entries {
		e := &entries[i]
		if e.ID != id || e.State != StateApproved {
			continue
		}
		if now.After(e.Expires) {
			return false
		}
		e.State = StateUsed
		e.Expires = now
		if err := s.saveLocked(entries); err != nil {
			return false
		}
		s.auditLocked("consume", id, e.Class, e.Command)
		return true
	}
	return false
}

// List returns live entries (pending and approved), newest first.
func (s *Store) List() ([]Entry, error) {
	if s == nil {
		return nil, errors.New("approval store is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries := s.loadLocked()
	now := s.now()
	live := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.Done() || now.After(e.Expires) {
			continue
		}
		live = append(live, e)
	}
	sort.Slice(live, func(i, j int) bool { return live[i].Created.After(live[j].Created) })
	return live, nil
}

func normalizeID(id string) string {
	// Аргумент может прийти с markdown-мусором («`423873d1`,») — из чата
	// или кнопки. Срезаем обрамляющие кавычки/бэктики и пунктуацию,
	// середину не трогаем.
	id = strings.Trim(id, "`*_~\"'([{< ")
	id = strings.TrimRight(id, ".,;:!?)>]}\"'`*_~ ")
	return strings.ToLower(strings.TrimSpace(id))
}

func (s *Store) loadLocked() []Entry {
	entries, ok := s.readRawLocked()
	if !ok {
		return nil
	}
	kept, _ := s.pruneLocked(entries)
	return kept
}

// readRawLocked returns every entry as stored on disk, without filtering.
func (s *Store) readRawLocked() ([]Entry, bool) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, false
	}
	var fd fileData
	if err := json.Unmarshal(data, &fd); err != nil {
		return nil, false
	}
	return fd.Entries, true
}

// pruneLocked drops finished entries immediately and expired ones after the
// grace period, so a long-expired approval can never be revived. It returns the
// kept entries and how many were removed.
func (s *Store) pruneLocked(entries []Entry) ([]Entry, int) {
	now := s.now()
	grace := s.grace
	if grace <= 0 {
		grace = expiryGrace
	}
	kept := entries[:0]
	for _, e := range entries {
		if e.Done() {
			continue
		}
		if now.After(e.Expires.Add(grace)) {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) > maxEntries {
		kept = kept[len(kept)-maxEntries:]
	}
	return kept, len(entries) - len(kept)
}

// CleanExpired rewrites the store file without finished and long-expired
// entries and returns how many were dropped. A clean file is not rewritten, and
// a missing file is not created. Callers may run it at any time; the background
// janitor started by Start does it periodically.
func (s *Store) CleanExpired() (int, error) {
	if s == nil {
		return 0, errors.New("approval store is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, ok := s.readRawLocked()
	if !ok || len(entries) == 0 {
		return 0, nil
	}
	kept, removed := s.pruneLocked(entries)
	if removed == 0 {
		return 0, nil
	}
	if err := s.saveLocked(kept); err != nil {
		return 0, err
	}
	return removed, nil
}

// Start runs the cleanup janitor in the background. A zero or negative interval
// falls back to DefaultCleanupInterval. Safe to call multiple times: only the
// first call starts the goroutine, which runs until Stop or process exit.
func (s *Store) Start(interval time.Duration) {
	if s == nil || s.stop == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultCleanupInterval
	}
	s.startOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					_, _ = s.CleanExpired()
				case <-s.stop:
					return
				}
			}
		}()
	})
}

// Stop terminates the janitor. Safe to call multiple times.
func (s *Store) Stop() {
	if s == nil || s.stop == nil {
		return
	}
	s.stopOnce.Do(func() { close(s.stop) })
}

func (s *Store) saveLocked(entries []Entry) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(fileData{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) auditLocked(action, id, class, command string) {
	if s.logPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.logPath), 0o700); err != nil {
		return
	}
	s.rotateAuditLocked()
	f, err := os.OpenFile(s.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s\t%s\t%s\t%s\t%q\n",
		s.now().UTC().Format(time.RFC3339), action, id, class, truncate(command, 200))
}

// rotateAuditLocked shifts approvals.log → .1 → … → .N once the file reaches
// the size limit, so the audit trail stays bounded. Missing generations are not
// an error: rotation simply fills the lowest free slot.
func (s *Store) rotateAuditLocked() {
	limit := s.auditMax
	if limit <= 0 {
		limit = auditMaxBytes
	}
	fi, err := os.Stat(s.logPath)
	if err != nil || fi.Size() < limit {
		return
	}
	keep := auditKeepFiles
	if keep < 1 {
		keep = 1
	}
	for i := keep; i > 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", s.logPath, i-1), fmt.Sprintf("%s.%d", s.logPath, i))
	}
	_ = os.Rename(s.logPath, s.logPath+".1")
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
