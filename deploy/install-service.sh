#!/usr/bin/env bash
set -euo pipefail

SERVICE_NAME="discord-dice.service"
UNIT_PATH="/etc/systemd/system/${SERVICE_NAME}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORKDIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
TEMPLATE_PATH="${SCRIPT_DIR}/discord-dice.service.tmpl"

MODE="install"
for arg in "$@"; do
    case "$arg" in
        --dry-run)
            MODE="dry-run"
            ;;
        --uninstall)
            MODE="uninstall"
            ;;
        -h|--help)
            cat <<'EOF'
Usage: ./deploy/install-service.sh [--dry-run | --uninstall]

Options:
  --dry-run     Print the rendered systemd unit file without installing
  --uninstall   Stop, disable, and remove /etc/systemd/system/discord-dice.service
  -h, --help    Show this help message

Environment overrides:
  SERVICE_USER   User to run the bot as (default: $SUDO_USER or current user)
  SERVICE_GROUP  Group to run the bot as (default: primary group of SERVICE_USER)
  ALLOW_ROOT=1   Allow installing the service to run as root
EOF
            exit 0
            ;;
        *)
            echo "Unknown option: ${arg}" >&2
            exit 1
            ;;
    esac
done

run_root() {
    if [ "$(id -u)" -eq 0 ]; then
        "$@"
    else
        sudo "$@"
    fi
}

if [ "$MODE" = "uninstall" ]; then
    echo "Stopping and disabling ${SERVICE_NAME}..."
    run_root systemctl disable --now "$SERVICE_NAME" 2>/dev/null || true
    if [ -f "$UNIT_PATH" ]; then
        run_root rm -f "$UNIT_PATH"
    fi
    run_root systemctl daemon-reload
    echo "Uninstalled ${SERVICE_NAME}."
    exit 0
fi

SERVICE_USER="${SERVICE_USER:-${SUDO_USER:-$(id -un)}}"
SERVICE_GROUP="${SERVICE_GROUP:-$(id -gn "$SERVICE_USER")}"

if [ ! -f "$TEMPLATE_PATH" ]; then
    echo "Missing template: ${TEMPLATE_PATH}" >&2
    exit 1
fi

if [ "$SERVICE_USER" = "root" ] && [ "${ALLOW_ROOT:-0}" != "1" ]; then
    echo "Refusing to run discord-dice as root. Run as a non-root user or set SERVICE_USER=<user> (or ALLOW_ROOT=1)." >&2
    exit 1
fi

render_unit() {
    sed \
        -e "s|__USER__|${SERVICE_USER}|g" \
        -e "s|__GROUP__|${SERVICE_GROUP}|g" \
        -e "s|__WORKDIR__|${WORKDIR}|g" \
        "$TEMPLATE_PATH"
}

if [ "$MODE" = "dry-run" ]; then
    render_unit
    exit 0
fi

if [ ! -f "${WORKDIR}/.discord_token" ] && [ ! -f "${WORKDIR}/.env" ]; then
    echo "Warning: neither ${WORKDIR}/.discord_token nor ${WORKDIR}/.env exists yet." >&2
    echo "Create .discord_token (or set DISCORD_TOKEN in .env) before the bot can connect." >&2
fi

cd "$WORKDIR"

echo "Building discord-dice binary atomically..."
if [ "$(id -u)" -eq 0 ] && [ "$SERVICE_USER" != "root" ]; then
    su -s /bin/bash "$SERVICE_USER" -c "cd '${WORKDIR}' && go build -o discord-dice.new ./cmd/discord-dice && mv -f discord-dice.new discord-dice"
else
    go build -o discord-dice.new ./cmd/discord-dice
    mv -f discord-dice.new discord-dice
fi

mkdir -p "${WORKDIR}/logs"
run_root chown "${SERVICE_USER}:${SERVICE_GROUP}" "${WORKDIR}/logs"

echo "Installing ${UNIT_PATH} (user=${SERVICE_USER}, group=${SERVICE_GROUP}, workdir=${WORKDIR})..."
render_unit | run_root tee "$UNIT_PATH" >/dev/null

run_root systemctl daemon-reload
run_root systemctl enable --now "$SERVICE_NAME"
run_root systemctl status "$SERVICE_NAME" --no-pager
