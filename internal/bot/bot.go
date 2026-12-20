package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/peterson-dnd/discord-dice/internal/dice"
)

const (
	// DiscordMessageLimit is Discord's standard per-message character cap.
	DiscordMessageLimit = 2000
	RollPrefix          = "`Roll: `"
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
	session, err := discordgo.New("Bot " + strings.TrimSpace(cfg.Token))
	if err != nil {
		return nil, fmt.Errorf("create discord session: %w", err)
	}
	session.Identify.Intents = discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentsMessageContent

	ctx, cancel := context.WithCancel(context.Background())
	b := &Bot{
		cfg:     cfg,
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
		log.Printf("warning: failed to register /roll slash command: %v", err)
	} else {
		b.registeredCmdID = created.ID
		log.Printf("registered /roll slash command (id=%s guild=%q)", created.ID, b.cfg.GuildID)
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

// FormatMessages formats the Roll breakdown and Total as two separate Discord messages,
// strictly enforcing Discord's 2,000-character message limit.
//
// TODO: Consider combining Roll and Total into a single Discord message later to halve
// API calls and reduce rate-limit pressure.
func FormatMessages(res *dice.Result) (rollMsg string, totalMsg string) {
	if !res.DetailOmitted && len(RollPrefix)+len(res.Breakdown) <= DiscordMessageLimit {
		rollMsg = RollPrefix + res.Breakdown
	} else {
		rollMsg = TooLargeMsg
	}

	totalMsg = TotalPrefix + res.FormatTotal()
	if len(totalMsg) > DiscordMessageLimit {
		keep := DiscordMessageLimit - len(truncatedSuffix)
		if keep < len(TotalPrefix) {
			keep = len(TotalPrefix)
		}
		totalMsg = totalMsg[:keep] + truncatedSuffix
	}
	return rollMsg, totalMsg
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
	log.Printf("We have logged in as %s#%s", r.User.Username, r.User.Discriminator)
}

func (b *Bot) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
	if m.Author == nil || m.Author.Bot {
		return
	}
	expr, ok := ParsePrefixCommand(m.Content, b.cfg.Prefix)
	if !ok {
		return
	}

	res, err := b.executeRoll(b.rootCtx, expr)
	if err != nil {
		b.sendAndExpire(s, m.ChannelID, fmt.Sprintf("Failed to roll: %v", err))
		return
	}

	rollMsg, totalMsg := FormatMessages(res)
	// TODO: Consider combining Roll and Total into a single Discord message later to halve
	// API calls and reduce rate-limit pressure.
	b.sendAndExpire(s, m.ChannelID, rollMsg)
	b.sendAndExpire(s, m.ChannelID, totalMsg)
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

	res, err := b.executeRoll(b.rootCtx, expr)
	if err != nil {
		b.respondSlash(s, i.Interaction, fmt.Sprintf("Failed to roll: %v", err), "")
		return
	}

	rollMsg, totalMsg := FormatMessages(res)
	// TODO: Consider combining Roll and Total into a single Discord message later to halve
	// API calls and reduce rate-limit pressure.
	b.respondSlash(s, i.Interaction, rollMsg, totalMsg)
}

func (b *Bot) respondSlash(s *discordgo.Session, inter *discordgo.Interaction, firstMsg, secondMsg string) {
	err := s.InteractionRespond(inter, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Content: firstMsg},
	})
	if err != nil {
		log.Printf("error responding to /roll interaction: %v", err)
		return
	}
	if b.cfg.RollTTL > 0 {
		if msg, err := s.InteractionResponse(inter); err == nil && msg != nil {
			b.scheduleDelete(s, msg.ChannelID, msg.ID)
		}
	}
	if secondMsg != "" {
		msg, err := s.FollowupMessageCreate(inter, true, &discordgo.WebhookParams{Content: secondMsg})
		if err != nil {
			log.Printf("error sending /roll followup message: %v", err)
			return
		}
		if b.cfg.RollTTL > 0 && msg != nil {
			b.scheduleDelete(s, msg.ChannelID, msg.ID)
		}
	}
}

func (b *Bot) sendAndExpire(s *discordgo.Session, channelID, content string) {
	msg, err := s.ChannelMessageSend(channelID, content)
	if err != nil {
		log.Printf("error sending message to channel %s: %v", channelID, err)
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
				log.Printf("warning: failed to delete message %s: %v", messageID, err)
			}
		case <-b.rootCtx.Done():
		}
	}()
}
