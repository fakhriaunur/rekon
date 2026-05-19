// Package money provides financial value objects for the rekon system.
// All monetary amounts and currency operations live here.
package money

import (
	"fmt"
	"math/big"

	"github.com/shopspring/decimal"
)

// Amount represents a monetary value in a given currency.
// Uses decimal arithmetic to avoid floating-point errors.
type Amount struct {
	value    decimal.Decimal
	currency string
}

// NewAmount creates a Amount with the given decimal value and currency.
func NewAmount(value decimal.Decimal, currency string) Amount {
	return Amount{value: value, currency: currency}
}

// NewAmountFromInt64 creates an Amount from an int64 value and currency.
func NewAmountFromInt64(value int64, currency string) Amount {
	return Amount{value: decimal.NewFromInt(value), currency: currency}
}

// Value returns the decimal value.
func (a Amount) Value() decimal.Decimal { return a.value }

// Currency returns the currency code.
func (a Amount) Currency() string { return a.currency }

// Add returns a new Amount representing the sum.
func (a Amount) Add(b Amount) (Amount, error) {
	if a.currency != b.currency {
		return Amount{}, fmt.Errorf("currency mismatch: %s vs %s", a.currency, b.currency)
	}
	return Amount{value: a.value.Add(b.value), currency: a.currency}, nil
}

// Sub returns a new Amount representing the difference.
func (a Amount) Sub(b Amount) (Amount, error) {
	if a.currency != b.currency {
		return Amount{}, fmt.Errorf("currency mismatch: %s vs %s", a.currency, b.currency)
	}
	return Amount{value: a.value.Sub(b.value), currency: a.currency}, nil
}

// Abs returns a new Amount with absolute value.
func (a Amount) Abs() Amount {
	return Amount{value: a.value.Abs(), currency: a.currency}
}

// Cmp compares amounts. Returns -1, 0, or 1.
func (a Amount) Cmp(b Amount) (int, error) {
	if a.currency != b.currency {
		return 0, fmt.Errorf("currency mismatch: %s vs %s", a.currency, b.currency)
	}
	return a.value.Cmp(b.value), nil
}

// IsZero returns true if the value is zero.
func (a Amount) IsZero() bool {
	return a.value.IsZero()
}

// Sign returns -1, 0, or 1 for negative, zero, positive.
func (a Amount) Sign() int {
	return a.value.Sign()
}

// String implements fmt.Stringer.
func (a Amount) String() string {
	return fmt.Sprintf("%s %s", a.value.StringFixed(2), a.currency)
}

// MarshalText implements encoding.TextMarshaler.
func (a Amount) MarshalText() ([]byte, error) {
	return []byte(fmt.Sprintf("%s %s", a.value.StringFixed(2), a.currency)), nil
}

// Currency constants.
const (
	IDR = "IDR"
	XIDR = "XIDR"
)

// DecimalFromString creates a decimal from string.
func DecimalFromString(s string) (decimal.Decimal, error) {
	return decimal.NewFromString(s)
}

// RoundingMode is unused at this scaffold stage but reserved for later precision
// policies.
type RoundingMode int8

const (
	RoundHalfUp   RoundingMode = iota
	RoundHalfDown RoundingMode = iota
	RoundDown     RoundingMode = iota
	RoundUp       RoundingMode = iota
)

var _ fmt.Stringer = Amount{}

// bigIntAliases ensures math/big is importable here; unused in this scaffold.
var _ = big.NewInt
