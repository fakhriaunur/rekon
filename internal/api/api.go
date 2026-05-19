// Package api provides HTTP handlers for rekon.
//
// Handlers coordinate the request-response cycle for upload, run, break,
// history, and report surfaces. They must not contain reconciliation or
// workflow rules inline.
package api

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/fakhriaunur/rekon/internal/app"
	"github.com/fakhriaunur/rekon/internal/ingest"
	"github.com/fakhriaunur/rekon/internal/recon"
)

// OOB IDs for break detail page header metadata refresh.
const (
	oobOwnerID      = "owner-display"
	oobStatusID     = "status-display"
	oobUpdatedAtID  = "updated-at-display"
)

//go:embed templates/*.html
var templateFS embed.FS

// Handler serves the browser-visible intake, run result, and break workflow flows.
type Handler struct {
	intakeSvc   *app.IntakeService
	runSvc      *app.RunService
	investigate *app.AppInvestigationService
	tmpl        *template.Template
}

// NewHandler creates a handler wired to intake, run, and investigation services.
func NewHandler(intakeSvc *app.IntakeService, runSvc *app.RunService, investigationSvc *app.AppInvestigationService) (*Handler, error) {
	funcMap := template.FuncMap{
		"dict": func(values ...interface{}) map[string]interface{} {
			m := make(map[string]interface{})
			for i := 0; i < len(values)-1; i += 2 {
				key, ok := values[i].(string)
				if !ok {
					continue
				}
				m[key] = values[i+1]
			}
			return m
		},
		"join": func(sep string, parts ...string) string {
			result := ""
			for i, p := range parts {
				if i > 0 {
					result += sep
				}
				result += p
			}
			return result
		},
		"add": func(a, b int) int {
			return a + b
		},
		"seq": func(s string, count int) []string {
			// For generating option lists in templates.
			return make([]string, count)
		},
	}
	tmpl, err := template.New("").Funcs(funcMap).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &Handler{
		intakeSvc:   intakeSvc,
		runSvc:      runSvc,
		investigate: investigationSvc,
		tmpl:        tmpl,
	}, nil
}

// IntakePage renders the main intake/create-run page.
func (h *Handler) IntakePage(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session")
	if sessionID == "" {
		// Create a new session on first visit.
		sessionID = h.intakeSvc.CreateSession()
	}

	session := h.intakeSvc.GetSession(sessionID)
	if session == nil {
		sessionID = h.intakeSvc.CreateSession()
		session = h.intakeSvc.GetSession(sessionID)
	}

	data := map[string]interface{}{
		"SessionID":      sessionID,
		"Bank":           session.Bank,
		"Ledger":         session.Ledger,
		"CanCreateRun":   session.CanCreateRun(),
		"ValidationBusy": session.Busy,
		"BothPresent":    session.BothFilesPresent(),
		"RunError":       session.RunError,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "intake.html", data)
}

// UploadBank handles bank statement CSV upload.
func (h *Handler) UploadBank(w http.ResponseWriter, r *http.Request) {
	h.handleUpload(w, r, ingest.FileBank, "bank-slot")
}

// UploadLedger handles internal ledger CSV upload.
func (h *Handler) UploadLedger(w http.ResponseWriter, r *http.Request) {
	h.handleUpload(w, r, ingest.FileLedger, "ledger-slot")
}

