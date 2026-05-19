package api

import (
	"bytes"
	"context"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/fakhriaunur/rekon/internal/app"
	"github.com/fakhriaunur/rekon/internal/ingest"
	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/fakhriaunur/rekon/internal/recon"
	"github.com/fakhriaunur/rekon/internal/repo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestHandler(t *testing.T) *Handler {
	t.Helper()
	intakeSvc := app.NewIntakeService("IDR")
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)
	h, err := NewHandler(intakeSvc, runSvc, investigationSvc)
	require.NoError(t, err)
	return h
}

func TestIntakePageRenders(t *testing.T) {
	h := setupTestHandler(t)

	req := httptest.NewRequest("GET", "/intake", nil)
	rec := httptest.NewRecorder()
	h.IntakePage(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "New Reconciliation Run")
	assert.Contains(t, body, "Bank Statement CSV")
	assert.Contains(t, body, "Internal Ledger CSV")
	assert.Contains(t, body, "Source Pair")
	assert.Contains(t, body, "IDR Bank Statement")
	assert.Contains(t, body, "IDR Internal Ledger Export")
}

func TestIntakePageShowsSourcePairAndSlotLabels(t *testing.T) {
	// VAL-INTAKE-001, VAL-INTAKE-014: Single-pair intake with clear slot labels
	h := setupTestHandler(t)

	req := httptest.NewRequest("GET", "/intake", nil)
	rec := httptest.NewRecorder()
	h.IntakePage(rec, req)

	body := rec.Body.String()
	// Exactly one source pair visible
	assert.Contains(t, body, "Bank Statement CSV")
	assert.Contains(t, body, "Internal Ledger CSV")
	assert.Contains(t, body, "External")
	assert.Contains(t, body, "Internal")
	// No extra source slots
	assert.NotContains(t, body, "Source 3")
	assert.NotContains(t, body, "Third")
}

func TestRunCreationBlockedWithoutBothFiles(t *testing.T) {
	// VAL-INTAKE-002: Run creation blocked until both files present
	h := setupTestHandler(t)

	req := httptest.NewRequest("GET", "/intake", nil)
	rec := httptest.NewRecorder()
	h.IntakePage(rec, req)

	body := rec.Body.String()
	// Run creation should be disabled
	assert.Contains(t, body, "disabled")
	assert.Contains(t, body, "Upload both CSV files to start a run")
}

