package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/memorycmd"
)

const (
	// MemoryFileName is the legacy workspace memory filename.
	MemoryFileName = "MEMORY.md"

	// MemoryStateKey stores the rendered memory text in ADK session state.
	MemoryStateKey = "balda_memory"
	// MemoryVersionStateKey stores the memory snapshot version in ADK session state.
	MemoryVersionStateKey = "balda_memory_version"
	// MemoryUpdatedAtStateKey stores the latest memory update timestamp in ADK session state.
	MemoryUpdatedAtStateKey = "balda_memory_updated_at"

	kvMemoryKey = memorycmd.Key
)

// KVStore persists JSON-compatible values by key.
type KVStore interface {
	GetJSON(ctx context.Context, key string) (value any, ok bool, err error)
	SetJSON(ctx context.Context, key string, value any) error
}

// Snapshot is a rendered view of the persisted memory state at one update boundary.
type Snapshot struct {
	Content   string
	Version   int64
	UpdatedAt string
	Found     bool
}

// Store manages Balda memory persistence.
//
// Writes are serialized inside this process. Balda assumes one active process
// per state database; the KV store does not provide cross-process compare-and-swap.
type Store struct {
	kv             KVStore
	legacyStateDir string
	memoryEnabled  bool
	mu             sync.Mutex
}

// NewStore creates a memory store backed by kv.
func NewStore(kv KVStore, legacyStateDir string, memoryEnabled bool) *Store {
	return &Store{
		kv:             kv,
		legacyStateDir: strings.TrimSpace(legacyStateDir),
		memoryEnabled:  memoryEnabled,
	}
}

// MemoryEnabled reports whether memory operations should read and write data.
func (s *Store) MemoryEnabled() bool {
	return s != nil && s.memoryEnabled
}

// ReadMemory returns the rendered memory content.
func (s *Store) ReadMemory(ctx context.Context) (string, error) {
	snapshot, err := s.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	return snapshot.Content, nil
}

