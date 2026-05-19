package recon

import (
	"testing"
	"time"

	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAmount is a helper to create amounts for tests.
func testAmount(val string, cur string) money.Amount {
	d, err := decimal.NewFromString(val)
	if err != nil {
		panic(err)
	}
	return money.NewAmount(d, cur)
}

// testDate is a helper to create dates for tests.
func testDate(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// makeRecord builds a Record with the given parameters.
func makeRecord(seq int, role SourceRole, ref string, amt money.Amount, date time.Time) Record {
	return Record{
		Identity:   RecordIdentity{RunID: "test-run", Sequence: seq},
		SourceRole: role,
		Reference:  ref,
		Amount:     amt,
		Date:       date,
	}
}

// defaultConfig returns a typical rule config for tests.
func defaultConfig() RuleConfig {
	return RuleConfig{
		ExactRefEnabled:  true,
		DateWindowDays:   3,
		ToleranceAmount:  testAmount("1000", "IDR"),
		ToleranceBPS:     10,
		DefaultCurrency:  "IDR",
	}
}

// ---------------------------------------------------------------------------
// Exact reference matching
// ---------------------------------------------------------------------------

func TestExactRefMatch(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(2, SourceExternal, "INV-002", testAmount("200000", "IDR"), testDate(2026, 5, 2)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(20, SourceInternal, "INV-002", testAmount("200000", "IDR"), testDate(2026, 5, 2)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 2, len(outcome.Matches), "should have 2 matches")
	assert.Equal(t, 0, len(outcome.BreakSeeds), "should have 0 breaks")
	assert.Equal(t, MatchExactRef, outcome.Matches[0].Rule)
	assert.Equal(t, MatchExactRef, outcome.Matches[1].Rule)
}

func TestExactRefMatchWithAmountDifferenceWithinTolerance(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: testAmount("500", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("100300", "IDR"), testDate(2026, 5, 1)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 1, len(outcome.Matches), "should match within tolerance")
	assert.Equal(t, 0, len(outcome.BreakSeeds), "should have 0 breaks")
	assert.Equal(t, MatchExactRef, outcome.Matches[0].Rule)
}

func TestExactRefMatchAmountMismatchBreak(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: testAmount("500", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("200000", "IDR"), testDate(2026, 5, 1)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 0, len(outcome.Matches), "should not match")
	require.Equal(t, 1, len(outcome.BreakSeeds), "should create 1 break")
	assert.Equal(t, BreakAmountMismatch, outcome.BreakSeeds[0].Type)
}

// ---------------------------------------------------------------------------
// Amount + date window matching
// ---------------------------------------------------------------------------

func TestAmountDateWindowMatch(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "", testAmount("100000", "IDR"), testDate(2026, 5, 2)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 1, len(outcome.Matches), "should match by amount+date window")
	assert.Equal(t, MatchAmountDateWindow, outcome.Matches[0].Rule)
}

func TestAmountDateWindowOutsideWindow(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: false,
		DateWindowDays:  3,
		ToleranceAmount: testAmount("0", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "", testAmount("100000", "IDR"), testDate(2026, 5, 10)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 0, len(outcome.Matches), "should not match outside date window")
	assert.Equal(t, 2, len(outcome.BreakSeeds), "both records become orphans")
}

func TestAmountDateWindowDifferentAmounts(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: false,
		DateWindowDays:  3,
		ToleranceAmount: testAmount("0", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "", testAmount("99999", "IDR"), testDate(2026, 5, 2)),
	}

	outcome := engine.Run(ext, intl)

	// Amounts differ, so no date-window match (equal amounts required).
	assert.Equal(t, 0, len(outcome.Matches))
}

// ---------------------------------------------------------------------------
// Tolerance matching
// ---------------------------------------------------------------------------

func TestToleranceMatch(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: false,
		DateWindowDays:  0,
		ToleranceAmount: testAmount("1000", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "EXT-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INT-001", testAmount("100500", "IDR"), testDate(2026, 5, 10)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 1, len(outcome.Matches), "tolerance match")
	assert.Equal(t, MatchTolerance, outcome.Matches[0].Rule)
}

func TestToleranceMatchByBPS(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: false,
		DateWindowDays:  0,
		ToleranceAmount: testAmount("0", "IDR"),
		ToleranceBPS:    50, // 0.5%
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "EXT-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INT-001", testAmount("100400", "IDR"), testDate(2026, 5, 10)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 1, len(outcome.Matches), "bps tolerance match")
	assert.Equal(t, MatchTolerance, outcome.Matches[0].Rule)
}