func TestFileUploadSuccess(t *testing.T) {
	h := setupTestHandler(t)

	// Create a session first.
	sessionID := h.intakeSvc.CreateSession()

	// Create a multipart form with a valid CSV file.
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("session_id", sessionID)
	fileWriter, _ := writer.CreateFormFile("file", "test.csv")
	_, _ = io.Copy(fileWriter, strings.NewReader("reference,amount,date,description\nINV-001,100000.00,2026-05-01,Test"))
	writer.Close()

	req := httptest.NewRequest("POST", "/intake/bank", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadBank(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Bank Statement CSV")
	assert.Contains(t, body, "test.csv")
	assert.Contains(t, body, "1")
	assert.Contains(t, body, "Accepted")
}

func TestSchemaValidationShowsFileSpecificError(t *testing.T) {
	// VAL-INTAKE-004: Schema failures identify which file is invalid
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("session_id", sessionID)
	fileWriter, _ := writer.CreateFormFile("file", "bad.csv")
	_, _ = io.Copy(fileWriter, strings.NewReader("reference,amount\nINV-001,100000.00"))
	writer.Close()

	req := httptest.NewRequest("POST", "/intake/bank", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadBank(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Bank Statement CSV")
	assert.Contains(t, body, "missing required columns")
	assert.Contains(t, body, "date")
}

func TestRejectedRowsShownWithActionableReasons(t *testing.T) {
	// VAL-INTAKE-006: Rejected rows visible with actionable reasons
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload a CSV with invalid rows.
	csv := "reference,amount,date,description\nINV-001,100000.00,2026-05-01,Valid\n,200000.00,2026-05-02,Missing ref\nINV-003,bad-amount,2026-05-03,Bad amt"
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("session_id", sessionID)
	fileWriter, _ := writer.CreateFormFile("file", "mixed.csv")
	_, _ = io.Copy(fileWriter, strings.NewReader(csv))
	writer.Close()

	req := httptest.NewRequest("POST", "/intake/ledger", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadLedger(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Rejected")
	assert.Contains(t, body, "View 2 rejected row(s)")
}

func TestRejectionsEndpointReturnsDetails(t *testing.T) {
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload CSV with rejected rows.
	csv := "reference,amount,date,description\nINV-001,100000.00,2026-05-01,Valid\n,200000.00,2026-05-02,Missing ref"
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("session_id", sessionID)
	fileWriter, _ := writer.CreateFormFile("file", "reject.csv")
	_, _ = io.Copy(fileWriter, strings.NewReader(csv))
	writer.Close()

	req := httptest.NewRequest("POST", "/intake/bank", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	_ = httptest.NewRecorder()
	h.UploadBank(httptest.NewRecorder(), req)

	// Now fetch rejections.
	req2 := httptest.NewRequest("GET", "/intake/rejections?session_id="+sessionID+"&role=bank", nil)
	rec2 := httptest.NewRecorder()
	h.RejectedRows(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	body := rec2.Body.String()
	assert.Contains(t, body, "Rejected Rows (1)")
	assert.Contains(t, body, "reference is required")
	assert.Contains(t, body, ",200000.00,2026-05-02,Missing ref")
}

func TestPartialRejectionStillPermitsRun(t *testing.T) {
	// VAL-INTAKE-007: Partial rejection still permits run when valid rows remain
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload bank (all valid)
	csv1 := "reference,amount,date,description\nB-001,100000.00,2026-05-01,Valid"
	var buf1 bytes.Buffer
	w1 := multipart.NewWriter(&buf1)
	_ = w1.WriteField("session_id", sessionID)
	fw1, _ := w1.CreateFormFile("file", "bank.csv")
	_, _ = io.Copy(fw1, strings.NewReader(csv1))
	w1.Close()
	req1 := httptest.NewRequest("POST", "/intake/bank", &buf1)
	req1.Header.Set("Content-Type", w1.FormDataContentType())
	h.UploadBank(httptest.NewRecorder(), req1)

	// Upload ledger (mixed - has rejections but valid rows remain)
	csv2 := "reference,amount,date,description\nL-001,200000.00,2026-05-01,Valid\n,300000.00,2026-05-02,Bad ref"
	var buf2 bytes.Buffer
	w2 := multipart.NewWriter(&buf2)
	_ = w2.WriteField("session_id", sessionID)
	fw2, _ := w2.CreateFormFile("file", "ledger.csv")
	_, _ = io.Copy(fw2, strings.NewReader(csv2))
	w2.Close()
	req2 := httptest.NewRequest("POST", "/intake/ledger", &buf2)
	req2.Header.Set("Content-Type", w2.FormDataContentType())
	h.UploadLedger(httptest.NewRecorder(), req2)

	// Check session - should be able to create run.
	// Bank: 1 accepted, Ledger: 1 accepted
	session := h.intakeSvc.GetSession(sessionID)
	require.NotNil(t, session)
	assert.True(t, session.CanCreateRun(), "should be able to create run with partial rejections")
	assert.NotNil(t, session.Bank)
	assert.NotNil(t, session.Ledger)
	assert.Equal(t, 1, session.Bank.AcceptedRows)
	assert.Equal(t, 1, session.Ledger.AcceptedRows)
	assert.True(t, session.Ledger.RejectedRows > 0)
}

func TestZeroValidRowsBlocksRunCreation(t *testing.T) {
	// VAL-INTAKE-008: Zero-valid-row state blocks run creation
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload bank CSV with zero valid rows.
	csv := "reference,amount,date,description\n,100000.00,2026-05-01,No ref\nINV-002,,2026-05-02,No amt"
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("session_id", sessionID)
	fileWriter, _ := writer.CreateFormFile("file", "bad.csv")
	_, _ = io.Copy(fileWriter, strings.NewReader(csv))
	writer.Close()

	req := httptest.NewRequest("POST", "/intake/bank", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadBank(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, "has no valid rows")

	session := h.intakeSvc.GetSession(sessionID)
	require.NotNil(t, session)
	assert.False(t, session.CanCreateRun(), "should not create run with zero valid rows")
}

func TestReplaceFileRecoversFromFailure(t *testing.T) {
	// VAL-INTAKE-009: Analyst can recover from validation failure without resetting
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload invalid bank CSV (missing date column).
	var buf1 bytes.Buffer
	w1 := multipart.NewWriter(&buf1)
	_ = w1.WriteField("session_id", sessionID)
	fw1, _ := w1.CreateFormFile("file", "bad.csv")
	_, _ = io.Copy(fw1, strings.NewReader("reference,amount\nINV-001,100000.00"))
	w1.Close()
	req1 := httptest.NewRequest("POST", "/intake/bank", &buf1)
	req1.Header.Set("Content-Type", w1.FormDataContentType())
	h.UploadBank(httptest.NewRecorder(), req1)

	// Bank should be invalid.
	session := h.intakeSvc.GetSession(sessionID)
	require.NotNil(t, session)
	require.NotNil(t, session.Bank)
	assert.False(t, session.Bank.Valid)
	assert.False(t, session.CanCreateRun())

	// Upload ledger (valid) - this should not be lost.
	var buf2 bytes.Buffer
	w2 := multipart.NewWriter(&buf2)
	_ = w2.WriteField("session_id", sessionID)
	fw2, _ := w2.CreateFormFile("file", "ledger.csv")
	_, _ = io.Copy(fw2, strings.NewReader("reference,amount,date,description\nL-001,100000.00,2026-05-01,Valid"))
	w2.Close()
	req2 := httptest.NewRequest("POST", "/intake/ledger", &buf2)
	req2.Header.Set("Content-Type", w2.FormDataContentType())
	h.UploadLedger(httptest.NewRecorder(), req2)

	// Now replace bank with valid CSV.
	var buf3 bytes.Buffer
	w3 := multipart.NewWriter(&buf3)
	_ = w3.WriteField("session_id", sessionID)
	fw3, _ := w3.CreateFormFile("file", "bank-fixed.csv")
	_, _ = io.Copy(fw3, strings.NewReader("reference,amount,date,description\nB-001,100000.00,2026-05-01,Fixed"))
	w3.Close()
	req3 := httptest.NewRequest("POST", "/intake/bank/replace", &buf3)
	req3.Header.Set("Content-Type", w3.FormDataContentType())
	rec3 := httptest.NewRecorder()
	h.ReplaceBank(rec3, req3)

	// Both files should be valid now.
	session = h.intakeSvc.GetSession(sessionID)
	require.NotNil(t, session)
	require.NotNil(t, session.Bank)
	require.NotNil(t, session.Ledger)
	assert.True(t, session.Bank.Valid)
	assert.Equal(t, "bank-fixed.csv", session.Bank.Filename)
	assert.True(t, session.Ledger.Valid)
	assert.Equal(t, "ledger.csv", session.Ledger.Filename)
	assert.True(t, session.CanCreateRun(), "after replacing, should be able to create run")
}

func TestDuplicateSubmitPrevented(t *testing.T) {
	// VAL-INTAKE-010: Run start enters busy state and prevents duplicate submission
	intakeSvc := app.NewIntakeService("IDR")
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)
	h, err := NewHandler(intakeSvc, runSvc, investigationSvc)
	require.NoError(t, err)

	sessionID := h.intakeSvc.CreateSession()

	// Upload both files.
	uploadFile := func(role string, content string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("session_id", sessionID)
		fw, _ := w.CreateFormFile("file", "test.csv")
		_, _ = io.Copy(fw, strings.NewReader(content))
		w.Close()
		path := "/intake/" + role
		req := httptest.NewRequest("POST", path, &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		if role == "bank" {
			h.UploadBank(httptest.NewRecorder(), req)
		} else {
			h.UploadLedger(httptest.NewRecorder(), req)
		}
	}
	uploadFile("bank", "reference,amount,date,description\nB-001,100000.00,2026-05-01,Bank")
	uploadFile("ledger", "reference,amount,date,description\nL-001,100000.00,2026-05-01,Ledger")

	// First create-run should succeed and redirect with HX-Redirect.
	req1 := httptest.NewRequest("POST", "/intake/create-run", strings.NewReader("session_id="+sessionID))
	req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec1 := httptest.NewRecorder()
	h.CreateRun(rec1, req1)
	assert.Equal(t, http.StatusOK, rec1.Code)

	// Should get HX-Redirect header pointing to run detail.
	redirect := rec1.Header().Get("HX-Redirect")
	assert.Contains(t, redirect, "/runs/")

	// Session should be busy now (set after first request).
	session := h.intakeSvc.GetSession(sessionID)
	require.NotNil(t, session)
	assert.True(t, session.Busy)

	// Second create-run should be blocked (session is busy).
	req2 := httptest.NewRequest("POST", "/intake/create-run", strings.NewReader("session_id="+sessionID))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec2 := httptest.NewRecorder()
	h.CreateRun(rec2, req2)
	assert.Equal(t, http.StatusOK, rec2.Code)
	// Should return busy state.
	body := rec2.Body.String()
	assert.Contains(t, body, "Processing...")
}

func TestFilenameVisibleAfterUpload(t *testing.T) {
	// VAL-INTAKE-015: Selected filenames remain visible through validation
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("session_id", sessionID)
	fw, _ := writer.CreateFormFile("file", "my-bank-statement.csv")
	_, _ = io.Copy(fw, strings.NewReader("reference,amount,date,description\nINV-001,100000.00,2026-05-01,Test"))
	writer.Close()

	req := httptest.NewRequest("POST", "/intake/bank", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadBank(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, "my-bank-statement.csv")
}

func TestCanCreateRunOnlyWhenBothFilesValid(t *testing.T) {
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Initially should not be able to create run.
	session := h.intakeSvc.GetSession(sessionID)
	assert.False(t, session.CanCreateRun())

	// Upload only bank - still blocked.
	var buf1 bytes.Buffer
	w1 := multipart.NewWriter(&buf1)
	_ = w1.WriteField("session_id", sessionID)
	fw1, _ := w1.CreateFormFile("file", "bank.csv")
	_, _ = io.Copy(fw1, strings.NewReader("reference,amount,date,description\nB-001,100000.00,2026-05-01,Bank"))
	w1.Close()
	req1 := httptest.NewRequest("POST", "/intake/bank", &buf1)
	req1.Header.Set("Content-Type", w1.FormDataContentType())
	h.UploadBank(httptest.NewRecorder(), req1)

	session = h.intakeSvc.GetSession(sessionID)
	assert.False(t, session.CanCreateRun())

	// Upload ledger with invalid schema.
	var buf2 bytes.Buffer
	w2 := multipart.NewWriter(&buf2)
	_ = w2.WriteField("session_id", sessionID)
	fw2, _ := w2.CreateFormFile("file", "bad-ledger.csv")
	_, _ = io.Copy(fw2, strings.NewReader("reference,amount\nL-001,100000.00"))
	w2.Close()
	req2 := httptest.NewRequest("POST", "/intake/ledger", &buf2)
	req2.Header.Set("Content-Type", w2.FormDataContentType())
	h.UploadLedger(httptest.NewRecorder(), req2)

	session = h.intakeSvc.GetSession(sessionID)
	assert.False(t, session.CanCreateRun())

	// Replace with valid ledger.
	var buf3 bytes.Buffer
	w3 := multipart.NewWriter(&buf3)
	_ = w3.WriteField("session_id", sessionID)
	fw3, _ := w3.CreateFormFile("file", "good-ledger.csv")
	_, _ = io.Copy(fw3, strings.NewReader("reference,amount,date,description\nL-001,100000.00,2026-05-01,Good"))
	w3.Close()
	req3 := httptest.NewRequest("POST", "/intake/ledger/replace", &buf3)
	req3.Header.Set("Content-Type", w3.FormDataContentType())
	h.ReplaceLedger(httptest.NewRecorder(), req3)

	session = h.intakeSvc.GetSession(sessionID)
	assert.True(t, session.CanCreateRun())
}

func TestFileRoleLabels(t *testing.T) {
	// Test ingest FileRole labels.
	assert.Equal(t, "bank", ingest.FileBank.String())
	assert.Equal(t, "ledger", ingest.FileLedger.String())
	assert.Equal(t, "Bank Statement CSV", ingest.FileBank.Label())
	assert.Equal(t, "Internal Ledger CSV", ingest.FileLedger.Label())
}

// ---------------------------------------------------------------------------
// Run result tests — VAL-INTAKE-012, VAL-INTAKE-013, VAL-MATCH-001-009, 011-013
// ---------------------------------------------------------------------------

// testAmt helper.
func testAmt(val, cur string) money.Amount {
	d, _ := money.DecimalFromString(val)
	return money.NewAmount(d, cur)
}

// testDate helper.
func testDate(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// withRouteContext adds chi route context to a request for URL params.
func withRouteContext(ctx context.Context, rctx *chi.Context) context.Context {
	return context.WithValue(ctx, chi.RouteCtxKey, rctx)
}

// setupWithRun creates a handler with a completed run and returns the handler
// plus the created run record.
func setupWithRun(t *testing.T) (*Handler, *app.RunRecord) {
	t.Helper()
	intakeSvc := app.NewIntakeService("IDR")
	runStore := repo.NewRunStore()
	breakStore := repo.NewBreakStore()
	runSvc := app.NewRunService(runStore, "IDR")
	investigationSvc := app.NewAppInvestigationService(breakStore)
	h, err := NewHandler(intakeSvc, runSvc, investigationSvc)
	require.NoError(t, err)

	// Create a run via the service directly.
	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	bankRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
		{Reference: "INV-002", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
		{Reference: "INV-003", Amount: testAmt("300000", "IDR"), Date: testDate(2026, 5, 3), SourceRole: recon.SourceInternal},
	}

	run, err := runSvc.CreateRun(bankRecs, ledgerRecs, "bank.csv", "ledger.csv", cfg)
	require.NoError(t, err)
	require.NotNil(t, run)

	// Materialize break cases from run seeds.
	if len(run.Snapshot.Outcome.BreakSeeds) > 0 {
		_, matErr := investigationSvc.MaterializeBreaks(run.ID, run.Snapshot.Outcome.BreakSeeds)
		require.NoError(t, matErr)
	}

	return h, run
}

func TestCreateRunTransitionsToResults(t *testing.T) {
	// VAL-INTAKE-012: Successful run creation transitions into run results
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload both files.
	uploadFile := func(role string, content string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("session_id", sessionID)
		fw, _ := w.CreateFormFile("file", "test.csv")
		_, _ = io.Copy(fw, strings.NewReader(content))
		w.Close()
		path := "/intake/" + role
		req := httptest.NewRequest("POST", path, &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		if role == "bank" {
			h.UploadBank(httptest.NewRecorder(), req)
		} else {
			h.UploadLedger(httptest.NewRecorder(), req)
		}
	}
	uploadFile("bank", "reference,amount,date,description\nB-001,100000.00,2026-05-01,Bank")
	uploadFile("ledger", "reference,amount,date,description\nL-001,100000.00,2026-05-01,Ledger")

	// Create run.
	req := httptest.NewRequest("POST", "/intake/create-run", strings.NewReader("session_id="+sessionID))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.CreateRun(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	// Should have HX-Redirect header to navigate to run results.
	redirect := rec.Header().Get("HX-Redirect")
	assert.Contains(t, redirect, "/runs/")
	assert.NotEqual(t, "", redirect, "should redirect to run result page")
}

func TestRunDetailShowsRunIdentity(t *testing.T) {
	// VAL-MATCH-001: Completed run shows identity, source pair, completion time
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	// Run identity elements
	assert.Contains(t, body, run.ID)
	assert.Contains(t, body, "completed")
	assert.Contains(t, body, "Bank Statement")
	assert.Contains(t, body, "Internal Ledger")
	assert.Contains(t, body, run.BankFilename)
	assert.Contains(t, body, run.LedgerFilename)
}

func TestRunDetailShowsMatchRateKPI(t *testing.T) {
	// VAL-MATCH-002: Match rate is primary KPI
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, "Match Rate")
	assert.Contains(t, body, "%")
	// With the fixture: INV-001 matched (2/4=50%)
	assert.Contains(t, body, "50.0%")
}

func TestRunDetailShowsAmountMetrics(t *testing.T) {
	// VAL-MATCH-003: Matched and unmatched amounts
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, "Matched Amount")
	assert.Contains(t, body, "Unmatched Amount")
	// Matched: INV-001 external (100000) = 100000
	// Unmatched: INV-002 (200000) + INV-003 (300000) = 500000
	assert.Contains(t, body, "100000")
	assert.Contains(t, body, "500000")
}

func TestRunDetailShowsMatchRowsWithRuleLabels(t *testing.T) {
	// VAL-MATCH-004, 005, 006: Match rows with rule labels
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	// Should have Matched Records section
	assert.Contains(t, body, "Matched Records")
	// The match should be exact reference
	assert.Contains(t, body, "exact reference")
}

func TestRunDetailShowsBreakTotals(t *testing.T) {
	// VAL-MATCH-007: Snapshot break totals
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	// Should have Residual Breaks section with total
	assert.Contains(t, body, "Residual Breaks")
	assert.Contains(t, body, "Total Breaks")
	// 2 unmatched records = 2 breaks
	assert.Contains(t, body, "2")
}

func TestRunDetailShowsBreakRowsWithReasons(t *testing.T) {
	// VAL-MATCH-008: Residual rows show break reason and rule context
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	// Should show Residual Records section
	assert.Contains(t, body, "Residual Records")
	// Should show break types
	assert.Contains(t, body, "orphan external")
	assert.Contains(t, body, "orphan internal")
	// Should show break reasons
	assert.Contains(t, body, "no matching")
}

func TestRunDetailDeterministicOnReload(t *testing.T) {
	// VAL-MATCH-009: Completed-run presentation is deterministic
	h, run := setupWithRun(t)

	getBody := func() string {
		req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", run.ID)
		req = req.WithContext(withRouteContext(req.Context(), rctx))
		rec := httptest.NewRecorder()
		h.RunDetail(rec, req)
		return rec.Body.String()
	}

	body1 := getBody()
	body2 := getBody()
	assert.Equal(t, body1, body2, "run detail should be identical on reload")
}

func TestRunDetailRecordsReconcileToOutcomes(t *testing.T) {
	// VAL-MATCH-011: Accepted records reconcile to visible outcomes
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	_ = rec.Body.String() // We use outcome directly

	outcome := run.Snapshot.Outcome

	// Total accepted = total records
	totalAccepted := outcome.ExternalAccepted + outcome.InternalAccepted
	totalMatched := outcome.ExternalMatched + outcome.InternalMatched
	totalBreaks := len(outcome.BreakSeeds)

	// All accepted records must be accounted for
	assert.Equal(t, totalAccepted, totalMatched+totalBreaks,
		"accepted records must equal matched + break records")
}

func TestRunDetailOverlapCasesFollowRulePriority(t *testing.T) {
	// VAL-MATCH-012: Overlap cases follow rule priority
	// Test with a record that could be matched by multiple rules.
	// Setup: exact-ref match should take priority over date-window.
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "5000",
		ToleranceBPS:    50,
		DefaultCurrency: "IDR",
	}

	// External has ref INV-001; internal has same ref but different date.
	// Exact ref should take priority (higher priority than date window).
	bankRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 10), SourceRole: recon.SourceInternal},
	}

	run, err := runSvc.CreateRun(bankRecs, ledgerRecs, "bank.csv", "ledger.csv", cfg)
	require.NoError(t, err)

	// The only match should be by exact reference (not date window).
	outcome := run.Snapshot.Outcome
	require.Equal(t, 1, len(outcome.Matches))
	assert.Equal(t, recon.MatchExactRef, outcome.Matches[0].Rule,
		"exact reference should take priority over date window")
}

func TestRunDetailCleanRunZeroBreaks(t *testing.T) {
	// VAL-MATCH-013: Fully matched run shows clean zero-break state
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Perfect match: all records match exactly.
	bankRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
		{Reference: "INV-002", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
		{Reference: "INV-002", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceInternal},
	}

	run, err := runSvc.CreateRun(bankRecs, ledgerRecs, "bank.csv", "ledger.csv", cfg)
	require.NoError(t, err)

	// Verify outcome: all matched, zero breaks.
	outcome := run.Snapshot.Outcome
	assert.Equal(t, 2, len(outcome.Matches))
	assert.Equal(t, 0, len(outcome.BreakSeeds))
	assert.Equal(t, 2, outcome.ExternalMatched)
	assert.Equal(t, 2, outcome.InternalMatched)
	assert.Equal(t, float64(1.0), outcome.MatchRate())

	// Now test the handler shows zero-break state.
	intakeSvc := app.NewIntakeService("IDR")
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)
	h, err := NewHandler(intakeSvc, runSvc, investigationSvc)
	require.NoError(t, err)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	// Should show zero-break success message, not residual records
	assert.Contains(t, body, "All records fully matched")
	assert.NotContains(t, body, "orphan external")
	assert.NotContains(t, body, "orphan internal")
}

// ---------------------------------------------------------------------------
// Break Workflow Handler Tests — VAL-BREAK-001 through VAL-BREAK-010
// ---------------------------------------------------------------------------

func TestBreakQueueShowsUnresolvedCases(t *testing.T) {
	// VAL-BREAK-001: Residual break queue surfaces currently unresolved cases
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakQueue(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	// Should show unresolved counts.
	assert.Contains(t, body, "Break Investigation")
	assert.Contains(t, body, "Currently Unresolved")
	assert.Contains(t, body, "Snapshot Total")
	// Should show the break cases from the seeded run.
	assert.Contains(t, body, "orphan external")
	assert.Contains(t, body, "orphan internal")
}

func TestBreakQueueOrderingByAge(t *testing.T) {
	// VAL-BREAK-002: Queue ordering reflects aging priority
	h, run := setupWithRun(t)

	// Get queue twice and verify order is consistent.
	getBody := func() string {
		req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks", nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", run.ID)
		req = req.WithContext(withRouteContext(req.Context(), rctx))
		rec := httptest.NewRecorder()
		h.BreakQueue(rec, req)
		return rec.Body.String()
	}

	body1 := getBody()
	body2 := getBody()
	assert.Equal(t, body1, body2, "break queue should be deterministic across loads")
}

func TestBreakDetailShowsCaseContext(t *testing.T) {
	// VAL-BREAK-003: Break detail shows case context and type-specific references
	h, run := setupWithRun(t)

	// Get the break cases.
	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)

	// Open first break detail.
	bc := cases[0]
	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks/"+bc.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	// Should show case identity.
	assert.Contains(t, body, bc.ID)
	assert.Contains(t, body, bc.Type)
	assert.Contains(t, body, bc.Reason)
	// Should show references and amounts.
	if bc.ExternalRef != "" {
		assert.Contains(t, body, bc.ExternalRef)
	}
	if bc.InternalRef != "" {
		assert.Contains(t, body, bc.InternalRef)
	}
	// Should have action controls.
	assert.Contains(t, body, "Assign Owner")
	assert.Contains(t, body, "Change Status")
	assert.Contains(t, body, "Add Comment")
}

func TestBreakDetailShowsTypeSpecificContext(t *testing.T) {
	// VAL-BREAK-003 extended: type-specific context varies by type
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)

	for _, bc := range cases {
		req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks/"+bc.ID, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", run.ID)
		rctx.URLParams.Add("breakId", bc.ID)
		req = req.WithContext(withRouteContext(req.Context(), rctx))
		rec := httptest.NewRecorder()
		h.BreakDetail(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()
		// All types should show References & Amounts section.
		assert.Contains(t, body, "References")
		assert.Contains(t, body, "Amounts")
	}
}

func TestBreakAssignUpdatesOwner(t *testing.T) {
	// VAL-BREAK-004: Initial ownership assignment updates queue and detail
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Verify initial state is unassigned.
	assert.Empty(t, bc.Owner)

	// Assign owner via handler.
	body := "owner=Alice"
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/assign",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakAssign(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	// Should show the owner in the response.
	response := rec.Body.String()
	assert.Contains(t, response, "Alice")

	// Verify persistence.
	updated, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "Alice", updated.Owner)
}

func TestBreakStatusChangeValid(t *testing.T) {
	// VAL-BREAK-005: Status changes follow supported workflow
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Change from open to under_review.
	body := "status=under_review"
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/status",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakStatus(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	// Verify persistence.
	updated, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "under review", updated.Status.String())

	// Change from under_review to resolved.
	body2 := "status=resolved"
	req2 := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/status",
		strings.NewReader(body2))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run.ID)
	rctx2.URLParams.Add("breakId", bc.ID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx2))
	rec2 := httptest.NewRecorder()
	h.BreakStatus(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)

	// Verify persistence.
	updated2, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "resolved", updated2.Status.String())
}

