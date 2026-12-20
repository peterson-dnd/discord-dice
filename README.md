# discord-dice

Fast, memory-safe Discord dice-rolling bot written in Go (`discordgo`).

### Add This Bot
https://discord.com/api/oauth2/authorize?client_id=874624607007703111&scope=bot&permissions=277025602624

> **Important:** Prefix commands (`!roll`) require **Message Content Intent** enabled in the Discord Developer Portal. Slash commands (`/roll`) work without it.

## Commands
- Prefix: `!roll 1d20 + 7`, `!roll 4d6+2-1d4`, `!roll d100`
- Slash: `/roll expression:2d20 + 5`

Individual roll breakdowns are omitted automatically when a response would exceed Discord's 2,000-character limit.

## Build, Test & Run

```bash
# Build
go build -o discord-dice ./cmd/discord-dice

# Run unit tests (with race detector)
go test -race ./...

# Run benchmarks
go test -bench=. -benchmem ./internal/dice

# Run bot (reads DISCORD_TOKEN env var or .discord_token file)
./discord-dice
```

## Configuration

All settings are optional except the Discord bot token (`DISCORD_TOKEN` env var or `.discord_token` file).

| Variable | Default | Description |
|---|---|---|
| `DISCORD_TOKEN` | `.discord_token` | Discord bot token |
| `DISCORD_GUILD_ID` | *(global)* | Optional guild ID for instant `/roll` slash registration |
| `ROLL_PREFIX` | `!` | Command prefix for text commands |
| `ROLL_TTL` | `5h` | Auto-delete delay for bot messages (`0` disables) |
| `ROLL_TIMEOUT` | `2s` | Max execution time per roll request |
| `MAX_CONCURRENT` | `2 * NumCPU` (min 4) | Max simultaneous roll evaluations |
| `MAX_DICE` | `100000` | Maximum total dice allowed per command |
| `MAX_TERMS` | `500` | Maximum terms allowed per expression |
