// Package repo provides persistence adapters for rekon.
//
// It stores and retrieves runs, snapshots, break cases, and comments.
// Repository code persists domain results; it must not contain business rules.
package repo

import (
	"sync"
	"time"

	"github.com/fakhriaunur/rekon/internal/recon"
)

// RunRecord represents a persisted reconciliation run with its snapshot.
type RunRecord struct {
	ID             string
	Status         string
	CreatedAt      time.Time
	CompletedAt    time.Time
	BankFilename   string
	LedgerFilename string
	Snapshot       *recon.RunSnapshot
}

// RunStore provides thread-safe in-memory storage for runs.
// Used during early v0.1.0 development before Postgres-backed persistence
// is wired in a later feature.
type RunStore struct {
	mu   sync.RWMutex
	runs map[string]*RunRecord
}

// NewRunStore creates an empty run store.
func NewRunStore() *RunStore {
	return &RunStore{
		runs: make(map[string]*RunRecord),
	}
}

// SaveRun persists a run record.
func (s *RunStore) SaveRun(run *RunRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[run.ID] = run
}

// GetRun retrieves a run record by ID.
// The bool indicates whether the run was found.
func (s *RunStore) GetRun(id string) (*RunRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	run, ok := s.runs[id]
	return run, ok
}

// ListRuns returns all completed runs sorted newest first.
// Currently returns in arbitrary order; Postgres-backed store will
// add proper ordering.
func (s *RunStore) ListRuns() []*RunRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]*RunRecord, 0, len(s.runs))
	for _, run := range s.runs {
		result = append(result, run)
	}
	return result
}