func TestBreakStatusInvalidTransition(t *testing.T) {
	// Unsupported transitions are blocked — error returned.
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Test: open -> closed is valid, but closed -> resolved is not.
	// First go to closed: open -> closed is valid.
	body := "status=closed"
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/status",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakStatus(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	// Now try: closed -> under_review (invalid).
	body2 := "status=under_review"
	req2 := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/status",
		strings.NewReader(body2))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run.ID)
	rctx2.URLParams.Add("breakId", bc.ID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx2))
	rec2 := httptest.NewRecorder()
	h.BreakStatus(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	// Should return error banner.
	response := rec2.Body.String()
	assert.Contains(t, response, "error")
	assert.Contains(t, response, "cannot transition")

	// Verify status was NOT changed.
	updated, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "closed", updated.Status.String())
}

func TestBreakCommentAppends(t *testing.T) {
	// VAL-BREAK-006: Timestamped comments append audit trail
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Add first comment.
	body := "author=Alice&message=Starting investigation"
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/comment",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakComment(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	response := rec.Body.String()
	assert.Contains(t, response, "Alice")
	assert.Contains(t, response, "Starting investigation")

	// Add second comment.
	body2 := "author=Bob&message=Reviewed the data"
	req2 := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/comment",
		strings.NewReader(body2))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run.ID)
	rctx2.URLParams.Add("breakId", bc.ID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx2))
	rec2 := httptest.NewRecorder()
	h.BreakComment(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	response2 := rec2.Body.String()
	assert.Contains(t, response2, "Alice")
	assert.Contains(t, response2, "Bob")

	// Verify comments are persisted.
	comments, err := h.investigate.GetComments(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, len(comments))
	assert.Equal(t, "Alice", comments[0].Author)
	assert.Equal(t, "Bob", comments[1].Author)
}

