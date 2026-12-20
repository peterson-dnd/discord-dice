package bot

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/peterson-dnd/discord-dice/internal/dice"
)

func TestParsePrefixCommand(t *testing.T) {
	cases := []struct {
		content  string
		prefix   string
		wantExpr string
		wantOK   bool
	}{
		{"!roll 1d20 + 7", "!", "1d20 + 7", true},
		{"!ROLL d6", "!", "d6", true},
		{"!roll", "!", "", true},
		{"!roller 1d6", "!", "", false},
		{"!other 1d6", "!", "", false},
		{"roll 1d6", "!", "", false},
		{"?roll 2d8", "?", "2d8", true},
	}
	for _, tc := range cases {
		expr, ok := ParsePrefixCommand(tc.content, tc.prefix)
		if ok != tc.wantOK || expr != tc.wantExpr {
			t.Errorf("ParsePrefixCommand(%q, %q) = (%q, %v), want (%q, %v)",
				tc.content, tc.prefix, expr, ok, tc.wantExpr, tc.wantOK)
		}
	}
}

func TestFormatMessageStrictDiscordLimit(t *testing.T) {
	// Normal roll combines both lines in one message
	normal := &dice.Result{
		Total:     big.NewInt(14),
		Breakdown: "(4+2)+8",
	}
	got := FormatMessage(normal)
	want := "`Roll: `(4+2)+8\n`Total:` 14"
	if got != want {
		t.Errorf("FormatMessage(normal) = %q, want %q", got, want)
	}

	// Boundary test: rollLine alone fits (1992 chars), but adding "\n" + "`Total:` 12345" exceeds 2000
	borderline := &dice.Result{
		Total:     big.NewInt(12345),
		Breakdown: strings.Repeat("1", 1992-len(RollPrefix)),
	}
	gotBorder := FormatMessage(borderline)
	if len(gotBorder) > DiscordMessageLimit {
		t.Errorf("borderline message exceeded 2000 chars: len=%d", len(gotBorder))
	}
	if !strings.HasPrefix(gotBorder, TooLargeMsg+"\n") {
		t.Errorf("expected fallback to TooLargeMsg on borderline roll, got prefix %q", gotBorder[:50])
	}

	// Regression check: Python crash windows (996d6, 781d20, 1500d6) stay strictly <= 2000 chars
	for _, expr := range []string{"996d6", "781d20", "1500d6"} {
		res, err := dice.Evaluate(context.Background(), expr, dice.Options{
			Limits: dice.Limits{MaxDice: 2000, MaxTerms: 100, MaxSidesDigits: 100, MaxDetailDice: 2000},
		})
		if err != nil {
			t.Fatalf("%s failed: %v", expr, err)
		}
		msg := FormatMessage(res)
		if len(msg) > DiscordMessageLimit {
			t.Errorf("%s message exceeded 2000 chars: len=%d", expr, len(msg))
		}
		if !strings.Contains(msg, "\n"+TotalPrefix) {
			t.Errorf("%s message missing total line: %q", expr, msg)
		}
	}

	// DetailOmitted streaming roll falls back cleanly
	streamed := &dice.Result{
		Total:         big.NewInt(3500124),
		DetailOmitted: true,
	}
	gotStreamed := FormatMessage(streamed)
	wantStreamed := TooLargeMsg + "\n`Total:` 3,500,124"
	if gotStreamed != wantStreamed {
		t.Errorf("FormatMessage(streamed) = %q, want %q", gotStreamed, wantStreamed)
	}

	// Huge 2500-digit total truncates safely under 2000 chars including TooLargeMsg line
	hugeTotal, _ := new(big.Int).SetString("1"+strings.Repeat("0", 2500), 10)
	gotHuge := FormatMessage(&dice.Result{Total: hugeTotal, DetailOmitted: true})
	if len(gotHuge) > DiscordMessageLimit {
		t.Errorf("huge message exceeded 2000 chars: len=%d", len(gotHuge))
	}
	if !strings.HasPrefix(gotHuge, TooLargeMsg+"\n"+TotalPrefix) {
		t.Errorf("unexpected huge message prefix: %q", gotHuge[:60])
	}
	if !strings.HasSuffix(gotHuge, truncatedSuffix) {
		t.Errorf("expected truncation suffix on huge total")
	}
}

func TestExecuteRollSemaphoreTimeout(t *testing.T) {
	b := &Bot{
		cfg: Config{
			RollTimeout:   25 * time.Millisecond,
			MaxConcurrent: 1,
			Limits:        dice.DefaultLimits(),
		},
		sem: make(chan struct{}, 1),
	}
	// Hold the single semaphore slot
	b.sem <- struct{}{}
	defer func() { <-b.sem }()

	_, err := b.executeRoll(context.Background(), "1d6")
	if !errors.Is(err, dice.ErrCanceled) {
		t.Errorf("expected ErrCanceled when semaphore full, got %v", err)
	}
}
