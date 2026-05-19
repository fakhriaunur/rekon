// Package investigation provides the mutable break workflow layer for rekon.
//
// It manages break case creation from residual seeds, owner assignment,
// status transitions, timestamped comments, and reassignment.
// This package does not recompute match outcomes.
package investigation

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/fakhriaunur/rekon/internal/recon"
)

// Status represents the workflow status of a break case.
type Status int

const (
	StatusOpen        Status = iota // break is open and unresolved
	StatusUnderReview               // analyst is actively reviewing
	StatusResolved                  // analyst has resolved the break
	StatusClosed                    // case is closed
)

// String returns a human-readable label.
func (s Status) String() string {
	switch s {
	case StatusOpen:
		return "open"
	case StatusUnderReview:
		return "under review"
	case StatusResolved:
		return "resolved"
	case StatusClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// DBString returns a compact DB-safe label for the status.
func (s Status) DBString() string {
	switch s {
	case StatusOpen:
		return "open"
	case StatusUnderReview:
		return "under_review"
	case StatusResolved:
		return "resolved"
	case StatusClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// ParseStatus parses a status string (short or long form) into a Status value.
func ParseStatus(s string) (Status, error) {
	switch s {
	case "open", "Open":
		return StatusOpen, nil
	case "under_review", "under review", "Under Review":
		return StatusUnderReview, nil
	case "resolved", "Resolved":
		return StatusResolved, nil
	case "closed", "Closed":
		return StatusClosed, nil
	default:
		return StatusOpen, fmt.Errorf("invalid status: %s", s)
	}
}

// ValidTransitions returns the statuses that can be transitioned to from
// the current status.
func (s Status) ValidTransitions() []Status {
	switch s {
	case StatusOpen:
		return []Status{StatusUnderReview, StatusResolved, StatusClosed}
	case StatusUnderReview:
		return []Status{StatusResolved, StatusOpen, StatusClosed}
	case StatusResolved:
		return []Status{StatusClosed, StatusOpen}
	case StatusClosed:
		return []Status{StatusOpen}
	default:
		return nil
	}
}

// CanTransitionTo reports whether a transition to the target status is valid.
func (s Status) CanTransitionTo(target Status) bool {
	for _, t := range s.ValidTransitions() {
		if t == target {
			return true
		}
	}
	return false
}

// Case is a mutable break workflow case materialized from a residual seed.
type Case struct {
	ID             string
	RunID          string
	SeedID         string
	Type           string // break type (human-readable)
	Status         Status
	Owner          string
	ExternalRef    string
	InternalRef    string
	ExternalAmt    string
	InternalAmt    string
	Reason         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Comment is a timestamped message on a break case.
type Comment struct {
	ID        string
	BreakID   string
	Author    string
	Message   string
	CreatedAt time.Time
}

// NewCaseFromSeed creates a Case from a break seed and run metadata.
func NewCaseFromSeed(id string, runID string, seed recon.BreakSeed) Case {
	c := Case{
		ID:        id,
		RunID:     runID,
		SeedID:    seed.SeedID(),
		Type:      seed.Type.String(),
		Status:    StatusOpen,
		Reason:    seed.Reason,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}

	if seed.ExternalRecord != nil {
		c.ExternalRef = seed.ExternalRecord.Reference
		c.ExternalAmt = seed.ExternalRecord.Amount.String()
	}
	if seed.InternalRecord != nil {
		c.InternalRef = seed.InternalRecord.Reference
		c.InternalAmt = seed.InternalRecord.Amount.String()
	}

	return c
}

// ---------------------------------------------------------------------------
// Store interface
// ---------------------------------------------------------------------------

// Store defines persistence operations for break cases.
type Store interface {
	CreateCase(c Case) error
	GetCase(id string) (*Case, bool)
	GetCaseBySeed(runID, seedID string) (*Case, bool)
	ListCasesByRun(runID string) ([]Case, error)
	ListUnresolvedCasesByRun(runID string) ([]Case, error)
	UpdateCase(c Case) error
	AddComment(comment Comment) error
	ListComments(breakID string) ([]Comment, error)
}

// ---------------------------------------------------------------------------
// Service — validates workflow operations
// ---------------------------------------------------------------------------

// Service provides validated operations on break cases.
type Service struct {
	store Store
}

// NewService creates a new break investigation service.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// MaterializeBreaks creates cases from break seeds for a completed run.
// It skips seeds that already have cases (idempotent).
func (s *Service) MaterializeBreaks(runID string, seeds []recon.BreakSeed) ([]Case, error) {
	var created []Case
	for _, seed := range seeds {
		// Check if a case already exists for this seed (idempotent).
		if existing, ok := s.store.GetCaseBySeed(runID, seed.SeedID()); ok && existing != nil {
			continue
		}

		caseID := newCaseID()
		c := NewCaseFromSeed(caseID, runID, seed)
		if err := s.store.CreateCase(c); err != nil {
			return created, fmt.Errorf("create case: %w", err)
		}
		created = append(created, c)
	}
	return created, nil
}

// GetCase retrieves a break case by ID.
func (s *Service) GetCase(id string) (*Case, error) {
	c, ok := s.store.GetCase(id)
	if !ok {
		return nil, fmt.Errorf("case %s not found", id)
	}
	return c, nil
}

// GetCaseBySeed retrieves a break case by run ID and seed ID.
func (s *Service) GetCaseBySeed(runID, seedID string) (*Case, error) {
	c, ok := s.store.GetCaseBySeed(runID, seedID)
	if !ok {
		return nil, fmt.Errorf("case for run %s seed %s not found", runID, seedID)
	}
	return c, nil
}

// ListCasesByRun returns all break cases for a run.
func (s *Service) ListCasesByRun(runID string) ([]Case, error) {
	return s.store.ListCasesByRun(runID)
}

// ListUnresolvedCasesByRun returns only unresolved break cases for a run.
func (s *Service) ListUnresolvedCasesByRun(runID string) ([]Case, error) {
	return s.store.ListUnresolvedCasesByRun(runID)
}

// AssignOwner assigns (or reassigns) an owner to a break case.
func (s *Service) AssignOwner(caseID, owner string) (*Case, error) {
	c, ok := s.store.GetCase(caseID)
	if !ok {
		return nil, fmt.Errorf("case %s not found", caseID)
	}
	c.Owner = owner
	c.UpdatedAt = time.Now().UTC()
	if err := s.store.UpdateCase(*c); err != nil {
		return nil, fmt.Errorf("update case: %w", err)
	}
	return c, nil
}

// ChangeStatus transitions the case to a new status if the transition is valid.
func (s *Service) ChangeStatus(caseID string, newStatus Status) (*Case, error) {
	c, ok := s.store.GetCase(caseID)
	if !ok {
		return nil, fmt.Errorf("case %s not found", caseID)
	}
	if !c.Status.CanTransitionTo(newStatus) {
		return nil, fmt.Errorf(
			"cannot transition from %q to %q",
			c.Status.String(), newStatus.String(),
		)
	}
	c.Status = newStatus
	c.UpdatedAt = time.Now().UTC()
	if err := s.store.UpdateCase(*c); err != nil {
		return nil, fmt.Errorf("update case: %w", err)
	}
	return c, nil
}

// AddComment adds a timestamped comment to a break case and updates
// the case's updated-at timestamp to reflect the new activity.
func (s *Service) AddComment(caseID, author, message string) (*Comment, error) {
	// Verify case exists.
	c, ok := s.store.GetCase(caseID)
	if !ok {
		return nil, fmt.Errorf("case %s not found", caseID)
	}

	comment := Comment{
		ID:        newCommentID(),
		BreakID:   caseID,
		Author:    author,
		Message:   message,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.store.AddComment(comment); err != nil {
		return nil, fmt.Errorf("add comment: %w", err)
	}

	// Update case updated-at to reflect new comment activity.
	c.UpdatedAt = time.Now().UTC()
	if err := s.store.UpdateCase(*c); err != nil {
		return nil, fmt.Errorf("update case timestamp: %w", err)
	}

	return &comment, nil
}

// GetComments returns all comments for a break case, oldest first.
func (s *Service) GetComments(caseID string) ([]Comment, error) {
	return s.store.ListComments(caseID)
}

// newCaseID generates a random hex case ID.
func newCaseID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "brk-" + hex.EncodeToString(b)
}

// newCommentID generates a random hex comment ID.
func newCommentID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "cmt-" + hex.EncodeToString(b)
}