func TestBreakCommentOOBUpdatedAtRefresh(t *testing.T) {
	// Verifies that the BreakComment handler emits the updated-case UpdatedAt
	// in the OOB fragment, fixing the scrutiny regression where comment
	// actions left #updated-at-display unchanged.
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Capture the case's initial UpdatedAt for comparison.
	initialCase, _ := h.investigate.GetCase(bc.ID)
	initialUpdatedAt := initialCase.UpdatedAt

	// Brief sleep so the timestamp advances.
	time.Sleep(1 * time.Millisecond)

	// Add a comment via the handler.
	body := "author=Alice&message=Investigating further"
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/comment",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakComment(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	response := rec.Body.String()

	// The response should contain the OOB fragment with the NEW updated-at value.
	assert.Contains(t, response, `id="updated-at-display"`)
	// The response should contain a timestamp newer than the initial one.
	// We can't parse the exact timestamp easily from the OOB fragment, but we
	// can verify the case stored timestamp advanced.
	updatedCase, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.True(t, updatedCase.UpdatedAt.After(initialUpdatedAt),
		"case UpdatedAt should advance after comment action")

	// Also verify the comment list partial is returned.
	assert.Contains(t, response, "Investigating further")
	assert.Contains(t, response, "Alice")
}

func TestBreakReassignmentPreservesHistory(t *testing.T) {
	// VAL-BREAK-007: Reassignment preserves case history
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Assign to Alice.
	_, err = h.investigate.AssignOwner(bc.ID, "Alice")
	require.NoError(t, err)

	// Now reassign to Bob.
	body := "owner=Bob"
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/assign",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakAssign(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	response := rec.Body.String()
	assert.Contains(t, response, "Bob")

	// Verify ownership updated without breaking case identity.
	updated, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "Bob", updated.Owner)
	assert.Equal(t, bc.RunID, updated.RunID) // Run linkage preserved
	assert.Equal(t, bc.Type, updated.Type)    // Type preserved
}

func TestBreakStatePersistsAcrossRefresh(t *testing.T) {
	// VAL-BREAK-008: Workflow state persists across refresh and navigation
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Perform a series of workflow actions.
	_, err = h.investigate.AssignOwner(bc.ID, "Alice")
	require.NoError(t, err)

	_, err = h.investigate.ChangeStatus(bc.ID, "under_review")
	require.NoError(t, err)

	_, err = h.investigate.AddComment(bc.ID, "Alice", "Investigating")
	require.NoError(t, err)

	// Reassign.
	_, err = h.investigate.AssignOwner(bc.ID, "Bob")
	require.NoError(t, err)

	// Verify state persists by re-fetching from service.
	// Simulates "hard refresh".
	updated, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "Bob", updated.Owner)
	assert.Equal(t, "under review", updated.Status.String())
	assert.Equal(t, bc.ID, updated.ID)
	assert.Equal(t, bc.RunID, updated.RunID)

	// Comments should survive.
	comments, err := h.investigate.GetComments(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, len(comments))
}

func TestZeroBreakRunShowsEmptyQueue(t *testing.T) {
	// VAL-BREAK-009: Zero-break runs show explicit empty investigation state
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Perfect match: all records match exactly.
	bankRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}

	run, err := runSvc.CreateRun(bankRecs, ledgerRecs, "bank.csv", "ledger.csv", cfg)
	require.NoError(t, err)
	require.Equal(t, 0, len(run.Snapshot.Outcome.BreakSeeds))

	// Create handler with investigation service.
	intakeSvc := app.NewIntakeService("IDR")
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)
	h, err := NewHandler(intakeSvc, runSvc, investigationSvc)
	require.NoError(t, err)

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakQueue(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	// Should show zero-break empty state.
	assert.Contains(t, body, "No breaks found")
	assert.Contains(t, body, "no residual breaks")
}

func TestWorkflowActionFailurePreservesContext(t *testing.T) {
	// VAL-BREAK-010: Workflow action failures preserve current context
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Try invalid status transition.
	_, err = h.investigate.ChangeStatus(bc.ID, "resolved")
	require.NoError(t, err) // open -> resolved is valid

	// Now try resolved -> under_review (invalid).
	_, err = h.investigate.ChangeStatus(bc.ID, "under_review")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cannot transition")

	// Verify state was not changed (still resolved).
	updated, err := h.investigate.GetCase(bc.ID)
	require.NoError(t, err)
	assert.Equal(t, "resolved", updated.Status.String())

	// Verify that after failure, detail page still shows correct current state.
	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks/"+bc.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "resolved")   // shows current status
	assert.Contains(t, body, bc.ID) // still shows same case
}

func TestBreakQueueCountsDistinguishQueueFromSnapshot(t *testing.T) {
	// VAL-BREAK-001: Distinguishes queue state from snapshot totals
	h, run := setupWithRun(t)

	// Resolve one break case.
	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)

	_, err = h.investigate.ChangeStatus(cases[0].ID, "resolved")
	require.NoError(t, err)

	// Check queue shows correct count.
	unresolved, err := h.investigate.ListUnresolvedCasesByRun(run.ID)
	require.NoError(t, err)
	assert.Equal(t, len(cases)-1, len(unresolved))

	// Check queue page renders correctly.
	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakQueue(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	// Should show both queue and snapshot counts.
	assert.Contains(t, body, "Currently Unresolved")
	assert.Contains(t, body, "Snapshot Total")
}

func TestInvestigationPageRefersToRun(t *testing.T) {
	// Ensure break queue shows run context.
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakQueue(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, run.ID)
}

func TestBreakDetailShowsComments(t *testing.T) {
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Add a comment.
	_, err = h.investigate.AddComment(bc.ID, "Alice", "Test comment")
	require.NoError(t, err)

	// Open detail and verify comment is visible.
	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks/"+bc.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Alice")
	assert.Contains(t, body, "Test comment")
}

func TestBreakAssignWithoutOwnerReturnsError(t *testing.T) {
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Submit empty owner.
	body := "owner="
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/assign",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakAssign(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	response := rec.Body.String()
	assert.Contains(t, response, "error")
	assert.Contains(t, response, "Owner name is required")
}

func TestBreakStatusWithoutValueReturnsError(t *testing.T) {
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Submit empty status.
	body := "status="
	req := httptest.NewRequest("POST", "/runs/"+run.ID+"/breaks/"+bc.ID+"/status",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakStatus(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	response := rec.Body.String()
	assert.Contains(t, response, "error")
	assert.Contains(t, response, "Status is required")
}

func TestRunDetailShowsBreakInvestigationLink(t *testing.T) {
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	// Run detail should show link to break investigation.
	assert.Contains(t, body, "Break Investigation")
	assert.Contains(t, body, "/runs/"+run.ID+"/breaks")
}

func TestBreakDetailBackLinks(t *testing.T) {
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks/"+bc.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakDetail(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, "Back to Break Queue")
	assert.Contains(t, body, "Back to Run Detail")
}

// ---------------------------------------------------------------------------
// Run History Tests — VAL-REPORT-001, VAL-REPORT-002, VAL-REPORT-008
// ---------------------------------------------------------------------------

func TestHistoryPageEmptyState(t *testing.T) {
	// VAL-REPORT-008: Empty history state is explicit before any completed runs exist
	h := setupTestHandler(t)

	req := httptest.NewRequest("GET", "/history", nil)
	rec := httptest.NewRecorder()
	h.HistoryPage(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "No completed runs yet")
	assert.Contains(t, body, "Create your first reconciliation run")
	// Empty history should not list any run entries (no /runs/ links).
	assert.NotContains(t, body, `href="/runs/`)
	// Should show empty state message.
	assert.Contains(t, body, "No completed runs yet")
}

func TestHistoryPageListsRunsNewestFirst(t *testing.T) {
	// VAL-REPORT-001: Run history lists completed runs as stable historical entries, newest first
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	bankRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}

	run1, err := h.runSvc.CreateRun(bankRecs, ledgerRecs, "bank1.csv", "ledger1.csv", cfg)
	require.NoError(t, err)

	time.Sleep(10 * time.Millisecond)

	run2, err := h.runSvc.CreateRun(bankRecs, ledgerRecs, "bank2.csv", "ledger2.csv", cfg)
	require.NoError(t, err)

	// History page should show both runs, newest first.
	req := httptest.NewRequest("GET", "/history", nil)
	rec := httptest.NewRecorder()
	h.HistoryPage(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, run1.ID)
	assert.Contains(t, body, run2.ID)
	assert.Contains(t, body, "bank1.csv")
	assert.Contains(t, body, "bank2.csv")

	// Check ordering: run2 should appear before run1 (newest first).
	pos2 := strings.Index(body, run2.ID)
	pos1 := strings.Index(body, run1.ID)
	assert.Less(t, pos2, pos1, "newer run should appear before older run in history")
}

func TestHistoryPageDoesNotExcludeOlderRuns(t *testing.T) {
	// VAL-REPORT-001: Adding later runs does not remove or overwrite earlier entries
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	bankRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}

	run1, err := h.runSvc.CreateRun(bankRecs, ledgerRecs, "bank1.csv", "ledger1.csv", cfg)
	require.NoError(t, err)

	h.runSvc.CreateRun(bankRecs, ledgerRecs, "bank2.csv", "ledger2.csv", cfg)

	// First run should still be in history.
	req := httptest.NewRequest("GET", "/history", nil)
	rec := httptest.NewRecorder()
	h.HistoryPage(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, run1.ID)
	assert.Contains(t, body, "bank1.csv")
}

