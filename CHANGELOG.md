# Changelog

## Unreleased

### Added
- **FreeBSD support.** USB radios on `/dev/cuaU*` are found by the scanner,
  the setup wizard and `SET LORA`; voice memos and calls use OSS
  (`/dev/dsp`) through `ffmpeg`; battery level comes from
  `hw.acpi.battery.*`; power off and reboot use `shutdown(8)`; the bridge
  starts with a versioned `python3.X` (or `$RETIC_PYTHON`) when there is no `python3`.
  `install.sh` is now plain `sh`, and `build.sh install` uses
  `/usr/local/share/xsessions` and `doas`. CI builds and tests every change
  in a FreeBSD VM.

### Fixed
- The power menu's status line was drawn below its box and cut off.
- **Alerts no longer default to a made-up position.** Earlier versions used
  `26.0523, -80.1439` as the default location, so an SOS or beacon sent
  without a GPS fix reported that spot as yours. There is now no default;
  alerts say "position unknown" until you set one, and the sample value is
  removed from existing configs on start.
- First run without a config file left the LoRa region and the AI endpoint
  blank (the top bar showed an empty `|  |` field). Defaults now apply.
- Pressing `Esc` with no dialog open quit the whole workbench (and the X
  session when run as one). It no longer does.
- **UI stopped updating after 200 events.** Poll cursors were list indexes into
  lists capped at 100-200 entries, so once a list filled up nothing new was
  ever delivered to the workbench (announces, mail, alerts, receipts, RRC).
  Cursors are now sequence numbers that survive trimming and deletion.
- **Bridge restarts are picked up.** The bridge reports a session id; the
  workbench resets its cursors when it changes instead of waiting forever.
- **Outbox could lose messages** queued while a retry pass was running. Retries
  now back off (8 s to 10 min) and a message expires after 48 h
  (`RETIC_OUTBOX_TTL_S`) instead of after 12 tries (about 96 seconds).
- Failed deliveries were reported as `SENT`; they are now `FAILED`.
- A redelivered LXMF message was stored and answered twice.
- The bridge did not exit on SIGTERM while LXMF stamp workers were running.
- A second bridge on the same socket silently replaced the first.
- The workbench never restarted a bridge that died; it now retries (at most
  twice a minute) and waits for the old process to exit on a manual restart.
- "Restart bridge" ran `pkill -f bridge.py`, which could kill unrelated
  programs. It now uses the systemd unit or a `shutdown` socket command.
- `rnstatus` could freeze the window indefinitely; it is limited to 4 s.
- DM history could be written by several goroutines at once and was not
  reliably flushed on exit. Config, contacts and DM history are written
  atomically.
- History replay at startup no longer pops the DM panel open.
- **No more invented data.** A fresh install used to show made-up inbox
  messages marked signature-verified, fake "UP" interfaces with byte
  counters when `rnstatus` failed, and fake announces, peers, relay chat
  lines, a fake Micron page and bookmarks. All of it is gone; panels start
  empty and say why.
- Two sample contacts were written into the real `contacts.toml` on first
  run (and so into the remote-shell allowlist). They are no longer created,
  and are removed from existing installs on start, as are the sample Micron
  bookmarks.
- "Copy ID" exported the RNS transport id (or a fake one) as your address
  when the bridge was offline; it now reports that no address is available.
- `prune_peers` compared `HH:MM:SS` strings and misbehaved around midnight.
- `./build.sh install` referenced `packaging/` files that did not exist.
- `go.mod` required Go 1.27.4 although the code builds with 1.22.

### Security
- **Remote shell host was open to the whole mesh when the contact list was
  empty**, and matched contacts against the wrong kind of hash otherwise.
  It is now fail-closed with exact, full-length matching, and contact changes
  are pushed to the bridge immediately.
- **A caller could start your microphone** by sending the "accept" control
  packet on a call you had not answered.
- Control socket is created `0600` (was `0660`, set after bind).
- Attachment names supplied by the sender are sanitised; attachment size is
  capped (`RETIC_MAX_ATTACHMENT_BYTES`, default 8 MB).
