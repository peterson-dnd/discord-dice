package bot

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/peterson-dnd/discord-dice/internal/dice"
	"go.uber.org/zap"
)

const (
	// DiscordMessageLimit is Discord's standard per-message character cap.
	DiscordMessageLimit = 2000
	// MaxLogFieldLen caps logged result fields (total, breakdown) to avoid bloating logs.
	MaxLogFieldLen  = 256
	RollPrefix      = "`Roll: `"
	TotalPrefix         = "`Total:` "
	TooLargeMsg         = "Roll: too large to output individual rolls"
	truncatedSuffix     = "... (truncated)"
)

// Config defines runtime settings for the Discord dice bot.
type Config struct {
	Token         string
	Prefix        string
	GuildID       string // Optional; when set, registers /roll instantly for that guild.
	RollTTL       time.Duration
	RollTimeout   time.Duration
	MaxConcurrent int
	Limits        dice.Limits
	Logger        *zap.Logger
}

// DefaultConfig returns sensible defaults matching the original Python bot.
func DefaultConfig(token string) Config {
	maxConc := runtime.NumCPU() * 2
	if maxConc < 4 {
		maxConc = 4
	}
	return Config{
		Token:         token,
		Prefix:        "!",
		RollTTL:       5 * time.Hour, // 18000s, matching main.py
		RollTimeout:   2 * time.Second,
		MaxConcurrent: maxConc,
		Limits:        dice.DefaultLimits(),
	}
}

// Bot wraps a discordgo session with bounded concurrent dice evaluation.
type Bot struct {
	cfg             Config
	log             *zap.Logger
	session         *discordgo.Session
	sem             chan struct{}
	rootCtx         context.Context
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	registeredCmdID string
}

// New constructs a Bot instance without connecting to Discord.
func New(cfg Config) (*Bot, error) {
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("discord token is required")
	}
	if cfg.Prefix == "" {
		cfg.Prefix = "!"
	}
	if cfg.RollTimeout <= 0 {
		cfg.RollTimeout = 2 * time.Second
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 4
	}
	logger := cfg.Logger
	if logger == nil {
		logger = zap.NewNop()
	}

	session, err := discordgo.New("Bot " + strings.TrimSpace(cfg.Token))
	if err != nil {
		return nil, fmt.Errorf("create discord session: %w", err)
	}
	session.Identify.Intents = discordgo.IntentsGuilds |
		discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentsMessageContent

	ctx, cancel := context.WithCancel(context.Background())
	b := &Bot{
		cfg:     cfg,
		log:     logger,
		session: session,
		sem:     make(chan struct{}, cfg.MaxConcurrent),
		rootCtx: ctx,
		cancel:  cancel,
	}
	session.AddHandler(b.handleReady)
	session.AddHandler(b.handleMessageCreate)
	session.AddHandler(b.handleInteractionCreate)
	return b, nil
}

// Start opens the Discord gateway connection and registers the /roll slash command.
func (b *Bot) Start(ctx context.Context) error {
	if err := b.session.Open(); err != nil {
		return fmt.Errorf("open discord session: %w", err)
	}
	cmd := &discordgo.ApplicationCommand{
		Name:        "roll",
		Description: "Roll dice using standard notation (e.g. 1d20 + 7)",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionString,
				Name:        "expression",
				Description: "Dice expression to roll (e.g. 4d6 + 2)",
				Required:    true,
			},
		},
	}
	created, err := b.session.ApplicationCommandCreate(b.session.State.User.ID, b.cfg.GuildID, cmd)
	if err != nil {
		b.log.Warn("failed to register /roll slash command",
			zap.String("guild_id", b.cfg.GuildID),
			zap.Error(err),
		)
	} else {
		b.registeredCmdID = created.ID
		b.log.Info("registered /roll slash command",
			zap.String("command_id", created.ID),
			zap.String("guild_id", b.cfg.GuildID),
		)
	}

	<-ctx.Done()
	return b.Close()
}

// Close cancels pending delete timers and shuts down the Discord session.
func (b *Bot) Close() error {
	b.cancel()
	err := b.session.Close()
	b.wg.Wait()
	return err
}