func (h *Handler) handleUpload(w http.ResponseWriter, r *http.Request, role ingest.FileRole, slotID string) {
	if err := r.ParseMultipartForm(32 << 20); err != nil { // 32MB max
		http.Error(w, "cannot parse upload", http.StatusBadRequest)
		return
	}

	sessionID := r.FormValue("session_id")
	if sessionID == "" {
		sessionID = h.intakeSvc.CreateSession()
	}

	roleStr := fileRoleToString(role)

	// Get session to compute run creation state for OOB swap.
	session := h.intakeSvc.GetSession(sessionID)

	file, header, err := r.FormFile("file")
	if err != nil {
		// No file selected or unreadable.
		validation := &ingest.FileValidation{
			Filename: "",
			FileRole: role,
			Valid:    false,
			Error:    "No file selected or file could not be read",
		}
		data := map[string]interface{}{
			"SessionID":    sessionID,
			"Validation":   validation,
			"SlotID":       slotID,
			"Role":         roleStr,
			"CanCreateRun": session != nil && session.CanCreateRun(),
			"Busy":         session != nil && session.Busy,
			"BothPresent":  session != nil && session.BothFilesPresent(),
			"RunError":     "",
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_file_slot.html", data)
		return
	}
	defer file.Close()

	// Validate the CSV.
	validation := h.intakeSvc.ValidateFile(sessionID, header.Filename, role, io.Reader(file))

	// Re-fetch session after validation to get updated state.
	session = h.intakeSvc.GetSession(sessionID)

	data := map[string]interface{}{
		"SessionID":    sessionID,
		"Validation":   validation,
		"SlotID":       slotID,
		"Role":         roleStr,
		"CanCreateRun": session != nil && session.CanCreateRun(),
		"Busy":         session != nil && session.Busy,
		"BothPresent":  session != nil && session.BothFilesPresent(),
		"RunError":     "",
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "_file_slot.html", data)
}

func fileRoleToString(role ingest.FileRole) string {
	switch role {
	case ingest.FileBank:
		return "bank"
	case ingest.FileLedger:
		return "ledger"
	default:
		return ""
	}
}

// ReplaceBank handles replacement of bank CSV (clears and re-validates).
func (h *Handler) ReplaceBank(w http.ResponseWriter, r *http.Request) {
	sessionID := r.FormValue("session_id")
	if sessionID != "" {
		h.intakeSvc.ClearFile(sessionID, ingest.FileBank)
	}
	h.handleUpload(w, r, ingest.FileBank, "bank-slot")
}

// ReplaceLedger handles replacement of ledger CSV.
func (h *Handler) ReplaceLedger(w http.ResponseWriter, r *http.Request) {
	sessionID := r.FormValue("session_id")
	if sessionID != "" {
		h.intakeSvc.ClearFile(sessionID, ingest.FileLedger)
	}
	h.handleUpload(w, r, ingest.FileLedger, "ledger-slot")
}

// RejectedRows returns an HTML fragment showing rejected rows for a role.
func (h *Handler) RejectedRows(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	roleStr := r.URL.Query().Get("role")

	var role ingest.FileRole
	switch roleStr {
	case "bank":
		role = ingest.FileBank
	case "ledger":
		role = ingest.FileLedger
	default:
		http.Error(w, "invalid role", http.StatusBadRequest)
		return
	}

	session := h.intakeSvc.GetSession(sessionID)
	if session == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	var validation *ingest.FileValidation
	switch role {
	case ingest.FileBank:
		validation = session.Bank
	case ingest.FileLedger:
		validation = session.Ledger
	}

	if validation == nil {
		http.Error(w, "no validation for this role", http.StatusNotFound)
		return
	}

	data := map[string]interface{}{
		"Validation":    validation,
		"Role":          roleStr,
		"RejectionType": "upload",
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "_rejections.html", data)
}

// IntakeStatus returns an HTML fragment for the run creation button state.
func (h *Handler) IntakeStatus(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	session := h.intakeSvc.GetSession(sessionID)

	canCreate := false
	busy := false
	var errMsg string
	if session != nil {
		canCreate = session.CanCreateRun()
		busy = session.Busy
		errMsg = session.RunError
	}

	data := map[string]interface{}{
		"SessionID":    sessionID,
		"CanCreateRun": canCreate,
		"Busy":         busy,
		"RunError":     errMsg,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "_run_creation.html", data)
}

// CreateRun handles the run creation request.
// It orchestrates full run execution: validates intake state, runs the
// reconciliation engine, persists the run+snapshot, and redirects
// to the run detail page on success.
func (h *Handler) CreateRun(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "cannot parse form", http.StatusBadRequest)
		return
	}

	sessionID := r.FormValue("session_id")
	session := h.intakeSvc.GetSession(sessionID)
	if session == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	if session.Busy {
		// Duplicate submission blocked.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_run_creation.html", map[string]interface{}{
			"SessionID":    sessionID,
			"CanCreateRun": false,
			"Busy":         true,
			"RunError":     "",
		})
		return
	}

	if !session.CanCreateRun() {
		h.intakeSvc.SetRunError(sessionID, "Both files must be present and valid before starting a run.")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_run_creation.html", map[string]interface{}{
			"SessionID":    sessionID,
			"CanCreateRun": false,
			"Busy":         false,
			"RunError":     "Both files must be present and valid before starting a run.",
		})
		return
	}

	// Mark as busy to prevent duplicate submissions.
	h.intakeSvc.SetBusy(sessionID, true)

	// Build rule configuration from intake session (defaults for v0.1.0).
	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Create the run via the service.
	run, err := h.runSvc.CreateRun(
		session.Bank.Records,
		session.Ledger.Records,
		session.Bank.Filename,
		session.Ledger.Filename,
		cfg,
	)
	if err != nil {
		h.intakeSvc.SetBusy(sessionID, false)
		h.intakeSvc.SetRunError(sessionID, fmt.Sprintf("Run creation failed: %v", err))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_run_creation.html", map[string]interface{}{
			"SessionID":    sessionID,
			"CanCreateRun": false,
			"Busy":         false,
			"RunError":     fmt.Sprintf("Run creation failed: %v", err),
		})
		return
	}

	// Materialize break cases from residual seeds.
	if len(run.Snapshot.Outcome.BreakSeeds) > 0 && h.investigate != nil {
		_, matErr := h.investigate.MaterializeBreaks(run.ID, run.Snapshot.Outcome.BreakSeeds)
		if matErr != nil {
			// Non-fatal: log but still navigate to run detail.
			// The break queue will simply show no entries.
			fmt.Printf("materialize breaks: %v\n", matErr)
		}
	}

	// Navigate to run detail via HX-Redirect.
	w.Header().Set("HX-Redirect", "/runs/"+run.ID)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte{})
}

