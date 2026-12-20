package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

// Config controls structured OTel-aligned logging and file rotation.
type Config struct {
	ServiceName  string
	Level        string // debug, info, warn, error
	StdoutFormat string // json (default) or console
	FilePath     string // Path for rotated NDJSON logs; "" or "none" disables file sink
	MaxSizeMB    int
	MaxBackups   int
	MaxAgeDays   int
	Compress     bool
}

// DefaultConfig returns production defaults: OTel JSON to stdout and rotated file.
func DefaultConfig() Config {
	return Config{
		ServiceName:  "discord-dice",
		Level:        "info",
		StdoutFormat: "json",
		FilePath:     filepath.Join("logs", "discord-dice.log"),
		MaxSizeMB:    10,
		MaxBackups:   5,
		MaxAgeDays:   30,
		Compress:     true,
	}
}

// New builds an OpenTelemetry-aligned zap.Logger with optional rotating NDJSON file output.
// No XML configuration or formatting is used anywhere.
func New(cfg Config) (*zap.Logger, func() error, error) {
	if strings.TrimSpace(cfg.ServiceName) == "" {
		cfg.ServiceName = "discord-dice"
	}
	if strings.TrimSpace(cfg.Level) == "" {
		cfg.Level = "info"
	}
	level, err := zapcore.ParseLevel(strings.ToLower(strings.TrimSpace(cfg.Level)))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid log level %q: %w", cfg.Level, err)
	}

	stdoutFormat := strings.ToLower(strings.TrimSpace(cfg.StdoutFormat))
	if stdoutFormat == "" {
		stdoutFormat = "json"
	}
	if stdoutFormat != "json" && stdoutFormat != "console" {
		return nil, nil, fmt.Errorf("invalid log format %q (expected \"json\" or \"console\")", cfg.StdoutFormat)
	}

	otelEncCfg := zapcore.EncoderConfig{
		TimeKey:        "timestamp",
		LevelKey:       "severity_text",
		NameKey:        "logger.name",
		CallerKey:      "code.filepath",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "body",
		StacktraceKey:  "exception.stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeTime:     utcRFC3339NanoEncoder,
		EncodeDuration: zapcore.MillisDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	var stdoutEnc zapcore.Encoder
	if stdoutFormat == "console" {
		consoleCfg := otelEncCfg
		consoleCfg.EncodeLevel = zapcore.CapitalColorLevelEncoder
		stdoutEnc = zapcore.NewConsoleEncoder(consoleCfg)
	} else {
		stdoutEnc = zapcore.NewJSONEncoder(otelEncCfg)
	}

	cores := []zapcore.Core{
		zapcore.NewCore(stdoutEnc, zapcore.Lock(os.Stdout), level),
	}

	var rotator *lumberjack.Logger
	filePath := strings.TrimSpace(cfg.FilePath)
	if filePath != "" && !strings.EqualFold(filePath, "none") {
		if cfg.MaxSizeMB <= 0 {
			cfg.MaxSizeMB = 10
		}
		if cfg.MaxBackups < 0 {
			cfg.MaxBackups = 5
		}
		if cfg.MaxAgeDays < 0 {
			cfg.MaxAgeDays = 30
		}
		if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
			return nil, nil, fmt.Errorf("create log directory for %q: %w", filePath, err)
		}
		rotator = &lumberjack.Logger{
			Filename:   filePath,
			MaxSize:    cfg.MaxSizeMB,
			MaxBackups: cfg.MaxBackups,
			MaxAge:     cfg.MaxAgeDays,
			Compress:   cfg.Compress,
			LocalTime:  false,
		}
		fileEnc := zapcore.NewJSONEncoder(otelEncCfg)
		cores = append(cores, zapcore.NewCore(fileEnc, zapcore.AddSync(rotator), level))
	}

	core := zapcore.NewTee(cores...)
	logger := zap.New(core, zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel)).
		With(zap.String("service.name", cfg.ServiceName))

	cleanup := func() error {
		var firstErr error
		if err := logger.Sync(); err != nil && !isIgnorableSyncErr(err) {
			firstErr = err
		}
		if rotator != nil {
			if err := rotator.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}

	return logger, cleanup, nil
}

func utcRFC3339NanoEncoder(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
	enc.AppendString(t.UTC().Format(time.RFC3339Nano))
}

func isIgnorableSyncErr(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.EBADF)
}
