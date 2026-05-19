package recon

import (
	"fmt"
	"sort"
	"time"

	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/shopspring/decimal"
)

// Match is a single matched pair produced by the reconciliation engine.
type Match struct {
	ExternalID  RecordIdentity
	InternalID  RecordIdentity
	ExternalRef string
	InternalRef string
	Rule        MatchRule
}

// RunOutcome is the deterministic result of running reconciliation on a
// set of external and internal records.
type RunOutcome struct {
	Matches    []Match
	BreakSeeds []BreakSeed

	ExternalAccepted int
	InternalAccepted int
	ExternalMatched  int
	InternalMatched  int
	MatchedAmount    money.Amount
	UnmatchedAmount  money.Amount
}

// MatchRate returns the match rate as a float between 0 and 1.
// Returns 0 if no accepted records exist.
func (o *RunOutcome) MatchRate() float64 {
	total := o.ExternalAccepted + o.InternalAccepted
	if total == 0 {
		return 0
	}
	matched := o.ExternalMatched + o.InternalMatched
	return float64(matched) / float64(total)
}

// Engine is the pure reconciliation engine.
// It is stateless and thread-safe; all configuration is provided at creation.
type Engine struct {
	cfg RuleConfig
}

// NewEngine creates a reconciliation engine with the given rule configuration.
func NewEngine(cfg RuleConfig) *Engine {
	return &Engine{cfg: cfg}
}

