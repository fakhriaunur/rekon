package recon

import (
	"testing"
	"time"

	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/shopspring/decimal"
	"pgregory.net/rapid"
)

// rapid-generator helpers.

// genRecordSet generates paired external and internal record slices for property testing.
// n is the number of records to generate per side.
func genRecordSet(t *rapid.T, n int) (externals, internals []Record) {
	runID := rapid.StringMatching(`[a-z0-9]{8}`).Draw(t, "runID")
	hasExactRefs := rapid.Bool().Draw(t, "hasExactRefs")
	currency := rapid.SampledFrom([]string{"IDR", "XIDR"}).Draw(t, "currency")

	externals = make([]Record, n)
	internals = make([]Record, n)

	for i := 0; i < n; i++ {
		ref := rapid.StringMatching(`(INV|TRX|PAY)-[0-9]{4,6}`).Draw(t, "ref")
		amt := rapid.Int64Range(10000, 5_000_000).Draw(t, "amt")
		month := rapid.IntRange(1, 6).Draw(t, "month")
		day := rapid.IntRange(1, 28).Draw(t, "day")
		hasOffset := rapid.Bool().Draw(t, "hasOffset")

		date := time.Date(2026, time.Month(month), day, 0, 0, 0, 0, time.UTC)

		extAmt := decimal.NewFromInt(amt)
		intAmt := decimal.NewFromInt(amt)

		if hasOffset {
			offset := rapid.Int64Range(-5000, 5000).Draw(t, "offset")
			intAmt = intAmt.Add(decimal.NewFromInt(offset))
		}

		extRef := ref
		intRef := ref

		if !hasExactRefs {
			extRef = "EXT-" + ref
			intRef = "INT-" + ref
		}

		externals[i] = Record{
			Identity:   RecordIdentity{RunID: runID, Sequence: i},
			SourceRole: SourceExternal,
			Reference:  extRef,
			Amount:     money.NewAmount(extAmt, currency),
			Date:       date,
		}
		internals[i] = Record{
			Identity:   RecordIdentity{RunID: runID, Sequence: n + i},
			SourceRole: SourceInternal,
			Reference:  intRef,
			Amount:     money.NewAmount(intAmt, currency),
			Date:       date,
		}
	}

	return externals, internals
}

// genRuleConfig generates a random RuleConfig for property testing.
func genRuleConfig(t *rapid.T) RuleConfig {
	return RuleConfig{
		ExactRefEnabled: rapid.Bool().Draw(t, "exactRefEnabled"),
		DateWindowDays:  rapid.IntRange(0, 7).Draw(t, "dateWindowDays"),
		ToleranceAmount: money.NewAmount(
			decimal.NewFromInt(rapid.Int64Range(0, 5000).Draw(t, "tolAmt")),
			"IDR",
		),
		ToleranceBPS:    rapid.IntRange(0, 100).Draw(t, "tolBPS"),
		DefaultCurrency: rapid.SampledFrom([]string{"IDR", "XIDR"}).Draw(t, "defCur"),
	}
}

// genRecordCount returns a random number of records per side.
func genRecordCount(t *rapid.T) int {
	return rapid.IntRange(1, 12).Draw(t, "recordCount")
}

// ---------------------------------------------------------------------------
// Invariant: Deterministic outcomes
// ---------------------------------------------------------------------------

// TestRapidDeterministicOutcomes proves that identical inputs and rule
// configuration always produce identical outcomes.
func TestRapidDeterministicOutcomes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := genRecordCount(t)
		externals, internals := genRecordSet(t, n)
		cfg := genRuleConfig(t)
		engine := NewEngine(cfg)

		outcome1 := engine.Run(externals, internals)
		outcome2 := engine.Run(externals, internals)
		outcome3 := engine.Run(externals, internals)

		// All runs must produce identical match counts.
		if len(outcome1.Matches) != len(outcome2.Matches) ||
			len(outcome2.Matches) != len(outcome3.Matches) {
			t.Fatalf("match count varies: %d, %d, %d",
				len(outcome1.Matches), len(outcome2.Matches), len(outcome3.Matches))
		}

		// All runs must produce identical break counts.
		if len(outcome1.BreakSeeds) != len(outcome2.BreakSeeds) ||
			len(outcome2.BreakSeeds) != len(outcome3.BreakSeeds) {
			t.Fatalf("break seed count varies: %d, %d, %d",
				len(outcome1.BreakSeeds), len(outcome2.BreakSeeds), len(outcome3.BreakSeeds))
		}

		// Verify match details are identical.
		for i := range outcome1.Matches {
			m1 := outcome1.Matches[i]
			m2 := outcome2.Matches[i]
			if m1.ExternalID != m2.ExternalID || m1.InternalID != m2.InternalID || m1.Rule != m2.Rule {
				t.Fatalf("match %d differs between runs: %+v vs %+v", i, m1, m2)
			}
		}

		// Verify break details are identical.
		for i := range outcome1.BreakSeeds {
			b1 := outcome1.BreakSeeds[i]
			b2 := outcome2.BreakSeeds[i]
			if b1.Type != b2.Type {
				t.Fatalf("break seed %d type differs: %v vs %v", i, b1.Type, b2.Type)
			}
		}

		// Verify summary metrics.
		if outcome1.ExternalMatched != outcome2.ExternalMatched {
			t.Fatalf("ExternalMatched varies: %d vs %d", outcome1.ExternalMatched, outcome2.ExternalMatched)
		}
	})
}

// ---------------------------------------------------------------------------
// Invariant: No double match
// ---------------------------------------------------------------------------

