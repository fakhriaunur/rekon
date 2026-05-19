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
	"github.com/fakhriaunur/rekon/internal/investigation"
	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/fakhriaunur/rekon/internal/recon"
	"github.com/fakhriaunur/rekon/internal/repo"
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

// ---------------------------------------------------------------------------
// RunService — orchestrates reconciliation run creation and retrieval.
// ---------------------------------------------------------------------------

// RunConfig holds the rule configuration for a reconciliation run.
type RunConfig struct {
	ExactRefEnabled bool
	DateWindowDays  int
	ToleranceAmount string // decimal string
	ToleranceBPS    int
	DefaultCurrency string
}

// ToRuleConfig converts the RunConfig to a recon.RuleConfig.
func (c RunConfig) ToRuleConfig() recon.RuleConfig {
	amt, _ := money.DecimalFromString(c.ToleranceAmount)
	return recon.RuleConfig{
		ExactRefEnabled:  c.ExactRefEnabled,
		DateWindowDays:   c.DateWindowDays,
		ToleranceAmount:  money.NewAmount(amt, c.DefaultCurrency),
		ToleranceBPS:     c.ToleranceBPS,
		DefaultCurrency:  c.DefaultCurrency,
	}
}

// RunRecord is the application-level representation of a completed run
// with its full snapshot data, used by handlers and templates.
type RunRecord struct {
	ID             string
	Status         string
	CreatedAt      time.Time
	CompletedAt    time.Time
	BankFilename   string
	LedgerFilename string
	InputFingerprint string
	RuleFingerprint  string
	Snapshot       recon.RunSnapshot
}

// MatchRow is a display-ready match row for templates.
type MatchRow struct {
	ExternalRef string
	InternalRef string
	ExternalAmt string
	InternalAmt string
	RuleLabel   string
	RuleDetail  string // additional rule-specific context
}

// BreakRow is a display-ready residual break row for templates.
type BreakRow struct {
	Type        string
	SourceRole  string // "external", "internal", or "both"
	ExternalRef string
	InternalRef string
	ExternalAmt string
	InternalAmt string
	BreakReason string
	RuleContext string
	DiffAmt     string // for amount mismatch: the difference
}

// RunService orchestrates reconciliation run creation.
type RunService struct {
	store       RunStoreInterface
	currency    string
}

// RunStoreInterface abstracts persistence for run records.
type RunStoreInterface interface {
	SaveRun(run *repo.RunRecord)
	GetRun(id string) (*repo.RunRecord, bool)
	ListRuns() []*repo.RunRecord
}

// NewRunService creates a run service backed by the given store.
func NewRunService(store RunStoreInterface, currency string) *RunService {
	return &RunService{
		store:    store,
		currency: currency,
	}
}

// CreateRun executes a full reconciliation run: assigns identities, runs
// the engine, persists results, and returns the run ID.
func (s *RunService) CreateRun(bankRecords, ledgerRecords []recon.Record, bankFilename, ledgerFilename string, cfg RunConfig) (*RunRecord, error) {
	runID := newRunID()

	// Assign run-scoped identities.
	for i := range bankRecords {
		bankRecords[i].Identity = recon.RecordIdentity{RunID: runID, Sequence: i}
	}
	offset := len(bankRecords)
	for i := range ledgerRecords {
		ledgerRecords[i].Identity = recon.RecordIdentity{RunID: runID, Sequence: offset + i}
	}

	// Compute fingerprints.
	ruleCfg := cfg.ToRuleConfig()
	inputFP := recon.ComputeInputFingerprint(bankRecords, ledgerRecords)
	ruleFP := recon.ComputeRuleFingerprint(ruleCfg)

	// Run engine.
	engine := recon.NewEngine(ruleCfg)
	outcome := engine.Run(bankRecords, ledgerRecords)

	now := time.Now().UTC()

	// Build snapshot.
	snapshot := recon.RunSnapshot{
		RunID:            runID,
		CompletedAt:      now,
		InputFingerprint: inputFP,
		RuleFingerprint:  ruleFP,
		Outcome:          outcome,
	}

	// Build run record and persist.
	runRecord := &repo.RunRecord{
		ID:             runID,
		Status:         "completed",
		CreatedAt:      now,
		CompletedAt:    now,
		BankFilename:   bankFilename,
		LedgerFilename: ledgerFilename,
		Snapshot:       &snapshot,
	}
	s.store.SaveRun(runRecord)

	appRecord := s.recordFromRepo(runRecord)
	return appRecord, nil
}

// GetRun retrieves a run record by ID.
func (s *RunService) GetRun(id string) (*RunRecord, error) {
	repoRecord, ok := s.store.GetRun(id)
	if !ok {
		return nil, fmt.Errorf("run %s not found", id)
	}
	return s.recordFromRepo(repoRecord), nil
}

// ListRuns returns all completed runs sorted newest first.
func (s *RunService) ListRuns() []*RunRecord {
	repoRecords := s.store.ListRuns()
	result := make([]*RunRecord, 0, len(repoRecords))
	for _, r := range repoRecords {
		result = append(result, s.recordFromRepo(r))
	}
	return result
}