// RunDetail renders the full run detail/results page.
func (h *Handler) RunDetail(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	if runID == "" {
		http.Error(w, "run ID required", http.StatusBadRequest)
		return
	}

	run, err := h.runSvc.GetRun(runID)
	if err != nil {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}

	outcome := run.Snapshot.Outcome

	matchRows := app.ToMatchRows(outcome.Matches, nil, nil)
	breakRows := app.ToBreakRows(outcome.BreakSeeds)

	// Compute break type breakdown.
	breakTypeCounts := map[string]int{
		"orphan external": 0,
		"orphan internal": 0,
		"amount mismatch": 0,
	}
	for _, b := range outcome.BreakSeeds {
		breakTypeCounts[b.Type.String()]++
	}

	hasBreaks := len(outcome.BreakSeeds) > 0

	// Get unresolved break count from investigation service.
	unresolvedCount := 0
	unresolvedLabel := ""
	if h.investigate != nil {
		cases, _ := h.investigate.ListUnresolvedCasesByRun(runID)
		unresolvedCount = len(cases)
		if hasBreaks && unresolvedCount == 0 {
			unresolvedLabel = "All breaks resolved"
		} else if unresolvedCount > 0 {
			unresolvedLabel = fmt.Sprintf("%d unresolved", unresolvedCount)
		}
	}

	// Format matched/unmatched amounts.
	matchedDisplay := run.Snapshot.Outcome.MatchedAmount.String()
	unmatchedDisplay := run.Snapshot.Outcome.UnmatchedAmount.String()

	data := map[string]interface{}{
		"Run":              run,
		"Outcome":          outcome,
		"MatchRows":        matchRows,
		"BreakRows":        breakRows,
		"HasBreaks":        hasBreaks,
		"BreakTypeCounts":  breakTypeCounts,
		"MatchRate":        outcome.MatchRate(),
		"MatchRatePct":     fmt.Sprintf("%.1f%%", outcome.MatchRate()*100),
		"MatchedDisplay":   matchedDisplay,
		"UnmatchedDisplay": unmatchedDisplay,
		"UnresolvedCount":  unresolvedCount,
		"UnresolvedLabel":  unresolvedLabel,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "run_detail.html", data)
}

// ---------------------------------------------------------------------------
// Run History Handlers
// ---------------------------------------------------------------------------

// HistoryPage renders the run history list with all completed runs.
// Shows empty state when no runs exist.
func (h *Handler) HistoryPage(w http.ResponseWriter, r *http.Request) {
	runs := h.runSvc.ListRuns()

	summaries := make([]app.RunSummary, 0, len(runs))
	for _, run := range runs {
		summaries = append(summaries, app.ToRunSummary(run))
	}

	hasRuns := len(summaries) > 0

	data := map[string]interface{}{
		"Runs":    summaries,
		"HasRuns": hasRuns,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "run_history.html", data)
}