- `/post` bulletins are bounded in size, name length and count.
- Micron page serving and the Micron cache can no longer be pointed outside
  their directories (including through symlinks).
- Config and contacts files are written `0600`.

### Changed
- Visual polish: button labels are centred consistently, dock labels are
  centred, the selected contact is highlighted, the help overlay is a clean
  two-column key list (and current), the power menu lost its dead space, the
  map labels its hop rings and says when it has no routes, the AI panel
  explains itself when empty, and `F12` is described as a screen cover.

### Added
- **Peer locations and a geographic map.** Sideband location telemetry in
  LXMF messages (direct and from collectors) is decoded, kept per peer for 7
  days, and shown on a new `MAP` → `VIEW:GEO`: Web Mercator, centred on you,
  zoomable, with names, age and accuracy. Position-only reports no longer
  create empty inbox messages.
- **Offline map tiles** from `~/.local/share/retic-de/tiles/{z}/{x}/{y}.png`
  (`RETIC_TILES_DIR`), with a lat/lon grid when there are none. Nothing is
  downloaded.
- **Group channels.** `/group #name alias alias` in relay chat, then
  `/add`, `/remove`, `/join`, `/groups`, and a `CH` button to switch.
  Lines go to each member as LXMF messages tagged with the channel (so
  receipts, retries and propagation nodes apply, and other LXMF apps still
  show them). Groups are kept by the bridge in `history/groups.json`; an
  unknown group is learned from its first message, but a message can never
  rewrite a group you already have.
- **Host a propagation node.** `PROP HOST` in the RNS panel turns this
  station into an LXMF propagation node that stores mail for offline peers
  (500 MB cap by default, `prop_store_mb`) and delivers it when they sync.
  The setting is kept in `config.toml` and re-applied to every new bridge.
- **First-run setup wizard.** Callsign, optional lock passphrase, radio
  (port scan, band guessed from the time zone, writes the RNode interface
  and restarts the bridge), then announce. Opens when there is no config
  file yet; rerun it from the command palette.
- **Passphrase lock.** Set one in `PWR` → `SET PASS`. With it, retic-de starts
  locked and `F12` locks; without it, `F12` stays a plain cover. The lock is a
  full-screen mode, so nothing underneath receives clicks or keys. Background
  work (messages, alerts, battery protection, beacons) keeps running.
- **Encrypted backups.** With a passphrase set, every backup file is
  AES-256-GCM encrypted. Restore decrypts everything before writing, asks for
  the backup's passphrase if needed, and changes nothing on a wrong one.
  `RETIC_BACKUP_DIR` picks where backups go.
- **Compressed voice calls.** Calls use Opus (8 kbit/s, 60 ms frames, three
  frames per packet): about 12 kbit/s on the link instead of about 160.
  Each end announces what it can play, so a call with an older version, or
  with a machine that lacks ffmpeg/libopus, still works uncompressed. Lost
  packets cause a short gap instead of breaking the stream.
- **Per-contact rights.** `SHELL`, `PRIO` and `MUTE` buttons in `ADR` for the
  selected contact. Remote-shell access now has to be granted per contact
  (`trust = "shell"` in `contacts.toml`); being a saved contact is no longer
  enough. **Upgrade note:** existing contacts start without shell access, so
  re-grant it where you want it.
- **`SET LORA` now configures the radio.** It writes a real RNode interface
  (port, frequency, bandwidth, spreading factor, coding rate, power) for the
  chosen band into the Reticulum config and restarts the bridge on it. It
  used to write only a comment. Only a clearly marked block is touched, the
  previous file is kept as `config.retic-de.bak`, the port is stored by its
  stable `/dev/serial/by-id` name, an interface you wrote yourself on the
  same port is never modified, and region `OFF` removes the block. The
  button takes two presses.
- `/ping` and `/status` auto-responder commands (documented but missing),
  rate limited per sender.
- Test suites for the bridge and for the Go helpers, plus CI.
- `packaging/` X session files, `requirements.txt`, `.gitignore`.
