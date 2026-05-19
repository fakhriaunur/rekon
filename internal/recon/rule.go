package recon

import "github.com/fakhriaunur/rekon/internal/money"

// MatchRule identifies which rule produced a match outcome.
type MatchRule int

const (
	MatchExactRef         MatchRule = iota // exact reference match
	MatchAmountDateWindow                  // amount + date window match
	MatchTolerance                         // tolerance match
)

// String returns a human-readable label for the match rule.
func (r MatchRule) String() string {
	switch r {
	case MatchExactRef:
		return "exact reference"
	case MatchAmountDateWindow:
		return "amount + date window"
	case MatchTolerance:
		return "tolerance"
	default:
		return "unknown"
	}
}

// RuleConfig configures matching behaviour for a source pair.
type RuleConfig struct {
	// ExactRefEnabled enables exact-reference matching pass.
	ExactRefEnabled bool

	// DateWindowDays is the maximum days difference allowed for
	// amount + date window matching.
	DateWindowDays int

	// ToleranceAmount is the absolute amount tolerance for matching.
	ToleranceAmount money.Amount

	// ToleranceBPS is the basis-points tolerance (1 bps = 0.01 %).
	ToleranceBPS int

	// DefaultCurrency is the expected currency for all amounts in this run.
	DefaultCurrency string
}
