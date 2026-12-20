#!/usr/bin/env bash
set -euo pipefail

ROOT_PATH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_PATH" || {
    echo "Failed to cd to root path: ${ROOT_PATH}" >&2
    exit 1
}

# Pull latest updates
git pull

# Build binary
go build -o discord-dice ./cmd/discord-dice

# Gracefully stop existing instance if running
if pkill -TERM -x discord-dice 2>/dev/null; then
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        if ! pgrep -x discord-dice >/dev/null 2>&1; then
            break
        fi
        sleep 1
    done
fi

# Run bot
exec ./discord-dice