// ParsePrefixCommand parses "<prefix>roll <expr>" (case-insensitive command name).
func ParsePrefixCommand(content, prefix string) (string, bool) {
	if prefix == "" {
		prefix = "!"
	}
	if !strings.HasPrefix(content, prefix) {
		return "", false
	}
	rest := content[len(prefix):]
	if len(rest) < 4 || !strings.EqualFold(rest[:4], "roll") {
		return "", false
	}
	after := rest[4:]
	if after != "" && after[0] != ' ' && after[0] != '\t' && after[0] != '\n' {
		return "", false
	}
	return strings.TrimSpace(after), true
}

// FormatMessage formats both the Roll breakdown and Total into a single two-line
// Discord message while strictly enforcing Discord's 2,000-character limit.
func FormatMessage(res *dice.Result) string {
	totalLine := TotalPrefix + res.FormatTotal()
	maxTotalLen := DiscordMessageLimit - len(TooLargeMsg) - 1
	if len(totalLine) > maxTotalLen {
		keep := maxTotalLen - len(truncatedSuffix)
		if keep < len(TotalPrefix) {
			keep = len(TotalPrefix)
		}
		totalLine = totalLine[:keep] + truncatedSuffix
	}

	rollLine := TooLargeMsg
	if !res.DetailOmitted && len(RollPrefix)+len(res.Breakdown)+1+len(totalLine) <= DiscordMessageLimit {
		rollLine = RollPrefix + res.Breakdown
	}

	return rollLine + "\n" + totalLine
}

func (b *Bot) executeRoll(parentCtx context.Context, expr string) (*dice.Result, error) {
	ctx, cancel := context.WithTimeout(parentCtx, b.cfg.RollTimeout)
	defer cancel()

	select {
	case b.sem <- struct{}{}:
		defer func() { <-b.sem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: server busy, please retry", dice.ErrCanceled)
	}

	return dice.Evaluate(ctx, expr, dice.Options{Limits: b.cfg.Limits})
}

func (b *Bot) handleReady(_ *discordgo.Session, r *discordgo.Ready) {
	b.log.Info("connected to Discord gateway",
		zap.String("user", r.User.Username+"#"+r.User.Discriminator),
		zap.String("user_id", r.User.ID),
		zap.Int("guild_count", len(r.Guilds)),
	)
}

func resolveContextNames(s *discordgo.Session, guildID, channelID string) (guildName, channelName string) {
	if guildID == "" {
		return "DM", "DM"
	}
	if s == nil || s.State == nil {
		return "", ""
	}
	if g, err := s.State.Guild(guildID); err == nil && g != nil {
		guildName = g.Name
	}
	if ch, err := s.State.Channel(channelID); err == nil && ch != nil {
		channelName = ch.Name
	}
	return guildName, channelName
}

func safeResultLogFields(res *dice.Result) []zap.Field {
	if res == nil {
		return nil
	}
	fields := make([]zap.Field, 0, 2)
	totalStr := res.FormatTotal()
	if len(totalStr) <= MaxLogFieldLen {
		fields = append(fields, zap.String("total", totalStr))
	}
	if !res.DetailOmitted && res.Breakdown != "" && len(res.Breakdown) <= MaxLogFieldLen {
		fields = append(fields, zap.String("breakdown", res.Breakdown))
	}
	return fields
}

func (b *Bot) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
	if m.Author == nil || m.Author.Bot {
		return
	}
	expr, ok := ParsePrefixCommand(m.Content, b.cfg.Prefix)
	if !ok {
		return
	}

	guildName, channelName := resolveContextNames(s, m.GuildID, m.ChannelID)
	start := time.Now()
	res, err := b.executeRoll(b.rootCtx, expr)
	durationMS := float64(time.Since(start).Nanoseconds()) / 1e6
	if err != nil {
		b.log.Warn("roll failed",
			zap.String("command", b.cfg.Prefix+"roll"),
			zap.String("guild_id", m.GuildID),
			zap.String("guild_name", guildName),
			zap.String("channel_id", m.ChannelID),
			zap.String("channel_name", channelName),
			zap.String("user_id", m.Author.ID),
			zap.String("username", m.Author.Username),
			zap.String("expression", expr),
			zap.Float64("duration_ms", durationMS),
			zap.Error(err),
		)
		b.sendAndExpire(s, m.ChannelID, fmt.Sprintf("Failed to roll: %v", err))
		return
	}

	msg := FormatMessage(res)
	fields := append([]zap.Field{
		zap.String("command", b.cfg.Prefix+"roll"),
		zap.String("guild_id", m.GuildID),
		zap.String("guild_name", guildName),
		zap.String("channel_id", m.ChannelID),
		zap.String("channel_name", channelName),
		zap.String("user_id", m.Author.ID),
		zap.String("username", m.Author.Username),
		zap.String("expression", expr),
		zap.Int64("total_dice", res.TotalDice),
		zap.Bool("detail_omitted", res.DetailOmitted),
		zap.Int("response_len", len(msg)),
		zap.Float64("duration_ms", durationMS),
	}, safeResultLogFields(res)...)
	b.log.Info("roll evaluated", fields...)
	b.sendAndExpire(s, m.ChannelID, msg)
}

