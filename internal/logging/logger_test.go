package logging

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestOTelJSONLogFormatAndNoXML(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "logs", "discord-dice.log")
	cfg := DefaultConfig()
	cfg.Level = "debug"
	cfg.FilePath = logPath

	logger, cleanup, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	logger.Info("roll evaluated",
		zap.String("command", "!roll"),
		zap.Int64("total_dice", 4),
		zap.Float64("duration_ms", 0.12),
	)
	logger.Warn("roll failed", zap.String("expression", "1d0"))
	logger.Error("discord send error", zap.String("channel_id", "12345"))

	if err := cleanup(); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	content := string(raw)
	if strings.Contains(content, "<") || strings.Contains(content, ">") {
		t.Fatalf("unexpected XML-like angle brackets in log output: %s", content)
	}

	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 log lines, got %d: %s", len(lines), content)
	}

	wantLevels := []string{"INFO", "WARN", "ERROR"}
	for i, line := range lines {
		var entry map[string]interface{}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("line %d is not valid JSON: %v (%q)", i, err, line)
		}
		ts, ok := entry["timestamp"].(string)
		if !ok || !strings.HasSuffix(ts, "Z") {
			t.Errorf("line %d timestamp missing or not UTC Z: %v", i, entry["timestamp"])
		} else if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
			t.Errorf("line %d invalid RFC3339Nano timestamp %q: %v", i, ts, err)
		}
		if got := entry["severity_text"]; got != wantLevels[i] {
			t.Errorf("line %d severity_text=%v, want %s", i, got, wantLevels[i])
		}
		if entry["service.name"] != "discord-dice" {
			t.Errorf("line %d service.name=%v, want discord-dice", i, entry["service.name"])
		}
		if _, ok := entry["body"].(string); !ok {
			t.Errorf("line %d missing body field", i)
		}
		if _, ok := entry["code.filepath"].(string); !ok {
			t.Errorf("line %d missing code.filepath field", i)
		}
		if i == 0 {
			if entry["command"] != "!roll" || entry["total_dice"] != float64(4) {
				t.Errorf("line 0 missing structured fields: %v", entry)
			}
		}
	}
}

func TestDisableFileSinkAndConsoleMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.FilePath = "none"
	cfg.StdoutFormat = "console"

	logger, cleanup, err := New(cfg)
	if err != nil {
		t.Fatalf("New with console/none failed: %v", err)
	}
	logger.Info("console check")
	if err := cleanup(); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
}

func TestLogRotation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "bot.log")
	cfg := DefaultConfig()
	cfg.FilePath = logPath
	cfg.MaxSizeMB = 1
	cfg.MaxBackups = 2
	cfg.Compress = false

	logger, cleanup, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	payload := strings.Repeat("x", 1024)
	// Write ~1.3 MB to trigger at least one rotation
	for i := 0; i < 1300; i++ {
		logger.Info("rotation test", zap.String("payload", payload))
	}
	if err := cleanup(); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir failed: %v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("expected rotated backup file(s), found only %d file(s)", len(entries))
	}
}