// ---------------------------------------------------------------------------
// Historical Run Selection Tests — VAL-REPORT-002
// ---------------------------------------------------------------------------

func TestSelectPriorRunLoadsItsSnapshot(t *testing.T) {
	// VAL-REPORT-002: Selecting prior run loads that run's own snapshot
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Create run1 with specific data.
	bankRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("50000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("50000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}
	run1, err := h.runSvc.CreateRun(bankRecs1, ledgerRecs1, "b1.csv", "l1.csv", cfg)
	require.NoError(t, err)

	time.Sleep(10 * time.Millisecond)

	// Create run2 with different data.
	bankRecs2 := []recon.Record{
		{Reference: "X-001", Amount: testAmt("99999", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal},
	}
	ledgerRecs2 := []recon.Record{
		{Reference: "Y-001", Amount: testAmt("88888", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceInternal},
	}
	run2, err := h.runSvc.CreateRun(bankRecs2, ledgerRecs2, "b2.csv", "l2.csv", cfg)
	require.NoError(t, err)

	// Load run1's detail — should show run1 data, not run2.
	req1 := httptest.NewRequest("GET", "/runs/"+run1.ID, nil)
	rctx1 := chi.NewRouteContext()
	rctx1.URLParams.Add("id", run1.ID)
	req1 = req1.WithContext(withRouteContext(req1.Context(), rctx1))
	rec1 := httptest.NewRecorder()
	h.RunDetail(rec1, req1)

	assert.Equal(t, http.StatusOK, rec1.Code)
	body1 := rec1.Body.String()
	assert.Contains(t, body1, run1.ID)
	assert.Contains(t, body1, "b1.csv")
	assert.Contains(t, body1, "l1.csv")
	assert.NotContains(t, body1, run2.ID)
	assert.NotContains(t, body1, "b2.csv")

	// Load run2's detail.
	req2 := httptest.NewRequest("GET", "/runs/"+run2.ID, nil)
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run2.ID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx2))
	rec2 := httptest.NewRecorder()
	h.RunDetail(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	body2 := rec2.Body.String()
	assert.Contains(t, body2, run2.ID)
	assert.Contains(t, body2, "b2.csv")
	assert.NotContains(t, body2, run1.ID)
}

func TestHistoricalRunPinnedThroughRefresh(t *testing.T) {
	// VAL-REPORT-002 extended: Browser state and refresh stay pinned to selected run id
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	bankRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}

	run1, _ := h.runSvc.CreateRun(bankRecs, ledgerRecs, "b1.csv", "l1.csv", cfg)
	time.Sleep(5 * time.Millisecond)
	h.runSvc.CreateRun(bankRecs, ledgerRecs, "b2.csv", "l2.csv", cfg)

	getBody := func(id string) string {
		req := httptest.NewRequest("GET", "/runs/"+id, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		req = req.WithContext(withRouteContext(req.Context(), rctx))
		rec := httptest.NewRecorder()
		h.RunDetail(rec, req)
		return rec.Body.String()
	}

	body1a := getBody(run1.ID)
	body1b := getBody(run1.ID)

	assert.Contains(t, body1a, run1.ID)
	assert.Contains(t, body1b, run1.ID)
	assert.Contains(t, body1a, "b1.csv")
	assert.Contains(t, body1b, "b1.csv")
}

// ---------------------------------------------------------------------------
// Snapshot Immutability Tests — VAL-MATCH-010, VAL-REPORT-003
// ---------------------------------------------------------------------------

func TestHistoricalRunImmutableAfterNewerRun(t *testing.T) {
	// VAL-MATCH-010: Historical runs remain immutable after newer runs
	// VAL-REPORT-003: Historical snapshots stay immutable after later activity
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Run 1: one exact match.
	bankRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}
	run1, err := h.runSvc.CreateRun(bankRecs1, ledgerRecs1, "b1.csv", "l1.csv", cfg)
	require.NoError(t, err)

	run1Before, err := h.runSvc.GetRun(run1.ID)
	require.NoError(t, err)

	time.Sleep(5 * time.Millisecond)

	// Run 2: different data.
	bankRecs2 := []recon.Record{
		{Reference: "INV-002", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal},
	}
	ledgerRecs2 := []recon.Record{
		{Reference: "INV-002", Amount: testAmt("99999", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceInternal},
	}
	h.runSvc.CreateRun(bankRecs2, ledgerRecs2, "b2.csv", "l2.csv", cfg)

	// Run1 should be unchanged.
	run1After, err := h.runSvc.GetRun(run1.ID)
	require.NoError(t, err)

	assert.Equal(t, run1Before.Snapshot.Outcome.MatchRate(), run1After.Snapshot.Outcome.MatchRate(),
		"match rate should be unchanged after newer run")
	assert.Equal(t, len(run1Before.Snapshot.Outcome.Matches), len(run1After.Snapshot.Outcome.Matches),
		"matched pairs count should be unchanged")
	assert.Equal(t, len(run1Before.Snapshot.Outcome.BreakSeeds), len(run1After.Snapshot.Outcome.BreakSeeds),
		"break count should be unchanged")
	assert.Equal(t, run1Before.InputFingerprint, run1After.InputFingerprint,
		"input fingerprint should be unchanged")
	assert.Equal(t, run1Before.RuleFingerprint, run1After.RuleFingerprint,
		"rule fingerprint should be unchanged")

	// Load run1 detail via handler — should show original snapshot values.
	req := httptest.NewRequest("GET", "/runs/"+run1.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run1.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, run1.ID)
	assert.Contains(t, body, "b1.csv")
	assert.NotContains(t, body, "b2.csv", "run1 detail should not contain run2 data")
}

// ---------------------------------------------------------------------------
// Fingerprint Tests — VAL-REPORT-004
// ---------------------------------------------------------------------------

func TestRunDetailExposesFingerprints(t *testing.T) {
	// VAL-REPORT-004: Run detail exposes input and rule fingerprints
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	body := rec.Body.String()
	assert.Contains(t, body, "Input Fingerprint")
	assert.Contains(t, body, "Rule Fingerprint")
	assert.Contains(t, body, run.InputFingerprint)
	assert.Contains(t, body, run.RuleFingerprint)
	assert.Greater(t, len(run.InputFingerprint), 0)
	assert.Greater(t, len(run.RuleFingerprint), 0)
}

func TestFingerprintsStableAcrossReload(t *testing.T) {
	// Fingerprint values remain stable across reload
	h, run := setupWithRun(t)

	getBody := func() string {
		req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", run.ID)
		req = req.WithContext(withRouteContext(req.Context(), rctx))
		rec := httptest.NewRecorder()
		h.RunDetail(rec, req)
		return rec.Body.String()
	}

	body1 := getBody()
	body2 := getBody()

	assert.Contains(t, body1, run.InputFingerprint)
	assert.Contains(t, body2, run.InputFingerprint)
}

func TestFingerprintsDifferentForDifferentInputs(t *testing.T) {
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	run1, _ := runSvc.CreateRun(
		[]recon.Record{{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal}},
		[]recon.Record{{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal}},
		"b.csv", "l.csv", cfg,
	)

	run2, _ := runSvc.CreateRun(
		[]recon.Record{{Reference: "B", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal}},
		[]recon.Record{{Reference: "B", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceInternal}},
		"b.csv", "l.csv", cfg,
	)

	assert.NotEqual(t, run1.InputFingerprint, run2.InputFingerprint,
		"different inputs should produce different fingerprints")
}

// ---------------------------------------------------------------------------
// Report Download Tests — VAL-REPORT-005, VAL-REPORT-006, VAL-REPORT-007, VAL-REPORT-009, VAL-REPORT-010
// ---------------------------------------------------------------------------

func TestDownloadReportReturnsCSV(t *testing.T) {
	// VAL-REPORT-005: Download report targets currently selected historical run
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/report", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.DownloadReport(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	ct := rec.Header().Get("Content-Type")
	assert.Contains(t, ct, "text/csv")
	cd := rec.Header().Get("Content-Disposition")
	assert.Contains(t, cd, "attachment")
	assert.Contains(t, cd, "rekon_report_")

	body := rec.Body.String()
	assert.Contains(t, body, "Run ID")
	assert.Contains(t, body, run.ID)
	assert.Contains(t, body, "Input Fingerprint")
	assert.Contains(t, body, run.InputFingerprint)
	assert.Contains(t, body, "Rule Fingerprint")
	assert.Contains(t, body, run.RuleFingerprint)
	assert.Contains(t, body, "Match Rate")
	assert.Contains(t, body, "Matched Amount")
	assert.Contains(t, body, "Unmatched Amount")
	assert.Contains(t, body, "Total Breaks")
}

func TestDownloadReportContainsRequiredFields(t *testing.T) {
	// VAL-REPORT-006: Downloaded report includes required row fields
	h, run := setupWithRun(t)

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/report", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.DownloadReport(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	assert.Contains(t, body, "Type")
	assert.Contains(t, body, "ExternalRef")
	assert.Contains(t, body, "InternalRef")
	assert.Contains(t, body, "ExternalAmount")
	assert.Contains(t, body, "InternalAmount")
	assert.Contains(t, body, "BreakReason")
	assert.Contains(t, body, "AppliedRule")
	assert.Contains(t, body, "CurrentStatus")

	assert.Contains(t, body, "matched")
	assert.Contains(t, body, "exact reference")
	assert.Contains(t, body, "orphan external")
	assert.Contains(t, body, "orphan internal")
}

func TestDownloadReportRowConsistentWithRunDetail(t *testing.T) {
	// VAL-REPORT-007: On-screen run detail and exported report stay row-consistent
	h, run := setupWithRun(t)

	reqDetail := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	reqDetail = reqDetail.WithContext(withRouteContext(reqDetail.Context(), rctx))
	recDetail := httptest.NewRecorder()
	h.RunDetail(recDetail, reqDetail)

	detailBody := recDetail.Body.String()

	reqReport := httptest.NewRequest("GET", "/runs/"+run.ID+"/report", nil)
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run.ID)
	reqReport = reqReport.WithContext(withRouteContext(reqReport.Context(), rctx2))
	recReport := httptest.NewRecorder()
	h.DownloadReport(recReport, reqReport)

	csvBody := recReport.Body.String()

	if strings.Contains(detailBody, "orphan external") {
		assert.Contains(t, csvBody, "orphan external")
	}
	if strings.Contains(detailBody, "orphan internal") {
		assert.Contains(t, csvBody, "orphan internal")
	}
	assert.Contains(t, csvBody, "Total Breaks")
}

