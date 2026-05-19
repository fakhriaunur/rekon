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

	"github.com/go-chi/chi/v5"
	"github.com/fakhriaunur/rekon/internal/app"
	"github.com/fakhriaunur/rekon/internal/ingest"
	"github.com/fakhriaunur/rekon/internal/recon"
)

//go:embed templates/*.html
var templateFS embed.FS

// Handler serves the browser-visible intake and run result flows.
type Handler struct {
	intakeSvc *app.IntakeService
	runSvc    *app.RunService
	tmpl      *template.Template
}

// NewHandler creates a handler wired to intake and run services.
func NewHandler(intakeSvc *app.IntakeService, runSvc *app.RunService) (*Handler, error) {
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
	}
	tmpl, err := template.New("").Funcs(funcMap).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &Handler{
		intakeSvc: intakeSvc,
		runSvc:    runSvc,
		tmpl:      tmpl,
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
			"SessionID":  sessionID,
			"Validation": validation,
			"SlotID":     slotID,
			"Role":       roleStr,
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = h.tmpl.ExecuteTemplate(w, "_file_slot.html", data)
		return
	}
	defer file.Close()

	// Validate the CSV.
	validation := h.intakeSvc.ValidateFile(sessionID, header.Filename, role, io.Reader(file))

	data := map[string]interface{}{
		"SessionID":  sessionID,
		"Validation": validation,
		"SlotID":     slotID,
		"Role":       roleStr,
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

	// Format matched/unmatched amounts.
	matchedDisplay := run.Snapshot.Outcome.MatchedAmount.String()
	unmatchedDisplay := run.Snapshot.Outcome.UnmatchedAmount.String()

	data := map[string]interface{}{
		"Run":            run,
		"Outcome":        outcome,
		"MatchRows":      matchRows,
		"BreakRows":      breakRows,
		"HasBreaks":      hasBreaks,
		"BreakTypeCounts": breakTypeCounts,
		"MatchRate":      outcome.MatchRate(),
		"MatchRatePct":   fmt.Sprintf("%.1f%%", outcome.MatchRate()*100),
		"MatchedDisplay": matchedDisplay,
		"UnmatchedDisplay": unmatchedDisplay,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "run_detail.html", data)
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

// Ensure imports are used.
var (
	_ = templateFS
	_ = strconv.Itoa
	_ = recon.MatchExactRef
)
