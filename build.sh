#!/bin/sh
set -e

APP_NAME="retic-de"
BIN_DIR="/usr/local/bin"
XSESSION_DIR="/usr/share/xsessions"

echo "=== RETIC-DE // BUILD & INSTALL SCRIPT ==="

# 1. Verify Go toolchain
if ! command -v go >/dev/null 2>&1; then
    echo "ERR: Go compiler not found. Install go (e.g. pacman -S go or apt install golang)."
    exit 1
fi

# 2. Check X11 / OpenGL headers (Linux)
if [ "$(uname -s)" = "Linux" ]; then
    if ! pkg-config --exists x11 gl 2>/dev/null; then
        echo "WARN: X11 or OpenGL dev headers may be missing."
        echo "  Arch:   sudo pacman -S libx11 libxcursor libxrandr libxinerama libxi mesa"
        echo "  Debian: sudo apt install libx11-dev libxcursor-dev libxrandr-dev libxinerama-dev libxi-dev libgl1-mesa-dev"
    fi
fi

# 3. Fetch Go dependencies & compile static-linked Go binary
echo "[1/3] Tidying Go modules..."
go mod tidy

echo "[2/3] Compiling ${APP_NAME}..."
mkdir -p build
CGO_ENABLED=1 go build -ldflags="-s -w" -o "build/${APP_NAME}" ./cmd/retic-de
echo "      Built ./build/${APP_NAME}"

# 4. Optional system-wide installation
if [ "${1:-}" = "install" ]; then
    echo "[3/3] Installing system-wide (requires root/sudo)..."
    sudo install -m 755 "build/${APP_NAME}" "${BIN_DIR}/${APP_NAME}"
    sudo install -m 755 "cmd/retic-bridge/bridge.py" "${BIN_DIR}/retic-bridge.py"
    sudo install -m 755 "packaging/retic-de-session" "${BIN_DIR}/retic-de-session"
    sudo mkdir -p "${XSESSION_DIR}"
    sudo install -m 644 "packaging/retic-de.desktop" "${XSESSION_DIR}/retic-de.desktop"
    echo "      Installed to ${BIN_DIR} and ${XSESSION_DIR}."
    echo "      Run standalone with: startx ${BIN_DIR}/retic-de-session"
else
    echo "[3/3] Build complete."
    echo "      Test nested in Xephyr: Xephyr :2 -screen 1280x800 & DISPLAY=:2 ./build/${APP_NAME}"
    echo "      Or install system-wide: ./build.sh install"
fi