func (b *Bot) handleInteractionCreate(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}
	data := i.ApplicationCommandData()
	if data.Name != "roll" {
		return
	}

	var expr string
	for _, opt := range data.Options {
		if opt.Name == "expression" {
			expr = opt.StringValue()
			break
		}
	}

	var userID, username string
	if i.Member != nil && i.Member.User != nil {
		userID = i.Member.User.ID
		username = i.Member.User.Username
	} else if i.User != nil {
		userID = i.User.ID
		username = i.User.Username
	}

	guildName, channelName := resolveContextNames(s, i.GuildID, i.ChannelID)
	start := time.Now()
	res, err := b.executeRoll(b.rootCtx, expr)
	durationMS := float64(time.Since(start).Nanoseconds()) / 1e6
	if err != nil {
		b.log.Warn("roll failed",
			zap.String("command", "/roll"),
			zap.String("guild_id", i.GuildID),
			zap.String("guild_name", guildName),
			zap.String("channel_id", i.ChannelID),
			zap.String("channel_name", channelName),
			zap.String("user_id", userID),
			zap.String("username", username),
			zap.String("expression", expr),
			zap.Float64("duration_ms", durationMS),
			zap.Error(err),
		)
		b.respondSlash(s, i.Interaction, fmt.Sprintf("Failed to roll: %v", err))
		return
	}

	msg := FormatMessage(res)
	fields := append([]zap.Field{
		zap.String("command", "/roll"),
		zap.String("guild_id", i.GuildID),
		zap.String("guild_name", guildName),
		zap.String("channel_id", i.ChannelID),
		zap.String("channel_name", channelName),
		zap.String("user_id", userID),
		zap.String("username", username),
		zap.String("expression", expr),
		zap.Int64("total_dice", res.TotalDice),
		zap.Bool("detail_omitted", res.DetailOmitted),
		zap.Int("response_len", len(msg)),
		zap.Float64("duration_ms", durationMS),
	}, safeResultLogFields(res)...)
	b.log.Info("roll evaluated", fields...)
	b.respondSlash(s, i.Interaction, msg)
}

func (b *Bot) respondSlash(s *discordgo.Session, inter *discordgo.Interaction, content string) {
	err := s.InteractionRespond(inter, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Content: content},
	})
	if err != nil {
		b.log.Error("failed to respond to /roll interaction",
			zap.String("channel_id", inter.ChannelID),
			zap.Error(err),
		)
		return
	}
	if b.cfg.RollTTL > 0 {
		if msg, err := s.InteractionResponse(inter); err == nil && msg != nil {
			b.scheduleDelete(s, msg.ChannelID, msg.ID)
		}
	}
}

func (b *Bot) sendAndExpire(s *discordgo.Session, channelID, content string) {
	msg, err := s.ChannelMessageSend(channelID, content)
	if err != nil {
		b.log.Error("failed to send message",
			zap.String("channel_id", channelID),
			zap.Error(err),
		)
		return
	}
	if b.cfg.RollTTL > 0 && msg != nil {
		b.scheduleDelete(s, channelID, msg.ID)
	}
}

func (b *Bot) scheduleDelete(s *discordgo.Session, channelID, messageID string) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		timer := time.NewTimer(b.cfg.RollTTL)
		defer timer.Stop()
		select {
		case <-timer.C:
			if err := s.ChannelMessageDelete(channelID, messageID); err != nil {
				b.log.Warn("failed to delete expired message",
					zap.String("channel_id", channelID),
					zap.String("message_id", messageID),
					zap.Error(err),
				)
			}
		case <-b.rootCtx.Done():
		}
	}()
}
