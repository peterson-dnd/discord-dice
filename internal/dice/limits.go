package dice

import "errors"

// Sentinel errors returned by Parse and Evaluate.
var (
	ErrEmptyExpression = errors.New("dice expression cannot be empty")
	ErrInvalidSyntax   = errors.New("invalid dice expression syntax")
	ErrInvalidDie      = errors.New("invalid die specification")
	ErrLimitExceeded   = errors.New("roll exceeds safety limits")
	ErrCanceled        = errors.New("roll canceled or timed out")
)

const (
	defaultMaxDice        int64 = 100_000
	defaultMaxTerms             = 500
	defaultMaxSidesDigits       = 1000
	defaultMaxDetailDice  int64 = 1_000
)

// Limits bounds parsing and execution before rolling any dice.
type Limits struct {
	MaxDice        int64
	MaxTerms       int
	MaxSidesDigits int
	MaxDetailDice  int64
}

// DefaultLimits returns production-safe defaults for a small host.
func DefaultLimits() Limits {
	return Limits{
		MaxDice:        defaultMaxDice,
		MaxTerms:       defaultMaxTerms,
		MaxSidesDigits: defaultMaxSidesDigits,
		MaxDetailDice:  defaultMaxDetailDice,
	}
}

func normalizeLimits(l Limits) Limits {
	if l.MaxDice <= 0 {
		l.MaxDice = defaultMaxDice
	}
	if l.MaxTerms <= 0 {
		l.MaxTerms = defaultMaxTerms
	}
	if l.MaxSidesDigits <= 0 {
		l.MaxSidesDigits = defaultMaxSidesDigits
	}
	if l.MaxDetailDice <= 0 {
		l.MaxDetailDice = defaultMaxDetailDice
	}
	return l
}
