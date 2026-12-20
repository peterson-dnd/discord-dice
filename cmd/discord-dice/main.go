package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/peterson-dnd/discord-dice/internal/bot"
	"github.com/peterson-dnd/discord-dice/internal/logging"
	"go.uber.org/zap"
)

func loadToken() (string, error) {
	if tok := strings.TrimSpace(os.Getenv("DISCORD_TOKEN")); tok != "" {
		return strings.TrimPrefix(tok, "Bot "), nil
	}
	data, err := os.ReadFile(".discord_token")
	if err != nil {
		return "", err
	}
	line := strings.SplitN(string(data), "\n", 2)[0]
	return strings.TrimPrefix(strings.TrimSpace(line), "Bot "), nil
}

func envInt64(logger *zap.Logger, key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		logger.Warn("ignoring invalid integer env var", zap.String("key", key), zap.String("value", raw))
		return fallback
	}
	return v
}

func envIntAllowZero(logger *zap.Logger, key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		logger.Warn("ignoring invalid integer env var", zap.String("key", key), zap.String("value", raw))
		return fallback
	}
	return v
}

func envBool(logger *zap.Logger, key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		logger.Warn("ignoring invalid bool env var", zap.String("key", key), zap.String("value", raw))
		return fallback
	}
	return v
}

func envDuration(logger *zap.Logger, key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
		return d
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	logger.Warn("ignoring invalid duration env var", zap.String("key", key), zap.String("value", raw))
	return fallback
}

func loadLogConfig() logging.Config {
	cfg := logging.DefaultConfig()
	if v := strings.TrimSpace(os.Getenv("LOG_LEVEL")); v != "" {
		cfg.Level = v
	}
	if v := strings.TrimSpace(os.Getenv("LOG_FORMAT")); v != "" {
		cfg.StdoutFormat = v
	}
	if v, ok := os.LookupEnv("LOG_FILE"); ok {
		cfg.FilePath = strings.TrimSpace(v)
	}
	if raw := strings.TrimSpace(os.Getenv("LOG_MAX_SIZE_MB")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			cfg.MaxSizeMB = v
		}
	}
	if raw := strings.TrimSpace(os.Getenv("LOG_MAX_BACKUPS")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			cfg.MaxBackups = v
		}
	}
	if raw := strings.TrimSpace(os.Getenv("LOG_MAX_AGE_DAYS")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			cfg.MaxAgeDays = v
		}
	}
	if raw := strings.TrimSpace(os.Getenv("LOG_COMPRESS")); raw != "" {
		if v, err := strconv.ParseBool(raw); err == nil {
			cfg.Compress = v
		}
	}
	return cfg
}

func main() {
	logCfg := loadLogConfig()
	logger, cleanup, err := logging.New(logCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize logger: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		_ = cleanup()
	}()

	// Validate optional rotation env vars after logger is initialized
	_ = envIntAllowZero(logger, "LOG_MAX_BACKUPS", logCfg.MaxBackups)
	_ = envIntAllowZero(logger, "LOG_MAX_AGE_DAYS", logCfg.MaxAgeDays)
	_ = envBool(logger, "LOG_COMPRESS", logCfg.Compress)

	token, err := loadToken()
	if err != nil {
		logger.Error("failed to load Discord token (set DISCORD_TOKEN or create .discord_token)", zap.Error(err))
		_ = cleanup()
		os.Exit(1)
	}

	cfg := bot.DefaultConfig(token)
	cfg.Logger = logger
	if p := strings.TrimSpace(os.Getenv("ROLL_PREFIX")); p != "" {
		cfg.Prefix = p
	}
	cfg.GuildID = strings.TrimSpace(os.Getenv("DISCORD_GUILD_ID"))
	cfg.RollTTL = envDuration(logger, "ROLL_TTL", cfg.RollTTL)
	cfg.RollTimeout = envDuration(logger, "ROLL_TIMEOUT", cfg.RollTimeout)
	cfg.MaxConcurrent = int(envInt64(logger, "MAX_CONCURRENT", int64(cfg.MaxConcurrent)))
	cfg.Limits.MaxDice = envInt64(logger, "MAX_DICE", cfg.Limits.MaxDice)
	cfg.Limits.MaxTerms = int(envInt64(logger, "MAX_TERMS", int64(cfg.Limits.MaxTerms)))

	b, err := bot.New(cfg)
	if err != nil {
		logger.Error("failed to initialize bot", zap.Error(err))
		_ = cleanup()
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("starting discord-dice",
		zap.String("prefix", cfg.Prefix),
		zap.String("guild_id", cfg.GuildID),
		zap.Int64("max_dice", cfg.Limits.MaxDice),
		zap.Int("max_terms", cfg.Limits.MaxTerms),
		zap.Int("max_concurrent", cfg.MaxConcurrent),
		zap.Duration("roll_ttl", cfg.RollTTL),
		zap.Duration("roll_timeout", cfg.RollTimeout),
		zap.String("log_file", logCfg.FilePath),
		zap.String("log_format", logCfg.StdoutFormat),
	)

	if err := b.Start(ctx); err != nil {
		logger.Error("bot exited with error", zap.Error(err))
		_ = cleanup()
		os.Exit(1)
	}
	logger.Info("discord-dice stopped cleanly")
}
