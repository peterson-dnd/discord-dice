package dice

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"sync"
	"testing"
)

type seqRNG struct {
	vals []int64
	idx  int
}

func (s *seqRNG) Int63n(n int64) int64 {
	v := s.vals[s.idx%len(s.vals)]
	s.idx++
	return v % n
}

func (s *seqRNG) BigInt(max *big.Int) *big.Int {
	v := s.vals[s.idx%len(s.vals)]
	s.idx++
	return new(big.Int).Mod(big.NewInt(v), max)
}

func TestEvaluateParityAndSyntax(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		expr      string
		wantTotal string
		wantBreak string
		rngVals   []int64
	}{
		{
			name:      "python test_roll_build parity",
			expr:      "20d1 + 8",
			wantTotal: "28",
			wantBreak: "(" + strings.Repeat("1+", 19) + "1)+8",
		},
		{
			name:      "omitted die count",
			expr:      "d1",
			wantTotal: "1",
			wantBreak: "(1)",
		},
		{
			name:      "deterministic breakdown",
			expr:      "2d6 + 8",
			wantTotal: "14",
			wantBreak: "(4+2)+8",
			rngVals:   []int64{3, 1},
		},
		{
			name:      "compact subtraction and negative total",
			expr:      "1d1-10",
			wantTotal: "-9",
			wantBreak: "(1)-10",
		},
		{
			name:      "leading negative modifier",
			expr:      "-5 + 2d1",
			wantTotal: "-3",
			wantBreak: "-5+(1+1)",
		},
		{
			name:      "uppercase D and compact multi-term",
			expr:      "2D1+3-1D1",
			wantTotal: "4",
			wantBreak: "(1+1)+3-(1)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var opts Options
			opts.Limits = DefaultLimits()
			if len(tc.rngVals) > 0 {
				opts.RNG = &seqRNG{vals: tc.rngVals}
			}
			res, err := Evaluate(ctx, tc.expr, opts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := res.Total.String(); got != tc.wantTotal {
				t.Errorf("total = %s, want %s", got, tc.wantTotal)
			}
			if got := res.Breakdown; got != tc.wantBreak {
				t.Errorf("breakdown = %q, want %q", got, tc.wantBreak)
			}
		})
	}
}

