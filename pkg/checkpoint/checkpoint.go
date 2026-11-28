// Package checkpoint keeps the previous content of files touched by the file
// tools so a bad edit can be rolled back without hand-made .bak copies.
//
// Layout: one pair of files per snapshot inside the store directory:
//
//	<id>.bak   — raw bytes of the file before the change
//	<id>.json  — metadata (path, tool, created_at, size, sha256)
//
// Every snapshot is written atomically (temp file + rename, mode 0600).
package checkpoint

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// MaxSnapshotSize is the largest file we are willing to copy.
	MaxSnapshotSize = 2 * 1024 * 1024 // 2 MiB
	DefaultMaxCount = 300
	DefaultMaxAge   = 14 * 24 * time.Hour
)

// ErrTooLarge is returned when the file is bigger than MaxSnapshotSize.
var ErrTooLarge = errors.New("file is too large to snapshot")

// Entry describes one saved snapshot.
type Entry struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Tool      string    `json:"tool"`
	CreatedAt time.Time `json:"created_at"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
}

// Store is a directory of snapshots. It is safe for concurrent use: each
// snapshot is an independent file pair and listing reads the directory.
type Store struct {
	dir      string
	maxCount int
	maxAge   time.Duration
}

// DefaultDir returns <picoclaw home>/checkpoints.
func DefaultDir() string {
	if home := os.Getenv("PICOCLAW_HOME"); home != "" {
		return filepath.Join(home, "checkpoints")
	}
	if userHome, err := os.UserHomeDir(); err == nil && userHome != "" {
		return filepath.Join(userHome, ".picoclaw", "checkpoints")
	}
	return filepath.Join(".picoclaw", "checkpoints")
}

// NewStore creates a store rooted at dir. Empty dir means DefaultDir.
func NewStore(dir string) *Store {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultDir()
	}
	return &Store{dir: dir, maxCount: DefaultMaxCount, maxAge: DefaultMaxAge}
}

// WithLimits overrides the pruning thresholds (maxCount <= 0 keeps the default).
func (s *Store) WithLimits(maxCount int, maxAge time.Duration) *Store {
	if maxCount > 0 {
		s.maxCount = maxCount
	}
	if maxAge > 0 {
		s.maxAge = maxAge
	}
	return s
}

// Dir returns the snapshot directory.
func (s *Store) Dir() string { return s.dir }

// Snap stores content as the previous version of path.
func (s *Store) Snap(path string, content []byte, tool string) (Entry, error) {
	if int64(len(content)) > MaxSnapshotSize {
		return Entry{}, ErrTooLarge
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Entry{}, err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Entry{}, err
	}

	sum := sha256.Sum256(content)
	entry := Entry{
		ID:        newID(),
		Path:      abs,
		Tool:      tool,
		CreatedAt: time.Now(),
		Size:      int64(len(content)),
		SHA256:    hex.EncodeToString(sum[:]),
	}

	if err := writeFileAtomic(s.blobPath(entry.ID), content); err != nil {
		return Entry{}, err
	}
	meta, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return Entry{}, err
	}
	if err := writeFileAtomic(s.metaPath(entry.ID), meta); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

// List returns snapshots, newest first. limit <= 0 means no limit.
func (s *Store) List(limit int) ([]Entry, error) {
	metas, err := filepath.Glob(filepath.Join(s.dir, "*.json"))
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(metas))
	for _, m := range metas {
		raw, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			continue
		}
		if e.ID == "" {
			continue
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].CreatedAt.After(entries[j].CreatedAt) })
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

// Get returns a snapshot entry by ID. Besides the exact ID it accepts a unique
// prefix or a unique suffix, so the short random tail shown by /restore works.
func (s *Store) Get(id string) (Entry, error) {
	entries, err := s.List(0)
	if err != nil {
		return Entry{}, err
	}
	var matches []Entry
	for _, e := range entries {
		if e.ID == id {
			return e, nil
		}
		if strings.HasPrefix(e.ID, id) || strings.HasSuffix(e.ID, id) {
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Entry{}, fmt.Errorf("checkpoint %q not found", id)
	default:
		return Entry{}, fmt.Errorf("checkpoint %q is ambiguous (%d matches)", id, len(matches))
	}
}

// Content returns the saved bytes of a snapshot.
func (s *Store) Content(e Entry) ([]byte, error) {
	data, err := os.ReadFile(s.blobPath(e.ID))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if e.SHA256 != "" && hex.EncodeToString(sum[:]) != e.SHA256 {
		return nil, fmt.Errorf("checkpoint %s is corrupted (sha256 mismatch)", e.ID)
	}
	return data, nil
}

// Restore writes the snapshot back to target. Empty target means the original
// path. When the target has changed since the snapshot and force is false the
// restore is refused.
func (s *Store) Restore(id, target string, force bool) (Entry, error) {
	e, err := s.Get(id)
	if err != nil {
		return Entry{}, err
	}
	data, err := s.Content(e)
	if err != nil {
		return Entry{}, err
	}
	if strings.TrimSpace(target) == "" {
		target = e.Path
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return Entry{}, err
	}
	// Guard against restoring into a secret location by accident.
	if isSensitivePath(abs) {
		return Entry{}, fmt.Errorf("refusing to restore into %s (secret path)", abs)
	}
	if !force {
		if current, err := os.ReadFile(abs); err == nil {
			sum := sha256.Sum256(current)
			if hex.EncodeToString(sum[:]) != e.SHA256 {
				return Entry{}, fmt.Errorf(
					"%s changed since the snapshot; pass --force to overwrite", abs)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return Entry{}, err
	}
	if err := writeFileAtomic(abs, data); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// Prune removes snapshots older than maxAge and keeps at most maxCount newest.
func (s *Store) Prune() (int, error) {
	entries, err := s.List(0)
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-s.maxAge)
	removed := 0
	for i, e := range entries {
		tooOld := e.CreatedAt.Before(cutoff)
		tooMany := i >= s.maxCount
		if !tooOld && !tooMany {
			continue
		}
		for _, p := range []string{s.blobPath(e.ID), s.metaPath(e.ID)} {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return removed, err
			}
		}
		removed++
	}
	return removed, nil
}

func (s *Store) blobPath(id string) string { return filepath.Join(s.dir, id+".bak") }
func (s *Store) metaPath(id string) string { return filepath.Join(s.dir, id+".json") }

func newID() string {
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	return time.Now().Format("20060102-150405.000") + "-" + hex.EncodeToString(buf)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func isSensitivePath(path string) bool {
	lower := strings.ToLower(filepath.ToSlash(path))
	base := strings.ToLower(filepath.Base(path))
	if base == ".env" || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".pem") {
		return true
	}
	return strings.Contains(lower, "/svault/") || strings.Contains(lower, "/vault-keys/")
}
