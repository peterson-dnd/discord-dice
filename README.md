# discord-dice

Fast, memory-safe Discord dice-rolling bot written in Go (`discordgo`).

### Add This Bot
https://discord.com/api/oauth2/authorize?client_id=874624607007703111&scope=bot&permissions=277025602624

> **Important:** Prefix commands (`!roll`) require **Message Content Intent** enabled in the Discord Developer Portal. Slash commands (`/roll`) work without it.

## Commands
- Prefix: `!roll 1d20 + 7`, `!roll 4d6+2-1d4`, `!roll d100`
- Slash: `/roll expression:2d20 + 5`

Individual roll breakdowns and totals are sent together in a single two-line message. Breakdowns are omitted automatically when a response would exceed Discord's 2,000-character limit.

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

## Deploying on Debian (Auto-Start on Reboot)

Use the included `systemd` unit template and installer so the bot starts automatically on boot and restarts on crashes:

```bash
# 1. One-time setup (builds binary, installs & enables discord-dice.service)
./deploy/install-service.sh

# Preview the rendered unit file without installing:
./deploy/install-service.sh --dry-run

# 2. Updating later (pulls git, atomically rebuilds, restarts systemd service)
./deploy.sh
```

Useful service commands:

```bash
sudo systemctl status discord-dice
sudo systemctl restart discord-dice
journalctl -u discord-dice -f
./deploy/install-service.sh --uninstall
```

You can optionally create a `.env` file in the repository root to override any configuration variable below without editing the unit file (loaded automatically via `EnvironmentFile=-<workdir>/.env`).

## Logging

Logs are emitted in an OpenTelemetry-aligned structured JSON (NDJSON) format using `zap` with automatic log rotation via `lumberjack` (no XML anywhere):

```json
{"severity_text":"INFO","timestamp":"2026-12-20T22:06:19.123456Z","code.filepath":"bot/bot.go:270","body":"roll evaluated","service.name":"discord-dice","command":"!roll","guild_id":"123","guild_name":"Tabletop Tavern","channel_id":"456","channel_name":"dice-rolls","user_id":"789","username":"frodo","expression":"4d6 + 2","total_dice":4,"detail_omitted":false,"response_len":29,"duration_ms":0.04,"total":"18","breakdown":"(3+6+2+5)+2"}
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
| `LOG_LEVEL` | `info` | Minimum log level (`debug`, `info`, `warn`, `error`) |
| `LOG_FORMAT` | `json` | Stdout format (`json` or `console`) |
| `LOG_FILE` | `logs/discord-dice.log` | Rotated NDJSON log path (`""` or `none` disables file logging) |
| `LOG_MAX_SIZE_MB` | `10` | Max log file size in MB before rotation |
| `LOG_MAX_BACKUPS` | `5` | Number of rotated backup files to retain |
| `LOG_MAX_AGE_DAYS` | `30` | Days to retain rotated log files |
| `LOG_COMPRESS` | `true` | Gzip-compress rotated backup files |