// TestRapidNoDoubleMatch proves that no record is matched more than once.
func TestRapidNoDoubleMatch(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := genRecordCount(t)
		externals, internals := genRecordSet(t, n)
		cfg := genRuleConfig(t)
		engine := NewEngine(cfg)

		outcome := engine.Run(externals, internals)

		extMatched := make(map[RecordIdentity]int)
		intMatched := make(map[RecordIdentity]int)

		for _, m := range outcome.Matches {
			extMatched[m.ExternalID]++
			intMatched[m.InternalID]++
		}

		for id, count := range extMatched {
			if count > 1 {
				t.Fatalf("external record %v matched %d times", id, count)
			}
		}
		for id, count := range intMatched {
			if count > 1 {
				t.Fatalf("internal record %v matched %d times", id, count)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Invariant: One accepted record → one outcome
// ---------------------------------------------------------------------------

// TestRapidOneRecordOneOutcome proves that each accepted record appears in
// exactly one outcome bucket (match or break seed), never both, never zero.
func TestRapidOneRecordOneOutcome(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := genRecordCount(t)
		externals, internals := genRecordSet(t, n)
		cfg := genRuleConfig(t)
		engine := NewEngine(cfg)

		outcome := engine.Run(externals, internals)

		// Track which records ended up where.
		inMatch := make(map[RecordIdentity]bool)
		inBreak := make(map[RecordIdentity]bool)

		for _, m := range outcome.Matches {
			inMatch[m.ExternalID] = true
			inMatch[m.InternalID] = true
		}
		for _, b := range outcome.BreakSeeds {
			if b.ExternalRecord != nil {
				inBreak[b.ExternalRecord.Identity] = true
			}
			if b.InternalRecord != nil {
				inBreak[b.InternalRecord.Identity] = true
			}
		}

		// Check all external records.
		for _, rec := range externals {
			matched := inMatch[rec.Identity]
			broken := inBreak[rec.Identity]
			if matched && broken {
				t.Fatalf("external record %v appears in both matches and breaks", rec.Identity)
			}
			if !matched && !broken {
				t.Fatalf("external record %v appears in neither matches nor breaks", rec.Identity)
			}
		}

		// Check all internal records.
		for _, rec := range internals {
			matched := inMatch[rec.Identity]
			broken := inBreak[rec.Identity]
			if matched && broken {
				t.Fatalf("internal record %v appears in both matches and breaks", rec.Identity)
			}
			if !matched && !broken {
				t.Fatalf("internal record %v appears in neither matches nor breaks", rec.Identity)
			}
		}

		// Verify summary counts reconcile.
		extMatchedCount := 0
		for _, rec := range externals {
			if inMatch[rec.Identity] {
				extMatchedCount++
			}
		}
		intMatchedCount := 0
		for _, rec := range internals {
			if inMatch[rec.Identity] {
				intMatchedCount++
			}
		}
		if extMatchedCount != outcome.ExternalMatched {
			t.Fatalf("ExternalMatched count %d doesn't match reconstructed %d",
				outcome.ExternalMatched, extMatchedCount)
		}
		if intMatchedCount != outcome.InternalMatched {
			t.Fatalf("InternalMatched count %d doesn't match reconstructed %d",
				outcome.InternalMatched, intMatchedCount)
		}
	})
}

// ---------------------------------------------------------------------------
// Invariant: Break classification determinism
// ---------------------------------------------------------------------------

// TestRapidBreakClassification proves that break seeds classify stably
// into orphan external, orphan internal, or amount mismatch without
// cross-type flips across repeated runs.
func TestRapidBreakClassification(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := genRecordCount(t)
		externals, internals := genRecordSet(t, n)
		cfg := genRuleConfig(t)
		engine := NewEngine(cfg)

		outcome1 := engine.Run(externals, internals)
		outcome2 := engine.Run(externals, internals)

		// Break types must be identical across runs.
		if len(outcome1.BreakSeeds) != len(outcome2.BreakSeeds) {
			t.Fatalf("break count differs: %d vs %d", len(outcome1.BreakSeeds), len(outcome2.BreakSeeds))
		}
		for i := range outcome1.BreakSeeds {
			if outcome1.BreakSeeds[i].Type != outcome2.BreakSeeds[i].Type {
				t.Fatalf("break seed %d type differs: %v vs %v",
					i, outcome1.BreakSeeds[i].Type, outcome2.BreakSeeds[i].Type)
			}
		}

		// All break types must be valid.
		for _, b := range outcome1.BreakSeeds {
			switch b.Type {
			case BreakOrphanExternal, BreakOrphanInternal, BreakAmountMismatch:
				// valid
			default:
				t.Fatalf("invalid break type: %v", b.Type)
			}

			// Check invariant: orphan external requires ExternalRecord set.
			if b.Type == BreakOrphanExternal && b.ExternalRecord == nil {
				t.Fatal("orphan external without external record")
			}
			if b.Type == BreakOrphanInternal && b.InternalRecord == nil {
				t.Fatal("orphan internal without internal record")
			}
			if b.Type == BreakAmountMismatch && (b.ExternalRecord == nil || b.InternalRecord == nil) {
				t.Fatal("amount mismatch without both records")
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Invariant: Match rate bounds
// ---------------------------------------------------------------------------

// TestRapidMatchRateBounds proves match rate is always in [0, 1].
func TestRapidMatchRateBounds(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 10).Draw(t, "n")
		externals, internals := genRecordSet(t, n)
		cfg := genRuleConfig(t)
		engine := NewEngine(cfg)

		outcome := engine.Run(externals, internals)

		rate := outcome.MatchRate()
		if rate < 0 || rate > 1 {
			t.Fatalf("match rate %f outside [0,1]", rate)
		}

		// If no records, rate must be 0.
		if outcome.ExternalAccepted+outcome.InternalAccepted == 0 {
			if rate != 0 {
				t.Fatalf("match rate for empty input should be 0, got %f", rate)
			}
		}
	})
}

