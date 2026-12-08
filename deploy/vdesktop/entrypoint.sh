#!/usr/bin/env bash
# Starts an isolated Xvfb display, private D-Bus + AT-SPI bus, Fluxbox window manager,
# and the authenticated pure-Go x11stage streamer.
set -euo pipefail

export DISPLAY="${DISPLAY:-:99}"
export HOME="${HOME:-/home/podgents}"
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/tmp/podgents-runtime}"
export AGENT_DESKTOP_HOME="${AGENT_DESKTOP_HOME:-/home/podgents/.agent-desktop}"
export AGENT_BROWSER_NAMESPACE="${AGENT_BROWSER_NAMESPACE:-podgents-vdesktop}"
export GTK_MODULES="gail:atk-bridge"
export QT_ACCESSIBILITY=1
export ACCESSIBILITY_ENABLED=1

mkdir -p "${XDG_RUNTIME_DIR}" "${AGENT_DESKTOP_HOME}" "${HOME}/.fluxbox"
chmod 0700 "${XDG_RUNTIME_DIR}" "${AGENT_DESKTOP_HOME}"

RES="${VDESKTOP_RESOLUTION:-1280x800}"
if [[ ! "${RES}" =~ ^[0-9]+x[0-9]+$ ]]; then
  RES="1280x800"
fi

# Start virtual X11 framebuffer with XTEST enabled for mouse/keyboard forwarding.
Xvfb "${DISPLAY}" -screen 0 "${RES}x24" -nolisten tcp -ac +extension XTEST &
XVFB_PID=$!

for _ in $(seq 1 50); do
  if [ -S "/tmp/.X11-unix/X${DISPLAY#:}" ]; then
    break
  fi
  sleep 0.1
done

# Start private D-Bus session and write its address for exec'd commands.
DBUS_ADDR_FILE="${XDG_RUNTIME_DIR}/dbus.addr"
rm -f "${DBUS_ADDR_FILE}"
dbus-daemon --session --nofork --nopidfile --address="unix:path=${XDG_RUNTIME_DIR}/bus" &
DBUS_PID=$!
export DBUS_SESSION_BUS_ADDRESS="unix:path=${XDG_RUNTIME_DIR}/bus"
printf '%s\n' "${DBUS_SESSION_BUS_ADDRESS}" > "${DBUS_ADDR_FILE}"
chmod 0600 "${DBUS_ADDR_FILE}"

for _ in $(seq 1 30); do
  if [ -S "${XDG_RUNTIME_DIR}/bus" ]; then
    break
  fi
  sleep 0.1
done

# Launch AT-SPI accessibility bus so agent-desktop observes Linux GUI apps.
if [ -x /usr/libexec/at-spi-bus-launcher ]; then
  /usr/libexec/at-spi-bus-launcher --launch-immediately &
elif [ -x /usr/lib/at-spi2-core/at-spi-bus-launcher ]; then
  /usr/lib/at-spi2-core/at-spi-bus-launcher --launch-immediately &
fi

# Start lightweight MIT-licensed Fluxbox window manager.
fluxbox >/dev/null 2>&1 &

TOKEN_ARGS=()
if [ -n "${VDESKTOP_STREAM_TOKEN_FILE:-}" ] && [ -r "${VDESKTOP_STREAM_TOKEN_FILE}" ]; then
  TOKEN_ARGS=(--token-file "${VDESKTOP_STREAM_TOKEN_FILE}")
fi

cleanup() {
  kill "${DBUS_PID:-}" "${XVFB_PID:-}" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

# Listen on 0.0.0.0:17890 inside the container; host publishes strictly to 127.0.0.1:<port>.
exec /usr/local/bin/x11stage --display "${DISPLAY}" --listen "0.0.0.0:17890" "${TOKEN_ARGS[@]}"
