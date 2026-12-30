#!/bin/sh
# Build retic-de. `./build.sh` only compiles; `./build.sh install` also
# installs system-wide (binary, bridge and an X session entry) using sudo.
# For a per-user install with the bridge as a systemd user service, use
# ./install.sh instead.
set -e

APP_NAME="retic-de"
BIN_DIR="${BIN_DIR:-/usr/local/bin}"
OS="$(uname -s)"
if [ "$OS" = "FreeBSD" ]; then
    # Third-party software lives under /usr/local on FreeBSD.
    XSESSION_DIR="${XSESSION_DIR:-/usr/local/share/xsessions}"
else
    XSESSION_DIR="${XSESSION_DIR:-/usr/share/xsessions}"
fi
# sudo on most Linux systems; doas is common on FreeBSD.
SUDO="sudo"
if [ "$(id -u)" = "0" ]; then
    SUDO=""
elif ! command -v sudo >/dev/null 2>&1 && command -v doas >/dev/null 2>&1; then
    SUDO="doas"
fi

cd "$(dirname "$0")"

echo "=== RETIC-DE // BUILD SCRIPT ==="

if ! command -v go >/dev/null 2>&1; then
    echo "ERR: Go compiler not found. Install go (pacman -S go, apt install golang, or pkg install go)." >&2
    exit 1
fi

if [ "$OS" = "FreeBSD" ]; then
    if ! pkg-config --exists x11 gl 2>/dev/null; then
        echo "WARN: X11 or OpenGL headers may be missing."
        echo "  FreeBSD: sudo pkg install go pkgconf libX11 libXrandr libXinerama libXcursor libXi libXext libxkbcommon libglvnd mesa-libs"
    fi
elif [ "$OS" = "Linux" ] && command -v pkg-config >/dev/null 2>&1; then
    if ! pkg-config --exists x11 gl 2>/dev/null; then
        echo "WARN: X11 or OpenGL dev headers may be missing."
        echo "  Arch:   sudo pacman -S libx11 libxcursor libxrandr libxinerama libxi mesa libdrm libxkbcommon wayland"
        echo "  Debian: sudo apt install libx11-dev libxcursor-dev libxrandr-dev libxinerama-dev libxi-dev libgl1-mesa-dev libegl1-mesa-dev libdrm-dev libgbm-dev libxkbcommon-dev libwayland-dev"
    fi
fi

# No `go mod tidy` here: go.mod/go.sum are committed, and tidy needs the
# network, which an off-grid machine may not have.
echo "[1/2] Compiling ${APP_NAME}..."
mkdir -p build
CGO_ENABLED=1 go build -ldflags="-s -w" -o "build/${APP_NAME}" ./cmd/retic-de
echo "      Built ./build/${APP_NAME}"

if [ "${1:-}" = "install" ]; then
    echo "[2/2] Installing system-wide (requires root, sudo or doas)..."
    $SUDO install -d "${BIN_DIR}" "${XSESSION_DIR}"
    $SUDO install -m 755 "build/${APP_NAME}" "${BIN_DIR}/${APP_NAME}"
    $SUDO install -m 755 "cmd/retic-bridge/bridge.py" "${BIN_DIR}/retic-bridge.py"
    $SUDO install -m 755 "packaging/retic-de-session" "${BIN_DIR}/retic-de-session"
    $SUDO install -m 644 "packaging/retic-de.desktop" "${XSESSION_DIR}/retic-de.desktop"
    echo "      Installed to ${BIN_DIR} and ${XSESSION_DIR}."
    echo "      Pick RETIC-DE in your display manager, or run: startx ${BIN_DIR}/retic-de-session"
else
    echo "[2/2] Build complete."
    echo "      Run it:                 ./build/${APP_NAME}"
    echo "      Test nested in Xephyr:  Xephyr :2 -screen 1280x800 & DISPLAY=:2 ./build/${APP_NAME}"
    echo "      Install for this user:  ./install.sh"
    echo "      Install system-wide:    ./build.sh install"
fi
