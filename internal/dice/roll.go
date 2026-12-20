package dice

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"strconv"
	"strings"
)

const ctxCheckMask = (1 << 12) - 1 // check ctx.Err() every 4,096 rolls

// Options configures limits and RNG source for Evaluate.
type Options struct {
	Limits Limits
	RNG    RNG
}

// Result stores the evaluated total and optional formatted breakdown.
type Result struct {
	Total         *big.Int
	Breakdown     string
	DetailOmitted bool
	TotalDice     int64
	Nat20Count    int64
	Nat1Count     int64
}

// FormatTotal returns the total formatted with thousands separators (e.g. "3,500,124").
func (r *Result) FormatTotal() string {
	if r == nil || r.Total == nil {
		return "0"
	}
	s := r.Total.String()
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	n := len(s)
	if n <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}

	var b strings.Builder
	b.Grow(n + n/3 + 1)
	if neg {
		b.WriteByte('-')
	}
	lead := n % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(s[:lead])
	for i := lead; i < n; i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// Evaluate parses, validates, and rolls expr within ctx and opts.
// Above limits.MaxDetailDice, rolls stream directly into the sum with O(1) memory.
func Evaluate(ctx context.Context, expr string, opts Options) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	limits := normalizeLimits(opts.Limits)
	parsed, err := Parse(expr, limits)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCanceled, err)
	}

	rng := opts.RNG
	if rng == nil {
		rng = DefaultRNG()
	}

	recordDetail := parsed.TotalDice <= limits.MaxDetailDice
	var builder strings.Builder
	if recordDetail {
		// Rough pre-size to reduce reallocations on typical rolls
		builder.Grow(int(parsed.TotalDice*3 + int64(len(parsed.Terms)*2)))
	}

	var fastSum int64
	var bigSum *big.Int
	var nat20, nat1 int64

	addInt64 := func(v int64, sign int8) {
		if bigSum != nil {
			delta := big.NewInt(v)
			if sign < 0 {
				bigSum.Sub(bigSum, delta)
			} else {
				bigSum.Add(bigSum, delta)
			}
			return
		}
		var delta int64
		if sign < 0 {
			if v == math.MinInt64 {
				bigSum = big.NewInt(fastSum)
				bigSum.Sub(bigSum, big.NewInt(v))
				return
			}
			delta = -v
		} else {
			delta = v
		}
		if (delta > 0 && fastSum > math.MaxInt64-delta) || (delta < 0 && fastSum < math.MinInt64-delta) {
			bigSum = big.NewInt(fastSum)
			bigSum.Add(bigSum, big.NewInt(delta))
			return
		}
		fastSum += delta
	}

	addBig := func(v *big.Int, sign int8) {
		if bigSum == nil {
			bigSum = big.NewInt(fastSum)
		}
		if sign < 0 {
			bigSum.Sub(bigSum, v)
		} else {
			bigSum.Add(bigSum, v)
		}
	}

	// Fast path: borrow a pooled *rand.Rand once for the entire expression evaluation
	// so large streaming rolls avoid sync.Pool Get/Put per die.
	var borrowed *rand.Rand
	pooled, isPooled := rng.(*pooledRNG)
	if isPooled {
		borrowed = pooled.borrow()
		defer pooled.release(borrowed)
	}

	nextInt63n := func(sides int64) int64 {
		if borrowed != nil {
			return borrowed.Int63n(sides)
		}
		return rng.Int63n(sides)
	}
	nextBig := func(sides *big.Int) *big.Int {
		if borrowed != nil {
			return new(big.Int).Rand(borrowed, sides)
		}
		return rng.BigInt(sides)
	}

	var rolledCount int64
	oneBig := big.NewInt(1)
	var numBuf [24]byte

	for tIdx, term := range parsed.Terms {
		if recordDetail {
			if tIdx > 0 {
				if term.Sign < 0 {
					builder.WriteByte('-')
				} else {
					builder.WriteByte('+')
				}
			} else if term.Sign < 0 {
				builder.WriteByte('-')
			}
		}

		if !term.IsDice {
			if term.ConstBig != nil {
				addBig(term.ConstBig, term.Sign)
				if recordDetail {
					builder.WriteString(term.ConstBig.String())
				}
			} else {
				addInt64(term.ConstInt64, term.Sign)
				if recordDetail {
					builder.Write(strconv.AppendInt(numBuf[:0], term.ConstInt64, 10))
				}
			}
			continue
		}

		if recordDetail {
			builder.WriteByte('(')
		}

		if term.SidesBig != nil {
			for d := int64(0); d < term.Count; d++ {
				if (rolledCount & ctxCheckMask) == 0 {
					if err := ctx.Err(); err != nil {
						return nil, fmt.Errorf("%w: %v", ErrCanceled, err)
					}
				}
				rolledCount++
				v := nextBig(term.SidesBig)
				v.Add(v, oneBig)
				addBig(v, term.Sign)
				if recordDetail {
					if d > 0 {
						builder.WriteByte('+')
					}
					builder.WriteString(v.String())
				}
			}
		} else if term.SidesInt64 == 1 {
			// Deterministic d1 fast path
			if recordDetail {
				for d := int64(0); d < term.Count; d++ {
					if d > 0 {
						builder.WriteByte('+')
					}
					builder.WriteByte('1')
				}
			}
			addInt64(term.Count, term.Sign)
			rolledCount += term.Count
		} else {
			sides := term.SidesInt64
			isD20 := sides == 20
			if !recordDetail && bigSum == nil && (term.Count <= math.MaxInt64/sides) {
				// Hot streaming loop with no possible per-term overflow
				var termSum int64
				for d := int64(0); d < term.Count; d++ {
					if (rolledCount & ctxCheckMask) == 0 {
						if err := ctx.Err(); err != nil {
							return nil, fmt.Errorf("%w: %v", ErrCanceled, err)
						}
					}
					rolledCount++
					v := nextInt63n(sides) + 1
					termSum += v
					if isD20 {
						if v == 20 {
							nat20++
						} else if v == 1 {
							nat1++
						}
					}
				}
				addInt64(termSum, term.Sign)
			} else {
				for d := int64(0); d < term.Count; d++ {
					if (rolledCount & ctxCheckMask) == 0 {
						if err := ctx.Err(); err != nil {
							return nil, fmt.Errorf("%w: %v", ErrCanceled, err)
						}
					}
					rolledCount++
					v := nextInt63n(sides) + 1
					addInt64(v, term.Sign)
					if isD20 {
						if v == 20 {
							nat20++
						} else if v == 1 {
							nat1++
						}
					}
					if recordDetail {
						if d > 0 {
							builder.WriteByte('+')
						}
						builder.Write(strconv.AppendInt(numBuf[:0], v, 10))
					}
				}
			}
		}

		if recordDetail {
			builder.WriteByte(')')
		}
	}

	var total *big.Int
	if bigSum != nil {
		total = bigSum
	} else {
		total = big.NewInt(fastSum)
	}

	res := &Result{
		Total:         total,
		DetailOmitted: !recordDetail,
		TotalDice:     parsed.TotalDice,
		Nat20Count:    nat20,
		Nat1Count:     nat1,
	}
	if recordDetail {
		res.Breakdown = builder.String()
	}
	return res, nil
}
