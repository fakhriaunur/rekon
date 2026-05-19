package recon

import "fmt"

// BreakType classifies a residual break seed.
type BreakType int

const (
	BreakOrphanExternal BreakType = iota // external record with no internal match
	BreakOrphanInternal                  // internal record with no external match
	BreakAmountMismatch                   // linked records with amount difference beyond tolerance
)

// String returns a human-readable label for the break type.
func (t BreakType) String() string {
	switch t {
	case BreakOrphanExternal:
		return "orphan external"
	case BreakOrphanInternal:
		return "orphan internal"
	case BreakAmountMismatch:
		return "amount mismatch"
	default:
		return "unknown"
	}
}

// ShortType returns a compact DB-safe type label for the break type.
func (t BreakType) ShortType() string {
	switch t {
	case BreakOrphanExternal:
		return "orphan_external"
	case BreakOrphanInternal:
		return "orphan_internal"
	case BreakAmountMismatch:
		return "amount_mismatch"
	default:
		return "unknown"
	}
}

// BreakSeed is one residual record or amount discrepancy produced by the engine.
// Each seed maps to exactly one outcome bucket in the snapshot.
type BreakSeed struct {
	Type           BreakType
	ExternalRecord *Record // non-nil for orphan external and amount mismatch
	InternalRecord *Record // non-nil for orphan internal and amount mismatch
	Reason         string
}

// SeedID returns a deterministic, run-unique identifier for this break seed.
// It is used to link workflow cases back to their originating seed.
func (b *BreakSeed) SeedID() string {
	switch b.Type {
	case BreakOrphanExternal:
		if b.ExternalRecord != nil {
			return fmt.Sprintf("ext-%d", b.ExternalRecord.Identity.Sequence)
		}
		return "ext-unknown"
	case BreakOrphanInternal:
		if b.InternalRecord != nil {
			return fmt.Sprintf("int-%d", b.InternalRecord.Identity.Sequence)
		}
		return "int-unknown"
	case BreakAmountMismatch:
		extSeq := "?"
		intSeq := "?"
		if b.ExternalRecord != nil {
			extSeq = fmt.Sprintf("%d", b.ExternalRecord.Identity.Sequence)
		}
		if b.InternalRecord != nil {
			intSeq = fmt.Sprintf("%d", b.InternalRecord.Identity.Sequence)
		}
		return fmt.Sprintf("mismatch-%s-%s", extSeq, intSeq)
	default:
		return "unknown"
	}
}

// externalRef returns the external reference string if available.
func (b *BreakSeed) externalRef() string {
	if b.ExternalRecord != nil {
		return b.ExternalRecord.Reference
	}
	return ""
}

// internalRef returns the internal reference string if available.
func (b *BreakSeed) internalRef() string {
	if b.InternalRecord != nil {
		return b.InternalRecord.Reference
	}
	return ""
}

// Summarise returns a one-line summary of the break seed.
func (b *BreakSeed) Summarise() string {
	switch b.Type {
	case BreakOrphanExternal:
		return fmt.Sprintf("orphan external: ref=%s amount=%s", b.externalRef(), b.ExternalRecord.Amount)
	case BreakOrphanInternal:
		return fmt.Sprintf("orphan internal: ref=%s amount=%s", b.internalRef(), b.InternalRecord.Amount)
	case BreakAmountMismatch:
		diff, err := b.ExternalRecord.Amount.Sub(b.InternalRecord.Amount)
		if err != nil {
			return fmt.Sprintf("amount mismatch: ext=%s int=%s", b.ExternalRecord.Amount, b.InternalRecord.Amount)
		}
		return fmt.Sprintf("amount mismatch: ext=%s int=%s diff=%s",
			b.ExternalRecord.Amount, b.InternalRecord.Amount, diff)
	default:
		return b.Reason
	}
}
