package ingest

import (
	"strings"
	"testing"

	"github.com/fakhriaunur/rekon/internal/recon"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testCurrency = "IDR"

// ---------------------------------------------------------------------------
// Happy path: valid CSV
// ---------------------------------------------------------------------------

func TestParseBankCSVValid(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,100000.00,2026-05-01,Payment from customer
INV-002,200000.00,2026-05-02,Another payment
INV-003,150000.00,2026-05-03,`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bank.csv", FileBank, testCurrency)

	assert.True(t, result.Valid, "should be valid")
	assert.Empty(t, result.Error)
	assert.Equal(t, "bank.csv", result.Filename)
	assert.Equal(t, FileBank, result.FileRole)
	assert.Equal(t, 3, result.TotalRows)
	assert.Equal(t, 3, result.AcceptedRows)
	assert.Equal(t, 0, result.RejectedRows)
	assert.Len(t, result.Records, 3)
	assert.Len(t, result.Rejections, 0)

	// Check first record.
	r0 := result.Records[0]
	assert.Equal(t, recon.SourceExternal, r0.SourceRole)
	assert.Equal(t, "INV-001", r0.Reference)
	assert.Equal(t, "100000.00", r0.Amount.Value().StringFixed(2))
	assert.Equal(t, "Payment from customer", r0.Description)
}

func TestParseLedgerCSVValid(t *testing.T) {
	csv := `reference,amount,date,description
TRX-001,100000.00,2026-05-01,Received payment
TRX-002,200000.00,2026-05-02,`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "ledger.csv", FileLedger, testCurrency)

	assert.True(t, result.Valid)
	assert.Empty(t, result.Error)
	assert.Equal(t, "ledger.csv", result.Filename)
	assert.Equal(t, FileLedger, result.FileRole)
	assert.Equal(t, 2, result.TotalRows)
	assert.Equal(t, 2, result.AcceptedRows)
	assert.Len(t, result.Records, 2)

	// Check source role is internal.
	r0 := result.Records[0]
	assert.Equal(t, recon.SourceInternal, r0.SourceRole)
	assert.Equal(t, "TRX-001", r0.Reference)
}

// ---------------------------------------------------------------------------
// Schema validation
// ---------------------------------------------------------------------------

func TestMissingRequiredColumns(t *testing.T) {
	csv := `reference,amount
INV-001,100000.00`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bad.csv", FileBank, testCurrency)

	assert.False(t, result.Valid, "should be invalid")
	assert.Contains(t, result.Error, "missing required columns")
	assert.Contains(t, result.Error, "date")
	assert.Empty(t, result.Records)
}

func TestEmptyCSV(t *testing.T) {
	csv := `reference,amount,date,description`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "empty.csv", FileBank, testCurrency)

	assert.True(t, result.Valid, "empty CSV with header is valid")
	assert.Equal(t, 0, result.TotalRows)
	assert.Equal(t, 0, result.AcceptedRows)
	assert.Equal(t, 0, result.RejectedRows)
	assert.Empty(t, result.Records)
}

func TestEmptyFile(t *testing.T) {
	r := strings.NewReader("")
	result := ParseCSV(r, "empty.csv", FileBank, testCurrency)

	assert.False(t, result.Valid)
	assert.Contains(t, result.Error, "cannot read CSV header")
}

// ---------------------------------------------------------------------------
// Row-level validation
// ---------------------------------------------------------------------------

func TestMissingReference(t *testing.T) {
	csv := "reference,amount,date,description\n,100000.00,2026-05-01,Missing ref\nINV-002,200000.00,2026-05-02,Ok"
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bad.csv", FileBank, testCurrency)

	assert.True(t, result.Valid, "file-level valid despite row rejections")
	assert.Equal(t, 2, result.TotalRows)
	assert.Equal(t, 1, result.AcceptedRows)
	assert.Equal(t, 1, result.RejectedRows)
	require.Len(t, result.Rejections, 1)
	assert.Equal(t, 1, result.Rejections[0].RowNumber) // first data row
	assert.Contains(t, result.Rejections[0].Reason, "reference is required")
}

func TestMissingAmount(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,,2026-05-01,Missing amount`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bad.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.TotalRows)
	assert.Equal(t, 0, result.AcceptedRows)
	assert.Equal(t, 1, result.RejectedRows)
	assert.Contains(t, result.Rejections[0].Reason, "amount is required")
}