// RunSummary is a compact display record for the run history list.
type RunSummary struct {
	ID           string
	Status       string
	CompletedAt  string
	BankFilename string
	LedgerFilename string
	MatchRatePct string
	MatchedPairs int
	BreakCount   int
}

// recordFromRepo converts a repo.RunRecord to an app-level RunRecord.
func (s *RunService) recordFromRepo(r *repo.RunRecord) *RunRecord {
	if r == nil || r.Snapshot == nil {
		return nil
	}
	return &RunRecord{
		ID:               r.ID,
		Status:           r.Status,
		CreatedAt:        r.CreatedAt,
		CompletedAt:      r.CompletedAt,
		BankFilename:     r.BankFilename,
		LedgerFilename:   r.LedgerFilename,
		InputFingerprint: string(r.Snapshot.InputFingerprint),
		RuleFingerprint:  string(r.Snapshot.RuleFingerprint),
		Snapshot:         *r.Snapshot,
	}
}

// ToMatchRows converts matches to display-ready rows.
func ToMatchRows(matches []recon.Match, externals, internal []recon.Record) []MatchRow {
	// Build lookup maps for record amounts.
	extAmtByID := make(map[recon.RecordIdentity]string)
	intAmtByID := make(map[recon.RecordIdentity]string)
	for _, r := range externals {
		extAmtByID[r.Identity] = r.Amount.String()
	}
	for _, r := range internal {
		intAmtByID[r.Identity] = r.Amount.String()
	}

	rows := make([]MatchRow, 0, len(matches))
	for _, m := range matches {
		extAmt, _ := extAmtByID[m.ExternalID]
		intAmt, _ := intAmtByID[m.InternalID]

		row := MatchRow{
			ExternalRef: m.ExternalRef,
			InternalRef: m.InternalRef,
			ExternalAmt: extAmt,
			InternalAmt: intAmt,
			RuleLabel:   m.Rule.String(),
		}
		// Rule context details.
		switch m.Rule {
		case recon.MatchExactRef:
			row.RuleDetail = "Exact reference match"
		case recon.MatchAmountDateWindow:
			row.RuleDetail = "Amount + date window match"
		case recon.MatchTolerance:
			if m.ExternalRef == "" {
				row.RuleDetail = "Tolerance match by amount/date proximity"
			} else {
				row.RuleDetail = "Tolerance match"
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// ToBreakRows converts break seeds to display-ready rows.
func ToBreakRows(seeds []recon.BreakSeed) []BreakRow {
	rows := make([]BreakRow, 0, len(seeds))
	for _, b := range seeds {
		row := BreakRow{
			Type:        b.Type.String(),
			BreakReason: b.Reason,
		}
		switch b.Type {
		case recon.BreakOrphanExternal:
			row.SourceRole = "external"
			if b.ExternalRecord != nil {
				row.ExternalRef = b.ExternalRecord.Reference
				row.ExternalAmt = b.ExternalRecord.Amount.String()
			}
			row.RuleContext = "No matching internal record found"
		case recon.BreakOrphanInternal:
			row.SourceRole = "internal"
			if b.InternalRecord != nil {
				row.InternalRef = b.InternalRecord.Reference
				row.InternalAmt = b.InternalRecord.Amount.String()
			}
			row.RuleContext = "No matching external record found"
		case recon.BreakAmountMismatch:
			row.SourceRole = "both"
			if b.ExternalRecord != nil {
				row.ExternalRef = b.ExternalRecord.Reference
				row.ExternalAmt = b.ExternalRecord.Amount.String()
			}
			if b.InternalRecord != nil {
				row.InternalRef = b.InternalRecord.Reference
				row.InternalAmt = b.InternalRecord.Amount.String()
			}
			diff, err := b.ExternalRecord.Amount.Sub(b.InternalRecord.Amount)
			if err == nil {
				row.DiffAmt = diff.Abs().String()
			}
			row.RuleContext = "Amount difference exceeds tolerance"
		}
		rows = append(rows, row)
	}
	return rows
}

// newRunID generates a random UUID-style run ID.
func newRunID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// ---------------------------------------------------------------------------
// AppInvestigationService — application-level wrapper for break workflow
// ---------------------------------------------------------------------------

// AppInvestigationService provides break workflow operations with
// template-friendly data formatting.
type AppInvestigationService struct {
	svc   *investigation.Service
	store *repo.BreakStore
}

// NewAppInvestigationService creates a new investigation service.
func NewAppInvestigationService(store *repo.BreakStore) *AppInvestigationService {
	return &AppInvestigationService{
		svc:   investigation.NewService(store),
		store: store,
	}
}

// MaterializeBreaks creates break cases from residual seeds.
func (s *AppInvestigationService) MaterializeBreaks(runID string, seeds []recon.BreakSeed) ([]investigation.Case, error) {
	return s.svc.MaterializeBreaks(runID, seeds)
}

// GetCase retrieves a break case by ID.
func (s *AppInvestigationService) GetCase(id string) (*investigation.Case, error) {
	return s.svc.GetCase(id)
}

// GetCaseBySeed retrieves a break case by run ID and seed ID.
func (s *AppInvestigationService) GetCaseBySeed(runID, seedID string) (*investigation.Case, error) {
	return s.svc.GetCaseBySeed(runID, seedID)
}

// ListUnresolvedCasesByRun returns unresolved cases for a run, oldest first.
func (s *AppInvestigationService) ListUnresolvedCasesByRun(runID string) ([]investigation.Case, error) {
	return s.svc.ListUnresolvedCasesByRun(runID)
}

// ListCasesByRun returns all cases for a run.
func (s *AppInvestigationService) ListCasesByRun(runID string) ([]investigation.Case, error) {
	return s.svc.ListCasesByRun(runID)
}

// AssignOwner assigns or reassigns an owner to a break case.
func (s *AppInvestigationService) AssignOwner(caseID, owner string) (*investigation.Case, error) {
	return s.svc.AssignOwner(caseID, owner)
}

// ChangeStatus transitions the case to a new status.
func (s *AppInvestigationService) ChangeStatus(caseID, statusStr string) (*investigation.Case, error) {
	newStatus, err := investigation.ParseStatus(statusStr)
	if err != nil {
		return nil, err
	}
	return s.svc.ChangeStatus(caseID, newStatus)
}

// AddComment adds a timestamped comment to a break case.
func (s *AppInvestigationService) AddComment(caseID, author, message string) (*investigation.Comment, error) {
	return s.svc.AddComment(caseID, author, message)
}

// GetComments returns comments for a break case, oldest first.
func (s *AppInvestigationService) GetComments(caseID string) ([]investigation.Comment, error) {
	return s.svc.GetComments(caseID)
}

// CaseRow is a display-ready break case row for the queue template.
type CaseRow struct {
	ID          string
	RunID       string
	Type        string
	TypeBadge   string // CSS class for the type badge
	Owner       string
	Status      string
	StatusBadge string
	RefSummary  string
	CreatedAt   string
	Age         string // human-readable age
}

// ToCaseRows converts investigation cases to display-ready rows.
func ToCaseRows(cases []investigation.Case) []CaseRow {
	rows := make([]CaseRow, 0, len(cases))
	for _, c := range cases {
		badge := "badge-orphan-ext"
		switch c.Type {
		case "orphan external":
			badge = "badge-orphan-ext"
		case "orphan internal":
			badge = "badge-orphan-int"
		case "amount mismatch":
			badge = "badge-mismatch"
		}

		statusBadge := ""
		switch c.Status {
		case investigation.StatusOpen:
			statusBadge = "badge-open"
		case investigation.StatusUnderReview:
			statusBadge = "badge-review"
		case investigation.StatusResolved:
			statusBadge = "badge-resolved"
		case investigation.StatusClosed:
			statusBadge = "badge-closed"
		}

		refSummary := c.ExternalRef
		if c.InternalRef != "" {
			if refSummary != "" {
				refSummary += " / "
			}
			refSummary += c.InternalRef
		}
		if refSummary == "" {
			refSummary = "—"
		}

		age := time.Since(c.CreatedAt).Truncate(time.Minute).String()
		if len(age) > 8 {
			age = age[:len(age)-2] // remove "0s" suffix
		}

		owner := c.Owner
		if owner == "" {
			owner = "Unassigned"
		}

		rows = append(rows, CaseRow{
			ID:          c.ID,
			RunID:       c.RunID,
			Type:        c.Type,
			TypeBadge:   badge,
			Owner:       owner,
			Status:      c.Status.String(),
			StatusBadge: statusBadge,
			RefSummary:  refSummary,
			CreatedAt:   c.CreatedAt.Format("2006-01-02 15:04"),
			Age:         age,
		})
	}
	return rows
}

// StatusTransitions returns the list of valid status transitions for display.
func StatusTransitions(current investigation.Status) []string {
	transitions := current.ValidTransitions()
	labels := make([]string, len(transitions))
	for i, t := range transitions {
		labels[i] = t.String()
	}
	return labels
}

// ToRunSummary converts a RunRecord to a compact RunSummary for history list.
func ToRunSummary(r *RunRecord) RunSummary {
	bs := len(r.Snapshot.Outcome.BreakSeeds)
	return RunSummary{
		ID:             r.ID,
		Status:         r.Status,
		CompletedAt:    r.CompletedAt.Format("2006-01-02 15:04"),
		BankFilename:   r.BankFilename,
		LedgerFilename: r.LedgerFilename,
		MatchRatePct:   fmt.Sprintf("%.1f%%", r.Snapshot.Outcome.MatchRate()*100),
		MatchedPairs:   len(r.Snapshot.Outcome.Matches),
		BreakCount:     bs,
	}
}

// Ensure imports are used.
var _ = money.DecimalFromString
