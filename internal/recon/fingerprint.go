package recon

import (
	"crypto/sha256"
	"fmt"
	"sort"
)

// InputFingerprint is a deterministic hash of all accepted input records
// for a run. Stable for identical record sets.
type InputFingerprint string

// RuleFingerprint is a deterministic hash of the effective rule configuration
// used for a run.
type RuleFingerprint string

// inputRecord is a sortable representation of a record for fingerprinting.
type inputRecord struct {
	role      int
	sequence  int
	reference string
	amount    string
	date      string
	desc      string
}

// byInputOrder implements sort.Interface for []inputRecord.
type byInputOrder []inputRecord

func (s byInputOrder) Len() int           { return len(s) }
func (s byInputOrder) Less(i, j int) bool { return s[i].sequence < s[j].sequence }
func (s byInputOrder) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }

// ComputeInputFingerprint returns a deterministic fingerprint for a set of
// external and internal records.
func ComputeInputFingerprint(externals, internal []Record) InputFingerprint {
	entries := make([]inputRecord, 0, len(externals)+len(internal))

	for i := range externals {
		r := &externals[i]
		entries = append(entries, inputRecord{
			role:      int(r.SourceRole),
			sequence:  r.Identity.Sequence,
			reference: r.Reference,
			amount:    r.Amount.Value().String(),
			date:      r.Date.Format("2006-01-02"),
			desc:      r.Description,
		})
	}
	for i := range internal {
		r := &internal[i]
		entries = append(entries, inputRecord{
			role:      int(r.SourceRole),
			sequence:  r.Identity.Sequence,
			reference: r.Reference,
			amount:    r.Amount.Value().String(),
			date:      r.Date.Format("2006-01-02"),
			desc:      r.Description,
		})
	}

	// Sort by (role, sequence) for determinism.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].role != entries[j].role {
			return entries[i].role < entries[j].role
		}
		return entries[i].sequence < entries[j].sequence
	})

	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "%d|%s|%s|%s|%s\n", e.role, e.reference, e.amount, e.date, e.desc)
	}
	return InputFingerprint(fmt.Sprintf("%x", h.Sum(nil)))
}

// ComputeRuleFingerprint returns a deterministic fingerprint for a rule config.
func ComputeRuleFingerprint(cfg RuleConfig) RuleFingerprint {
	h := sha256.New()
	fmt.Fprintf(h, "exact=%t|window=%d|tol_amt=%s|tol_bps=%d|cur=%s",
		cfg.ExactRefEnabled,
		cfg.DateWindowDays,
		cfg.ToleranceAmount.Value().String(),
		cfg.ToleranceBPS,
		cfg.DefaultCurrency,
	)
	return RuleFingerprint(fmt.Sprintf("%x", h.Sum(nil)))
}