// Run executes the reconciliation passes and returns a deterministic outcome.
//
// Rule priority:
//  1. Exact reference: matching reference strings.
//  2. Amount + date window: matching amounts and dates within a window.
//  3. Tolerance: matching amounts within configured absolute + bps tolerance.
//
// Residual records are classified into break seeds.
func (e *Engine) Run(externals, internal []Record) RunOutcome {
	absTolerance := e.cfg.ToleranceAmount
	bps := e.cfg.ToleranceBPS

	// Pools of unmatched records (copies so inputs are never mutated).
	extPool := make([]Record, len(externals))
	copy(extPool, externals)
	intPool := make([]Record, len(internal))
	copy(intPool, internal)

	extUsed := make(map[RecordIdentity]bool, len(extPool))
	intUsed := make(map[RecordIdentity]bool, len(intPool))
	extMatchedSet := make(map[RecordIdentity]bool, len(extPool))
	intMatchedSet := make(map[RecordIdentity]bool, len(intPool))

	// Mark used as consumed.
	use := func(extIdx, intIdx int) {
		extUsed[extPool[extIdx].Identity] = true
		intUsed[intPool[intIdx].Identity] = true
	}

	var matches []Match
	var breaks []BreakSeed

	// -----------------------------------------------------------------------
	// PASS 1: Exact Reference
	// -----------------------------------------------------------------------
	if e.cfg.ExactRefEnabled {
		// Build index of internal records by reference (first match wins for determinism).
		extByRef := make(map[string]int)
		for i := range extPool {
			if ref := extPool[i].Reference; ref != "" {
				extByRef[ref] = i
			}
		}
		intByRef := make(map[string]int)
		for i := range intPool {
			if ref := intPool[i].Reference; ref != "" {
				intByRef[ref] = i
			}
		}

		// Process references deterministically: sort external refs.
		extRefs := make([]string, 0, len(extByRef))
		for ref := range extByRef {
			extRefs = append(extRefs, ref)
		}
		sort.Strings(extRefs)

		for _, ref := range extRefs {
			extIdx := extByRef[ref]
			intIdx, hasInternal := intByRef[ref]
			if !hasInternal {
				continue
			}

			// Skip if either already used.
			if extUsed[extPool[extIdx].Identity] || intUsed[intPool[intIdx].Identity] {
				continue
			}

			extRec := extPool[extIdx]
			intRec := intPool[intIdx]

			// Check if amounts are within tolerance.
			within := isWithinTolerance(extRec.Amount, intRec.Amount, absTolerance, bps)
			if within {
				matches = append(matches, Match{
					ExternalID:  extRec.Identity,
					InternalID:  intRec.Identity,
					ExternalRef: extRec.Reference,
					InternalRef: intRec.Reference,
					Rule:        MatchExactRef,
				})
				extMatchedSet[extRec.Identity] = true
				intMatchedSet[intRec.Identity] = true
				use(extIdx, intIdx)
			} else {
				// Same reference but amounts differ beyond tolerance → amount mismatch.
				extC := extRec
				intC := intRec
				breaks = append(breaks, BreakSeed{
					Type:           BreakAmountMismatch,
					ExternalRecord: &extC,
					InternalRecord: &intC,
					Reason:         fmt.Sprintf("exact reference %q but amounts differ: ext=%s int=%s", ref, extRec.Amount, intRec.Amount),
				})
				use(extIdx, intIdx) // mark consumed but not matched
			}
		}
	}

	// -----------------------------------------------------------------------
	// PASS 2: Amount + Date Window
	// -----------------------------------------------------------------------
	if e.cfg.DateWindowDays > 0 {
		// Collect remaining external records sorted by identity.
		remExt := make([]Record, 0, len(extPool))
		for i := range extPool {
			if !extUsed[extPool[i].Identity] {
				remExt = append(remExt, extPool[i])
			}
		}
		sort.Slice(remExt, func(i, j int) bool {
			return byIdentityLess(remExt[i].Identity, remExt[j].Identity)
		})

		for _, extRec := range remExt {
			if extUsed[extRec.Identity] {
				continue
			}

			// Find first (deterministic) internal record matching amount + date window.
			remInt := make([]Record, 0, len(intPool))
			for i := range intPool {
				if !intUsed[intPool[i].Identity] {
					remInt = append(remInt, intPool[i])
				}
			}
			sort.Slice(remInt, func(i, j int) bool {
				return byIdentityLess(remInt[i].Identity, remInt[j].Identity)
			})

			var matchedInt *Record
			for i := range remInt {
				if intUsed[remInt[i].Identity] {
					continue
				}
				if amountsEqual(extRec.Amount, remInt[i].Amount) && datesWithinWindow(extRec.Date, remInt[i].Date, e.cfg.DateWindowDays) {
					matchedInt = &remInt[i]
					break
				}
			}

			if matchedInt != nil {
				matches = append(matches, Match{
					ExternalID:  extRec.Identity,
					InternalID:  matchedInt.Identity,
					ExternalRef: extRec.Reference,
					InternalRef: matchedInt.Reference,
					Rule:        MatchAmountDateWindow,
				})
				extMatchedSet[extRec.Identity] = true
				intMatchedSet[matchedInt.Identity] = true
				extUsed[extRec.Identity] = true
				intUsed[matchedInt.Identity] = true
			}
		}
	}

	// -----------------------------------------------------------------------
	// PASS 3: Tolerance Matching
	// -----------------------------------------------------------------------
	if !absTolerance.IsZero() || bps > 0 {
		remExt := make([]Record, 0, len(extPool))
		for i := range extPool {
			if !extUsed[extPool[i].Identity] {
				remExt = append(remExt, extPool[i])
			}
		}
		sort.Slice(remExt, func(i, j int) bool {
			return byIdentityLess(remExt[i].Identity, remExt[j].Identity)
		})

		for _, extRec := range remExt {
			if extUsed[extRec.Identity] {
				continue
			}

			remInt := make([]Record, 0, len(intPool))
			for i := range intPool {
				if !intUsed[intPool[i].Identity] {
					remInt = append(remInt, intPool[i])
				}
			}
			sort.Slice(remInt, func(i, j int) bool {
				return byIdentityLess(remInt[i].Identity, remInt[j].Identity)
			})

			var matchedInt *Record
			for i := range remInt {
				if intUsed[remInt[i].Identity] {
					continue
				}
				if isWithinTolerance(extRec.Amount, remInt[i].Amount, absTolerance, bps) {
					matchedInt = &remInt[i]
					break
				}
			}

			if matchedInt != nil {
				matches = append(matches, Match{
					ExternalID:  extRec.Identity,
					InternalID:  matchedInt.Identity,
					ExternalRef: extRec.Reference,
					InternalRef: matchedInt.Reference,
					Rule:        MatchTolerance,
				})
				extMatchedSet[extRec.Identity] = true
				intMatchedSet[matchedInt.Identity] = true
				extUsed[extRec.Identity] = true
				intUsed[matchedInt.Identity] = true
			}
		}
	}

	// -----------------------------------------------------------------------
	// PASS 4: Residual Classification
	// -----------------------------------------------------------------------
	for i := range extPool {
		if !extUsed[extPool[i].Identity] {
			rec := extPool[i]
			breaks = append(breaks, BreakSeed{
				Type:           BreakOrphanExternal,
				ExternalRecord: &rec,
				Reason:         fmt.Sprintf("no matching internal record for external ref=%s amount=%s", rec.Reference, rec.Amount),
			})
		}
	}
	for i := range intPool {
		if !intUsed[intPool[i].Identity] {
			rec := intPool[i]
			breaks = append(breaks, BreakSeed{
				Type:           BreakOrphanInternal,
				InternalRecord: &rec,
				Reason:         fmt.Sprintf("no matching external record for internal ref=%s amount=%s", rec.Reference, rec.Amount),
			})
		}
	}

	// -----------------------------------------------------------------------
	// Compute summary metrics.
	// -----------------------------------------------------------------------
	extMatched := len(extMatchedSet)
	intMatched := len(intMatchedSet)

	// Matched amount: sum of all matched external amounts.
	zeroAmt := money.NewAmountFromInt64(0, e.cfg.DefaultCurrency)
	matchedAmt := zeroAmt
	unmatchedAmt := zeroAmt

	for id := range extMatchedSet {
		for i := range extPool {
			if extPool[i].Identity == id {
				matchedAmt, _ = matchedAmt.Add(extPool[i].Amount)
				break
			}
		}
	}

	// Unmatched amount: sum of amounts for all records not in a match outcome.
	for i := range extPool {
		if !extMatchedSet[extPool[i].Identity] {
			unmatchedAmt, _ = unmatchedAmt.Add(extPool[i].Amount)
		}
	}
	for i := range intPool {
		if !intMatchedSet[intPool[i].Identity] {
			unmatchedAmt, _ = unmatchedAmt.Add(intPool[i].Amount)
		}
	}

	return RunOutcome{
		Matches:           matches,
		BreakSeeds:        breaks,
		ExternalAccepted:  len(extPool),
		InternalAccepted:  len(intPool),
		ExternalMatched:   extMatched,
		InternalMatched:   intMatched,
		MatchedAmount:     matchedAmt,
		UnmatchedAmount:   unmatchedAmt,
	}
}