// Snapshot returns the complete rendered memory and its version.
func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	if s == nil || !s.memoryEnabled {
		return Snapshot{}, nil
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, err := s.loadRecordLocked(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	return snapshotFromRecord(rec), nil
}

// Remember appends fact to memory and returns the updated snapshot.
func (s *Store) Remember(ctx context.Context, fact string) (Snapshot, error) {
	if s == nil {
		return Snapshot{}, fmt.Errorf("memory store is required")
	}
	if !s.memoryEnabled {
		return Snapshot{}, fmt.Errorf("memory is disabled")
	}
	if s.kv == nil {
		return Snapshot{}, fmt.Errorf("memory kv store is required")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return Snapshot{}, fmt.Errorf("fact is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, err := s.loadRecordLocked(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if rec.Version == math.MaxInt64 {
		return Snapshot{}, memorycmd.ErrUnavailable
	}
	nextVersion := rec.Version + 1
	now := nextUpdatedAt(rec.UpdatedAt)
	rec.Version = nextVersion
	rec.UpdatedAt = now
	rec.Entries = append(rec.Entries, memorycmd.Entry{
		Version:   nextVersion,
		CreatedAt: now,
		Fact:      fact,
	})
	if err := s.saveRecordLocked(ctx, rec); err != nil {
		return Snapshot{}, err
	}
	return snapshotFromRecord(rec), nil
}

// VersionStateValue formats version for ADK session state.
func VersionStateValue(version int64) string {
	if version <= 0 {
		return ""
	}
	return strconv.FormatInt(version, 10)
}

// VersionFromState parses a memory version from ADK session state.
func VersionFromState(value any) int64 {
	switch v := value.(type) {
	case int:
		return int64(v)
	case int64:
		return v
	case float64:
		return int64(v)
	case string:
		version, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return version
	default:
		return 0
	}
}

func (s *Store) loadRecordLocked(ctx context.Context) (memorycmd.Record, error) {
	if s.kv == nil {
		return memorycmd.Record{}, nil
	}
	value, ok, err := s.kv.GetJSON(ctx, kvMemoryKey)
	if err != nil {
		return memorycmd.Record{}, fmt.Errorf("read memory kv: %w", err)
	}
	if ok {
		rec, err := normalizeRecord(value)
		if err != nil {
			return memorycmd.Record{}, err
		}
		return rec, nil
	}
	rec, imported, err := s.importLegacyRecord(ctx)
	if err != nil {
		return memorycmd.Record{}, err
	}
	if imported {
		if err := s.saveRecordLocked(ctx, rec); err != nil {
			return memorycmd.Record{}, err
		}
	}
	return rec, nil
}

func (s *Store) saveRecordLocked(ctx context.Context, rec memorycmd.Record) error {
	if s.kv == nil {
		return fmt.Errorf("memory kv store is required")
	}
	if err := s.kv.SetJSON(ctx, kvMemoryKey, rec); err != nil {
		return fmt.Errorf("write memory kv: %w", err)
	}
	return nil
}

func (s *Store) importLegacyRecord(ctx context.Context) (memorycmd.Record, bool, error) {
	if strings.TrimSpace(s.legacyStateDir) == "" {
		return memorycmd.Record{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return memorycmd.Record{}, false, err
	}
	content, err := os.ReadFile(filepath.Join(s.legacyStateDir, MemoryFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return memorycmd.Record{}, false, nil
		}
		return memorycmd.Record{}, false, fmt.Errorf("read legacy %s: %w", MemoryFileName, err)
	}
	fact := strings.TrimSpace(string(content))
	if fact == "" {
		return memorycmd.Record{}, false, nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	return memorycmd.Record{
		Version:   1,
		UpdatedAt: now,
		Entries: []memorycmd.Entry{{
			Version:   1,
			CreatedAt: now,
			Fact:      fact,
		}},
	}, true, nil
}

func normalizeRecord(value any) (memorycmd.Record, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return memorycmd.Record{}, memorycmd.ErrUnavailable
	}
	var rec *memorycmd.Record
	if err := json.Unmarshal(data, &rec); err != nil || rec == nil || rec.Version < 0 {
		return memorycmd.Record{}, memorycmd.ErrUnavailable
	}
	if rec.Version == 0 {
		if rec.UpdatedAt != "" || len(rec.Entries) != 0 {
			return memorycmd.Record{}, memorycmd.ErrUnavailable
		}
		return *rec, nil
	}
	updated, err := time.Parse(time.RFC3339Nano, rec.UpdatedAt)
	if err != nil || updated.IsZero() {
		return memorycmd.Record{}, memorycmd.ErrUnavailable
	}
	ids := make(map[int64]bool, len(rec.Entries))
	for _, entry := range rec.Entries {
		created, err := time.Parse(time.RFC3339Nano, entry.CreatedAt)
		if entry.Version <= 0 || entry.Version > rec.Version || ids[entry.Version] || strings.TrimSpace(entry.Fact) == "" || err != nil || created.IsZero() || created.After(updated) {
			return memorycmd.Record{}, memorycmd.ErrUnavailable
		}
		ids[entry.Version] = true
	}
	rec.UpdatedAt = updated.UTC().Format(time.RFC3339Nano)
	return *rec, nil
}

func nextUpdatedAt(previous string) string {
	now := time.Now().UTC()
	if previousAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(previous)); err == nil && !now.After(previousAt) {
		now = previousAt.Add(time.Nanosecond)
	}
	return now.Format(time.RFC3339Nano)
}

func snapshotFromRecord(rec memorycmd.Record) Snapshot {
	facts := make([]string, 0, len(rec.Entries))
	for _, item := range rec.Entries {
		if fact := strings.TrimSpace(item.Fact); fact != "" {
			facts = append(facts, fact)
		}
	}
	content := strings.Join(facts, "\n\n")
	return Snapshot{
		Content:   content,
		Version:   rec.Version,
		UpdatedAt: rec.UpdatedAt,
		Found:     content != "",
	}
}
