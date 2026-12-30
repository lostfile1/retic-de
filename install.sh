#!/bin/sh
# Per-user install: binary into ~/.local/bin, bridge into
# ~/.local/share/retic-de, and the bridge as a systemd user service where
# systemd exists (elsewhere, e.g. FreeBSD, retic-de starts the bridge itself).
# Override the target with PREFIX=/some/dir ./install.sh
set -eu

cd "$(dirname "$0")"

PREFIX="${PREFIX:-$HOME/.local}"
BIN_DIR="$PREFIX/bin"
SHARE_DIR="$PREFIX/share/retic-de"
SYSTEMD_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
PYTHON_BIN="${RETIC_PYTHON:-}"
if [ -z "$PYTHON_BIN" ]; then
  # FreeBSD's python311 package installs python3.11 but no python3.
  for py in python3 python3.14 python3.13 python3.12 python3.11 python3.10 python3.9; do
    if command -v "$py" >/dev/null 2>&1; then PYTHON_BIN="$(command -v "$py")"; break; fi
  done
fi

if ! command -v go >/dev/null 2>&1; then
  echo "[retic-de] ERR: Go compiler not found (apt install golang / pacman -S go / pkg install go)" >&2
  exit 1
fi
if [ -z "$PYTHON_BIN" ]; then
  echo "[retic-de] ERR: python3 not found; the Reticulum bridge needs it" >&2
  exit 1
fi

mkdir -p build "$BIN_DIR" "$SHARE_DIR" "$SHARE_DIR/pages" "$SHARE_DIR/docs" "$SHARE_DIR/wallpapers"

echo "[retic-de] running go vet & building binary..."
go vet ./...
go build -o build/retic-de ./cmd/retic-de

install -m 0755 build/retic-de "$BIN_DIR/retic-de"
install -m 0755 cmd/retic-bridge/bridge.py "$SHARE_DIR/bridge.py"

if ! "$PYTHON_BIN" -c 'import RNS, LXMF' >/dev/null 2>&1; then
  echo "[retic-de] WARN: Python modules 'rns' and 'lxmf' are not installed for $PYTHON_BIN."
  echo "           The bridge will start but stay offline until you run:"
  echo "             $PYTHON_BIN -m pip install --user -r requirements.txt"
fi

if command -v systemctl >/dev/null 2>&1; then
  mkdir -p "$SYSTEMD_DIR"
  # Restart=on-failure (not always): the bridge exits cleanly on purpose when
  # another bridge already owns the socket, and that must not respawn-loop.
  cat > "$SYSTEMD_DIR/retic-de-bridge.service" <<UNIT
[Unit]
Description=RETIC-DE Reticulum & LXMF UNIX Socket Bridge
After=network.target

[Service]
Type=simple
ExecStart=$PYTHON_BIN $SHARE_DIR/bridge.py
Restart=on-failure
RestartSec=3
TimeoutStopSec=15

[Install]
WantedBy=default.target
UNIT
  systemctl --user daemon-reload || true
  if systemctl --user enable retic-de-bridge.service >/dev/null 2>&1; then
    # restart, not just start: an upgrade must replace the running bridge
    systemctl --user restart retic-de-bridge.service || true
    echo "[retic-de] enabled user service retic-de-bridge.service"
  else
    echo "[retic-de] no systemd user session; retic-de will start the bridge itself"
  fi
else
  echo "[retic-de] no systemd; retic-de will start the bridge itself"
fi

echo "[retic-de] installed to $BIN_DIR/retic-de"
case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "[retic-de] note: $BIN_DIR is not on your PATH" ;;
esac