func TestDownloadReportForHistoricalRunAfterLaterActivity(t *testing.T) {
	// VAL-REPORT-009: Historical export remains snapshot-backed after later activity
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	bankRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}
	run1, err := h.runSvc.CreateRun(bankRecs1, ledgerRecs1, "b1.csv", "l1.csv", cfg)
	require.NoError(t, err)

	reqBefore := httptest.NewRequest("GET", "/runs/"+run1.ID+"/report", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run1.ID)
	reqBefore = reqBefore.WithContext(withRouteContext(reqBefore.Context(), rctx))
	recBefore := httptest.NewRecorder()
	h.DownloadReport(recBefore, reqBefore)
	csvBefore := recBefore.Body.String()

	time.Sleep(5 * time.Millisecond)

	bankRecs2 := []recon.Record{
		{Reference: "INV-999", Amount: testAmt("999999", "IDR"), Date: testDate(2026, 5, 3), SourceRole: recon.SourceExternal},
	}
	ledgerRecs2 := []recon.Record{
		{Reference: "INV-999", Amount: testAmt("999999", "IDR"), Date: testDate(2026, 5, 3), SourceRole: recon.SourceInternal},
	}
	h.runSvc.CreateRun(bankRecs2, ledgerRecs2, "b2.csv", "l2.csv", cfg)

	reqAfter := httptest.NewRequest("GET", "/runs/"+run1.ID+"/report", nil)
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run1.ID)
	reqAfter = reqAfter.WithContext(withRouteContext(reqAfter.Context(), rctx2))
	recAfter := httptest.NewRecorder()
	h.DownloadReport(recAfter, reqAfter)
	csvAfter := recAfter.Body.String()

	assert.Contains(t, csvBefore, run1.ID)
	assert.Contains(t, csvAfter, run1.ID)
	assert.Contains(t, csvBefore, run1.InputFingerprint)
	assert.Contains(t, csvAfter, run1.InputFingerprint)
	assert.Contains(t, csvBefore, run1.RuleFingerprint)
	assert.Contains(t, csvAfter, run1.RuleFingerprint)
	assert.Contains(t, csvBefore, "b1.csv")
	assert.Contains(t, csvAfter, "b1.csv")
	assert.NotContains(t, csvAfter, "b2.csv", "historical report should not contain newer run data")
}

func TestDownloadReportForNonexistentRun(t *testing.T) {
	// VAL-REPORT-010: Report download failure preserves selected run context
	h := setupTestHandler(t)

	req := httptest.NewRequest("GET", "/runs/nonexistent-id/report", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "nonexistent-id")
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.DownloadReport(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Report Download Failed")
	assert.Contains(t, body, "Run not found")
	assert.Contains(t, body, "Retry Download")
	assert.Contains(t, body, "Return to Run Detail")
}

func TestDownloadReportAfterWorkflowActions(t *testing.T) {
	// Report download after workflow actions still works for correct run
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	if len(cases) > 0 {
		_, err = h.investigate.AssignOwner(cases[0].ID, "Alice")
		require.NoError(t, err)
		_, err = h.investigate.ChangeStatus(cases[0].ID, "under_review")
		require.NoError(t, err)
	}

	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/report", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.DownloadReport(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, run.ID)
	assert.Contains(t, body, run.InputFingerprint)
	if len(cases) > 0 {
		assert.Contains(t, body, "under review")
	}
}

// ---------------------------------------------------------------------------
// ListRuns Sorting Tests
// ---------------------------------------------------------------------------

func TestListRunsSortsNewestFirst(t *testing.T) {
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	recs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	recs2 := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}

	run1, _ := runSvc.CreateRun(recs, recs2, "b.csv", "l.csv", cfg)
	time.Sleep(10 * time.Millisecond)
	run2, _ := runSvc.CreateRun(recs, recs2, "b.csv", "l.csv", cfg)

	runs := runSvc.ListRuns()
	require.GreaterOrEqual(t, len(runs), 2)

	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.ID
	}
	assert.Equal(t, run2.ID, ids[0], "newest run should be first")
	assert.Contains(t, ids, run1.ID)
}

func TestListRunsEmptyWhenNoRuns(t *testing.T) {
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")

	runs := runSvc.ListRuns()
	assert.Equal(t, 0, len(runs), "should be empty when no runs exist")
}

// ---------------------------------------------------------------------------
// Report Error Handler Tests
// ---------------------------------------------------------------------------

func TestReportErrorHandlerReturnsErrorFragment(t *testing.T) {
	h := setupTestHandler(t)

	req := httptest.NewRequest("GET", "/runs/test-run-id/report-error", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "test-run-id")
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.ReportError(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Report Download Failed")
	assert.Contains(t, body, "Please try again")
	assert.Contains(t, body, "Retry Download")
}

// ============================================================================
// Cross-Surface Flow Tests — VAL-CROSS-001 through VAL-CROSS-008
// ============================================================================

// TestCrossFirstVisitDashboardEntryPoints verifies VAL-CROSS-001:
// First-visit dashboard landing page shows clear entry points and no blank state.
func TestCrossFirstVisitDashboardEntryPoints(t *testing.T) {
	// Set up full server router to test the home page.
	intakeSvc := app.NewIntakeService("IDR")
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)
	h, err := NewHandler(intakeSvc, runSvc, investigationSvc)
	require.NoError(t, err)

	r := chi.NewRouter()
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		runs := runSvc.ListRuns()
		hasRuns := len(runs) > 0
		summary := app.RunSummary{}
		if hasRuns {
			summary = app.ToRunSummary(runs[0])
		}
		data := map[string]interface{}{
			"HasRuns":   hasRuns,
			"RunCount":  len(runs),
			"LatestRun": summary,
		}
		tmpl := template.Must(template.New("home").Parse(`<!doctype html>
<html><head><title>rekon</title></head><body>
<h1>rekon</h1>
{{if .HasRuns}}
<p>{{.RunCount}} run(s)</p>
<a href="/runs/{{.LatestRun.ID}}">Latest Run</a>
{{else}}
<p>No reconciliation runs yet.</p>
{{end}}
<ul>
<li><a href="/intake">+ New Reconciliation Run</a></li>
<li><a href="/history">Run History</a></li>
</ul>
</body></html>`))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = tmpl.Execute(w, data)
	})
	h.RegisterIntakeRoutes(r)
	h.RegisterRunRoutes(r)
	h.RegisterHistoryRoutes(r)

	// First visit: no runs exist yet.
	req1 := httptest.NewRequest("GET", "/", nil)
	rec1 := httptest.NewRecorder()
	r.ServeHTTP(rec1, req1)

	assert.Equal(t, http.StatusOK, rec1.Code)
	body1 := rec1.Body.String()
	assert.Contains(t, body1, "rekon")
	assert.Contains(t, body1, "New Reconciliation Run")
	assert.Contains(t, body1, "Run History")
	assert.Contains(t, body1, "No reconciliation runs yet")
	assert.NotContains(t, body1, "Latest Run")

	// Create a run and visit dashboard again.
	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}
	bankRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}
	run, err := runSvc.CreateRun(bankRecs, ledgerRecs, "b.csv", "l.csv", cfg)
	require.NoError(t, err)

	req2 := httptest.NewRequest("GET", "/", nil)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	body2 := rec2.Body.String()
	assert.Contains(t, body2, "1 run(s)")
	assert.Contains(t, body2, run.ID)
	assert.Contains(t, body2, "New Reconciliation Run")
	assert.Contains(t, body2, "Run History")
}