func TestInvalidAmount(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,not-a-number,2026-05-01,Bad amount`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bad.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.TotalRows)
	assert.Equal(t, 0, result.AcceptedRows)
	assert.Equal(t, 1, result.RejectedRows)
	assert.Contains(t, result.Rejections[0].Reason, "invalid amount")
}

func TestMissingDate(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,100000.00,,Missing date`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bad.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.TotalRows)
	assert.Equal(t, 0, result.AcceptedRows)
	assert.Equal(t, 1, result.RejectedRows)
	assert.Contains(t, result.Rejections[0].Reason, "date is required")
}

func TestInvalidDate(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,100000.00,not-a-date,Bad date`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "bad.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.TotalRows)
	assert.Equal(t, 0, result.AcceptedRows)
	assert.Equal(t, 1, result.RejectedRows)
	assert.Contains(t, result.Rejections[0].Reason, "invalid date")
}

func TestMixedValidAndInvalidRows(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,100000.00,2026-05-01,Valid
INV-002,,2026-05-02,Missing amount
INV-003,300000.00,2026-05-03,Valid
,400000.00,2026-05-04,Missing ref`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "mixed.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 4, result.TotalRows)
	assert.Equal(t, 2, result.AcceptedRows)
	assert.Equal(t, 2, result.RejectedRows)
	assert.Len(t, result.Rejections, 2)
	// First rejection should be row 2 (INV-002, second data row)
	assert.Contains(t, result.Rejections[0].Reason, "amount is required")
	assert.Equal(t, 2, result.Rejections[0].RowNumber)
	// Second rejection should be row 4 (empty ref, fourth data row)
	assert.Contains(t, result.Rejections[1].Reason, "reference is required")
	assert.Equal(t, 4, result.Rejections[1].RowNumber)
}

// ---------------------------------------------------------------------------
// Edge cases
// ---------------------------------------------------------------------------

func TestEmptyRowsAreSkipped(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,100000.00,2026-05-01,Valid

INV-002,200000.00,2026-05-02,Valid`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "file.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 2, result.TotalRows)       // header excluded
	assert.Equal(t, 2, result.AcceptedRows)
	assert.Equal(t, 0, result.RejectedRows)
}

func TestIntegerAmountFormat(t *testing.T) {
	csv := `reference,amount,date,description
INV-001,100000,2026-05-01,Integer amount`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "file.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.AcceptedRows)
	assert.Equal(t, "100000", result.Records[0].Amount.Value().String())
}

func TestAlternateColumnOrder(t *testing.T) {
	csv := `date,reference,amount,description
2026-05-01,INV-001,100000.00,Reordered`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "reordered.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.AcceptedRows)
	assert.Equal(t, "INV-001", result.Records[0].Reference)
}

func TestExtraColumnsAreIgnored(t *testing.T) {
	csv := `reference,amount,date,description,extra
INV-001,100000.00,2026-05-01,Has extra,ignored`
	r := strings.NewReader(csv)
	result := ParseCSV(r, "extra.csv", FileBank, testCurrency)

	assert.True(t, result.Valid)
	assert.Equal(t, 1, result.AcceptedRows)
}

// ---------------------------------------------------------------------------
// FileRole labeling
// ---------------------------------------------------------------------------

func TestFileRoleLabels(t *testing.T) {
	assert.Equal(t, "bank", FileBank.String())
	assert.Equal(t, "ledger", FileLedger.String())
	assert.Equal(t, "Bank Statement CSV", FileBank.Label())
	assert.Equal(t, "Internal Ledger CSV", FileLedger.Label())
}
