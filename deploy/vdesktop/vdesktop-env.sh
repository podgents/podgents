#!/usr/bin/env bash
# Loads the live virtual desktop display and private D-Bus session before executing a command.
set -euo pipefail

export DISPLAY="${DISPLAY:-:99}"
export HOME="${HOME:-/home/podgents}"
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/tmp/podgents-runtime}"
export AGENT_DESKTOP_HOME="${AGENT_DESKTOP_HOME:-/home/podgents/.agent-desktop}"
export AGENT_BROWSER_NAMESPACE="${AGENT_BROWSER_NAMESPACE:-podgents-vdesktop}"
export GTK_MODULES="gail:atk-bridge"
export QT_ACCESSIBILITY=1
export ACCESSIBILITY_ENABLED=1

if [ -r "${XDG_RUNTIME_DIR}/dbus.addr" ]; then
  export DBUS_SESSION_BUS_ADDRESS
  DBUS_SESSION_BUS_ADDRESS="$(cat "${XDG_RUNTIME_DIR}/dbus.addr")"
elif [ -S "${XDG_RUNTIME_DIR}/bus" ]; then
  export DBUS_SESSION_BUS_ADDRESS="unix:path=${XDG_RUNTIME_DIR}/bus"
fi

exec "$@"
