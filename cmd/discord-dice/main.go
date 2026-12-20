package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/peterson-dnd/discord-dice/internal/bot"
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

func envInt64(key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		log.Printf("warning: ignoring invalid %s=%q", key, raw)
		return fallback
	}
	return v
}

func envDuration(key string, fallback time.Duration) time.Duration {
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
	log.Printf("warning: ignoring invalid %s=%q", key, raw)
	return fallback
}

func main() {
	token, err := loadToken()
	if err != nil {
		log.Fatalf("failed to load Discord token (set DISCORD_TOKEN or create .discord_token): %v", err)
	}

	cfg := bot.DefaultConfig(token)
	if p := strings.TrimSpace(os.Getenv("ROLL_PREFIX")); p != "" {
		cfg.Prefix = p
	}
	cfg.GuildID = strings.TrimSpace(os.Getenv("DISCORD_GUILD_ID"))
	cfg.RollTTL = envDuration("ROLL_TTL", cfg.RollTTL)
	cfg.RollTimeout = envDuration("ROLL_TIMEOUT", cfg.RollTimeout)
	cfg.MaxConcurrent = int(envInt64("MAX_CONCURRENT", int64(cfg.MaxConcurrent)))
	cfg.Limits.MaxDice = envInt64("MAX_DICE", cfg.Limits.MaxDice)
	cfg.Limits.MaxTerms = int(envInt64("MAX_TERMS", int64(cfg.Limits.MaxTerms)))

	b, err := bot.New(cfg)
	if err != nil {
		log.Fatalf("failed to initialize bot: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("starting discord-dice (prefix=%q max_dice=%d max_terms=%d max_concurrent=%d ttl=%s)",
		cfg.Prefix, cfg.Limits.MaxDice, cfg.Limits.MaxTerms, cfg.MaxConcurrent, cfg.RollTTL)

	if err := b.Start(ctx); err != nil {
		log.Fatalf("bot exited with error: %v", err)
	}
}
