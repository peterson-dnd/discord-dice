package dice

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// Term represents a single signed dice roll or integer modifier.
type Term struct {
	Sign       int8 // +1 or -1
	IsDice     bool
	Count      int64
	SidesInt64 int64
	SidesBig   *big.Int
	ConstInt64 int64
	ConstBig   *big.Int
}

// ParsedRoll holds validated terms and aggregate die count prior to rolling.
type ParsedRoll struct {
	Terms     []Term
	TotalDice int64
}

// Parse tokenizes and validates a dice expression before any rolls are allocated.
// Supports both spaced ("1d20 + 7 - 2d4") and compact ("1d20+7-2d4", "d20") syntax.
func Parse(expr string, limits Limits) (*ParsedRoll, error) {
	limits = normalizeLimits(limits)
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, ErrEmptyExpression
	}

	var terms []Term
	var totalDice int64

	i := 0
	n := len(trimmed)
	expectSign := false

	for i < n {
		// Skip whitespace
		for i < n && unicode.IsSpace(rune(trimmed[i])) {
			i++
		}
		if i >= n {
			break
		}

		var sign int8 = 1
		if expectSign {
			if trimmed[i] != '+' && trimmed[i] != '-' {
				return nil, fmt.Errorf("%w: expected '+' or '-' at position %d", ErrInvalidSyntax, i)
			}
			if trimmed[i] == '-' {
				sign = -1
			}
			i++
			for i < n && unicode.IsSpace(rune(trimmed[i])) {
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("%w: trailing operator", ErrInvalidSyntax)
			}
		} else if trimmed[i] == '+' || trimmed[i] == '-' {
			if trimmed[i] == '-' {
				sign = -1
			}
			i++
			for i < n && unicode.IsSpace(rune(trimmed[i])) {
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("%w: trailing operator", ErrInvalidSyntax)
			}
		}

		if len(terms)+1 > limits.MaxTerms {
			return nil, fmt.Errorf("%w: expression exceeds max terms (%d)", ErrLimitExceeded, limits.MaxTerms)
		}

		start := i
		for i < n && !unicode.IsSpace(rune(trimmed[i])) && trimmed[i] != '+' && trimmed[i] != '-' {
			i++
		}
		token := trimmed[start:i]
		if token == "" {
			return nil, fmt.Errorf("%w: unexpected character at position %d", ErrInvalidSyntax, start)
		}

		term, err := parseTerm(token, sign, limits)
		if err != nil {
			return nil, err
		}

		if term.IsDice {
			if term.Count > math.MaxInt64-totalDice {
				return nil, fmt.Errorf("%w: total dice count overflows int64", ErrLimitExceeded)
			}
			totalDice += term.Count
			if totalDice > limits.MaxDice {
				return nil, fmt.Errorf("%w: total dice %d exceeds limit %d", ErrLimitExceeded, totalDice, limits.MaxDice)
			}
		}

		terms = append(terms, term)
		expectSign = true
	}

	if len(terms) == 0 {
		return nil, ErrEmptyExpression
	}

	return &ParsedRoll{
		Terms:     terms,
		TotalDice: totalDice,
	}, nil
}

func parseTerm(token string, sign int8, limits Limits) (Term, error) {
	dIdx := -1
	for i := 0; i < len(token); i++ {
		if token[i] == 'd' || token[i] == 'D' {
			if dIdx != -1 {
				return Term{}, fmt.Errorf("%w: invalid die token %q", ErrInvalidDie, token)
			}
			dIdx = i
		}
	}
	if dIdx == -1 {
		if !isAllDigits(token) {
			return Term{}, fmt.Errorf("%w: invalid token %q", ErrInvalidSyntax, token)
		}
		if len(stripLeadingZeros(token)) > limits.MaxSidesDigits {
			return Term{}, fmt.Errorf("%w: constant exceeds max digits (%d)", ErrLimitExceeded, limits.MaxSidesDigits)
		}
		if v, err := strconv.ParseInt(token, 10, 64); err == nil {
			return Term{Sign: sign, IsDice: false, ConstInt64: v}, nil
		}
		bi, ok := new(big.Int).SetString(token, 10)
		if !ok {
			return Term{}, fmt.Errorf("%w: invalid integer %q", ErrInvalidSyntax, token)
		}
		return Term{Sign: sign, IsDice: false, ConstBig: bi}, nil
	}

	countStr := token[:dIdx]
	sidesStr := token[dIdx+1:]

	if sidesStr == "" || !isAllDigits(sidesStr) {
		return Term{}, fmt.Errorf("%w: invalid die sides in %q", ErrInvalidDie, token)
	}

	var count int64 = 1
	if countStr != "" {
		if !isAllDigits(countStr) {
			return Term{}, fmt.Errorf("%w: invalid die count in %q", ErrInvalidDie, token)
		}
		// Reject huge counts immediately before strconv overflow details
		trimmedCount := stripLeadingZeros(countStr)
		if len(trimmedCount) > 19 {
			return Term{}, fmt.Errorf("%w: die count exceeds limit %d", ErrLimitExceeded, limits.MaxDice)
		}
		parsedCount, err := strconv.ParseInt(countStr, 10, 64)
		if err != nil {
			return Term{}, fmt.Errorf("%w: die count exceeds limit %d", ErrLimitExceeded, limits.MaxDice)
		}
		if parsedCount < 1 {
			return Term{}, fmt.Errorf("%w: die count must be >= 1 in %q", ErrInvalidDie, token)
		}
		if parsedCount > limits.MaxDice {
			return Term{}, fmt.Errorf("%w: die count %d exceeds limit %d", ErrLimitExceeded, parsedCount, limits.MaxDice)
		}
		count = parsedCount
	}

	trimmedSides := stripLeadingZeros(sidesStr)
	if trimmedSides == "0" {
		return Term{}, fmt.Errorf("%w: die sides must be >= 1 in %q", ErrInvalidDie, token)
	}
	if len(trimmedSides) > limits.MaxSidesDigits {
		return Term{}, fmt.Errorf("%w: die sides exceeds max digits (%d)", ErrLimitExceeded, limits.MaxSidesDigits)
	}

	if sides, err := strconv.ParseInt(sidesStr, 10, 64); err == nil {
		return Term{
			Sign:       sign,
			IsDice:     true,
			Count:      count,
			SidesInt64: sides,
		}, nil
	}

	sidesBig, ok := new(big.Int).SetString(sidesStr, 10)
	if !ok || sidesBig.Sign() <= 0 {
		return Term{}, fmt.Errorf("%w: invalid die sides in %q", ErrInvalidDie, token)
	}
	return Term{
		Sign:     sign,
		IsDice:   true,
		Count:    count,
		SidesBig: sidesBig,
	}, nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func stripLeadingZeros(s string) string {
	i := 0
	for i < len(s)-1 && s[i] == '0' {
		i++
	}
	return s[i:]
}
