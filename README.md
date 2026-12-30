# RETIC-DE // Off-Grid Reticulum & LXMF Desktop Workbench

`retic-de` is a lightweight, keyboard-first, CRT-styled workbench for radio operators on [Reticulum (RNS)](https://reticulum.network/) and [LXMF](https://github.com/markqvist/LXMF) mesh networks. One window gives you encrypted store-and-forward mail, Sideband-compatible direct chat, a NomadNet Micron (`.mu`) browser and host, relay chat, a hop-topology map, voice memos and calls, dead-drops, emergency alerts, and a local `llama.cpp` assistant.

It has two parts:

* **`retic-de`** — the user interface, written in Go with [`raylib-go`](https://github.com/gen2brain/raylib-go). It runs as a normal window, or as your whole X session.
* **`bridge.py`** — a small Python service that owns the Reticulum identity and talks to the mesh. The UI talks to it over a local UNIX socket and starts it for you.

Linux only. Panels start empty and fill in from your own mesh; nothing shown is sample data.

---

## Quick Start

```sh
git clone https://github.com/lostfile1/retic-de
cd retic-de
pip install -r requirements.txt     # rns + lxmf, for the bridge
./install.sh                        # builds, installs to ~/.local, enables the bridge service
retic-de
```

On first start a short setup wizard asks for your callsign, offers a lock passphrase, sets up a LoRa radio if one is plugged in (guessing the band from your time zone), and announces you. Rerun it any time with `Ctrl+K` → *Run Setup Wizard*.

`install.sh` puts the binary in `~/.local/bin`, `bridge.py` in `~/.local/share/retic-de/`, and enables the `retic-de-bridge.service` systemd user unit. Set `PREFIX=/some/dir` to install elsewhere.

* **No systemd?** Nothing else to do: `retic-de` starts the bridge itself and restarts it if it dies.
* **No GPU / remote desktop?** Run `LIBGL_ALWAYS_SOFTWARE=1 retic-de`.
* **As the whole desktop:** `./build.sh install` installs system-wide (with `sudo`) and adds a `RETIC-DE` entry to your display manager. `startx /usr/local/bin/retic-de-session` works too.
* **Just build:** `./build.sh` leaves the binary in `./build/retic-de`.
* **Check an install:** `retic-de --check` reports whether the config loads and the bridge answers.

**Setting up a LoRa radio (RNode) later:** plug it in, open the `RNS` panel, pick your band with the region button, pick the port with **`SER`**, and press **`SET LORA`** twice. That writes the radio interface into `~/.reticulum/config` and restarts the bridge on it. Other interface types (TCP, I2P, KISS TNCs and so on) are set up in that file the usual Reticulum way.

---

## Requirements

* **Go 1.22+** with CGo, plus the X11 and OpenGL development headers `raylib-go` needs:
  * Debian / Ubuntu: `sudo apt install golang libx11-dev libxcursor-dev libxrandr-dev libxinerama-dev libxi-dev libgl1-mesa-dev libegl1-mesa-dev libdrm-dev libgbm-dev libxkbcommon-dev libwayland-dev`
  * Arch: `sudo pacman -S go libx11 libxcursor libxrandr libxinerama libxi mesa libdrm libxkbcommon wayland`
  * FreeBSD: `sudo pkg install go pkgconf libX11 libXrandr libXinerama libXcursor libXi libXext libxkbcommon libglvnd mesa-libs python3 py312-cryptography py312-pyserial py312-sqlite3` (match the `py3XX-` prefix to your `python3` version)
* **Python 3.9+** with `rns` and `lxmf` (`pip install -r requirements.txt`). Without them the bridge still starts, but stays offline.
* **Optional tools** — each one only enables the feature next to it:

| Tool | Used for |
| :--- | :--- |
| `ffmpeg` | Voice memo recording, webcam capture, LoRa-compact image scaling |
| `ffplay`, `mpv` or `mplayer` | Voice memo playback |
| `parec`/`pacat` or `arecord`/`aplay` | Live voice calls (with `ffmpeg` + libopus they are compressed). On FreeBSD, `ffmpeg` alone handles calls through OSS (`/dev/dsp`) |
| `grim`, `scrot` or ImageMagick `import` | Screenshots |
| `wl-copy`, `xclip` or `xsel` | Clipboard |
| `gpsd` on `127.0.0.1:2947` | GPS position for alerts and the map |
| `rnsh` | Optional interop with the standard Reticulum remote shell |
| A `llama.cpp` server (or any OpenAI-compatible endpoint) | The `AI` panel |

---

## Panels

The dock on the right edge opens and closes panels. `F4` restores the default four-pane layout.

* **`RNS` — Mesh Telemetry (`MESH // TELEMETRY`)**
  * Interface status from `rnstatus` (`UP`/`DN`, RX/TX bytes, and where the interface reports them: noise floor, bitrate, airtime, channel load, battery).
  * Live announce stream with one-click **`+ADD PEER`**, and **`ANNOUNCE`** to announce yourself.
  * **`PROP HOST`**: host an LXMF propagation node. Your machine then stores mail for peers who are offline (up to `prop_store_mb` in `config.toml`, 500 MB by default) and hands it over when they sync, so an always-on station can be the mailbox for its local mesh. The line beside it shows stored messages, peers and how many have been delivered.
  * **`ACK:ON/OFF`** auto-responder: answers `/ping`, `/status`, and acknowledges other mail (see [Security Notes](#security-notes)).
  * **Radio setup.** Choose a band preset (`US915`, `US915_LR`, `EU868`, `EU433`, `AU915`, `AS923`, `CN470`) and the RNode's serial port (**`SER`**), then press **`SET LORA`** twice (the first press shows what will be written). This adds a `[[RETIC-DE RNode]]` interface with that frequency, bandwidth, spreading factor, coding rate and power to `~/.reticulum/config`, keeps the previous file as `config.retic-de.bak`, and restarts the bridge so the radio comes up. Region `OFF` removes it again.
* **`MSG` — LXMF Mail (`LXMF // ENCRYPTED DISPATCH`)**
  * Inbox with search, signature-verified badges, delivery state (`QUEUED` / `WAIT_PATH` / `SENT` / `DELIVERED` / `FAILED`), inline image and voice attachments, and `lxmf://` QR export (**`URI`**).
  * Composer with canned templates (**`TMPL`**), periodic auto-beacon (**`BCN`**), send via propagation node (**`VIA PROP`**), and a packet-size indicator (`[1-PKT]` vs `[LINK]`).
  * Outbox: mail to a peer with no known path is queued (**`Q(N)`**) and retried automatically for up to 48 hours; **`RETRY`** tries now.
  * Fetch waiting mail from a propagation node with **`PROP`** + **`SYNC`**.
* **`DM` — Live 1-on-1 Chat (`DM // LIVE CONTACT CHAT`)**
  * Persistent per-peer threads with unread markers and inline voice memos. Compatible with Sideband: an incoming message with no subject opens here.
  * Live voice calls to another `retic-de` node (**`CALL`** in `ADR`, then **`ANSWER`** / **`MUTE`** / **`HANGUP`** in the call bar). Calls use Opus at about 12 kbit/s when both ends have `ffmpeg` with libopus, and fall back to uncompressed audio otherwise; the call bar shows which.
* **`MCR` — Micron Browser & Host (`MICRON // NOMADNET NODE`)**
  * Fetches and renders NomadNet `.mu` pages (`nomad://<dest>:/page/index.mu`) with offline caching, **`BACK` / `FWD` / `HOME`**, bookmarks (**`+BM` / `-BM` / `BM(N)`**), form fields, and a raw source view (**`SRC`**).
  * **`HOST:ON`** serves your own pages from `~/.local/share/retic-de/pages/` and accepts `/post <title> | <body>` bulletins sent to you over LXMF.
* **`RRC` — Relay Chat (`RRC // RELAY COMMS`)**
  * **Group channels.** `/group #team alice bob` makes a channel from saved contacts (aliases or full addresses); `/add` and `/remove` change it, `/join #team` or **`CH`** switches channel, `/groups` lists them. Each line goes to every member as an LXMF message tagged with the channel, so it gets delivery receipts, retries and propagation-node storage, and members using Sideband or NomadNet still see it as a normal message. A message from a group you don't have creates it with the members it lists, so replies reach everyone; for a group you already have, a message can only add its sender, never change your list. Up to 16 members.
  * `#mesh` (or any channel that is not a group) is the classic mode: lines go to the one peer in `TO:` (**`PEER`** picks from announces).
* **`ADR` — Identity & Contacts (`ADR // IDENTITY & CONTACTS`)**
  * Your callsign, **`COPY ID`** (QR code and `retic-de://callsign@hash` card), **`SEND ID`**, reachability **`PING`**, discovered peers (**`SCAN`**, **`+ ADD`**, **`+ADD ALL`**), and backup/restore to a USB drive.
  * Per-contact settings for the selected contact, all off by default: **`SHELL`** (may open a remote shell on your machine, two presses to grant), **`PRIO`** (their mail always alerts) and **`MUTE`** (no sound for their mail). Contacts with a setting on are tagged in the list.
* **`SOS` — Emergency Alerts (`SOS // EMERGENCY BROADCASTS`)**
  * Opt-in alerts (`DISASTER`, `WEATHER`, `SOS`, `EVAC`, `PARANORMAL`, `ADVISORY`) and **`SOS MAYDAY`** with GPS position and Maidenhead grid, per-sender rate limiting, sirens and a flashing banner.
  * Optional low-battery alert and critical-battery auto-shutdown, each with a **`DRY-RUN`** button.
* **`XFR` — Files, Voice Memos & Dead-Drops (`XFR // FILE & PAYLOAD DROP`)**
  * **`FILES & VOX`:** send files up to 64 KB, pick a microphone (**`MIC:AUTO`**), record and send 12 kbps Opus voice memos (**`REC`**, **`PTT -> SEND`**, **`LEN:5s/8s/15s`**, **`PLAY VOX`**).
  * **`DEAD-DROPS`:** named text slots that you, or any peer by LXMF (`/drop <slot> <text>`, `/pickup <slot>`), can leave and collect.
* **`MAP` — Topology & Radar (`MAP // MESH HOP TOPOLOGY`)**
  * **`VIEW:HOPS`**: hop-ring view of known routes, plus Maidenhead grid, bearing and range for any message or alert that carried coordinates.
  * **`VIEW:GEO`**: a real map centred on your position (set it in `SOS`), with Sideband users who share their location shown by name and age (with their reported accuracy as a ring), alerts and pinned points. Zoom with **`+`**/**`-`** or the mouse wheel. Positions arrive in normal LXMF messages, including from Sideband telemetry collectors; position-only reports update the map without filling your inbox.
  * **Offline map tiles.** Put standard "slippy map" tiles in `~/.local/share/retic-de/tiles/{z}/{x}/{y}.png` (or `.jpg`; `RETIC_TILES_DIR` to use another folder) and the geographic view draws them; nothing is ever downloaded. Without tiles it draws a lat/lon grid. To get tiles, render them yourself from OpenStreetMap data (for example with TileMill or `mbutil` from an MBTiles file you are allowed to use) or use a provider that permits offline use. Do not bulk-download from `tile.openstreetmap.org`; its usage policy forbids it.
* **`AI` — Local Assistant (`AI // LLAMA.CPP OPERATOR`)**
  * Chats with a local OpenAI-compatible endpoint (default `http://127.0.0.1:8080/v1/chat/completions`). Your latest message, the field journal, and matching lines from files in `~/.local/share/retic-de/docs/` are added as context. Nothing leaves the machine unless you point it at a remote endpoint.
* **`CAM` — Screenshot & Webcam (`CAM // SCREENSHOT & WEBCAM`)**
  * Captures the screen or a webcam frame, optionally shrunk to a 320x240 greyscale JPEG for slow links (**`LORA:ON`**), then **`SHARE`** over LXMF or set as wallpaper (**`WALLPPR`**).
* **`NOT` — Field Journal (`NOT // JOURNAL & SCRATCH PAD`)**
  * Timestamped operator log with search, a pre-deployment checklist (**`CHKLIST`**), and forwarding to **`->MSG`**, **`->RRC`** or **`->SOS`**.
* **`TTY` — Diagnostics & Remote Shell (`SYS // RNPROBE & DIAGNOSTICS`)**
  * **`LOCAL TTY`:** runs a fixed set of diagnostic commands only (`rnstatus`, `rnpath`, `rnprobe`, `rnid`, `rnodeconf`, `uptime`, `ip`, `uname`), and can repeat one on a timer (**`CRON`**), logging to the journal.
  * **`REMOTE RNSH`:** a shell on another `retic-de` node over an encrypted link. **`HOST:ON`** lets your trusted contacts do the same to you. Read [Security Notes](#security-notes) first.

The **`PWR`** button (top right) exports or restores a backup, restarts the bridge, locks the screen, sets the lock passphrase, exits, reboots or powers off.

---

## Keyboard Shortcuts & CLI Flags

| Shortcut / Flag | Action |
| :--- | :--- |
| **`Ctrl+K`** or **`F9`** | Command palette (jump to a panel or trigger an action) |
| **`F1`** | Help overlay |
| **`F2`** | CRT scanlines on/off |
| **`F3`** | Cycle theme (`GREEN`, `AMBER`, `MONOCHROME`) |
| **`F4`** | Reset to the default four-pane layout |
| **`F5`** | Refresh telemetry, hardware status and topology |
| **`F6`** | Cycle wallpaper from `~/.local/share/retic-de/wallpapers/` |
| **`F12`** | Lock the screen (needs the passphrase to return; a plain cover if none is set) |
| **`Tab` / `Enter` / `Esc`** | Next field, submit, close dialog (`Esc` never quits; use **`PWR`**) |
| `--kiosk` / `--borderless` | No window decorations |
| `--check` | Check config, contacts and bridge socket, then exit |
| `--log <path>` / `--no-log` | Debug log location (default `~/.local/state/retic-de/debug.log`) or no log |

Set a lock passphrase with **`PWR`** → **`SET PASS`** (or `Ctrl+K` → *Set or Change Lock Passphrase*). With one set, `retic-de` starts locked and `F12` locks it. Without one, `F12` is only a privacy cover that `Enter` removes.

### Environment variables

| Variable | Effect |
| :--- | :--- |
| `RETIC_BRIDGE_SOCK` | Control socket path (UI and bridge; default `~/.reticulum/retic-de.sock`) |
| `RETIC_BRIDGE_SCRIPT` | Path to `bridge.py` for the UI to start |
| `RETIC_PYTHON` | Python interpreter the UI starts the bridge with (default `python3`, else `python3.X`) |
| `RETIC_CONFIG_FILE`, `RETIC_CONTACTS_FILE`, `RETIC_DM_THREADS_FILE`, `RETIC_NOTES_FILE` | Override where the UI keeps each file |
| `RETIC_LOG_FILE`, `RETIC_DEBUG=0` | Debug log path, or disable it |
| `RETIC_OUTBOX_TTL_S` | How long queued mail is retried (default 172800 = 48 h) |
| `RETIC_MAX_ATTACHMENT_BYTES` | Largest incoming attachment saved (default 8 MB) |
| `RETIC_TILES_DIR` | Folder of offline map tiles (`{z}/{x}/{y}.png`) for the geographic map |
| `RETIC_BACKUP_DIR` | Write backups here (and restore from here) instead of the first USB drive |
| `RETIC_VOICE_CODEC=pcm` | Never use Opus for calls (send and expect uncompressed audio) |
| `RETIC_VOICE_CAPTURE_CMD`, `RETIC_VOICE_PLAYBACK_CMD` | Replace the microphone / speaker command for calls: anything that writes / reads 8 kHz mono 16-bit PCM on stdout / stdin |

---

## Security Notes

* **Lock passphrase.** Stored only as a salted PBKDF2-SHA256 hash (600,000 rounds) in `config.toml`. Wrong guesses are slowed down after the third. Messages, alerts, battery protection and beacons keep running while locked, and an incoming emergency still sounds. The lock protects the screen, not the disk: anyone with a shell on the machine can still read your files. There is no recovery if you forget it; delete the `[security]` lines from `config.toml` to remove it.
* **Backups.** With a passphrase set, every file in a backup (including your identity key) is encrypted with AES-256-GCM using a key derived from it. Without one, backups are plain copies and the status line says so. Restoring an encrypted backup asks for its passphrase if it differs from your current one, and changes nothing if it is wrong.
* **Control socket.** `~/.reticulum/retic-de.sock` is owner-only (`0600`). Anything that can connect to it can send messages as you, so keep it that way.
* **Remote shell (`HOST:ON` in `TTY`).** Off by default. When on, a peer gets a shell as your user only if it has identified itself on the link *and* you have switched **`SHELL`** on for that contact in `ADR`. Saving a contact, including through **`+ADD ALL`**, grants nothing. With no such contacts everyone is refused, and switching `SHELL` off or deleting the contact revokes access immediately. In `contacts.toml` this is the line `trust = "shell"`. Only grant it to someone you would hand your keyboard to.
* **Voice calls.** Audio only starts after you press **`ANSWER`**; a caller cannot open your microphone.
* **What peers can write to your disk.** Attachments (`downloads/`, sanitised names, 8 MB cap), dead-drops (64 slots, 4 KB each) and, with Micron `HOST:ON`, `/post` bulletins (64 pages, 8 KB each). All are bounded and stay inside `~/.local/share/retic-de/`.
* **Dead-drops are not private.** Any peer who knows a slot name can read or overwrite it.
* **Auto-responder (`ACK:ON`).** Answers `/ping` with `[PONG]`, `/status` with a one-line node summary (uptime and counts), and anything else with `[ACK]`. At most one reply per sender every 5 seconds, and never in reply to another automated reply.
* **Critical-battery shutdown** runs `systemctl poweroff`. It is off until you set a threshold.

---

## Limitations

* **The band presets are starting points, not legal advice.** Check the frequency, power and duty-cycle rules where you operate, and what your board can actually output, before transmitting. The EU presets include a 10% airtime cap; the others have none.
* **`SET LORA` only manages its own interface.** If your config already has a hand-written interface on the same serial port, it refuses and tells you which one, rather than editing it. If a separate `rnsd` owns your radios, restart `rnsd` yourself after `SET LORA`.
* **Voice calls are still too heavy for typical LoRa.** With Opus a call needs about 12 kbit/s each way (it was about 160 uncompressed), which suits slow IP links and fast radio modems but not a few-kbit/s LoRa channel. Use voice memos there. Expect roughly a third of a second of delay.
* **Voice calls, remote shell and single-peer relay chat are `retic-de` to `retic-de`.** Group channels reach other LXMF apps as ordinary messages. Mail, direct chat and Micron pages interoperate with Sideband, NomadNet and other LXMF clients.
* **Linux or FreeBSD, on X11.** Wayland desktops work through XWayland. CI builds and tests every change on FreeBSD too, but nobody has run it on FreeBSD hardware with a radio yet.
* Not yet tested on real radio hardware by the automated tests; they cover the bridge logic and the UI helpers.

---

## FreeBSD

Install the packages listed under Requirements, then `./build.sh` and `sh ./install.sh` as on Linux (`install.sh` skips the systemd service and `retic-de` starts the bridge itself). Because `cryptography` comes from packages, give the bridge a venv that can see it: `python3 -m venv --system-site-packages ~/.venv/retic && ~/.venv/retic/bin/pip install -r requirements.txt`, and set `RETIC_PYTHON=~/.venv/retic/bin/python` so `retic-de` starts the bridge with it. Without `RETIC_PYTHON`, `retic-de` uses `python3`, or a versioned `python3.X` when there is no plain `python3`.

What differs from Linux:

* **Python's `sqlite3` module is a separate package** (`py312-sqlite3`); LXMF won't import without it, and the bridge would stay offline.
* **Radios** show up as `/dev/cuaU0`, `/dev/cuaU1`, ... Your user needs to be in the `dialer` group to open them (`sudo pw groupmod dialer -m $USER`).
* **Audio** goes through OSS: pick `OSS Default` (or a numbered `/dev/dspN`) in the audio device list. Voice memos and calls need `ffmpeg`.
* **Battery** comes from `hw.acpi.battery.*` instead of `/sys`.
* **Power off / reboot** run `shutdown -p now` / `shutdown -r now`, which works for root and members of the `operator` group.
* **`build.sh install`** puts the X session entry in `/usr/local/share/xsessions` and uses `doas` when `sudo` isn't installed.

---

## File Locations

| Path | Purpose |
| :--- | :--- |
| `~/.config/retic-de/config.toml` | Layout, callsign, theme, LoRa region, LLM endpoint, alert settings, bookmarks |
| `~/.config/retic-de/contacts.toml` | Saved contacts (`alias`, `dest`, `note`, `mute`, `priority`, `trust`) |
| `~/.reticulum/config` | Reticulum's own configuration (interfaces, radios). `SET LORA` edits one marked block in it and saves the previous version as `config.retic-de.bak`. |
| `~/.reticulum/retic_de_identity` | Your Reticulum / LXMF identity keys. **Back this up; losing it means a new address.** |
| `~/.reticulum/retic-de.sock` | Control socket between `retic-de` and `bridge.py` |
| `~/.local/share/retic-de/history/` | Inbox, DM threads, relay chat and outbox |
| `~/.local/share/retic-de/downloads/` | Received attachments |
| `~/.local/share/retic-de/captures/`, `voice/` | Your screenshots, webcam frames and voice memos |
| `~/.local/share/retic-de/pages/` | Micron pages you host (`HOST:ON` in `MCR`) |
| `~/.local/share/retic-de/micron_cache/` | Offline copies of fetched Micron pages |
| `~/.local/share/retic-de/drops/` | Dead-drop slots |
| `~/.local/share/retic-de/docs/` | Reference text for the `AI` panel |
| `~/.local/share/retic-de/wallpapers/` | Wallpapers for `F6` |
| `~/.local/share/retic-de/tiles/` | Offline map tiles for `MAP` → `VIEW:GEO` |
| `~/.local/share/retic-de/history/positions.json` | Latest known position of each peer (kept 7 days) |
| `~/.local/share/retic-de/history/groups.json` | Group channels and their members |
| `~/.local/share/retic-de/journal.txt` | Field journal (`NOT`) |
| `~/.local/share/retic-de/bridge.log` | Output of a bridge started by the UI. With the systemd unit, use `journalctl --user -u retic-de-bridge` instead. |
| `~/.local/state/retic-de/debug.log` | UI debug log |

---

## Troubleshooting

* **Top bar says `SOCK:DOWN`.** The bridge is not answering. Check `bridge.log` or `journalctl --user -u retic-de-bridge`; the usual cause is `rns` / `lxmf` not installed for the `python3` the service uses.
* **`RNS: rnstatus ...` in the telemetry panel.** The `rnstatus` tool is missing or cannot reach Reticulum. Messaging can still work; only the interface list is affected.
* **Mail stuck at `WAIT_PATH`.** No route to that address yet. It is retried automatically; it goes out once the peer announces or a path is found.
* **Black or missing window.** Try `LIBGL_ALWAYS_SOFTWARE=1 retic-de`.

---

## Development

```sh
go vet ./... && go test ./...                 # Go unit tests
python3 -m unittest discover -s tests -v      # bridge tests (no radio or network needed)
```

The bridge tests run with Reticulum switched off inside a temporary `HOME`; the few that need the real `rns` / `lxmf` modules are skipped when those are not installed. CI (`.github/workflows/ci.yml`) runs both suites plus `gofmt` and a full build. Changes are listed in [`CHANGELOG.md`](CHANGELOG.md).

Layout:

* `cmd/retic-de/` is the UI. `main.go` has start-up, the window and overlays; each panel's drawing is in `panel_<name>.go` (for example `panel_alerts.go`) next to its logic in `<name>.go` (`alerts.go`); shared widgets are in `ui.go`.
* `cmd/retic-bridge/bridge.py` is the bridge.
* `packaging/` holds the X session files, `tests/` the bridge tests.

---

## License

[MIT](LICENSE). `retic-de` depends on [raylib-go](https://github.com/gen2brain/raylib-go), [Reticulum](https://github.com/markqvist/Reticulum) and [LXMF](https://github.com/markqvist/LXMF), which are installed separately and carry their own licenses.
