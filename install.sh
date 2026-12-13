#!/usr/bin/env bash
set -euo pipefail

PREFIX="${PREFIX:-$HOME/.local}"
BIN_DIR="$PREFIX/bin"
SHARE_DIR="$PREFIX/share/retic-de"
SYSTEMD_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"

mkdir -p build "$BIN_DIR" "$SHARE_DIR" "$SHARE_DIR/pages" "$SHARE_DIR/docs" "$SHARE_DIR/wallpapers"

echo "[retic-de] running go vet & building binary..."
go vet ./...
go build -o build/retic-de ./cmd/retic-de

install -m 0755 build/retic-de "$BIN_DIR/retic-de"
install -m 0755 cmd/retic-bridge/bridge.py "$SHARE_DIR/bridge.py"

if command -v systemctl >/dev/null 2>&1; then
  mkdir -p "$SYSTEMD_DIR"
  cat > "$SYSTEMD_DIR/retic-de-bridge.service" <<EOF
[Unit]
Description=RETIC-DE Reticulum & LXMF UNIX Socket Bridge
After=network.target

[Service]
Type=simple
ExecStart=/usr/bin/python3 %h/.local/share/retic-de/bridge.py
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
EOF
  systemctl --user daemon-reload || true
  systemctl --user enable --now retic-de-bridge.service || true
  echo "[retic-de] enabled user service retic-de-bridge.service"
fi

echo "[retic-de] installed to $BIN_DIR/retic-de"