// ---------------------------------------------------------------------------
// Report Download Handler
// ---------------------------------------------------------------------------

// DownloadReport generates a CSV report for the selected run.
// The report includes run identity, fingerprints, and row-level data
// for matched records and residual breaks.
func (h *Handler) DownloadReport(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	if runID == "" {
		http.Error(w, "run ID required", http.StatusBadRequest)
		return
	}

	run, err := h.runSvc.GetRun(runID)
	if err != nil {
		// Return htmx error fragment so context is preserved.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = h.tmpl.ExecuteTemplate(w, "_report_error.html", map[string]interface{}{
			"RunID": runID,
			"Error": "Run not found. It may have been deleted or never existed.",
		})
		return
	}

	outcome := run.Snapshot.Outcome

	// Build CSV content.
	var buf strings.Builder

	// Header block: run identity and fingerprints.
	buf.WriteString(fmt.Sprintf("Run ID,%s\n", run.ID))
	buf.WriteString(fmt.Sprintf("Status,%s\n", run.Status))
	buf.WriteString(fmt.Sprintf("Completed At,%s\n", run.CompletedAt.Format("2006-01-02 15:04:05 MST")))
	buf.WriteString(fmt.Sprintf("Bank File,%s\n", run.BankFilename))
	buf.WriteString(fmt.Sprintf("Ledger File,%s\n", run.LedgerFilename))
	buf.WriteString(fmt.Sprintf("Input Fingerprint,%s\n", run.InputFingerprint))
	buf.WriteString(fmt.Sprintf("Rule Fingerprint,%s\n", run.RuleFingerprint))
	buf.WriteString(fmt.Sprintf("Match Rate,%s\n", fmt.Sprintf("%.1f%%", outcome.MatchRate()*100)))
	buf.WriteString(fmt.Sprintf("Matched Amount,%s\n", outcome.MatchedAmount.String()))
	buf.WriteString(fmt.Sprintf("Unmatched Amount,%s\n", outcome.UnmatchedAmount.String()))
	buf.WriteString(fmt.Sprintf("Total Breaks,%d\n", len(outcome.BreakSeeds)))
	buf.WriteString("\n")

	// Column headers for detail rows.
	buf.WriteString("Type,ExternalRef,InternalRef,ExternalAmount,InternalAmount,BreakReason,AppliedRule,CurrentStatus\n")

	// Matched records.
	for _, m := range outcome.Matches {
		status := "matched"
		reason := ""
		buf.WriteString(fmt.Sprintf("matched,%s,%s,%s,%s,%s,%s,%s\n",
			escapeCSV(m.ExternalRef),
			escapeCSV(m.InternalRef),
			"", "",
			escapeCSV(reason),
			escapeCSV(m.Rule.String()),
			status,
		))
	}

	// Residual break records.
	for _, b := range outcome.BreakSeeds {
		extRef := ""
		intRef := ""
		extAmt := ""
		intAmt := ""
		if b.ExternalRecord != nil {
			extRef = b.ExternalRecord.Reference
			extAmt = b.ExternalRecord.Amount.String()
		}
		if b.InternalRecord != nil {
			intRef = b.InternalRecord.Reference
			intAmt = b.InternalRecord.Amount.String()
		}

		ruleCtx := ""
		switch b.Type {
		case recon.BreakOrphanExternal:
			ruleCtx = "orphan external - no matching internal"
		case recon.BreakOrphanInternal:
			ruleCtx = "orphan internal - no matching external"
		case recon.BreakAmountMismatch:
			ruleCtx = "amount mismatch - difference exceeds tolerance"
		}

		// Get current workflow status for this break if available.
		caseStatus := "open"
		if h.investigate != nil {
			// Look up the case by seed.
			seedID := b.SeedID()
			bc, err := h.investigate.GetCaseBySeed(runID, seedID)
			if err == nil && bc != nil {
				caseStatus = bc.Status.String()
			}
		}

		buf.WriteString(fmt.Sprintf("%s,%s,%s,%s,%s,%s,%s,%s\n",
			escapeCSV(b.Type.String()),
			escapeCSV(extRef),
			escapeCSV(intRef),
			escapeCSV(extAmt),
			escapeCSV(intAmt),
			escapeCSV(b.Reason),
			escapeCSV(ruleCtx),
			caseStatus,
		))
	}

	// Write CSV response.
	filename := fmt.Sprintf("rekon_report_%s.csv", run.ID[:8])
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(buf.String()))
}

