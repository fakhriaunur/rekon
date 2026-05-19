// Package repo provides persistence adapters for rekon.
//
// It stores and retrieves runs, snapshots, break cases, and comments.
// Repository code persists domain results; it must not contain business rules.
package repo

import (
	"sort"
	"sync"
	"time"

	"github.com/fakhriaunur/rekon/internal/investigation"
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
func (s *RunStore) ListRuns() []*RunRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]*RunRecord, 0, len(s.runs))
	for _, run := range s.runs {
		result = append(result, run)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CompletedAt.After(result[j].CompletedAt)
	})
	return result
}

// ---------------------------------------------------------------------------
// BreakStore — in-memory storage for break cases and comments
// ---------------------------------------------------------------------------

// BreakStore provides thread-safe in-memory storage for break workflow state.
type BreakStore struct {
	mu       sync.RWMutex
	cases    map[string]*investigation.Case // case ID -> case
	bySeed   map[string]*investigation.Case // runID+seedID -> case
	comments map[string][]investigation.Comment // breakID -> comments
}

// NewBreakStore creates an empty break store.
func NewBreakStore() *BreakStore {
	return &BreakStore{
		cases:    make(map[string]*investigation.Case),
		bySeed:   make(map[string]*investigation.Case),
		comments: make(map[string][]investigation.Comment),
	}
}

// CreateCase persists a new break case.
func (s *BreakStore) CreateCase(c investigation.Case) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cases[c.ID] = &c
	seedKey := c.RunID + "|" + c.SeedID
	s.bySeed[seedKey] = &c
	return nil
}

// GetCase retrieves a break case by ID.
func (s *BreakStore) GetCase(id string) (*investigation.Case, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.cases[id]
	if !ok {
		return nil, false
	}
	// Return a copy to prevent external mutation.
	cp := *c
	return &cp, true
}

// GetCaseBySeed retrieves a break case by run ID and seed ID.
func (s *BreakStore) GetCaseBySeed(runID, seedID string) (*investigation.Case, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seedKey := runID + "|" + seedID
	c, ok := s.bySeed[seedKey]
	if !ok {
		return nil, false
	}
	cp := *c
	return &cp, true
}

// ListCasesByRun returns all break cases for a run, ordered by created_at ascending
// (oldest first), with case ID as tiebreaker for deterministic ordering.
func (s *BreakStore) ListCasesByRun(runID string) ([]investigation.Case, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []investigation.Case
	for _, c := range s.cases {
		if c.RunID == runID {
			result = append(result, *c)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if !result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].CreatedAt.Before(result[j].CreatedAt)
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}

// ListUnresolvedCasesByRun returns only unresolved cases for a run (open or under_review),
// ordered by created_at ascending (oldest first), with case ID as tiebreaker for
// deterministic ordering.
func (s *BreakStore) ListUnresolvedCasesByRun(runID string) ([]investigation.Case, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []investigation.Case
	for _, c := range s.cases {
		if c.RunID == runID && (c.Status == investigation.StatusOpen || c.Status == investigation.StatusUnderReview) {
			result = append(result, *c)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if !result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].CreatedAt.Before(result[j].CreatedAt)
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}

// UpdateCase updates an existing break case.
func (s *BreakStore) UpdateCase(c investigation.Case) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.cases[c.ID]
	if !ok {
		return nil // not found, silently ignore
	}
	*existing = c
	// Update seed index.
	seedKey := c.RunID + "|" + c.SeedID
	s.bySeed[seedKey] = existing
	return nil
}

// AddComment persists a timestamped comment on a break case.
func (s *BreakStore) AddComment(comment investigation.Comment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comments[comment.BreakID] = append(s.comments[comment.BreakID], comment)
	return nil
}

// ListComments returns all comments for a break case, ordered by created_at ascending.
func (s *BreakStore) ListComments(breakID string) ([]investigation.Comment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	comments := s.comments[breakID]
	result := make([]investigation.Comment, len(comments))
	copy(result, comments)
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	return result, nil
}

var _ investigation.Store = (*BreakStore)(nil)
