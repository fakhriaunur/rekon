// Package ingest handles CSV intake and normalization for rekon.
//
// This is a shell package: it owns file parsing, schema validation, and
// rejection accounting. It does not contain reconciliation logic.
package ingest

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/fakhriaunur/rekon/internal/recon"
)

// FileRole identifies which source role a file represents.
type FileRole int

const (
	FileBank   FileRole = iota // bank statement CSV
	FileLedger                  // internal ledger CSV
)

// String returns a human-readable label for the file role.
func (r FileRole) String() string {
	switch r {
	case FileBank:
		return "bank"
	case FileLedger:
		return "ledger"
	default:
		return "unknown"
	}
}

// Label returns the display label for the file role.
func (r FileRole) Label() string {
	switch r {
	case FileBank:
		return "Bank Statement CSV"
	case FileLedger:
		return "Internal Ledger CSV"
	default:
		return "Unknown"
	}
}

// RowRejection captures why a single CSV row was rejected during ingestion.
type RowRejection struct {
	RowNumber int    `json:"row_number"`
	Reason    string `json:"reason"`
	RawData   string `json:"raw_data"`
}

// FileValidation holds the complete validation result for one uploaded file.
type FileValidation struct {
	Filename     string          `json:"filename"`
	FileRole     FileRole        `json:"file_role"`
	TotalRows    int             `json:"total_rows"`
	AcceptedRows int             `json:"accepted_rows"`
	RejectedRows int             `json:"rejected_rows"`
	Rejections   []RowRejection  `json:"rejections,omitempty"`
	Records      []recon.Record  `json:"-"`
	Valid        bool            `json:"valid"`
	Error        string          `json:"error,omitempty"`
}

// Required CSV column names.
const (
	colReference   = "reference"
	colAmount      = "amount"
	colDate        = "date"
	colDescription = "description"
)

// expectedColumns lists the columns that must be present in both bank and
// ledger CSVs. Description is optional but reference, amount, and date are
// required.
var expectedColumns = []string{colReference, colAmount, colDate}

// ParseCSV parses a CSV reader and produces typed records for the given
// file role. It returns a FileValidation with accepted records and any
// row-level rejections.
//
// Expected CSV format:
//
//	reference,amount,date,description
//	INV-001,100000.00,2026-05-01,Payment from customer
//
// Amount is in the configured currency. Date must be YYYY-MM-DD.
func ParseCSV(r io.Reader, filename string, role FileRole, currency string) FileValidation {
	validation := FileValidation{
		Filename: filename,
		FileRole: role,
	}

	reader := csv.NewReader(r)
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1 // allow variable number of fields

	// Read header row.
	headers, err := reader.Read()
	if err != nil {
		validation.Error = fmt.Sprintf("cannot read CSV header: %v", err)
		return validation
	}

	// Build column index map.
	colIndex := make(map[string]int)
	for i, h := range headers {
		colIndex[strings.ToLower(strings.TrimSpace(h))] = i
	}

	// Validate required columns.
	var missingCols []string
	for _, col := range expectedColumns {
		if _, ok := colIndex[col]; !ok {
			missingCols = append(missingCols, col)
		}
	}
	if len(missingCols) > 0 {
		validation.Error = fmt.Sprintf("missing required columns: %s", strings.Join(missingCols, ", "))
		return validation
	}

	idxRef := colIndex[colReference]
	idxAmt := colIndex[colAmount]
	idxDate := colIndex[colDate]
	idxDesc, hasDesc := colIndex[colDescription]

	// Determine source role.
	var sourceRole recon.SourceRole
	switch role {
	case FileBank:
		sourceRole = recon.SourceExternal
	case FileLedger:
		sourceRole = recon.SourceInternal
	}

	rowNum := 0 // data row counter (header not counted)
	records := make([]recon.Record, 0)

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		rowNum++ // count every data row attempt, even if it fails

		if err != nil {
			validation.Rejections = append(validation.Rejections, RowRejection{
				RowNumber: rowNum,
				Reason:    fmt.Sprintf("cannot read row: %v", err),
				RawData:   strings.Join(row, ","),
			})
			continue
		}

		// Skip empty rows.
		if allEmpty(row) {
			continue
		}

		// Extract and validate reference.
		ref := ""
		if idxRef < len(row) {
			ref = strings.TrimSpace(row[idxRef])
		}
		if ref == "" {
			validation.Rejections = append(validation.Rejections, RowRejection{
				RowNumber: rowNum,
				Reason:    "reference is required",
				RawData:   strings.Join(row, ","),
			})
			continue
		}

		// Extract and validate amount.
		amtStr := ""
		if idxAmt < len(row) {
			amtStr = strings.TrimSpace(row[idxAmt])
		}
		if amtStr == "" {
			validation.Rejections = append(validation.Rejections, RowRejection{
				RowNumber: rowNum,
				Reason:    "amount is required",
				RawData:   strings.Join(row, ","),
			})
			continue
		}

		// Parse amount - allow both integer and decimal formats.
		amtStr = strings.ReplaceAll(amtStr, ",", "")
		amountVal, err := money.DecimalFromString(amtStr)
		if err != nil {
			validation.Rejections = append(validation.Rejections, RowRejection{
				RowNumber: rowNum,
				Reason:    fmt.Sprintf("invalid amount: %s", amtStr),
				RawData:   strings.Join(row, ","),
			})
			continue
		}

		// Extract and validate date.
		dateStr := ""
		if idxDate < len(row) {
			dateStr = strings.TrimSpace(row[idxDate])
		}
		if dateStr == "" {
			validation.Rejections = append(validation.Rejections, RowRejection{
				RowNumber: rowNum,
				Reason:    "date is required",
				RawData:   strings.Join(row, ","),
			})
			continue
		}

		dateVal, err := parseDate(dateStr)
		if err != nil {
			validation.Rejections = append(validation.Rejections, RowRejection{
				RowNumber: rowNum,
				Reason:    fmt.Sprintf("invalid date: %s", dateStr),
				RawData:   strings.Join(row, ","),
			})
			continue
		}

		// Extract description (optional).
		desc := ""
		if hasDesc && idxDesc < len(row) {
			desc = strings.TrimSpace(row[idxDesc])
		}

		record := recon.Record{
			Identity: recon.RecordIdentity{
				Sequence: len(records),
			},
			SourceRole:  sourceRole,
			Reference:   ref,
			Amount:      money.NewAmount(amountVal, currency),
			Date:        dateVal,
			Description: desc,
		}
		records = append(records, record)
	}

	validation.Records = records
	validation.TotalRows = rowNum
	validation.AcceptedRows = len(records)
	validation.RejectedRows = len(validation.Rejections)
	validation.Valid = validation.Error == "" && validation.TotalRows >= 0

	return validation
}

// allEmpty returns true if all fields in a CSV row are empty.
func allEmpty(row []string) bool {
	for _, f := range row {
		if strings.TrimSpace(f) != "" {
			return false
		}
	}
	return true
}

// parseDate attempts to parse a date string in various formats.
func parseDate(s string) (time.Time, error) {
	formats := []string{
		"2006-01-02",
		"2006/01/02",
		"02-01-2006",
		"02/01/2006",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date format: %s", s)
}

// IntValue is a helper for parsing integer strings (used by tests).
var IntValue = strconv.Atoi