// escapeCSV wraps a value in quotes if it contains commas, quotes, or newlines.
func escapeCSV(s string) string {
	if strings.ContainsAny(s, "\",\n\r") {
		s = strings.ReplaceAll(s, "\"", "\"\"")
		return "\"" + s + "\""
	}
	return s
}

// ReportError returns an error fragment for report download failures.
// Preserves selected run context and allows retry.
func (h *Handler) ReportError(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "_report_error.html", map[string]interface{}{
		"RunID": runID,
		"Error": "Report download failed. Please try again.",
	})
}

// RegisterHistoryRoutes adds run history routes.
func (h *Handler) RegisterHistoryRoutes(r chi.Router) {
	r.Get("/history", h.HistoryPage)
}

// RegisterReportRoutes adds report download routes.
func (h *Handler) RegisterReportRoutes(r chi.Router) {
	r.Get("/runs/{id}/report", h.DownloadReport)
	r.Get("/runs/{id}/report-error", h.ReportError)
}

// RemoveSessionRunError clears the run error on a session.
func (h *Handler) RemoveSessionRunError(w http.ResponseWriter, r *http.Request) {
	sessionID := r.FormValue("session_id")
	if sessionID != "" {
		h.intakeSvc.SetRunError(sessionID, "")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte{})
}

// ---------------------------------------------------------------------------
// Break Workflow Handlers
// ---------------------------------------------------------------------------

// BreakQueue renders the break investigation queue for a run.
// Shows only currently unresolved cases.
func (h *Handler) BreakQueue(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	if runID == "" {
		http.Error(w, "run ID required", http.StatusBadRequest)
		return
	}

	run, err := h.runSvc.GetRun(runID)
	if err != nil {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}

	// Get unresolved cases (open or under_review).
	cases, _ := h.investigate.ListUnresolvedCasesByRun(runID)
	caseRows := app.ToCaseRows(cases)

	// Get snapshot total for comparison.
	snapshotTotal := len(run.Snapshot.Outcome.BreakSeeds)

	unresolvedTotal := len(cases)
	hasUnresolved := unresolvedTotal > 0
	hasAnyBreaks := snapshotTotal > 0

	data := map[string]interface{}{
		"Run":             run,
		"Cases":           caseRows,
		"UnresolvedTotal": unresolvedTotal,
		"SnapshotTotal":   snapshotTotal,
		"HasUnresolved":   hasUnresolved,
		"HasAnyBreaks":    hasAnyBreaks,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "break_queue.html", data)
}

// BreakDetail renders the detail page for a single break case.
// Shows type-specific context, comments, and action controls.
func (h *Handler) BreakDetail(w http.ResponseWriter, r *http.Request) {
	breakID := chi.URLParam(r, "breakId")
	if breakID == "" {
		http.Error(w, "break ID required", http.StatusBadRequest)
		return
	}

	runID := chi.URLParam(r, "id")

	bc, err := h.investigate.GetCase(breakID)
	if err != nil {
		http.Error(w, "break case not found", http.StatusNotFound)
		return
	}

	// Verify the case belongs to the run in the URL.
	if runID != "" && bc.RunID != runID {
		http.Error(w, "break case does not belong to this run", http.StatusBadRequest)
		return
	}

	run, _ := h.runSvc.GetRun(bc.RunID)

	// Get comments.
	comments, _ := h.investigate.GetComments(breakID)

	// Valid status transitions.
	transitions := app.StatusTransitions(bc.Status)

	// Build type-specific context.
	var typeSpecificContext string
	var extAmt, intAmt, diffAmt string
	switch bc.Type {
	case "orphan external":
		typeSpecificContext = "External record with no matching internal side"
		extAmt = bc.ExternalAmt
	case "orphan internal":
		typeSpecificContext = "Internal record with no matching external side"
		intAmt = bc.InternalAmt
	case "amount mismatch":
		typeSpecificContext = "Both sides present but amounts differ"
		extAmt = bc.ExternalAmt
		intAmt = bc.InternalAmt
		// Compute diff.
		if bc.ExternalAmt != "" && bc.InternalAmt != "" {
			diffAmt = "See break details"
		}
	}

	data := map[string]interface{}{
		"Case":                bc,
		"Run":                 run,
		"Comments":            comments,
		"Transitions":         transitions,
		"TypeSpecificContext": typeSpecificContext,
		"ExtAmt":              extAmt,
		"IntAmt":              intAmt,
		"DiffAmt":             diffAmt,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "break_detail.html", data)
}