func TestToleranceMatchExceedsBoth(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: false,
		DateWindowDays:  0,
		ToleranceAmount: testAmount("100", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "EXT-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INT-001", testAmount("101000", "IDR"), testDate(2026, 5, 10)),
	}

	outcome := engine.Run(ext, intl)

	assert.Equal(t, 0, len(outcome.Matches), "exceeds tolerance")
	assert.Equal(t, 2, len(outcome.BreakSeeds), "both become orphans")
}

// ---------------------------------------------------------------------------
// Rule priority ordering
// ---------------------------------------------------------------------------

func TestRulePriorityExactRefBeatsDateWindow(t *testing.T) {
	// A record that could match by exact ref OR by amount+date window
	// should be matched by exact ref (higher priority).
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		// Same ref but intentionally different date (still exact-ref match).
		makeRecord(10, SourceInternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 10)),
	}

	outcome := engine.Run(ext, intl)

	require.Equal(t, 1, len(outcome.Matches))
	assert.Equal(t, MatchExactRef, outcome.Matches[0].Rule, "exact ref should take priority over date window")
}

func TestRulePriorityExactRefBeatsTolerance(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		// Different amounts but same ref => exact ref match (if within tolerance) or amount mismatch.
		makeRecord(10, SourceInternal, "INV-001", testAmount("100300", "IDR"), testDate(2026, 5, 10)),
	}

	outcome := engine.Run(ext, intl)

	require.Equal(t, 1, len(outcome.Matches))
	assert.Equal(t, MatchExactRef, outcome.Matches[0].Rule, "exact ref should take priority over tolerance")
}

func TestRulePriorityDateWindowBeatsTolerance(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: false,
		DateWindowDays:  3,
		ToleranceAmount: testAmount("5000", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "EXT-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INT-001", testAmount("100000", "IDR"), testDate(2026, 5, 2)),
	}

	outcome := engine.Run(ext, intl)

	require.Equal(t, 1, len(outcome.Matches))
	assert.Equal(t, MatchAmountDateWindow, outcome.Matches[0].Rule, "date window should take priority over tolerance")
}

// ---------------------------------------------------------------------------
// Break seed classification
// ---------------------------------------------------------------------------

func TestBreakOrphanExternal(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "EXT-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INT-001", testAmount("200000", "IDR"), testDate(2026, 5, 1)),
	}

	outcome := engine.Run(ext, intl)

	require.Equal(t, 2, len(outcome.BreakSeeds))
	// One orphan external, one orphan internal.
	orphanExt := false
	orphanInt := false
	for _, b := range outcome.BreakSeeds {
		if b.Type == BreakOrphanExternal {
			orphanExt = true
		}
		if b.Type == BreakOrphanInternal {
			orphanInt = true
		}
	}
	assert.True(t, orphanExt, "should have orphan external")
	assert.True(t, orphanInt, "should have orphan internal")
}

func TestBreakClassificationAmountMismatch(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: true,
		DateWindowDays:  3,
		ToleranceAmount: testAmount("500", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("150000", "IDR"), testDate(2026, 5, 1)),
	}

	outcome := engine.Run(ext, intl)

	require.Equal(t, 1, len(outcome.BreakSeeds))
	assert.Equal(t, BreakAmountMismatch, outcome.BreakSeeds[0].Type)
}

// ---------------------------------------------------------------------------
// One-record-one-outcome
// ---------------------------------------------------------------------------

func TestOneRecordOneOutcome(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(2, SourceExternal, "INV-002", testAmount("200000", "IDR"), testDate(2026, 5, 2)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(20, SourceInternal, "INV-002", testAmount("200000", "IDR"), testDate(2026, 5, 2)),
	}

	outcome := engine.Run(ext, intl)

	// All 4 records should be in exactly one outcome each.
	matchedIDs := make(map[RecordIdentity]bool)
	for _, m := range outcome.Matches {
		matchedIDs[m.ExternalID] = true
		matchedIDs[m.InternalID] = true
	}
	breakIDs := make(map[RecordIdentity]bool)
	for _, b := range outcome.BreakSeeds {
		if b.ExternalRecord != nil {
			breakIDs[b.ExternalRecord.Identity] = true
		}
		if b.InternalRecord != nil {
			breakIDs[b.InternalRecord.Identity] = true
		}
	}

	// No ID appears in both.
	for id := range matchedIDs {
		assert.False(t, breakIDs[id], "record %v appears in both matches and breaks", id)
	}
	for id := range breakIDs {
		assert.False(t, matchedIDs[id], "record %v appears in both breaks and matches", id)
	}

	// All IDs appear somewhere.
	allExtIDs := make(map[RecordIdentity]bool)
	for i := range ext {
		allExtIDs[ext[i].Identity] = true
	}
	allIntIDs := make(map[RecordIdentity]bool)
	for i := range intl {
		allIntIDs[intl[i].Identity] = true
	}

	for id := range allExtIDs {
		assert.True(t, matchedIDs[id] || breakIDs[id], "external record %v missing from all outcomes", id)
	}
	for id := range allIntIDs {
		assert.True(t, matchedIDs[id] || breakIDs[id], "internal record %v missing from all outcomes", id)
	}
}

