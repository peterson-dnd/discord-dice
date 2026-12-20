package dice

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func benchLimits() Limits {
	return Limits{
		MaxDice:        2_000_000,
		MaxTerms:       10_000,
		MaxSidesDigits: 1_500,
		MaxDetailDice:  1_000,
	}
}

func BenchmarkLargeNumbers(b *testing.B) {
	ctx := context.Background()
	limits := benchLimits()
	cases := []struct {
		name string
		expr string
	}{
		{"1d10", "1d10"},
		{"1d10e6", "1d1000000"},
		{"1d10e13", "1d10000000000000"},
		{"1d10e100", "1d1" + strings.Repeat("0", 100)},
		{"1d10e1000", "1d1" + strings.Repeat("0", 1000)},
		{"1d6+10e500", "1d6 + 1" + strings.Repeat("0", 500)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			opts := Options{Limits: limits}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Evaluate(ctx, tc.expr, opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkLargeDiceCounts(b *testing.B) {
	ctx := context.Background()
	limits := benchLimits()
	counts := []int{1, 10, 100, 1_000, 10_000, 50_000, 100_000, 250_000, 500_000, 1_000_000}
	for _, n := range counts {
		expr := fmt.Sprintf("%dd6", n)
		b.Run(expr, func(b *testing.B) {
			opts := Options{Limits: limits}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Evaluate(ctx, expr, opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkConcurrencyParallel(b *testing.B) {
	ctx := context.Background()
	opts := Options{Limits: benchLimits()}
	for _, expr := range []string{"4d6 + 2", "1000d20", "5000d6"} {
		b.Run(expr, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, err := Evaluate(ctx, expr, opts); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

func BenchmarkMultiTerm(b *testing.B) {
	ctx := context.Background()
	opts := Options{Limits: benchLimits()}
	for _, terms := range []int{10, 100, 500, 1_000, 2_500, 5_000} {
		parts := make([]string, terms)
		for i := range parts {
			parts[i] = "1d6"
		}
		expr := strings.Join(parts, " + ")
		b.Run(fmt.Sprintf("%dterms", terms), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Evaluate(ctx, expr, opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkGuardrailRejection(b *testing.B) {
	ctx := context.Background()
	opts := Options{Limits: DefaultLimits()}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Evaluate(ctx, "500000d20000001", opts); err == nil {
			b.Fatal("expected limit error")
		}
	}
}