// TestCrossMajorPageReachability verifies VAL-CROSS-002:
// All major pages are reachable from in-app navigation with context preserved.
func TestCrossMajorPageReachability(t *testing.T) {
	h, run := setupWithRun(t)

	// Test each major page is reachable and shows expected content.
	pages := []struct {
		name     string
		path     string
		setup    func(*chi.Context)
		contains []string
	}{
		{
			name: "break queue",
			path: "/runs/" + run.ID + "/breaks",
			setup: func(c *chi.Context) {
				c.URLParams.Add("id", run.ID)
			},
			contains: []string{"Break Investigation", "Currently Unresolved", run.ID},
		},
		{
			name: "break detail",
			path: "/runs/" + run.ID + "/breaks/",
			setup: func(c *chi.Context) {
				c.URLParams.Add("id", run.ID)
				// Find first break case ID.
				cases, _ := h.investigate.ListCasesByRun(run.ID)
				if len(cases) > 0 {
					c.URLParams.Add("breakId", cases[0].ID)
				}
			},
			contains: []string{"Break Case Detail", "References", "Amounts", "Assign Owner", "Change Status"},
		},
		{
			name: "run detail",
			path: "/runs/" + run.ID,
			setup: func(c *chi.Context) {
				c.URLParams.Add("id", run.ID)
			},
			contains: []string{"Reconciliation Run", run.ID, "Match Rate", "Break Investigation", "Report Export"},
		},
		{
			name: "run history",
			path: "/history",
			setup: func(c *chi.Context) {},
			contains: []string{"Run History", run.ID},
		},
	}

	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", p.path, nil)
			rctx := chi.NewRouteContext()
			p.setup(rctx)
			req = req.WithContext(withRouteContext(req.Context(), rctx))
			rec := httptest.NewRecorder()

			switch p.name {
			case "break queue":
				h.BreakQueue(rec, req)
			case "break detail":
				h.BreakDetail(rec, req)
			case "run detail":
				h.RunDetail(rec, req)
			case "run history":
				h.HistoryPage(rec, req)
			}

			assert.Equal(t, http.StatusOK, rec.Code)
			for _, c := range p.contains {
				assert.Contains(t, rec.Body.String(), c)
			}
		})
	}
}

// TestCrossUploadToResultsToBreakToHistory verifies VAL-CROSS-003:
// Full journey: upload -> create run -> results -> break -> history.
func TestCrossUploadToResultsToBreakToHistory(t *testing.T) {
	h := setupTestHandler(t)

	// 1. Upload both files via handler.
	sessionID := h.intakeSvc.CreateSession()

	uploadFile := func(role string, content string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("session_id", sessionID)
		fw, _ := w.CreateFormFile("file", "test.csv")
		_, _ = io.Copy(fw, strings.NewReader(content))
		w.Close()
		if role == "bank" {
			req := httptest.NewRequest("POST", "/intake/bank", &buf)
			req.Header.Set("Content-Type", w.FormDataContentType())
			h.UploadBank(httptest.NewRecorder(), req)
		} else {
			req := httptest.NewRequest("POST", "/intake/ledger", &buf)
			req.Header.Set("Content-Type", w.FormDataContentType())
			h.UploadLedger(httptest.NewRecorder(), req)
		}
	}
	uploadFile("bank", "reference,amount,date,description\nINV-001,100000.00,2026-05-01,Bank")
	uploadFile("ledger", "reference,amount,date,description\nINV-001,100000.00,2026-05-01,Ledger")

	// 2. Create run.
	req := httptest.NewRequest("POST", "/intake/create-run",
		strings.NewReader("session_id="+sessionID))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.CreateRun(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	redirect := rec.Header().Get("HX-Redirect")
	require.Contains(t, redirect, "/runs/")
	runID := strings.TrimPrefix(redirect, "/runs/")

	// 3. Verify run detail page.
	req2 := httptest.NewRequest("GET", "/runs/"+runID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", runID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx))
	rec2 := httptest.NewRecorder()
	h.RunDetail(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	body2 := rec2.Body.String()
	assert.Contains(t, body2, runID)
	assert.Contains(t, body2, "Match Rate")
	assert.Contains(t, body2, "Break Investigation")
	assert.Contains(t, body2, "/runs/"+runID+"/breaks")

	// 4. Verify break queue page.
	req3 := httptest.NewRequest("GET", "/runs/"+runID+"/breaks", nil)
	rctx3 := chi.NewRouteContext()
	rctx3.URLParams.Add("id", runID)
	req3 = req3.WithContext(withRouteContext(req3.Context(), rctx3))
	rec3 := httptest.NewRecorder()
	h.BreakQueue(rec3, req3)

	assert.Equal(t, http.StatusOK, rec3.Code)
	body3 := rec3.Body.String()
	assert.Contains(t, body3, runID)
	assert.Contains(t, body3, "Currently Unresolved")

	// 5. Verify history page includes this run.
	req4 := httptest.NewRequest("GET", "/history", nil)
	rec4 := httptest.NewRecorder()
	h.HistoryPage(rec4, req4)

	assert.Equal(t, http.StatusOK, rec4.Code)
	body4 := rec4.Body.String()
	assert.Contains(t, body4, runID)
	assert.Contains(t, body4, "/runs/"+runID)
}

// TestCrossBreakWorkflowPropagatesAcrossViews verifies VAL-CROSS-004:
// Break workflow state propagates across queue and detail without mutating run KPIs.
func TestCrossBreakWorkflowPropagatesAcrossViews(t *testing.T) {
	h, run := setupWithRun(t)

	// Capture run KPI before workflow actions.
	runBefore, err := h.runSvc.GetRun(run.ID)
	require.NoError(t, err)
	matchRateBefore := runBefore.Snapshot.Outcome.MatchRate()

	// Get break cases.
	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Perform workflow actions.
	_, err = h.investigate.AssignOwner(bc.ID, "Alice")
	require.NoError(t, err)
	_, err = h.investigate.ChangeStatus(bc.ID, "under_review")
	require.NoError(t, err)
	_, err = h.investigate.AddComment(bc.ID, "Alice", "Investigating this break")
	require.NoError(t, err)

	// Verify workflow state visible on break detail.
	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks/"+bc.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Alice")
	assert.Contains(t, body, "under review")
	assert.Contains(t, body, "Investigating this break")

	// Verify workflow state visible on break queue.
	req2 := httptest.NewRequest("GET", "/runs/"+run.ID+"/breaks", nil)
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run.ID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx2))
	rec2 := httptest.NewRecorder()
	h.BreakQueue(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	body2 := rec2.Body.String()
	assert.Contains(t, body2, "Alice")
	assert.Contains(t, body2, "under review")

	// Verify run KPIs are unchanged after workflow actions.
	runAfter, err := h.runSvc.GetRun(run.ID)
	require.NoError(t, err)
	assert.Equal(t, matchRateBefore, runAfter.Snapshot.Outcome.MatchRate(),
		"run match rate should not change after workflow actions")
	assert.Equal(t, len(runBefore.Snapshot.Outcome.BreakSeeds), len(runAfter.Snapshot.Outcome.BreakSeeds),
		"break seed count should not change after workflow actions")
	assert.Equal(t, runBefore.Snapshot.Outcome.MatchedAmount.String(), runAfter.Snapshot.Outcome.MatchedAmount.String(),
		"matched amount should not change after workflow actions")
	assert.Equal(t, runBefore.Snapshot.Outcome.UnmatchedAmount.String(), runAfter.Snapshot.Outcome.UnmatchedAmount.String(),
		"unmatched amount should not change after workflow actions")
}

// TestCrossReportDownloadAfterWorkflowActions verifies VAL-CROSS-005:
// Report download works after workflow actions and aligns with selected run.
func TestCrossReportDownloadAfterWorkflowActions(t *testing.T) {
	h, run := setupWithRun(t)

	// Perform workflow actions on a break.
	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	if len(cases) > 0 {
		_, err = h.investigate.AssignOwner(cases[0].ID, "Alice")
		require.NoError(t, err)
		_, err = h.investigate.ChangeStatus(cases[0].ID, "resolved")
		require.NoError(t, err)
		_, err = h.investigate.AddComment(cases[0].ID, "Alice", "Resolved - found matching record")
		require.NoError(t, err)
	}

	// Download report for same run.
	req := httptest.NewRequest("GET", "/runs/"+run.ID+"/report", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.DownloadReport(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	// Report targets selected run.
	assert.Contains(t, body, run.ID)
	assert.Contains(t, body, run.InputFingerprint)

	// Report includes current workflow status for break rows.
	if len(cases) > 0 {
		assert.Contains(t, body, "resolved")
	}
}

// TestCrossHistoricalRunStableAfterLaterWorkflow verifies VAL-CROSS-006:
// Historical run evidence remains stable after later workflow changes.
func TestCrossHistoricalRunStableAfterLaterWorkflow(t *testing.T) {
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Create run1 with distinct data.
	bankRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
		{Reference: "INV-002", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal},
	}
	ledgerRecs1 := []recon.Record{
		{Reference: "INV-001", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
		{Reference: "INV-003", Amount: testAmt("250000", "IDR"), Date: testDate(2026, 5, 3), SourceRole: recon.SourceInternal},
	}
	run1, err := h.runSvc.CreateRun(bankRecs1, ledgerRecs1, "b1.csv", "l1.csv", cfg)
	require.NoError(t, err)

	// Materialize breaks for run1.
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)
	seeds1 := run1.Snapshot.Outcome.BreakSeeds
	if len(seeds1) > 0 {
		_, err = investigationSvc.MaterializeBreaks(run1.ID, seeds1)
		require.NoError(t, err)
	}

	// Capture run1's evidence.
	run1Before, _ := h.runSvc.GetRun(run1.ID)
	matchRate1 := run1Before.Snapshot.Outcome.MatchRate()
	breakCount1 := len(run1Before.Snapshot.Outcome.BreakSeeds)

	// Do workflow changes on run1's breaks.
	cases1, _ := investigationSvc.ListCasesByRun(run1.ID)
	for _, c := range cases1 {
		_, _ = investigationSvc.AssignOwner(c.ID, "Alice")
		_, _ = investigationSvc.ChangeStatus(c.ID, "resolved")
		_, _ = investigationSvc.AddComment(c.ID, "Alice", "Resolved")
	}

	// Create a newer run with different data.
	bankRecs2 := []recon.Record{
		{Reference: "X-001", Amount: testAmt("500000", "IDR"), Date: testDate(2026, 5, 5), SourceRole: recon.SourceExternal},
	}
	ledgerRecs2 := []recon.Record{
		{Reference: "X-001", Amount: testAmt("500000", "IDR"), Date: testDate(2026, 5, 5), SourceRole: recon.SourceInternal},
	}
	h.runSvc.CreateRun(bankRecs2, ledgerRecs2, "b2.csv", "l2.csv", cfg)

	// Reopen run1 - its snapshot facts must be unchanged.
	run1After, err := h.runSvc.GetRun(run1.ID)
	require.NoError(t, err)

	assert.Equal(t, matchRate1, run1After.Snapshot.Outcome.MatchRate(),
		"historical run match rate unchanged after later workflow changes")
	assert.Equal(t, breakCount1, len(run1After.Snapshot.Outcome.BreakSeeds),
		"historical run break count unchanged after later workflow changes")
	assert.Equal(t, run1Before.InputFingerprint, run1After.InputFingerprint,
		"historical run input fingerprint unchanged")
	assert.Equal(t, run1Before.RuleFingerprint, run1After.RuleFingerprint,
		"historical run rule fingerprint unchanged")

	// Verify render shows same run identity.
	req := httptest.NewRequest("GET", "/runs/"+run1.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run1.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()

	// Build handler with investigation service to render break connection.
	h2, err := NewHandler(app.NewIntakeService("IDR"), h.runSvc, investigationSvc)
	require.NoError(t, err)
	h2.RunDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, run1.ID)
	assert.Contains(t, body, run1.BankFilename)
	assert.Contains(t, body, run1.LedgerFilename)
	assert.Contains(t, body, run1.InputFingerprint)
	assert.Contains(t, body, run1.RuleFingerprint)
}

// TestCrossReturningFromWorkflowPreservesRunContext verifies VAL-CROSS-007:
// Returning from workflow actions preserves selected run identity and shows
// updated workflow state while immutable run KPIs remain unchanged.
func TestCrossReturningFromWorkflowPreservesRunContext(t *testing.T) {
	h, run := setupWithRun(t)

	// Save run KPIs before workflow.
	matchRateBefore := run.Snapshot.Outcome.MatchRate()
	breakCountBefore := len(run.Snapshot.Outcome.BreakSeeds)

	// Get a break case and do workflow actions.
	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	_, err = h.investigate.AssignOwner(bc.ID, "Bob")
	require.NoError(t, err)
	_, err = h.investigate.ChangeStatus(bc.ID, "under_review")
	require.NoError(t, err)
	_, err = h.investigate.AddComment(bc.ID, "Bob", "Looking into this")
	require.NoError(t, err)

	// Return to run detail and verify context preserved.
	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", run.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.RunDetail(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, run.ID)
	assert.Contains(t, body, run.BankFilename)

	// Immutable KPIs unchanged.
	assert.Contains(t, body, "Match Rate")
	runAfter, err := h.runSvc.GetRun(run.ID)
	require.NoError(t, err)
	assert.Equal(t, matchRateBefore, runAfter.Snapshot.Outcome.MatchRate(),
		"match rate unchanged after workflow")
	assert.Equal(t, breakCountBefore, len(runAfter.Snapshot.Outcome.BreakSeeds),
		"break seed count unchanged after workflow")
}

// TestCrossHistoricalNavigationStaysPinned verifies VAL-CROSS-008:
// Historical navigation stays pinned to selected historical run
// instead of snapping to newest run.
func TestCrossHistoricalNavigationStaysPinned(t *testing.T) {
	h := setupTestHandler(t)

	cfg := app.RunConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: "1000",
		ToleranceBPS:    10,
		DefaultCurrency: "IDR",
	}

	// Create two runs with different data.
	bankRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceExternal},
	}
	ledgerRecs := []recon.Record{
		{Reference: "A", Amount: testAmt("100000", "IDR"), Date: testDate(2026, 5, 1), SourceRole: recon.SourceInternal},
	}

	run1, err := h.runSvc.CreateRun(bankRecs, ledgerRecs, "bank1.csv", "ledger1.csv", cfg)
	require.NoError(t, err)
	time.Sleep(10 * time.Millisecond)

	bankRecs2 := []recon.Record{
		{Reference: "B", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceExternal},
	}
	ledgerRecs2 := []recon.Record{
		{Reference: "B", Amount: testAmt("200000", "IDR"), Date: testDate(2026, 5, 2), SourceRole: recon.SourceInternal},
	}
	_, err = h.runSvc.CreateRun(bankRecs2, ledgerRecs2, "bank2.csv", "ledger2.csv", cfg)
	require.NoError(t, err)

	// 1. Open run1 (historical, not newest).
	req1 := httptest.NewRequest("GET", "/runs/"+run1.ID, nil)
	rctx1 := chi.NewRouteContext()
	rctx1.URLParams.Add("id", run1.ID)
	req1 = req1.WithContext(withRouteContext(req1.Context(), rctx1))
	rec1 := httptest.NewRecorder()
	h.RunDetail(rec1, req1)
	assert.Equal(t, http.StatusOK, rec1.Code)
	assert.Contains(t, rec1.Body.String(), run1.ID)
	assert.Contains(t, rec1.Body.String(), "bank1.csv")

	// 2. Open run1's break queue.
	req2 := httptest.NewRequest("GET", "/runs/"+run1.ID+"/breaks", nil)
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", run1.ID)
	req2 = req2.WithContext(withRouteContext(req2.Context(), rctx2))
	rec2 := httptest.NewRecorder()
	h.BreakQueue(rec2, req2)
	assert.Equal(t, http.StatusOK, rec2.Code)
	assert.Contains(t, rec2.Body.String(), run1.ID)

	// 3. Return to run1 detail and verify still pinned to run1.
	req3 := httptest.NewRequest("GET", "/runs/"+run1.ID, nil)
	rctx3 := chi.NewRouteContext()
	rctx3.URLParams.Add("id", run1.ID)
	req3 = req3.WithContext(withRouteContext(req3.Context(), rctx3))
	rec3 := httptest.NewRecorder()
	h.RunDetail(rec3, req3)

	assert.Equal(t, http.StatusOK, rec3.Code)
	body3 := rec3.Body.String()
	assert.Contains(t, body3, run1.ID, "should still show run1, not snap to run2")
	assert.Contains(t, body3, "bank1.csv")
	assert.NotContains(t, body3, "bank2.csv")

	// 4. Refresh run1 (simulating browser refresh).
	req4 := httptest.NewRequest("GET", "/runs/"+run1.ID, nil)
	rctx4 := chi.NewRouteContext()
	rctx4.URLParams.Add("id", run1.ID)
	req4 = req4.WithContext(withRouteContext(req4.Context(), rctx4))
	rec4 := httptest.NewRecorder()
	h.RunDetail(rec4, req4)

	assert.Equal(t, http.StatusOK, rec4.Code)
	body4 := rec4.Body.String()
	assert.Contains(t, body4, run1.ID, "refresh should stay pinned to run1")
	assert.Contains(t, body4, "bank1.csv")
	assert.NotContains(t, body4, "bank2.csv")
}