// BreakAssign posts an owner assignment (or reassignment).
// Scoped by run ID: validates the break case belongs to the run in the URL.
func (h *Handler) BreakAssign(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	breakID := chi.URLParam(r, "breakId")
	if breakID == "" {
		http.Error(w, "break ID required", http.StatusBadRequest)
		return
	}

	// Verify the case exists and belongs to the run in the URL.
	bc, err := h.investigate.GetCase(breakID)
	if err != nil {
		http.Error(w, "break case not found", http.StatusNotFound)
		return
	}
	if runID != "" && bc.RunID != runID {
		http.Error(w, "break case does not belong to this run", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, fmt.Sprintf("cannot parse form: %v", err), http.StatusBadRequest)
		return
	}

	owner := r.FormValue("owner")
	if owner == "" {
		// Return error fragment.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_error_banner.html", map[string]interface{}{
			"Error":    "Owner name is required",
			"Preserve": "assign",
		})
		return
	}

	updated, err := h.investigate.AssignOwner(breakID, owner)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_error_banner.html", map[string]interface{}{
			"Error":    fmt.Sprintf("Assignment failed: %v", err),
			"Preserve": "assign",
		})
		return
	}

	// OOB: refresh header owner and updated-at metadata.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<div id="%s" hx-swap-oob="true"><strong>%s</strong></div>`, oobOwnerID, updated.Owner)
	fmt.Fprintf(w, `<div id="%s" hx-swap-oob="true">%s</div>`, oobUpdatedAtID, updated.UpdatedAt.Format("2006-01-02 15:04 MST"))

	// Return updated owner partial.
	_ = h.tmpl.ExecuteTemplate(w, "_break_owner.html", map[string]interface{}{
		"Case":  updated,
		"Owner": updated.Owner,
	})
}

// BreakStatus posts a status transition.
// Scoped by run ID: validates the break case belongs to the run in the URL.
// On failure, returns the status controls with error message so the form
// remains mounted and retryable without a full reload.
func (h *Handler) BreakStatus(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	breakID := chi.URLParam(r, "breakId")
	if breakID == "" {
		http.Error(w, "break ID required", http.StatusBadRequest)
		return
	}

	// Verify the case exists and belongs to the run in the URL.
	bc, err := h.investigate.GetCase(breakID)
	if err != nil {
		http.Error(w, "break case not found", http.StatusNotFound)
		return
	}
	if runID != "" && bc.RunID != runID {
		http.Error(w, "break case does not belong to this run", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, fmt.Sprintf("cannot parse form: %v", err), http.StatusBadRequest)
		return
	}

	statusStr := r.FormValue("status")
	if statusStr == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_break_status_controls.html", map[string]interface{}{
			"Case":        bc,
			"Transitions": app.StatusTransitions(bc.Status),
			"Error":       "Status is required",
		})
		return
	}

	updated, err := h.investigate.ChangeStatus(breakID, statusStr)
	if err != nil {
		// Return the controls with error banner so retry path stays mounted.
		transitions := app.StatusTransitions(bc.Status)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_break_status_controls.html", map[string]interface{}{
			"Case":        bc,
			"Transitions": transitions,
			"Error":       fmt.Sprintf("Status change failed: %v", err),
		})
		return
	}

	// OOB: refresh header status and updated-at metadata.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<div id="%s" hx-swap-oob="true"><span class="badge badge-%s">%s</span></div>`,
		oobStatusID, statusBadgeClass(updated.Status.String()), updated.Status.String())
	fmt.Fprintf(w, `<div id="%s" hx-swap-oob="true">%s</div>`, oobUpdatedAtID, updated.UpdatedAt.Format("2006-01-02 15:04 MST"))

	// Return updated status and transitions partial.
	transitions := app.StatusTransitions(updated.Status)
	_ = h.tmpl.ExecuteTemplate(w, "_break_status_controls.html", map[string]interface{}{
		"Case":        updated,
		"Transitions": transitions,
	})
}

