// Package api provides HTTP handlers for rekon.
//
// Handlers coordinate the request-response cycle for upload, run, break,
// history, and report surfaces. They must not contain reconciliation or
// workflow rules inline.
package api

import (
	"embed"
	"html/template"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/fakhriaunur/rekon/internal/app"
	"github.com/fakhriaunur/rekon/internal/ingest"
)

//go:embed templates/*.html
var templateFS embed.FS

// IntakeHandler serves the browser-visible intake flow.
type IntakeHandler struct {
	intakeSvc *app.IntakeService
	tmpl      *template.Template
}

// NewIntakeHandler creates a handler wired to the intake service.
func NewIntakeHandler(intakeSvc *app.IntakeService) (*IntakeHandler, error) {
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
	}
	tmpl, err := template.New("").Funcs(funcMap).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	return &IntakeHandler{
		intakeSvc: intakeSvc,
		tmpl:      tmpl,
	}, nil
}

// IntakePage renders the main intake/create-run page.
func (h *IntakeHandler) IntakePage(w http.ResponseWriter, r *http.Request) {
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
func (h *IntakeHandler) UploadBank(w http.ResponseWriter, r *http.Request) {
	h.handleUpload(w, r, ingest.FileBank, "bank-slot")
}

// UploadLedger handles internal ledger CSV upload.
func (h *IntakeHandler) UploadLedger(w http.ResponseWriter, r *http.Request) {
	h.handleUpload(w, r, ingest.FileLedger, "ledger-slot")
}

func (h *IntakeHandler) handleUpload(w http.ResponseWriter, r *http.Request, role ingest.FileRole, slotID string) {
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
func (h *IntakeHandler) ReplaceBank(w http.ResponseWriter, r *http.Request) {
	sessionID := r.FormValue("session_id")
	if sessionID != "" {
		h.intakeSvc.ClearFile(sessionID, ingest.FileBank)
	}
	h.handleUpload(w, r, ingest.FileBank, "bank-slot")
}

// ReplaceLedger handles replacement of ledger CSV.
func (h *IntakeHandler) ReplaceLedger(w http.ResponseWriter, r *http.Request) {
	sessionID := r.FormValue("session_id")
	if sessionID != "" {
		h.intakeSvc.ClearFile(sessionID, ingest.FileLedger)
	}
	h.handleUpload(w, r, ingest.FileLedger, "ledger-slot")
}

// RejectedRows returns an HTML fragment showing rejected rows for a role.
func (h *IntakeHandler) RejectedRows(w http.ResponseWriter, r *http.Request) {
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
func (h *IntakeHandler) IntakeStatus(w http.ResponseWriter, r *http.Request) {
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
// In this feature, it validates the intake state and returns success/failure.
// The actual run persistence will be added in a later feature.
func (h *IntakeHandler) CreateRun(w http.ResponseWriter, r *http.Request) {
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

	// For now, simulate a successful run creation.
	// The actual run persistence and reconciliation will be wired in a later feature.
	// We return the intake status to show busy state, then redirect on success.
	_ = h.intakeSvc.GetSession(sessionID) // refresh

	// Redirect to a placeholder results page that will be built in a later feature.
	// For this feature, we return HTML that htmx will use to navigate.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.tmpl.ExecuteTemplate(w, "_run_creation.html", map[string]interface{}{
		"SessionID":       sessionID,
		"CanCreateRun":    false,
		"Busy":            false,
		"RunCreated":      true,
		"RunCreatedMsg":   "Run created successfully! Results will appear here in a future update.",
		"BankFilename":    session.Bank.Filename,
		"LedgerFilename":  session.Ledger.Filename,
		"BankAccepted":    strconv.Itoa(session.Bank.AcceptedRows),
		"LedgerAccepted":  strconv.Itoa(session.Ledger.AcceptedRows),
	})
}

// RegisterIntakeRoutes adds intake-related routes to the given router.
func (h *IntakeHandler) RegisterIntakeRoutes(r chi.Router) {
	r.Get("/intake", h.IntakePage)
	r.Post("/intake/bank", h.UploadBank)
	r.Post("/intake/ledger", h.UploadLedger)
	r.Post("/intake/bank/replace", h.ReplaceBank)
	r.Post("/intake/ledger/replace", h.ReplaceLedger)
	r.Get("/intake/rejections", h.RejectedRows)
	r.Get("/intake/status", h.IntakeStatus)
	r.Post("/intake/create-run", h.CreateRun)
}

// Ensure imports are used.
var (
	_ = templateFS
	_ = strconv.Itoa
)
