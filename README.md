# RETIC-DE // Standalone Off-Grid Reticulum Workbench

A standalone, single-binary retro-futuristic desktop environment written in Go and Raylib (`raylib-go`) designed to run directly on top of any Linux distribution (`startx` or X11 display manager) as an off-grid communications workbench over the Reticulum Network (`RNS`, `LXMF`, `NomadNet`, `RRC`).

## Directory Structure

```text
retic-de/
├── go.mod
├── README.md
├── cmd/
│   ├── retic-de/
│   │   └── main.go
│   └── retic-bridge/
│       └── bridge.py
└── packaging/
    ├── retic-de.desktop
    └── retic-de-session
```

## Build & Install

```bash
# Arch Linux dependencies
sudo pacman -S go libx11 libxcursor libxrandr libxinerama libxi mesa

# Build binary
go mod tidy
CGO_ENABLED=1 go build -ldflags="-s -w" -o /usr/local/bin/retic-de ./cmd/retic-de

# Install bridge and session launcher
sudo install -m 755 cmd/retic-bridge/bridge.py /usr/local/bin/retic-bridge.py
sudo install -m 755 packaging/retic-de-session /usr/local/bin/retic-de-session
sudo install -m 644 packaging/retic-de.desktop /usr/share/xsessions/retic-de.desktop
```

## Launch Standalone

```bash
startx /usr/local/bin/retic-de-session
```