func TestNat20AndNat1Counts(t *testing.T) {
	res, err := Evaluate(context.Background(), "4d20", Options{
		Limits: DefaultLimits(),
		RNG:    &seqRNG{vals: []int64{19, 0, 19, 5}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Nat20Count != 2 || res.Nat1Count != 1 {
		t.Errorf("got nat20=%d nat1=%d, want 2 and 1", res.Nat20Count, res.Nat1Count)
	}
	if res.Total.Int64() != 47 {
		t.Errorf("got total=%s, want 47", res.Total.String())
	}
}

func TestLargeNumbersAndOverflowPromotion(t *testing.T) {
	ctx := context.Background()
	limits := Limits{MaxDice: 2_000, MaxTerms: 100, MaxSidesDigits: 1_500, MaxDetailDice: 1_000}

	// 1d10^1000
	bigSides := "1" + strings.Repeat("0", 1000)
	maxExpected, _ := new(big.Int).SetString(bigSides, 10)
	res, err := Evaluate(ctx, "1d"+bigSides, Options{Limits: limits})
	if err != nil {
		t.Fatalf("1d10^1000 failed: %v", err)
	}
	if res.Total.Cmp(big.NewInt(1)) < 0 || res.Total.Cmp(maxExpected) > 0 {
		t.Errorf("1d10^1000 out of bounds: %s", res.Total.String())
	}

	// 1d6 + 10^500
	const500 := "1" + strings.Repeat("0", 500)
	cBig, _ := new(big.Int).SetString(const500, 10)
	res, err = Evaluate(ctx, "1d6 + "+const500, Options{Limits: limits})
	if err != nil {
		t.Fatalf("1d6 + 10^500 failed: %v", err)
	}
	lo := new(big.Int).Add(cBig, big.NewInt(1))
	hi := new(big.Int).Add(cBig, big.NewInt(6))
	if res.Total.Cmp(lo) < 0 || res.Total.Cmp(hi) > 0 {
		t.Errorf("1d6 + 10^500 out of bounds")
	}

	// int64 overflow promotion with max int64 sides
	maxI64 := fmt.Sprintf("%d", int64(math.MaxInt64))
	res, err = Evaluate(ctx, "1000d"+maxI64, Options{
		Limits: limits,
		RNG:    &seqRNG{vals: []int64{math.MaxInt64 - 1}},
	})
	if err != nil {
		t.Fatalf("overflow promotion test failed: %v", err)
	}
	want := new(big.Int).Mul(big.NewInt(1000), big.NewInt(math.MaxInt64))
	if res.Total.Cmp(want) != 0 {
		t.Errorf("overflow sum = %s, want %s", res.Total.String(), want.String())
	}
}

func TestStreamingModeOmitsDetail(t *testing.T) {
	limits := DefaultLimits()
	res, err := Evaluate(context.Background(), "5000d6", Options{Limits: limits})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.DetailOmitted {
		t.Errorf("expected DetailOmitted=true for 5000d6")
	}
	if res.Breakdown != "" {
		t.Errorf("expected empty breakdown in streaming mode, got len=%d", len(res.Breakdown))
	}
	if res.Total.Int64() < 5000 || res.Total.Int64() > 30000 {
		t.Errorf("5000d6 total out of range: %s", res.Total.String())
	}
}

func TestErrorsAndGuardrails(t *testing.T) {
	limits := DefaultLimits()
	cases := []struct {
		expr    string
		wantErr error
	}{
		{"", ErrEmptyExpression},
		{"   ", ErrEmptyExpression},
		{"abc", ErrInvalidSyntax},
		{"1d6 +", ErrInvalidSyntax},
		{"1d6 ++ 2", ErrInvalidSyntax},
		{"1d0", ErrInvalidDie},
		{"0d6", ErrInvalidDie},
		{"1d2d3", ErrInvalidDie},
		{"1d", ErrInvalidDie},
		{"İ", ErrInvalidSyntax},
		{"İd6", ErrInvalidDie},
		{"500000d20000001", ErrLimitExceeded},
		{"1d" + strings.Repeat("9", 1001), ErrLimitExceeded},
		{strings.Repeat("1d6+", 501) + "1d6", ErrLimitExceeded},
	}

	for _, tc := range cases {
		_, err := Evaluate(context.Background(), tc.expr, Options{Limits: limits})
		if !errors.Is(err, tc.wantErr) {
			t.Errorf("expr=%q err=%v, want %v", tc.expr, err, tc.wantErr)
		}
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Evaluate(ctx, "1000000d6", Options{
		Limits: Limits{MaxDice: 2_000_000, MaxTerms: 100, MaxSidesDigits: 100, MaxDetailDice: 1_000},
	})
	if !errors.Is(err, ErrCanceled) {
		t.Errorf("expected ErrCanceled, got %v", err)
	}
}

func TestFormatTotal(t *testing.T) {
	cases := []struct {
		val  string
		want string
	}{
		{"0", "0"},
		{"999", "999"},
		{"1000", "1,000"},
		{"1234567890", "1,234,567,890"},
		{"-1234567", "-1,234,567"},
		{"-999", "-999"},
	}
	for _, tc := range cases {
		bi, _ := new(big.Int).SetString(tc.val, 10)
		r := &Result{Total: bi}
		if got := r.FormatTotal(); got != tc.want {
			t.Errorf("FormatTotal(%s) = %q, want %q", tc.val, got, tc.want)
		}
	}
}

func TestConcurrentSafety(t *testing.T) {
	var wg sync.WaitGroup
	limits := DefaultLimits()
	for g := 0; g < 50; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				res, err := Evaluate(context.Background(), "4d6 + 2", Options{Limits: limits})
				if err != nil {
					t.Errorf("concurrent roll failed: %v", err)
					return
				}
				if res.Total.Int64() < 6 || res.Total.Int64() > 26 {
					t.Errorf("unexpected total: %s", res.Total.String())
					return
				}
			}
		}()
	}
	wg.Wait()
}

func FuzzParseAndEvaluate(f *testing.F) {
	seeds := []string{
		"1d20",
		"4d6 + 2",
		"20d1+8",
		"1d8 - 2d4 + 3",
		"d100",
		"-5",
		"1d0",
		"0d6",
		"abc",
		"1d2d3",
		"++",
		"",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	limits := Limits{MaxDice: 200, MaxTerms: 20, MaxSidesDigits: 50, MaxDetailDice: 100}
	f.Fuzz(func(t *testing.T, expr string) {
		res, err := Evaluate(context.Background(), expr, Options{Limits: limits})
		if err != nil {
			return
		}
		if res.Total == nil {
			t.Fatalf("nil Total for %q", expr)
		}
		_ = res.FormatTotal()
	})
}
