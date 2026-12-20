#!/usr/bin/env bash
set -euo pipefail

SERVICE_NAME="discord-dice.service"
UNIT_PATH="/etc/systemd/system/${SERVICE_NAME}"

ROOT_PATH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_PATH" || {
    echo "Failed to cd to root path: ${ROOT_PATH}" >&2
    exit 1
}

# Pull latest updates
git pull

# Build atomically to avoid ETXTBSY when the binary is currently running
go build -o discord-dice.new ./cmd/discord-dice
mv -f discord-dice.new discord-dice

# Restart via systemd if installed, otherwise fall back to direct process management
if [ -f "$UNIT_PATH" ] && command -v systemctl >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then
        systemctl restart "$SERVICE_NAME"
        systemctl is-active "$SERVICE_NAME"
    else
        sudo systemctl restart "$SERVICE_NAME"
        systemctl is-active "$SERVICE_NAME"
    fi
    exit 0
fi

echo "Tip: run ./deploy/install-service.sh once to auto-start on reboot via systemd."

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
