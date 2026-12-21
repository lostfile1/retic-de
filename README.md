# RETIC-DE // Off-Grid Reticulum & LXMF Desktop Workbench

`retic-de` is a lightweight, keyboard-first, CRT-styled retro-futuristic desktop environment and radio operator workbench for [Reticulum (RNS)](https://reticulum.network/) and [LXMF](https://github.com/markqvist/LXMF). Built in Go (`raylib-go`) paired with a Python UNIX-socket bridge (`bridge.py`), it provides encrypted store-and-forward messaging, Sideband-compatible live direct chat, NomadNet Micron (`.mu`) browsing and hosting, Relay Chat (`RRC`), Maidenhead tactical radar mapping, voice memos, dead-drops, emergency alerts, and local `llama.cpp` RAG assistance—without heavy desktop dependencies.

---

## Features

### 1. Core Workbench Panels (Right-Edge NeXTSTEP Dock)

* **`RNS` — Mesh Telemetry & Radio Control (`MESH // TELEMETRY`)**
  * Live `rnstatus` interface monitoring (`UP`/`DN`, RX/TX byte counters, noise floor, bitrate, airtime, channel load, and battery telemetry).
  * Regional LoRa preset selector (`US915`, `US915_LR`, `EU868`, `EU433`, `AU915`, `AS923`, `CN470`) and USB serial port scanner (`/dev/ttyACM*`, `/dev/ttyUSB*`).
  * One-click **`ANNOUNCE`** broadcast and **`ACK:ON/OFF`** automated LXMF responder (`/ping`, `/status`).
  * Live RNS announce stream with one-click **`+ADD PEER`**.
* **`MSG` — Encrypted LXMF Mail & Compose (`LXMF // ENCRYPTED DISPATCH`)**
  * Full LXMF inbox with search filtering, Ed25519 signature verification badges, delivery receipts (`QUEUED` / `SENT` / `DELIVERED`), inline image/voice attachment playback, and `lxmf://` QR code export (**`URI`**).
  * Outbound composer with canned field templates (**`TMPL`**), periodic auto-beacon (**`BCN`**), propagation-node routing toggle (**`VIA PROP`**), packet size indicator (`[1-PKT]` vs `[LINK]`), and automatic outbox retry queue (**`Q(N)` / `RETRY`**).
  * Inbound propagation node synchronization (**`PROP`** + **`SYNC`**) via `LXMRouter.request_messages_from_propagation_node`.
* **`DM` — Sideband-Compatible Live 1-on-1 Chat (`DM // LIVE CONTACT CHAT`)**
  * Dedicated persistent multi-peer chat window with sorted peer tabs, unread indicators, word-wrapped transcripts, inline voice memo playback, and auto-open on blank-subject incoming LXMF messages from Sideband.
* **`MCR` — NomadNet Micron Browser & Node Host (`MICRON // NOMADNET NODE`)**
  * Fetches and renders `.mu` pages (`nomad://<dest>:/page/index.mu`) over RNS Links and Resources, with offline disk caching, **`BACK` / `FWD` / `HOME`**, persistent bookmarks (**`+BM` / `-BM` / `BM(N)`**), interactive `<field|default>` form submission, and raw `.mu` source toggle (**`SRC`**).
  * Built-in Micron node hosting (**`HOST:ON/OFF`**) serving `~/.local/share/retic-de/pages/` and accepting remote LXMF `/post <title> | <body>` bulletins.
* **`RRC` — Reticulum Relay Chat (`RRC // RELAY COMMS`)**
  * Multi-channel group comms (`#mesh`, `/join #channel`), peer selector (**`PEER`**), byte counter, and persistent local history.
* **`ADR` — Identity & Trusted Contacts (`ADR // IDENTITY & CONTACTS`)**
  * Operator callsign configuration, local identity card export (**`COPY ID`** with QR modal & `retic-de://callsign@hash` URI), **`SEND ID`** card sharing, `rnpath` reachability probes (**`PING`**), live discovered peer list (**`SCAN`**, **`+ ADD`**, **`+ADD ALL`**), and USB backup/restore.
* **`SOS` — Emergency Broadcasts & Battery Safety (`SOS // EMERGENCY BROADCASTS`)**
  * Opt-in emergency alerts (`DISASTER`, `WEATHER`, `SOS`, `EVAC`, `PARANORMAL`, `ADVISORY`) and **`SOS MAYDAY`** distress beacons with `gpsd` (`127.0.0.1:2947`) coordinate lock, Maidenhead grid conversion, anti-spam rate limiting, synthesized audio sirens, and flashing alert banner.
  * Configurable low-battery auto-alert and critical-battery auto-shutdown thresholds with safe **`DRY-RUN`** test buttons.
* **`XFR` — File Transfer, PTT Voice Memos & Dead-Drops (`XFR // FILE & PAYLOAD DROP`)**
  * **`FILES & VOX` mode:** Send files up to `64 KB` over LXMF, cycle PulseAudio/ALSA microphone inputs (**`MIC:AUTO`**), and record/transmit compact `12 kbps` mono Opus voice memos (**`PTT -> SEND`**, **`REC`**, **`LEN:5s/8s/15s`**, **`PLAY VOX`**).
  * **`DEAD-DROPS` mode:** Bounded local slot storage (`~/.local/share/retic-de/drops/`) accessible locally or remotely by peers via LXMF `/drop <slot> <text>` and `/pickup <slot>`.
* **`MAP` — Mesh Hop Topology & Maidenhead Radar (`MAP // MESH HOP TOPOLOGY`)**
  * Concentric hop-ring radar plotting active RNS `path_table` routes alongside Maidenhead grid squares, bearing, and Haversine range (`km @ deg`) for GPS-tagged dispatches and alerts.
* **`AI` — Local `llama.cpp` Operator Assistant (`AI // LLAMA.CPP OPERATOR`)**
  * Connects to any OpenAI-compatible local endpoint (`http://127.0.0.1:8080/v1/chat/completions`) with automatic context injection from your latest LXMF dispatch, field journal, and `~/.local/share/retic-de/docs/`.
* **`CAM` — Screenshot & Webcam Capture (`CAM // SCREENSHOT & WEBCAM`)**
  * Captures desktop screenshots (`grim` / `scrot` / `import`) or V4L2 webcam frames (`ffmpeg`), with **`LORA:ON`** `320x240` grayscale JPEG compression for low-bitrate RF links, one-click LXMF **`SHARE`**, and desktop **`WALLPPR`** assignment.
* **`NOT` — Field Journal & Scratch Pad (`NOT // JOURNAL & SCRATCH PAD`)**
  * Timestamped local operator log (`~/.local/share/retic-de/journal.txt`) with search filter, 5-point pre-deployment checklist generator (**`CHKLIST`**), and one-click forwarding to **`->MSG`**, **`->RRC`**, or **`->SOS`**.
* **`TTY` — Diagnostics Shell & Cron Runner (`SYS // RNPROBE & DIAGNOSTICS`)**
  * Sandboxed diagnostic runner (`rnstatus`, `rnpath`, `rnprobe`, `rnid`, `rnodeconf`, `uptime`, `ip`, `uname`) plus periodic background task scheduling (**`CRON`**) logged to the field journal.

---

## Keyboard Shortcuts & CLI Flags

| Shortcut / Flag | Action |
| :--- | :--- |
| **`Ctrl+K`** or **`F9`** | Open searchable **Command Palette** (jump to any panel or trigger mesh actions) |
| **`F1`** | Toggle **Hotkeys & Flags** help overlay |
| **`F2`** | Toggle **CRT Scanlines** |
| **`F3`** | Cycle **Phosphor Theme** (`GREEN` P1, `AMBER` P3, `MONOCHROME` NeXT) |
| **`F4`** | Reset / **Tile Default 4-Pane Layout** |
| **`F5`** | Force refresh RNS telemetry, hardware status, and mesh topology |
| **`F6`** | Cycle desktop wallpaper from `~/.local/share/retic-de/wallpapers/` |
| **`F12`** | Lock / unlock workbench session |
| **`Tab` / `Enter` / `Esc`** | Cycle active input fields, submit forms/messages, or close modals |
| `--kiosk` / `--borderless` | Launch undecorated for standalone kiosk / Window Maker setups |
| `--check` | Verify configuration, contacts, and UNIX bridge socket reachability |
| `--log <path>` / `--no-log` | Set debug log file path or disable file logging |

---

## Requirements

* **Go** `1.22+` with CGo and OpenGL/X11/Wayland development headers required by `github.com/gen2brain/raylib-go/raylib`
* **Python 3.9+** with `rns` and `lxmf` installed (`pip install -r requirements.txt`)
* **Optional Field Utilities:**
  * `ffmpeg` (Opus voice memo recording, webcam capture, and LoRa-compact image scaling)
  * `ffplay` or `mpv` (voice memo playback)
  * `grim`, `scrot`, or `imagemagick` (`import`) for screenshots
  * `wl-copy`, `xclip`, or `xsel` for system clipboard integration
  * `gpsd` (`127.0.0.1:2947`) for live GPS coordinate fixes

---

## Installation & Quick Start

Use the included `install.sh` script to build `retic-de`, install `bridge.py` into `~/.local/share/retic-de/`, and enable the `retic-de-bridge.service` systemd user unit:

```sh
chmod +x install.sh
./install.sh
```

Then launch the workbench:

```sh
retic-de
```

*(If running on a system without hardware OpenGL acceleration, prefix with `LIBGL_ALWAYS_SOFTWARE=1 retic-de`.)*

The workbench starts the bridge by itself when it is not running (through the systemd user unit when installed, otherwise directly) and brings it back if it dies. Only one bridge runs per socket: a second copy notices the first and exits.

To run `retic-de` as the whole desktop session instead, use `./build.sh install`: it installs the binary, the bridge and a `RETIC-DE` X session entry (`packaging/`) system-wide.

---

## Security Notes

* **Control socket.** `~/.reticulum/retic-de.sock` is created owner-only (`0600`). Anything that can connect to it can send messages as you, so keep it that way.
* **Remote shell (`RNSH HOST`).** Off by default. When on, a peer gets a shell only if it has identified itself on the link *and* its full 32-character address is one of your saved contacts. With no matching contacts everyone is refused. Removing a contact revokes access immediately. Treat every contact as someone you would hand your keyboard to before turning this on.
* **Voice calls.** Audio only starts after you press answer; a caller cannot open your microphone.
* **Things peers can write to your disk.** Attachments (`downloads/`, sanitised names, 8 MB cap), dead-drops (64 slots, 4 KB each) and, with `HOST:ON`, `/post` bulletins (64 pages, 8 KB each). All are bounded and confined to `~/.local/share/retic-de/`.
* **Auto-responder (`ACK:ON`).** Answers `/ping` with `[PONG]`, `/status` with a one-line node summary and anything else with `[ACK]`, at most once every 5 seconds per sender and never in reply to another automated reply.

---

## Development

```sh
go vet ./... && go test ./...                 # Go unit tests
python3 -m unittest discover -s tests -v      # bridge tests (no radio or network needed)
```

The bridge tests run with Reticulum switched off inside a temporary `HOME`; the few that need the real `rns` / `lxmf` modules are skipped when those are not installed. CI (`.github/workflows/ci.yml`) runs both suites plus `gofmt` and a full build.

---

## File Locations & Configuration

| Path | Purpose |
| :--- | :--- |
| `~/.config/retic-de/config.toml` | Window layout, callsign, theme, LoRa band, LLM endpoint, and alert settings |
| `~/.config/retic-de/contacts.toml` | Saved trusted contacts (`alias`, `dest`, `note`, `mute`, `priority`) |
| `~/.reticulum/retic_de_identity` | Persistent Reticulum/LXMF cryptographic identity keypair |
| `~/.reticulum/retic-de.sock` | Local UNIX domain socket connecting `retic-de` to `bridge.py` |
| `~/.local/share/retic-de/history/` | Persistent JSONL/JSON histories for LXMF inbox, DM threads, RRC, and outbox |
| `~/.local/share/retic-de/pages/` | Local Micron (`.mu`) pages served when `HOST:ON` is active in `MCR` |
| `~/.local/share/retic-de/drops/` | Bounded dead-drop slots (`/drop` and `/pickup`) |
| `~/.local/share/retic-de/docs/` | Local text/markdown reference files indexed by the `AI` assistant |
| `~/.local/share/retic-de/journal.txt` | Persistent operator field journal (`NOT`) |
| `~/.local/share/retic-de/bridge.log` | Output of a bridge started by the workbench itself (not used with the systemd unit: see `journalctl --user -u retic-de-bridge`) |