// statusBadgeClass returns the CSS class for a status badge.
func statusBadgeClass(status string) string {
	switch status {
	case "open":
		return "open"
	case "under review":
		return "review"
	case "resolved":
		return "resolved"
	case "closed":
		return "closed"
	default:
		return "open"
	}
}

// BreakComment posts a new comment to a break case.
// Scoped by run ID: validates the break case belongs to the run in the URL.
func (h *Handler) BreakComment(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	breakID := chi.URLParam(r, "breakId")
	if breakID == "" {
		http.Error(w, "break ID required", http.StatusBadRequest)
		return
	}

	// Verify the case exists and belongs to the run in the URL.
	bc, err := h.investigate.GetCase(breakID)
	if err != nil {
		http.Error(w, "break case not found", http.StatusNotFound)
		return
	}
	if runID != "" && bc.RunID != runID {
		http.Error(w, "break case does not belong to this run", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, fmt.Sprintf("cannot parse form: %v", err), http.StatusBadRequest)
		return
	}

	author := r.FormValue("author")
	message := r.FormValue("message")
	if author == "" || message == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_error_banner.html", map[string]interface{}{
			"Error":    "Author and message are required",
			"Preserve": "comment",
		})
		return
	}

	_, err = h.investigate.AddComment(breakID, author, message)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_error_banner.html", map[string]interface{}{
			"Error":    fmt.Sprintf("Comment failed: %v", err),
			"Preserve": "comment",
		})
		return
	}

	// Re-fetch case to get fresh updated-at timestamp after comment.
	updatedCase, err := h.investigate.GetCase(breakID)
	if err != nil {
		// Non-fatal: fall back to pre-comment timestamp.
		updatedCase = bc
	}

	// OOB: refresh header updated-at metadata with the updated timestamp.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<div id="%s" hx-swap-oob="true">%s</div>`, oobUpdatedAtID, updatedCase.UpdatedAt.Format("2006-01-02 15:04 MST"))

	// Return updated comment list.
	comments, _ := h.investigate.GetComments(breakID)
	_ = h.tmpl.ExecuteTemplate(w, "_comment_list.html", map[string]interface{}{
		"CaseID":   breakID,
		"Comments": comments,
	})
}

// BreakQueueCount returns a partial with the unresolved break count for the
// run detail page nav.
func (h *Handler) BreakQueueCount(w http.ResponseWriter, r *http.Request) {
	runID := chi.URLParam(r, "id")
	if runID == "" {
		http.Error(w, "run ID required", http.StatusBadRequest)
		return
	}

	cases, _ := h.investigate.ListUnresolvedCasesByRun(runID)
	count := len(cases)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(fmt.Sprintf(`<span id="unresolved-count">%d unresolved</span>`, count)))
}

// RegisterIntakeRoutes adds intake-related routes to the given router.
func (h *Handler) RegisterIntakeRoutes(r chi.Router) {
	r.Get("/intake", h.IntakePage)
	r.Post("/intake/bank", h.UploadBank)
	r.Post("/intake/ledger", h.UploadLedger)
	r.Post("/intake/bank/replace", h.ReplaceBank)
	r.Post("/intake/ledger/replace", h.ReplaceLedger)
	r.Get("/intake/rejections", h.RejectedRows)
	r.Get("/intake/status", h.IntakeStatus)
	r.Post("/intake/create-run", h.CreateRun)
	r.Post("/intake/clear-error", h.RemoveSessionRunError)
}

// RegisterRunRoutes adds run detail routes to the given router.
func (h *Handler) RegisterRunRoutes(r chi.Router) {
	r.Get("/runs/{id}", h.RunDetail)
}

// RegisterBreakRoutes adds break workflow routes to the given router.
func (h *Handler) RegisterBreakRoutes(r chi.Router) {
	r.Get("/runs/{id}/breaks", h.BreakQueue)
	r.Get("/runs/{id}/breaks/{breakId}", h.BreakDetail)
	r.Post("/runs/{id}/breaks/{breakId}/assign", h.BreakAssign)
	r.Post("/runs/{id}/breaks/{breakId}/status", h.BreakStatus)
	r.Post("/runs/{id}/breaks/{breakId}/comment", h.BreakComment)
}

// Ensure imports are used.
var (
	_ = templateFS
	_ = strconv.Itoa
	_ = recon.MatchExactRef
)