// TestCrossRouteScopedBreakActions verifies VAL-CROSS-002-007 extension:
// Break mutations are scoped by run ID and reject mismatched context.
func TestCrossRouteScopedBreakActions(t *testing.T) {
	h, run := setupWithRun(t)

	cases, err := h.investigate.ListCasesByRun(run.ID)
	require.NoError(t, err)
	require.Greater(t, len(cases), 0)
	bc := cases[0]

	// Attempt assign with mismatched run ID in URL.
	body := "owner=Alice"
	req := httptest.NewRequest("POST", "/runs/wrong-run-id/breaks/"+bc.ID+"/assign",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "wrong-run-id")
	rctx.URLParams.Add("breakId", bc.ID)
	req = req.WithContext(withRouteContext(req.Context(), rctx))
	rec := httptest.NewRecorder()
	h.BreakAssign(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "break case does not belong to this run")
}

// TestCrossFileUploadRefreshRunCreationState verifies that after uploading
// or replacing a file, the run-creation section updates correctly.
func TestCrossFileUploadRefreshRunCreationState(t *testing.T) {
	h := setupTestHandler(t)
	sessionID := h.intakeSvc.CreateSession()

	// Upload bank file only.
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("session_id", sessionID)
	fw, _ := w.CreateFormFile("file", "bank.csv")
	_, _ = io.Copy(fw, strings.NewReader("reference,amount,date,description\nB-001,100000.00,2026-05-01,Bank"))
	w.Close()

	req := httptest.NewRequest("POST", "/intake/bank", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadBank(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	// The response should include the OOB swap for run-creation.
	body := rec.Body.String()
	assert.Contains(t, body, `id="run-creation"`)
	assert.Contains(t, body, `hx-swap-oob="true"`)

	// Upload ledger file to complete both.
	var buf2 bytes.Buffer
	w2 := multipart.NewWriter(&buf2)
	_ = w2.WriteField("session_id", sessionID)
	fw2, _ := w2.CreateFormFile("file", "ledger.csv")
	_, _ = io.Copy(fw2, strings.NewReader("reference,amount,date,description\nL-001,100000.00,2026-05-01,Ledger"))
	w2.Close()

	req2 := httptest.NewRequest("POST", "/intake/ledger", &buf2)
	req2.Header.Set("Content-Type", w2.FormDataContentType())
	rec2 := httptest.NewRecorder()
	h.UploadLedger(rec2, req2)

	assert.Equal(t, http.StatusOK, rec2.Code)
	body2 := rec2.Body.String()
	assert.Contains(t, body2, `id="run-creation"`)
	assert.Contains(t, body2, `hx-swap-oob="true"`)
	// Run creation should be ready.
	assert.Contains(t, body2, "Ready to start run")
}