// ---------------------------------------------------------------------------
// Determinism
// ---------------------------------------------------------------------------

func TestDeterministicOutput(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(2, SourceExternal, "INV-002", testAmount("200000", "IDR"), testDate(2026, 5, 2)),
		makeRecord(3, SourceExternal, "INV-003", testAmount("300000", "IDR"), testDate(2026, 5, 3)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(20, SourceInternal, "INV-003", testAmount("300000", "IDR"), testDate(2026, 5, 3)),
	}

	// Run multiple times.
	outcome1 := engine.Run(ext, intl)
	outcome2 := engine.Run(ext, intl)
	outcome3 := engine.Run(ext, intl)

	assertEqualOutcomes(t, outcome1, outcome2)
	assertEqualOutcomes(t, outcome2, outcome3)
}

func assertEqualOutcomes(t *testing.T, a, b RunOutcome) {
	t.Helper()

	assert.Equal(t, len(a.Matches), len(b.Matches), "match count differs")
	assert.Equal(t, len(a.BreakSeeds), len(b.BreakSeeds), "break seed count differs")
	assert.Equal(t, a.ExternalMatched, b.ExternalMatched, "external matched count differs")
	assert.Equal(t, a.InternalMatched, b.InternalMatched, "internal matched count differs")

	// Compare match details.
	for i := range a.Matches {
		if i < len(b.Matches) {
			assert.Equal(t, a.Matches[i].ExternalID, b.Matches[i].ExternalID)
			assert.Equal(t, a.Matches[i].InternalID, b.Matches[i].InternalID)
			assert.Equal(t, a.Matches[i].Rule, b.Matches[i].Rule)
		}
	}

	// Compare break seed types.
	for i := range a.BreakSeeds {
		if i < len(b.BreakSeeds) {
			assert.Equal(t, a.BreakSeeds[i].Type, b.BreakSeeds[i].Type)
		}
	}
}

// ---------------------------------------------------------------------------
// Edge cases
// ---------------------------------------------------------------------------

func TestEmptyInputs(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	outcome := engine.Run(nil, nil)

	assert.Equal(t, 0, len(outcome.Matches))
	assert.Equal(t, 0, len(outcome.BreakSeeds))
	assert.Equal(t, 0, outcome.ExternalAccepted)
	assert.Equal(t, 0, outcome.InternalAccepted)
	assert.Equal(t, float64(0), outcome.MatchRate())
}

func TestNoMatchingRecords(t *testing.T) {
	cfg := RuleConfig{
		ExactRefEnabled: true,
		DateWindowDays:  0,
		ToleranceAmount: testAmount("0", "IDR"),
		ToleranceBPS:    0,
		DefaultCurrency: "IDR",
	}
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "EXT-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INT-001", testAmount("99999", "IDR"), testDate(2026, 5, 1)),
	}

	outcome := engine.Run(ext, intl)

	// Different refs, zero tolerance = no matches, both become orphans.
	assert.Equal(t, 0, len(outcome.Matches))
	assert.Equal(t, 2, len(outcome.BreakSeeds))
}

func TestMatchRateCalculation(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(2, SourceExternal, "INV-002", testAmount("200000", "IDR"), testDate(2026, 5, 2)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(20, SourceInternal, "INV-003", testAmount("300000", "IDR"), testDate(2026, 5, 3)),
	}

	outcome := engine.Run(ext, intl)

	// 1 external matched, 1 internal matched out of 4 total = 2/4 = 0.5
	assert.Equal(t, 0.5, outcome.MatchRate())
}

func TestDuplicateRefsAreNotDoubleMatched(t *testing.T) {
	cfg := defaultConfig()
	engine := NewEngine(cfg)

	// Two externals with same ref, but only one internal with that ref.
	ext := []Record{
		makeRecord(1, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
		makeRecord(2, SourceExternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}
	intl := []Record{
		makeRecord(10, SourceInternal, "INV-001", testAmount("100000", "IDR"), testDate(2026, 5, 1)),
	}

	outcome := engine.Run(ext, intl)

	// Only one exact ref match should occur; the second external becomes orphan.
	assert.Equal(t, 1, len(outcome.Matches), "only one match")
	assert.Equal(t, 1, len(outcome.BreakSeeds), "one orphan external")
	assert.Equal(t, BreakOrphanExternal, outcome.BreakSeeds[0].Type)
}
