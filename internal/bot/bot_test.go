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

func TestFormatMessagesStrictDiscordLimit(t *testing.T) {
	// Normal roll
	normal := &dice.Result{
		Total:     big.NewInt(14),
		Breakdown: "(4+2)+8",
	}
	rollMsg, totalMsg := FormatMessages(normal)
	if rollMsg != "`Roll: `(4+2)+8" {
		t.Errorf("unexpected rollMsg: %q", rollMsg)
	}
	if totalMsg != "`Total:` 14" {
		t.Errorf("unexpected totalMsg: %q", totalMsg)
	}

	// Regression check: Python crash windows (996d6 and 781d20) must never exceed 2000 chars
	for _, expr := range []string{"996d6", "781d20", "1500d6"} {
		res, err := dice.Evaluate(context.Background(), expr, dice.Options{
			Limits: dice.Limits{MaxDice: 2000, MaxTerms: 100, MaxSidesDigits: 100, MaxDetailDice: 2000},
		})
		if err != nil {
			t.Fatalf("%s failed: %v", expr, err)
		}
		rMsg, tMsg := FormatMessages(res)
		if len(rMsg) > DiscordMessageLimit {
			t.Errorf("%s rollMsg exceeded 2000 chars: len=%d", expr, len(rMsg))
		}
		if len(tMsg) > DiscordMessageLimit {
			t.Errorf("%s totalMsg exceeded 2000 chars: len=%d", expr, len(tMsg))
		}
	}

	// DetailOmitted streaming roll falls back cleanly
	streamed := &dice.Result{
		Total:         big.NewInt(3500124),
		DetailOmitted: true,
	}
	rMsg, tMsg := FormatMessages(streamed)
	if rMsg != TooLargeMsg {
		t.Errorf("expected TooLargeMsg, got %q", rMsg)
	}
	if tMsg != "`Total:` 3,500,124" {
		t.Errorf("expected formatted total, got %q", tMsg)
	}

	// Huge 2500-digit total truncates safely under 2000 chars
	hugeTotal, _ := new(big.Int).SetString("1"+strings.Repeat("0", 2500), 10)
	_, tMsg = FormatMessages(&dice.Result{Total: hugeTotal, DetailOmitted: true})
	if len(tMsg) > DiscordMessageLimit {
		t.Errorf("huge totalMsg exceeded 2000 chars: len=%d", len(tMsg))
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