// RunSnapshot is the immutable record of a completed reconciliation run.
type RunSnapshot struct {
	RunID            string
	CompletedAt      time.Time
	InputFingerprint InputFingerprint
	RuleFingerprint  RuleFingerprint
	Outcome          RunOutcome
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// byIdentityLess orders RecordIdentity by (sequence, runID) for determinism.
func byIdentityLess(a, b RecordIdentity) bool {
	return a.Sequence < b.Sequence
}

// amountsEqual returns true if two amounts have the same numeric value.
func amountsEqual(a, b money.Amount) bool {
	cmp, err := a.Cmp(b)
	return err == nil && cmp == 0
}

// datesWithinWindow returns true if the difference in days between two dates
// is at most windowDays.
func datesWithinWindow(a, b time.Time, windowDays int) bool {
	diff := a.Sub(b)
	if diff < 0 {
		diff = -diff
	}
	return diff.Hours()/24 <= float64(windowDays)
}

// isWithinTolerance checks whether the absolute difference between two amounts
// is within the configured tolerance: either the absolute amount threshold or
// the basis-points threshold (whichever is larger).
func isWithinTolerance(a, b money.Amount, absTol money.Amount, bps int) bool {
	diff, err := a.Sub(b)
	if err != nil {
		return false
	}
	diff = diff.Abs()
	diffVal := diff.Value()

	// Check absolute tolerance.
	absTolVal := absTol.Value()
	if diffVal.Cmp(absTolVal) <= 0 {
		return true
	}

	// Check basis-points tolerance: apply bps to the larger amount.
	bpsTolAmt := bpsTolerance(a, b, bps)
	if diffVal.Cmp(bpsTolAmt.Value()) <= 0 {
		return true
	}

	return false
}

// bpsTolerance computes the amount-based tolerance from a basis-points value,
// applied to the larger of the two amounts.
func bpsTolerance(a, b money.Amount, bps int) money.Amount {
	// Use the maximum of the two amounts.
	cmp, _ := a.Cmp(b)
	var base money.Amount
	if cmp >= 0 {
		base = a
	} else {
		base = b
	}

	// tolerance = base × bps / 10000
	baseVal := base.Value()
	bpsDec := decimal.NewFromInt(int64(bps))
	tenK := decimal.NewFromInt(10000)
	tol := baseVal.Mul(bpsDec).Div(tenK)

	return money.NewAmount(tol, a.Currency())
}
