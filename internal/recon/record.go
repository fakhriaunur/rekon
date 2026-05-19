// Package recon is the pure reconciliation core for rekon.
//
// This package must remain free of I/O: no database calls, no HTTP handlers,
// no file reads, no CSV parsing. All inputs arrive as normalized typed records.
// All outputs are deterministic given identical inputs and rule configuration.
package recon

import (
	"time"

	"github.com/fakhriaunur/rekon/internal/money"
)

// SourceRole identifies which side of reconciliation a record belongs to.
type SourceRole int

const (
	SourceExternal SourceRole = iota // bank statement
	SourceInternal                   // internal ledger
)

// String returns a human-readable label for the source role.
func (r SourceRole) String() string {
	switch r {
	case SourceExternal:
		return "external"
	case SourceInternal:
		return "internal"
	default:
		return "unknown"
	}
}

// RecordIdentity is a stable run-scoped identity for a single record.
// It is assigned before core matching begins and remains with the record
// throughout snapshot, break seeds, and workflow overlays.
type RecordIdentity struct {
	RunID    string
	Sequence int
}

// String implements fmt.Stringer.
func (id RecordIdentity) String() string {
	return id.RunID + "/" + itoa(id.Sequence)
}

// Record is a single normalized transaction record ready for matching.
// All field values have been validated and typed during ingestion.
type Record struct {
	Identity    RecordIdentity
	SourceRole  SourceRole
	Reference   string
	Amount      money.Amount
	Date        time.Time
	Description string
}

// clone returns a shallow copy of the record.
func (r *Record) clone() Record {
	return Record{
		Identity:    r.Identity,
		SourceRole:  r.SourceRole,
		Reference:   r.Reference,
		Amount:      r.Amount,
		Date:        r.Date,
		Description: r.Description,
	}
}

// itoa is a small integer-to-string helper avoiding fmt import in this file.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
