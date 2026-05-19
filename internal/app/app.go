// Package app provides the application orchestration layer for rekon.
//
// It coordinates intake, reconciliation, persistence, and workflow
// materialisation while keeping those concerns out of HTTP handlers.
package app

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/fakhriaunur/rekon/internal/ingest"
)

// IntakeSession holds the in-memory validation state for a single intake
// flow. A session is created when the first file is uploaded and lives
// until the run is created or the session expires.
type IntakeSession struct {
	ID        string
	Bank      *ingest.FileValidation
	Ledger    *ingest.FileValidation
	CreatedAt time.Time
	Busy      bool // true when a run-creation request is in flight
	RunError  string
}

// CanCreateRun returns true when both files are present, valid, and have
// at least one accepted row each.
func (s *IntakeSession) CanCreateRun() bool {
	if s == nil {
		return false
	}
	if s.Busy {
		return false
	}
	return s.Bank != nil && s.Bank.Valid && s.Bank.AcceptedRows > 0 &&
		s.Ledger != nil && s.Ledger.Valid && s.Ledger.AcceptedRows > 0
}

// BothFilesPresent returns true when both files have been uploaded (valid
// or not).
func (s *IntakeSession) BothFilesPresent() bool {
	if s == nil {
		return false
	}
	return s.Bank != nil && s.Ledger != nil
}

// ValidationInProgress returns true if at least one file has been uploaded
// but validation hasn't completed for both.
func (s *IntakeSession) ValidationInProgress() bool {
	if s == nil {
		return false
	}
	if s.Bank == nil || s.Ledger == nil {
		return s.Bank != nil || s.Ledger != nil
	}
	return false
}

// IntakeService manages intake sessions for the analyst.
// In v0.1.0 this is purely in-memory; sessions are short-lived.
type IntakeService struct {
	mu       sync.RWMutex
	sessions map[string]*IntakeSession

	defaultCurrency string
}

// NewIntakeService creates a new intake service.
func NewIntakeService(defaultCurrency string) *IntakeService {
	return &IntakeService{
		sessions:        make(map[string]*IntakeSession),
		defaultCurrency: defaultCurrency,
	}
}

// CreateSession creates a new intake session and returns its ID.
func (s *IntakeService) CreateSession() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := newSessionID()
	s.sessions[id] = &IntakeSession{
		ID:        id,
		CreatedAt: time.Now(),
	}
	return id
}

// GetSession retrieves an intake session by ID.
func (s *IntakeService) GetSession(id string) *IntakeSession {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessions[id]
}

// ValidateFile validates an uploaded file for the given role and stores
// the result in the session. If no session exists for the ID, one is
// created.
func (s *IntakeService) ValidateFile(sessionID string, filename string, role ingest.FileRole, r io.Reader) *ingest.FileValidation {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[sessionID]
	if !ok {
		session = &IntakeSession{
			ID:        sessionID,
			CreatedAt: time.Now(),
		}
		s.sessions[sessionID] = session
	}

	result := ingest.ParseCSV(r, filename, role, s.defaultCurrency)

	switch role {
	case ingest.FileBank:
		session.Bank = &result
	case ingest.FileLedger:
		session.Ledger = &result
	}

	return &result
}

// ClearFile clears the validation result for a given file role in a
// session, allowing the analyst to replace a file.
func (s *IntakeService) ClearFile(sessionID string, role ingest.FileRole) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.sessions[sessionID]
	if session == nil {
		return
	}

	switch role {
	case ingest.FileBank:
		session.Bank = nil
	case ingest.FileLedger:
		session.Ledger = nil
	}
}

// SetBusy marks the session as having a run-creation request in flight.
func (s *IntakeService) SetBusy(sessionID string, busy bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.sessions[sessionID]
	if session == nil {
		return
	}
	session.Busy = busy
}

// SetRunError sets the run-creation error message on a session.
func (s *IntakeService) SetRunError(sessionID string, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	session := s.sessions[sessionID]
	if session == nil {
		return
	}
	session.RunError = errMsg
}

// newSessionID generates a random hex session ID.
func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Ensure fmt is used.
var _ = fmt.Sprintf
