#!/usr/bin/env python3
import bisect
import json
import os
import shlex
import signal
import socket
import stat
import struct
import subprocess
import sys
import threading
import time
from pathlib import Path

try:
    import RNS
    import LXMF
    HAS_RNS = True
except Exception as exc:
    RNS = None
    LXMF = None
    HAS_RNS = False
    _RNS_IMPORT_ERR = str(exc)


def default_sock_path() -> str:
    env_sock = os.environ.get("RETIC_BRIDGE_SOCK", "").strip()
    if env_sock:
        return env_sock
    home = os.environ.get("HOME") or str(Path.home())
    return os.path.join(home, ".reticulum", "retic-de.sock")


def default_data_dir() -> str:
    home = os.environ.get("HOME") or str(Path.home())
    return os.path.join(home, ".local", "share", "retic-de")


def default_rns_dir() -> str:
    home = os.environ.get("HOME") or str(Path.home())
    return os.path.join(home, ".reticulum")


# Tunables (override through the environment for unusual deployments).
OUTBOX_TTL_S = float(os.environ.get("RETIC_OUTBOX_TTL_S", str(48 * 3600)))
OUTBOX_RETRY_MIN_S = 8.0
OUTBOX_RETRY_MAX_S = 600.0
MAX_ATTACHMENT_BYTES = int(os.environ.get("RETIC_MAX_ATTACHMENT_BYTES", str(8 * 1024 * 1024)))
MAX_BULLETINS = 64
MAX_BULLETIN_BYTES = 8192
AUTO_REPLY_MIN_INTERVAL_S = 5.0
RNS_HASH_HEX_LEN = 32  # 16-byte truncated destination / identity hashes


def is_hex(text: str) -> bool:
    return bool(text) and all(ch in "0123456789abcdefABCDEF" for ch in text)


def clean_hash(text) -> str:
    return str(text or "").strip().strip("<>").lower()


def safe_slot(text: str, default: str = "general") -> str:
    return "".join(ch for ch in (text or "").lower() if ch.isalnum() or ch in "-_")[:32] or default


def safe_filename(name, default: str = "attachment.bin") -> str:
    """Reduce a peer-supplied attachment name to a harmless basename."""
    if isinstance(name, (bytes, bytearray)):
        name = bytes(name).decode("utf-8", errors="replace")
    name = os.path.basename(str(name or "").replace("\\", "/"))
    name = "".join(ch if (ch.isalnum() and ch.isascii()) or ch in "._-" else "_" for ch in name)
    name = name.lstrip(".")[:80]
    return name or default


# LoRa presets applied by SET LORA.  Keep in step with loraRegionSummary() in
# cmd/retic-de/main.go (tests/test_bridge.py checks that they agree).
# airtime_limit_long is a duty-cycle cap in percent, set where the band has one.
LORA_PRESETS = {
    "US915":    {"frequency": 914875000, "bandwidth": 125000, "spreadingfactor": 8,  "codingrate": 5, "txpower": 22},
    "US915_LR": {"frequency": 915000000, "bandwidth": 125000, "spreadingfactor": 10, "codingrate": 5, "txpower": 22},
    "EU868":    {"frequency": 869525000, "bandwidth": 125000, "spreadingfactor": 8,  "codingrate": 5, "txpower": 14, "airtime_limit_long": 10},
    "EU433":    {"frequency": 433600000, "bandwidth": 125000, "spreadingfactor": 8,  "codingrate": 5, "txpower": 10, "airtime_limit_long": 10},
    "AU915":    {"frequency": 925875000, "bandwidth": 250000, "spreadingfactor": 9,  "codingrate": 5, "txpower": 20},
    "AS923":    {"frequency": 920500000, "bandwidth": 125000, "spreadingfactor": 8,  "codingrate": 5, "txpower": 16},
    "CN470":    {"frequency": 470300000, "bandwidth": 125000, "spreadingfactor": 9,  "codingrate": 5, "txpower": 17},
}
LORA_OFF = "OFF"
RNODE_SECTION = "RETIC-DE RNode"
RNODE_BLOCK_BEGIN = "# >>> retic-de managed RNode interface (set with SET LORA; edits here are overwritten)"
RNODE_BLOCK_END = "# <<< retic-de managed RNode interface"
_LEGACY_LORA_MARKER = "# RETIC-DE LORA REGION"
_RNODE_KEY_ORDER = ("frequency", "bandwidth", "txpower", "spreadingfactor", "codingrate", "airtime_limit_long")


class LoraConfigError(Exception):
    """A problem the operator has to fix; the message is shown in the UI."""


def lora_preset_summary(region: str) -> str:
    pr = LORA_PRESETS[region]
    return (
        f"{region}: {pr['frequency'] / 1e6:.3f} MHz | BW {pr['bandwidth'] // 1000}kHz | "
        f"SF{pr['spreadingfactor']} | CR 4:{pr['codingrate']} | {pr['txpower']}dBm"
    )


def _load_configobj():
    """Reticulum's own config parser (it ships a copy), so we read the file
    exactly the way Reticulum will."""
    try:
        from RNS.vendor.configobj import ConfigObj
        return ConfigObj
    except Exception:
        try:
            from configobj import ConfigObj
            return ConfigObj
        except Exception:
            return None


IS_FREEBSD = sys.platform.startswith("freebsd")


def have_tool(name):
    return subprocess.call(["which", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0


def oss_devices():
    """OSS audio devices (FreeBSD): /dev/dsp plus numbered units."""
    devs = []
    if os.path.exists("/dev/dsp"):
        devs.append("/dev/dsp")
    devs.extend(str(p) for p in sorted(Path("/dev").glob("dsp[0-9]*")))
    return devs


def default_audio_sources():
    if IS_FREEBSD:
        return ["oss:/dev/dsp|OSS Default"]
    return ["pulse:default|Pulse Default", "alsa:default|ALSA Default"]


def list_serial_ports():
    ports = []
    # FreeBSD names USB serial adapters cuaU* (the call-out side of ttyU*).
    for pat in ("/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cuaU*", "/dev/cu.usb*"):
        ports.extend(sorted(Path("/").glob(pat.lstrip("/"))))
    return [str(p) for p in ports]


def stable_serial_path(port: str, by_id_dir: str = "/dev/serial/by-id") -> str:
    """Prefer the /dev/serial/by-id name: ttyUSB0 can become ttyUSB1 after a
    replug or reboot, the by-id link always points at the same adapter."""
    try:
        target = os.path.realpath(port)
        for entry in sorted(os.listdir(by_id_dir)):
            cand = os.path.join(by_id_dir, entry)
            if os.path.realpath(cand) == target:
                return cand
    except OSError:
        pass
    return port


def _strip_managed_lora_blocks(lines):
    """Drop our managed block and the comment block older versions wrote."""
    out = []
    skipping = False
    i = 0
    while i < len(lines):
        stripped = lines[i].strip()
        if skipping:
            if stripped == RNODE_BLOCK_END:
                skipping = False
            i += 1
            continue
        if stripped == RNODE_BLOCK_BEGIN:
            skipping = True
            if out and not out[-1].strip():
                out.pop()  # the separating blank line we put in front of it
            i += 1
            continue
        if stripped == _LEGACY_LORA_MARKER:
            i += 1
            if i < len(lines) and lines[i].strip().startswith("# region="):
                i += 1
            continue
        out.append(lines[i])
        i += 1
    if skipping:
        raise LoraConfigError("managed RNode block in the Reticulum config has no end marker; fix it by hand")
    while out and not out[-1].strip():
        out.pop()
    return out


def _is_top_section(line: str) -> bool:
    st = line.strip()
    return st.startswith("[") and not st.startswith("[[") and st.endswith("]")


def render_rnode_config(text: str, region: str, port: str) -> str:
    """Return the Reticulum config text with our RNode interface set to the
    given preset on the given port (or removed, for region OFF).

    Only our own clearly marked block is touched; every other line of the
    operator's config is left byte-for-byte as it was.
    """
    region = (region or "").strip().upper()
    if region != LORA_OFF and region not in LORA_PRESETS:
        raise LoraConfigError(f"unknown LoRa region {region!r}")
    lines = _strip_managed_lora_blocks(text.splitlines())

    ConfigObj = _load_configobj()
    if ConfigObj is None:
        raise LoraConfigError("Reticulum (rns) is not installed for this Python")
    try:
        current = ConfigObj(list(lines))
    except Exception as exc:
        raise LoraConfigError(f"Reticulum config does not parse ({exc}); not touching it")

    interfaces = current.get("interfaces")
    if interfaces is not None and not hasattr(interfaces, "keys"):
        raise LoraConfigError("Reticulum config has a malformed [interfaces] section")

    if region != LORA_OFF:
        if not port:
            raise LoraConfigError("no serial port selected")
        want = os.path.realpath(port)
        for name in (interfaces.keys() if interfaces is not None else []):
            sect = interfaces[name]
            if not hasattr(sect, "get"):
                continue
            if name == RNODE_SECTION:
                raise LoraConfigError(f"the config already has its own [[{RNODE_SECTION}]] section; rename or remove it")
            other_port = str(sect.get("port") or "")
            if other_port and os.path.realpath(other_port) == want:
                raise LoraConfigError(
                    f"{port} is already used by interface [[{name}]] in the Reticulum config; "
                    "edit that section by hand or remove it first"
                )

        preset = LORA_PRESETS[region]
        block = ["  " + RNODE_BLOCK_BEGIN, f"  [[{RNODE_SECTION}]]", "    type = RNodeInterface", "    enabled = yes", f"    port = {port}"]
        block += [f"    {key} = {preset[key]}" for key in _RNODE_KEY_ORDER if key in preset]
        block.append("  " + RNODE_BLOCK_END)

        start = next((i for i, ln in enumerate(lines) if ln.strip() == "[interfaces]"), None)
        if start is None:
            lines += ["", "[interfaces]"] + block
        else:
            end = next((i for i in range(start + 1, len(lines)) if _is_top_section(lines[i])), len(lines))
            insert_at = end
            while insert_at > start + 1 and not lines[insert_at - 1].strip():
                insert_at -= 1
            tail = lines[insert_at:]
            lines = lines[:insert_at] + [""] + block + ([""] if tail and tail[0].strip() else []) + tail

        # Read it back the way Reticulum will before anything is written.
        try:
            check = ConfigObj(list(lines))
            sect = check["interfaces"][RNODE_SECTION]
            ok = sect.get("type") == "RNodeInterface" and sect.get("port") == port and int(sect.get("frequency")) == preset["frequency"]
        except Exception as exc:
            raise LoraConfigError(f"generated config does not parse ({exc}); nothing written")
        if not ok:
            raise LoraConfigError("generated config did not read back correctly; nothing written")

    return "\n".join(lines) + "\n"


def write_rnode_config(cfg_file: str, region: str, port: str) -> bool:
    """Apply render_rnode_config to cfg_file. Returns True if the file changed.
    The previous version is kept next to it as config.retic-de.bak."""
    if not os.path.isfile(cfg_file):
        raise LoraConfigError(f"{cfg_file} does not exist yet; start Reticulum once so it creates it")
    with open(cfg_file, "r", encoding="utf-8") as cf:
        old = cf.read()
    new = render_rnode_config(old, region, port)
    if new == old:
        return False
    mode = stat.S_IMODE(os.stat(cfg_file).st_mode)
    with open(cfg_file + ".retic-de.bak", "w", encoding="utf-8") as bf:
        bf.write(old)
    os.chmod(cfg_file + ".retic-de.bak", mode)
    tmp = cfg_file + ".retic-de.tmp"
    with open(tmp, "w", encoding="utf-8") as tf:
        tf.write(new)
        tf.flush()
        os.fsync(tf.fileno())
    os.chmod(tmp, mode)
    os.replace(tmp, cfg_file)
    return True


# ---------------------------------------------------------------------------
# Voice call codec
#
# Calls used to send raw 8 kHz PCM: 320 bytes every 20 ms, about 128 kbit/s
# before Reticulum's own per-packet overhead.  When both ends can, they now
# send Opus instead: 8 kbit/s, 60 ms frames, three frames per packet.
#
# ffmpeg does the encoding and decoding (it is already used for voice memos),
# which means talking Ogg to it.  The Ogg framing never goes on the air: the
# sender unwraps the encoder's output into bare Opus frames, and the receiver
# wraps what it gets back into a fresh Ogg stream for its decoder.  That keeps
# packets small and means a lost packet can never take the stream headers
# with it.
# ---------------------------------------------------------------------------
VOICE_RATE = 8000
VOICE_OPUS_BITRATE = 8000
VOICE_OPUS_FRAME_MS = 60
VOICE_OPUS_FRAMES_PER_PACKET = 3
VOICE_CODECS_LOCAL_PCM = "pcm"
VOICE_CODEC_OPUS = "opus"
VOICE_OPUS_MAX_PAYLOAD = 380  # stays inside one Reticulum link packet


def _ogg_crc_table():
    table = []
    for i in range(256):
        r = i << 24
        for _ in range(8):
            r = ((r << 1) ^ 0x04C11DB7) if r & 0x80000000 else (r << 1)
        table.append(r & 0xFFFFFFFF)
    return table


_OGG_CRC = _ogg_crc_table()


def ogg_crc(data: bytes) -> int:
    crc = 0
    for b in data:
        crc = ((crc << 8) & 0xFFFFFFFF) ^ _OGG_CRC[((crc >> 24) & 0xFF) ^ b]
    return crc


def ogg_page(serial: int, seq: int, granule: int, packet: bytes, flags: int = 0) -> bytes:
    """One Ogg page holding exactly one packet."""
    lacing = [255] * (len(packet) // 255) + [len(packet) % 255]
    if len(lacing) > 255:
        raise ValueError("packet too large for a single Ogg page")
    head = b"OggS" + struct.pack("<BBqIII", 0, flags, granule, serial, seq, 0) + bytes([len(lacing)]) + bytes(lacing)
    crc = ogg_crc(head + packet)
    return head[:22] + struct.pack("<I", crc) + head[26:] + packet


class OggPacketReader:
    """Incrementally splits an Ogg byte stream into its packets."""

    def __init__(self):
        self.buf = bytearray()
        self.partial = bytearray()

    def feed(self, data: bytes):
        self.buf += data
        packets = []
        while True:
            start = self.buf.find(b"OggS")
            if start < 0:
                del self.buf[:max(0, len(self.buf) - 3)]
                break
            if start:
                del self.buf[:start]
            if len(self.buf) < 27:
                break
            nseg = self.buf[26]
            if len(self.buf) < 27 + nseg:
                break
            lacing = self.buf[27:27 + nseg]
            body_len = sum(lacing)
            total = 27 + nseg + body_len
            if len(self.buf) < total:
                break
            pos = 27 + nseg
            for seg in lacing:
                self.partial += self.buf[pos:pos + seg]
                pos += seg
                if seg < 255:
                    packets.append(bytes(self.partial))
                    self.partial = bytearray()
            del self.buf[:total]
        return packets


class OggOpusWriter:
    """Builds the Ogg Opus stream handed to the decoder from bare frames."""

    def __init__(self, serial: int = 0x52444531, frame_ms: int = VOICE_OPUS_FRAME_MS):
        self.serial = serial
        self.seq = 0
        self.granule = 0
        self.frame_samples = 48 * frame_ms  # Ogg Opus always counts at 48 kHz

    def headers(self) -> bytes:
        head = b"OpusHead" + struct.pack("<BBHIhB", 1, 1, 0, VOICE_RATE, 0, 0)
        vendor = b"retic-de"
        tags = b"OpusTags" + struct.pack("<I", len(vendor)) + vendor + struct.pack("<I", 0)
        out = ogg_page(self.serial, 0, 0, head, flags=0x02) + ogg_page(self.serial, 1, 0, tags)
        self.seq = 2
        return out

    def frame(self, packet: bytes) -> bytes:
        self.granule += self.frame_samples
        page = ogg_page(self.serial, self.seq, self.granule, packet)
        self.seq += 1
        return page


def pack_opus_frames(seq: int, frames) -> bytes:
    """seq (2 bytes) + [length (1 byte) + frame]..., for one link packet."""
    out = bytearray(struct.pack(">H", seq & 0xFFFF))
    for fr in frames:
        if not 0 < len(fr) <= 255:
            raise ValueError("opus frame size out of range")
        out.append(len(fr))
        out += fr
    return bytes(out)


def unpack_opus_frames(payload: bytes):
    """Inverse of pack_opus_frames; returns (seq, frames) or None if the
    payload is malformed (it comes from the network)."""
    if len(payload) < 3:
        return None
    seq = struct.unpack(">H", payload[:2])[0]
    frames = []
    pos = 2
    while pos < len(payload):
        ln = payload[pos]
        pos += 1
        if ln == 0 or pos + ln > len(payload):
            return None
        frames.append(payload[pos:pos + ln])
        pos += ln
    if not frames or len(frames) > 16:
        return None
    return seq, frames


def opus_seq_newer(seq: int, last: int) -> bool:
    """True if seq comes after last in 16-bit wrap-around order."""
    return last < 0 or 0 < ((seq - last) & 0xFFFF) < 0x8000


def voice_opus_encode_cmd():
    return [
        # probesize/analyzeduration: without them ffmpeg sits on the first
        # two seconds of microphone audio before it emits anything.
        "ffmpeg", "-loglevel", "quiet", "-probesize", "32", "-analyzeduration", "0",
        "-f", "s16le", "-ar", str(VOICE_RATE), "-ac", "1", "-i", "pipe:0",
        "-c:a", "libopus", "-b:a", str(VOICE_OPUS_BITRATE), "-vbr", "off",
        "-application", "voip", "-frame_duration", str(VOICE_OPUS_FRAME_MS),
        "-f", "ogg", "-page_duration", "1", "-flush_packets", "1", "pipe:1",
    ]


def voice_opus_decode_cmd():
    return [
        "ffmpeg", "-loglevel", "quiet", "-fflags", "nobuffer", "-flags", "low_delay",
        "-probesize", "32", "-analyzeduration", "0",
        "-f", "ogg", "-i", "pipe:0",
        "-f", "s16le", "-ar", str(VOICE_RATE), "-ac", "1", "-flush_packets", "1", "pipe:1",
    ]


_OPUS_AVAILABLE = None


def voice_opus_available() -> bool:
    """ffmpeg with libopus is needed on this end to send or play Opus."""
    global _OPUS_AVAILABLE
    if os.environ.get("RETIC_VOICE_CODEC", "").strip().lower() == "pcm":
        return False  # operator asked for uncompressed audio
    if _OPUS_AVAILABLE is None:
        try:
            out = subprocess.run(
                ["ffmpeg", "-hide_banner", "-encoders"],
                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=10,
            ).stdout.decode("utf-8", errors="ignore")
            _OPUS_AVAILABLE = "libopus" in out
        except Exception:
            _OPUS_AVAILABLE = False
    return _OPUS_AVAILABLE


GROUP_FIELD_TYPE = "retic-de/group"


def HAS_LXMF_CONST(fields) -> bool:
    return LXMF is not None and getattr(LXMF, "FIELD_CUSTOM_TYPE", None) in fields
MAX_GROUP_MEMBERS = 16


def clean_channel(name) -> str:
    """'#Team!' -> '#team'; '' -> ''."""
    body = "".join(ch for ch in str(name or "").strip().lstrip("#").lower() if ch.isalnum() or ch in "-_")[:32]
    return "#" + body if body else ""


def clean_member_list(items, exclude=()):
    out = []
    for it in items if isinstance(items, (list, tuple)) else []:
        h = clean_hash(it)
        if len(h) == RNS_HASH_HEX_LEN and is_hex(h) and h not in exclude and h not in out:
            out.append(h)
    return out[:MAX_GROUP_MEMBERS]


# Sideband telemetry (LXMF FIELD_TELEMETRY = 0x02, FIELD_TELEMETRY_STREAM =
# 0x03): a msgpack map of sensor id -> packed reading. The location sensor
# (id 0x02) packs [lat, lon, alt, speed, bearing, accuracy, last_update] with
# the first six as big-endian ints scaled by 1e6, 1e6, 1e2, 1e2, 1e2, 1e2
# (see sideband/sense.py, Location.pack). We only read locations.
SB_FIELD_TELEMETRY = 0x02
SB_FIELD_TELEMETRY_STREAM = 0x03
SB_SID_TIME = 0x01
SB_SID_LOCATION = 0x02
MAX_PEER_POSITIONS = 256
PEER_POSITION_MAX_AGE_S = 7 * 24 * 3600


def _msgpack_unpackb(raw):
    try:
        from RNS.vendor import umsgpack
    except Exception:
        import msgpack as umsgpack  # pragma: no cover
    return umsgpack.unpackb(raw)


def parse_sideband_location(packed):
    """Packed Sideband telemetry -> {lat, lon, ...} or None."""
    try:
        tel = _msgpack_unpackb(packed) if isinstance(packed, (bytes, bytearray)) else packed
        if not isinstance(tel, dict):
            return None
        loc = tel.get(SB_SID_LOCATION)
        if not isinstance(loc, (list, tuple)) or len(loc) < 6:
            return None
        lat = struct.unpack("!i", bytes(loc[0]))[0] / 1e6
        lon = struct.unpack("!i", bytes(loc[1]))[0] / 1e6
        if not (-90.0 <= lat <= 90.0 and -180.0 <= lon <= 180.0) or (lat == 0.0 and lon == 0.0):
            return None
        out = {
            "lat": round(lat, 6), "lon": round(lon, 6),
            "alt": struct.unpack("!i", bytes(loc[2]))[0] / 1e2,
            "speed": struct.unpack("!I", bytes(loc[3]))[0] / 1e2,
            "bearing": struct.unpack("!i", bytes(loc[4]))[0] / 1e2,
            "acc": struct.unpack("!H", bytes(loc[5]))[0] / 1e2,
        }
        ts = loc[6] if len(loc) > 6 else None
        if not isinstance(ts, (int, float)) or ts <= 0:
            ts = tel.get(SB_SID_TIME)
        out["ts"] = int(ts) if isinstance(ts, (int, float)) and ts > 0 else int(time.time())
        return out
    except Exception:
        return None


class SeqLog:
    """Bounded in-memory log addressed by monotonic sequence numbers.

    The UI polls with "give me everything since cursor N".  Cursors used to be
    plain list indexes, which stopped advancing as soon as a list reached its
    size cap (the list was trimmed, so len() never grew past the cap and every
    later slice came back empty).  Sequence numbers keep growing when old
    entries are trimmed or deleted, so a cursor always stays meaningful.
    """

    def __init__(self, cap: int):
        self.cap = cap
        self.items = []
        self.seqs = []
        self.next_seq = 0

    def __len__(self):
        return len(self.items)

    def __iter__(self):
        return iter(self.items)

    def append(self, item):
        self.items.append(item)
        self.seqs.append(self.next_seq)
        self.next_seq += 1
        extra = len(self.items) - self.cap
        if extra > 0:
            del self.items[:extra]
            del self.seqs[:extra]

    def since(self, cursor: int):
        """Return (entries with seq >= cursor, next cursor)."""
        if cursor < 0 or cursor > self.next_seq:
            cursor = 0  # cursor from another bridge run: start over
        idx = bisect.bisect_left(self.seqs, cursor)
        return self.items[idx:], self.next_seq

    def remove_if(self, pred) -> int:
        keep = [(q, it) for q, it in zip(self.seqs, self.items) if not pred(it)]
        removed = len(self.items) - len(keep)
        self.seqs = [q for q, _ in keep]
        self.items = [it for _, it in keep]
        return removed


class ReticBridge:
    def __init__(self, sock_path: str):
        self.sock_path = sock_path
        self.data_dir = default_data_dir()
        self.rns_dir = default_rns_dir()
        self.downloads_dir = os.path.join(self.data_dir, "downloads")
        self.captures_dir = os.path.join(self.data_dir, "captures")
        self.voice_dir = os.path.join(self.data_dir, "voice")
        self.history_dir = os.path.join(self.data_dir, "history")
        self.micron_cache_dir = os.path.join(self.data_dir, "micron_cache")
        self.pages_dir = os.path.join(self.data_dir, "pages")
        self.drops_dir = os.path.join(self.data_dir, "drops")
        for d in (
            self.data_dir,
            self.downloads_dir,
            self.captures_dir,
            self.voice_dir,
            self.history_dir,
            self.micron_cache_dir,
            self.pages_dir,
            self.drops_dir,
        ):
            os.makedirs(d, exist_ok=True)

        self.inbox_history_path = os.path.join(self.history_dir, "inbox.jsonl")
        self.rrc_history_path = os.path.join(self.history_dir, "rrc_history.jsonl")
        self.groups_path = os.path.join(os.path.dirname(self.rrc_history_path), "groups.json")
        self.outbox_path = os.path.join(self.history_dir, "outbox.json")

        self.lock = threading.Lock()
        # Changes on every start so the UI can tell a restarted bridge apart
        # and reset its poll cursors.
        self.session = f"{os.getpid()}-{int(time.time() * 1000)}"
        self.started_at = time.time()
        self.events = SeqLog(200)
        self.messages = SeqLog(200)
        self.alerts = SeqLog(100)
        self.receipts = SeqLog(200)
        self.outbox = []
        self.peer_metrics = {}
        self.rrc_channels = {"#mesh": SeqLog(100)}
        self._auto_reply_last = {}
        self._load_history()
        self.prop_nodes = []
        self.propagation_node = ""
        self.auto_ack = False
        self.micron_host = False
        # Hosting an LXMF propagation node: store mail for peers that are
        # offline and hand it over when they sync.
        self.prop_host = False
        self.prop_store_mb = 500
        self.prop_name = ""
        # Group channels: {"#team": [member LXMF addresses]}, kept in
        # history/groups.json. Messages travel as LXMF with a group tag.
        self.groups = {}
        self._seen_group_msgs = set()
        # Latest known position per peer, from Sideband telemetry.
        self.peer_positions = {}
        self._load_groups()
        self.positions_path = os.path.join(self.history_dir, "positions.json")
        self._load_positions()

        self.rns = None
        self.identity = None
        self.lxmf_router = None
        self.lxmf_dest = None
        self.rrc_dest = None
        self.micron_dest = None
        self.voice_dest = None
        self.init_error = ""

        # Full-duplex / PTT RNS Link Voice Call State
        self.voice_link = None
        self.voice_call_state = "IDLE"   # IDLE, CALLING, RINGING, ACTIVE
        self.voice_peer_hash = ""
        self.voice_peer_alias = ""
        self.voice_muted = False
        self.voice_audio_dev = ""
        self.voice_rx_frames = 0
        self.voice_tx_frames = 0
        self.voice_status_note = ""
        self.voice_stop_evt = threading.Event()
        self.voice_rx_queue = []
        self.voice_peer_codecs = set()
        self.voice_tx_codec = ""

        # Remote Shell over RNS.Link (`retic_de.rnsh` + `rnsh` CLI interop)
        self.rnsh_dest = None
        self.rnsh_host_enabled = False
        self.rnsh_allowed_hashes = set()
        self.rnsh_client_link = None
        self.rnsh_client_state = "DISCONNECTED"  # DISCONNECTED, CONNECTING, CONNECTED
        self.rnsh_client_peer = ""
        self.rnsh_client_alias = ""
        self.rnsh_client_note = ""
        self.rnsh_output_lines = []
        self.rnsh_server_procs = {}

        self._init_reticulum()
        threading.Thread(target=self._outbox_retry_loop, daemon=True).start()

    def _log(self, msg: str):
        ts = time.strftime("%H:%M:%S")
        print(f"[{ts}] [bridge] {msg}", file=sys.stderr, flush=True)

    def _load_history(self):
        if os.path.isfile(self.inbox_history_path):
            try:
                with open(self.inbox_history_path, "r", encoding="utf-8", errors="ignore") as f:
                    loaded_msgs = []
                    for ln in f:
                        ln = ln.strip()
                        if not ln:
                            continue
                        try:
                            obj = json.loads(ln)
                            if isinstance(obj, dict):
                                loaded_msgs.append(obj)
                        except Exception:
                            pass
                    for obj in loaded_msgs[-self.messages.cap:]:
                        self.messages.append(obj)
            except Exception as exc:
                self._log(f"load inbox history warning: {exc}")
        if os.path.isfile(self.rrc_history_path):
            try:
                with open(self.rrc_history_path, "r", encoding="utf-8", errors="ignore") as f:
                    for ln in f:
                        ln = ln.strip()
                        if not ln:
                            continue
                        try:
                            obj = json.loads(ln)
                            if isinstance(obj, dict):
                                ch = (obj.get("channel") or "#mesh").strip()
                                if not ch.startswith("#"):
                                    ch = "#" + ch
                                buf = self.rrc_channels.setdefault(ch, SeqLog(100))
                                buf.append({
                                    "ts": obj.get("ts") or "",
                                    "nick": obj.get("nick") or "peer",
                                    "text": obj.get("text") or "",
                                })
                        except Exception:
                            pass
            except Exception as exc:
                self._log(f"load rrc history warning: {exc}")
        if os.path.isfile(self.outbox_path):
            try:
                with open(self.outbox_path, "r", encoding="utf-8", errors="ignore") as f:
                    data = json.load(f)
                    if isinstance(data, list):
                        self.outbox = [x for x in data if isinstance(x, dict)]
            except Exception as exc:
                self._log(f"load outbox warning: {exc}")

    def _save_outbox_locked(self):
        try:
            with open(self.outbox_path, "w", encoding="utf-8") as f:
                json.dump(self.outbox[-100:], f, separators=(",", ":"))
        except Exception as exc:
            self._log(f"save outbox warning: {exc}")

    def _queue_outbox(self, dest_hex: str, subject: str, body: str, msg_id: str = "", attach_path: str = "", via_prop: bool = False, group=None):
        clean_dest = dest_hex.strip().strip("<>")
        if not clean_dest:
            return
        now = time.time()
        with self.lock:
            for item in self.outbox:
                if msg_id and item.get("msg_id") == msg_id:
                    return
            self.outbox.append({
                "msg_id": msg_id or f"ob-{int(now * 1000)}",
                "dest": clean_dest,
                "subject": subject,
                "body": body,
                "attach_path": attach_path,
                "via_prop": bool(via_prop),
                "group": group if isinstance(group, dict) else None,
                "attempts": 1,
                "queued_at": now,
                "next_try": now + OUTBOX_RETRY_MIN_S,
            })
            self._save_outbox_locked()

    def _append_receipt(self, msg_id: str, dest: str, status: str):
        with self.lock:
            self.receipts.append({
                "id": msg_id or "",
                "ts": time.strftime("%H:%M:%S"),
                "dest": dest or "",
                "status": status,
            })

    def _retry_outbox_once(self, force: bool = False):
        """Try to dispatch queued messages. Returns (sent, still_waiting).

        Only the entries that were actually handled are removed afterwards, so
        a message queued while this runs is never lost.  Each entry backs off
        exponentially (8s .. 10min) to keep path requests off slow links, and
        expires after OUTBOX_TTL_S instead of after a fixed number of tries.
        """
        now = time.time()
        with self.lock:
            pending = list(self.outbox)
        done = set()
        expired = []
        sent = 0
        for item in pending:
            queued_at = float(item.get("queued_at") or now)
            if now - queued_at > OUTBOX_TTL_S:
                expired.append(item)
                done.add(id(item))
                continue
            if not force and now < float(item.get("next_try") or 0):
                continue
            ok, _err = self._send_lxmf_internal(
                dest_hex=item.get("dest") or "",
                subject=item.get("subject") or "",
                body=item.get("body") or "",
                msg_id=item.get("msg_id") or "",
                attach_path=item.get("attach_path") or "",
                from_retry=True,
                via_prop=bool(item.get("via_prop")),
                group=item.get("group") if isinstance(item.get("group"), dict) else None,
            )
            if ok:
                sent += 1
                done.add(id(item))
                self._log(f"outbox retry dispatched {item.get('msg_id')} to {(item.get('dest') or '')[:12]}...")
            else:
                attempts = int(item.get("attempts") or 1) + 1
                item["attempts"] = attempts
                delay = min(OUTBOX_RETRY_MAX_S, OUTBOX_RETRY_MIN_S * (2 ** min(attempts - 1, 10)))
                item["next_try"] = time.time() + delay
        with self.lock:
            self.outbox = [x for x in self.outbox if id(x) not in done]
            remaining = len(self.outbox)
            self._save_outbox_locked()
        for item in expired:
            self._log(f"outbox expiring {item.get('msg_id')} after {int(now - float(item.get('queued_at') or now))}s")
            self._append_receipt(item.get("msg_id") or "", item.get("dest") or "", "FAILED")
        return sent, remaining

    def _outbox_retry_loop(self):
        while True:
            time.sleep(OUTBOX_RETRY_MIN_S)
            if not HAS_RNS or self.lxmf_router is None or self.lxmf_dest is None:
                continue
            try:
                self._retry_outbox_once()
            except Exception as exc:
                self._log(f"outbox retry warning: {exc}")

    def _persist_jsonl(self, path: str, record: dict):
        try:
            with open(path, "a", encoding="utf-8") as f:
                f.write(json.dumps(record, separators=(",", ":")) + "\n")
        except Exception as exc:
            self._log(f"persist history warning ({os.path.basename(path)}): {exc}")

    def _append_event(self, ev_type: str, dest: str, hops: int, data: str):
        ev = {
            "type": ev_type,
            "ts": time.strftime("%H:%M:%S"),
            "t": time.time(),
            "dest": dest or "",
            "hops": int(hops),
            "data": data or "",
        }
        with self.lock:
            self.events.append(ev)

    def _append_rrc(self, channel: str, nick: str, text: str):
        ch = (channel or "#mesh").strip()
        if not ch.startswith("#"):
            ch = "#" + ch
        item = {
            "ts": time.strftime("%H:%M"),
            "nick": (nick or "peer").strip(),
            "text": (text or "").strip(),
        }
        with self.lock:
            self.rrc_channels.setdefault(ch, SeqLog(100)).append(item)
        self._persist_jsonl(self.rrc_history_path, {"channel": ch, **item})

    def _append_alert(self, category: str, text: str, sender: str = "LOCAL", dest_hash: str = "", verified: bool = True):
        al = {
            "id": f"al-{int(time.time() * 1000)}",
            "ts": time.strftime("%H:%M:%S"),
            "from": sender or "LOCAL",
            "dest_hash": dest_hash or "",
            "category": (category or "DISASTER").upper(),
            "text": text or "",
            "verified": bool(verified),
        }
        with self.lock:
            self.alerts.append(al)

    def _init_reticulum(self):
        if not HAS_RNS:
            self.init_error = f"RNS/LXMF unavailable: {_RNS_IMPORT_ERR}"
            self._log(self.init_error)
            return
        try:
            self.rns = RNS.Reticulum(configdir=self.rns_dir)
            id_path = os.path.join(self.rns_dir, "retic_de_identity")
            if os.path.exists(id_path):
                self.identity = RNS.Identity.from_file(id_path)
            if self.identity is None:
                self.identity = RNS.Identity()
                self.identity.to_file(id_path)

            storage_path = os.path.join(self.data_dir, "lxmf_storage")
            os.makedirs(storage_path, exist_ok=True)
            self.lxmf_router = LXMF.LXMRouter(identity=self.identity, storagepath=storage_path)
            self.lxmf_router.register_delivery_callback(self._on_lxmf_delivery)

            self.lxmf_dest = self.lxmf_router.register_delivery_identity(
                self.identity,
                display_name="RETIC-DE",
            )
            self.rrc_dest = RNS.Destination(
                self.identity,
                RNS.Destination.IN,
                RNS.Destination.SINGLE,
                "retic_de",
                "rrc",
            )
            self.rrc_dest.set_packet_callback(self._on_rrc_packet)

            self.micron_dest = RNS.Destination(
                self.identity,
                RNS.Destination.IN,
                RNS.Destination.SINGLE,
                "nomadnetwork",
                "node",
            )
            self.micron_dest.set_link_established_callback(self._on_micron_link)
            self._register_local_micron_handlers()

            self.voice_dest = RNS.Destination(
                self.identity,
                RNS.Destination.IN,
                RNS.Destination.SINGLE,
                "retic_de",
                "voice",
            )
            self.voice_dest.set_link_established_callback(self._on_voice_link_established)

            self.rnsh_dest = RNS.Destination(
                self.identity,
                RNS.Destination.IN,
                RNS.Destination.SINGLE,
                "retic_de",
                "rnsh",
            )
            self.rnsh_dest.set_link_established_callback(self._on_rnsh_server_link)

            RNS.Transport.register_announce_handler(_BridgeAnnounceHandler(self))
            try:
                if hasattr(self.lxmf_router, "announce") and self.lxmf_dest is not None:
                    self.lxmf_router.announce(self.lxmf_dest.hash)
                elif self.lxmf_dest is not None:
                    self.lxmf_dest.announce(app_data=b"RETIC-DE")
                if self.voice_dest is not None:
                    self.voice_dest.announce(app_data=b"RETIC-DE")
            except Exception as ann_exc:
                self._log(f"initial lxmf announce warning: {ann_exc}")
            self._log(f"initialized RNS & LXMF; lxmf_dest={self.lxmf_dest.hexhash} id={self.identity.hexhash}")
        except Exception as exc:
            self.init_error = str(exc)
            self._log(f"RNS init warning: {exc}")

    def _register_local_micron_handlers(self):
        if not HAS_RNS or self.micron_dest is None:
            return
        paths = {"/page/index.mu", "/page/status.mu"}
        try:
            for root, _, files in os.walk(self.pages_dir):
                for fn in files:
                    if fn.endswith(".mu") or fn.endswith(".txt") or fn.endswith(".md"):
                        rel = os.path.relpath(os.path.join(root, fn), self.pages_dir).replace("\\", "/")
                        paths.add("/page/" + rel.lstrip("/"))
        except Exception as exc:
            self._log(f"scan pages_dir warning: {exc}")
        for _mpath in sorted(paths):
            try:
                self.micron_dest.register_request_handler(
                    _mpath,
                    response_generator=self._on_micron_request,
                    allow=RNS.Destination.ALLOW_ALL,
                )
            except Exception:
                pass

    def _build_local_micron_page(self, req_path: str) -> str:
        p = (req_path or "/page/index.mu").strip()
        if not p.startswith("/"):
            p = "/" + p
        rel = p[len("/page/"):] if p.startswith("/page/") else p.lstrip("/")
        rel = os.path.normpath(rel)
        pages_root = os.path.realpath(self.pages_dir)
        cand = os.path.realpath(os.path.join(pages_root, rel))
        # Only ever serve files that really live inside pages_dir.
        if rel not in ("", ".") and cand.startswith(pages_root + os.sep):
            if os.path.isfile(cand):
                try:
                    with open(cand, "r", encoding="utf-8", errors="replace") as pf:
                        return pf.read()
                except Exception as exc:
                    self._log(f"read local page error ({cand}): {exc}")
        if p == "/page/status.mu":
            with self.lock:
                peer_cnt = len(self.peer_metrics)
                msg_cnt = len(self.messages)
                ob_cnt = len(self.outbox)
            return (
                f">>> RETIC-DE NODE TELEMETRY <<<\n"
                f"========================================\n"
                f"`F2a8`!Identity:`! {self.lxmf_dest.hexhash if self.lxmf_dest else 'offline'}\n"
                f"`Ffa2`!Tracked Peers:`! {peer_cnt} | Inbox: {msg_cnt} | Outbox: {ob_cnt}\n"
                f"  -> [Index] :/page/index.mu\n"
            )
        # Auto-generate directory listing of ~/.local/share/retic-de/pages/
        lines = [
            ">>> RETIC-DE MICRON NODE <<<",
            "========================================",
            f"`F2a8`!Path:`! {p}",
            "`Ffa2`!Status:`! ONLINE (Directory Hosting: ~/.local/share/retic-de/pages/)",
            "",
            "Available Pages:",
            "  -> [Index] :/page/index.mu",
            "  -> [Node Status] :/page/status.mu",
        ]
        try:
            for root, _, files in os.walk(self.pages_dir):
                for fn in sorted(files):
                    if fn.endswith(".mu") or fn.endswith(".txt") or fn.endswith(".md"):
                        r = os.path.relpath(os.path.join(root, fn), self.pages_dir).replace("\\", "/")
                        link = "/page/" + r.lstrip("/")
                        if link not in ("/page/index.mu", "/page/status.mu"):
                            lines.append(f"  -> [{fn}] :{link}")
        except Exception:
            pass
        return "\n".join(lines) + "\n"

    def _on_micron_request(self, path, data, request_id, link_id, remote_identity, requested_at):
        if not self.micron_host:
            return None
        return self._build_local_micron_page(path).encode("utf-8")

    def _on_micron_link(self, link):
        def _on_packet(data, packet):
            try:
                req_path = data.decode("utf-8", errors="ignore").strip()
                if not req_path.startswith("/"):
                    req_path = "/page/index.mu"
                body = (
                    f">>> RETIC-DE MICRON NODE <<<\n"
                    f"========================================\n"
                    f"`F2a8`!Path:`! {req_path}\n"
                    f"`Ffa2`!Status:`! ONLINE\n"
                    f"  -> [Index] :/page/index.mu\n"
                    f"  -> [Status] :/page/status.mu\n"
                )
                if self.micron_host:
                    raw_body = body.encode("utf-8")
                    if len(raw_body) > 400 and hasattr(RNS, "Resource"):
                        try:
                            RNS.Resource(raw_body, link).advertise()
                        except Exception:
                            RNS.Packet(link, raw_body[:400]).send()
                    else:
                        RNS.Packet(link, raw_body).send()
            except Exception as exc:
                self._log(f"micron link packet error: {exc}")

        link.set_packet_callback(_on_packet)

    def _voice_build_capture_cmd(self):
        # RETIC_VOICE_CAPTURE_CMD / RETIC_VOICE_PLAYBACK_CMD replace the audio
        # tools for unusual setups (and tests): any command that writes, or
        # reads, 8 kHz mono signed 16-bit PCM on stdout / stdin.
        override = os.environ.get("RETIC_VOICE_CAPTURE_CMD", "").strip()
        if override:
            return shlex.split(override)
        dev = (self.voice_audio_dev or "").strip()
        # 8kHz mono signed 16-bit PCM (16,000 B/s -> 320B per 20ms frame -> <420B per RNS packet)
        if dev.startswith("pulse:"):
            src = dev.split(":", 1)[1] or "default"
            return ["ffmpeg", "-loglevel", "quiet", "-f", "pulse", "-i", src, "-ac", "1", "-ar", "8000", "-f", "s16le", "-"]
        if dev.startswith("alsa:"):
            src = dev.split(":", 1)[1] or "default"
            return ["ffmpeg", "-loglevel", "quiet", "-f", "alsa", "-i", src, "-ac", "1", "-ar", "8000", "-f", "s16le", "-"]
        if dev.startswith("oss:"):
            src = dev.split(":", 1)[1] or "/dev/dsp"
            return ["ffmpeg", "-loglevel", "quiet", "-f", "oss", "-i", src, "-ac", "1", "-ar", "8000", "-f", "s16le", "-"]
        if IS_FREEBSD and not have_tool("parec"):
            return ["ffmpeg", "-loglevel", "quiet", "-f", "oss", "-i", "/dev/dsp", "-ac", "1", "-ar", "8000", "-f", "s16le", "-"]
        if subprocess.call(["which", "parec"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
            return ["parec", "--format=s16le", "--rate=8000", "--channels=1", "--latency-msec=40"]
        if subprocess.call(["which", "arecord"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
            return ["arecord", "-q", "-f", "S16_LE", "-r", "8000", "-c", "1", "-t", "raw"]
        return ["ffmpeg", "-loglevel", "quiet", "-f", "pulse", "-i", "default", "-ac", "1", "-ar", "8000", "-f", "s16le", "-"]

    def _voice_build_playback_cmd(self):
        override = os.environ.get("RETIC_VOICE_PLAYBACK_CMD", "").strip()
        if override:
            return shlex.split(override)
        if subprocess.call(["which", "pacat"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
            return ["pacat", "--format=s16le", "--rate=8000", "--channels=1", "--latency-msec=60"]
        if subprocess.call(["which", "aplay"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
            return ["aplay", "-q", "-f", "S16_LE", "-r", "8000", "-c", "1", "-t", "raw"]
        if IS_FREEBSD and have_tool("ffmpeg") and oss_devices():
            return ["ffmpeg", "-loglevel", "quiet", "-f", "s16le", "-ar", "8000", "-ac", "1", "-i", "-", "-f", "oss", oss_devices()[0]]
        if subprocess.call(["which", "ffplay"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
            return ["ffplay", "-nodisp", "-loglevel", "quiet", "-f", "s16le", "-ar", "8000", "-ch_layout", "mono", "-i", "-"]
        return None

    def _voice_attach_link_callbacks(self, link):
        def _on_pkt(data, packet):
            try:
                if not data:
                    return
                if data.startswith(b"VCTL:"):
                    ctrl = data[5:].decode("utf-8", errors="ignore").strip()
                    if ctrl.startswith("CALL:"):
                        caller = ctrl[5:].strip() or "PEER"
                        with self.lock:
                            if self.voice_call_state in ("IDLE", "RINGING"):
                                self.voice_call_state = "RINGING"
                                self.voice_peer_alias = caller
                                self.voice_status_note = f"INCOMING CALL from {caller}"
                        self._append_event("voice_ring", self.voice_peer_hash, 0, caller)
                    elif ctrl == "ACCEPT":
                        # ACCEPT is only meaningful as the answer to a call we
                        # placed on this link.  Honouring it in any other state
                        # would let a caller switch on our microphone without
                        # the operator ever pressing ANSWER.
                        with self.lock:
                            accepted = self.voice_call_state == "CALLING" and self.voice_link is link
                            if accepted:
                                self.voice_call_state = "ACTIVE"
                                self.voice_status_note = "CONNECTED (live audio)"
                        if accepted:
                            self._start_voice_media_workers(link)
                        else:
                            self._log("ignored unexpected voice ACCEPT from remote peer")
                    elif ctrl.startswith("CODECS:"):
                        # What the other end can play. Older versions never
                        # send this and get PCM, which everything understands.
                        offered = {c.strip().lower() for c in ctrl[7:].split(",") if c.strip()}
                        with self.lock:
                            if self.voice_link is link:
                                self.voice_peer_codecs = offered
                    elif ctrl == "HANGUP":
                        self._teardown_voice_call("remote hangup")
                elif data.startswith(b"VAUD:"):
                    pcm = data[5:]
                    if pcm:
                        with self.lock:
                            self.voice_rx_frames += 1
                            if len(self.voice_rx_queue) < 40:
                                self.voice_rx_queue.append(("pcm", pcm))
                elif data.startswith(b"VOPA:"):
                    parsed = unpack_opus_frames(data[5:])
                    if parsed is not None:
                        with self.lock:
                            self.voice_rx_frames += len(parsed[1])
                            if len(self.voice_rx_queue) < 40:
                                self.voice_rx_queue.append(("opus", parsed[0], parsed[1]))
            except Exception as exc:
                self._log(f"voice packet err: {exc}")

        def _on_closed(closed_link):
            self._teardown_voice_call("link closed")

        link.set_packet_callback(_on_pkt)
        if hasattr(link, "set_link_closed_callback"):
            link.set_link_closed_callback(_on_closed)

    def _on_voice_link_established(self, link):
        peer_hex = ""
        try:
            rem = link.get_remote_identity()
            if rem is not None:
                peer_hex = rem.hexhash
        except Exception:
            pass
        with self.lock:
            if self.voice_link is not None and self.voice_call_state != "IDLE":
                # Busy (dialing, ringing or talking): do not let a second
                # caller replace the link of the call in progress.
                try:
                    link.teardown()
                except Exception:
                    pass
                return
            self.voice_link = link
            self.voice_peer_hash = peer_hex
            if not self.voice_peer_alias:
                self.voice_peer_alias = (peer_hex[:12] + "...") if len(peer_hex) > 12 else (peer_hex or "PEER")
            self.voice_call_state = "RINGING"
            self.voice_rx_frames = 0
            self.voice_tx_frames = 0
            self.voice_peer_codecs = set()
            self.voice_tx_codec = ""
            self.voice_status_note = f"RINGING from {self.voice_peer_alias}"
            self.voice_stop_evt.clear()
        self._voice_attach_link_callbacks(link)
        self._append_event("voice_ring", peer_hex, 0, self.voice_peer_alias)
        self._log(f"incoming voice link from {peer_hex[:12]}...")

    def _voice_codecs_packet(self) -> bytes:
        codecs = [VOICE_CODEC_OPUS, VOICE_CODECS_LOCAL_PCM] if voice_opus_available() else [VOICE_CODECS_LOCAL_PCM]
        return ("VCTL:CODECS:" + ",".join(codecs)).encode("utf-8")

    @staticmethod
    def _stop_proc(proc):
        if proc is None:
            return
        try:
            for stream in (proc.stdin, proc.stdout):
                if stream is not None:
                    try:
                        stream.close()
                    except Exception:
                        pass
            proc.terminate()
            proc.wait(timeout=1)
        except Exception:
            try:
                proc.kill()
            except Exception:
                pass

    def _voice_link_live(self, link) -> bool:
        with self.lock:
            return self.voice_call_state == "ACTIVE" and self.voice_link is link

    def _voice_send(self, link, payload: bytes, frames: int = 1) -> bool:
        try:
            RNS.Packet(link, payload).send()
            with self.lock:
                self.voice_tx_frames += frames
            return True
        except Exception:
            return False

    def _voice_tx_pcm(self, link, cap):
        frame_bytes = 320  # 20ms @ 8kHz mono s16le
        while not self.voice_stop_evt.is_set():
            chunk = cap.stdout.read(frame_bytes)
            if not chunk or not self._voice_link_live(link):
                break
            if self.voice_muted:
                continue
            if not self._voice_send(link, b"VAUD:" + chunk):
                break

    def _voice_tx_opus(self, link, cap):
        # microphone -> ffmpeg (Opus in Ogg) -> bare Opus frames -> link
        enc = subprocess.Popen(voice_opus_encode_cmd(), stdin=cap.stdout, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        cap.stdout.close()  # the encoder owns the pipe now
        try:
            reader = OggPacketReader()
            pending = []
            seq = 0
            fd = enc.stdout.fileno()
            while not self.voice_stop_evt.is_set():
                data = os.read(fd, 4096)
                if not data or not self._voice_link_live(link):
                    break
                for pkt in reader.feed(data):
                    if pkt.startswith(b"OpusHead") or pkt.startswith(b"OpusTags") or not 0 < len(pkt) <= 255:
                        continue  # the receiver writes its own stream headers
                    pending.append(pkt)
                    size = 2 + sum(len(x) + 1 for x in pending)
                    if len(pending) < VOICE_OPUS_FRAMES_PER_PACKET and size < VOICE_OPUS_MAX_PAYLOAD - 256:
                        continue
                    payload = b"VOPA:" + pack_opus_frames(seq, pending)
                    count = len(pending)
                    seq = (seq + count) & 0xFFFF  # advances while muted too
                    pending = []
                    if self.voice_muted:
                        continue
                    if not self._voice_send(link, payload, count):
                        return
        finally:
            self._stop_proc(enc)

    def _start_voice_media_workers(self, link):
        self.voice_stop_evt.clear()

        def _tx_loop():
            cap = None
            try:
                # Give the peer's codec list a moment to arrive, then decide.
                for _ in range(10):
                    with self.lock:
                        known = bool(self.voice_peer_codecs)
                    if known or self.voice_stop_evt.is_set():
                        break
                    time.sleep(0.05)
                with self.lock:
                    use_opus = VOICE_CODEC_OPUS in self.voice_peer_codecs
                use_opus = use_opus and voice_opus_available()
                with self.lock:
                    self.voice_tx_codec = VOICE_CODEC_OPUS if use_opus else VOICE_CODECS_LOCAL_PCM
                    if self.voice_call_state == "ACTIVE" and self.voice_link is link:
                        self.voice_status_note = "CONNECTED (Opus, ~12 kbit/s)" if use_opus else "CONNECTED (uncompressed PCM, needs a fast link)"
                self._log(f"voice tx codec: {self.voice_tx_codec}")
                cap = subprocess.Popen(self._voice_build_capture_cmd(), stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                if use_opus:
                    self._voice_tx_opus(link, cap)
                else:
                    self._voice_tx_pcm(link, cap)
            except Exception as exc:
                self._log(f"voice tx worker warning: {exc}")
            finally:
                self._stop_proc(cap)

        def _rx_loop():
            play_cmd = self._voice_build_playback_cmd()
            if not play_cmd:
                self._log("voice rx worker: no pacat/aplay/ffmpeg(oss)/ffplay available")
                return
            # Whatever arrives decides the path: PCM goes straight to the
            # player, Opus goes through a decoder that feeds its own player.
            pcm_player = None
            opus_dec = None
            opus_player = None
            writer = None
            last_seq = -1
            try:
                while not self.voice_stop_evt.is_set():
                    with self.lock:
                        active = (self.voice_call_state == "ACTIVE" and self.voice_link is link)
                        item = self.voice_rx_queue.pop(0) if self.voice_rx_queue else None
                    if not active:
                        break
                    if item is None:
                        time.sleep(0.01)
                        continue
                    if item[0] == "pcm":
                        if pcm_player is None:
                            pcm_player = subprocess.Popen(play_cmd, stdin=subprocess.PIPE, stderr=subprocess.DEVNULL)
                        pcm_player.stdin.write(item[1])
                        pcm_player.stdin.flush()
                        continue
                    if not voice_opus_available():
                        continue
                    _, seq, frames = item
                    if not opus_seq_newer(seq, last_seq):
                        continue  # duplicate or late packet
                    last_seq = seq
                    if opus_dec is None:
                        opus_dec = subprocess.Popen(voice_opus_decode_cmd(), stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                        opus_player = subprocess.Popen(play_cmd, stdin=opus_dec.stdout, stderr=subprocess.DEVNULL)
                        opus_dec.stdout.close()
                        writer = OggOpusWriter()
                        opus_dec.stdin.write(writer.headers())
                    for fr in frames:
                        opus_dec.stdin.write(writer.frame(fr))
                    opus_dec.stdin.flush()
            except Exception as exc:
                self._log(f"voice rx worker warning: {exc}")
            finally:
                for proc in (opus_dec, opus_player, pcm_player):
                    self._stop_proc(proc)

        threading.Thread(target=_tx_loop, daemon=True).start()
        threading.Thread(target=_rx_loop, daemon=True).start()

    def _teardown_voice_call(self, reason: str = "ended"):
        self.voice_stop_evt.set()
        with self.lock:
            lnk = self.voice_link
            self.voice_link = None
            self.voice_call_state = "IDLE"
            self.voice_rx_queue.clear()
            self.voice_peer_codecs = set()
            self.voice_tx_codec = ""
            self.voice_status_note = f"CALL ENDED ({reason})"
        if lnk is not None:
            try:
                RNS.Packet(lnk, b"VCTL:HANGUP").send()
            except Exception:
                pass
            try:
                lnk.teardown()
            except Exception:
                pass
        self._log(f"voice call ended: {reason}")

    def _start_outbound_voice_call(self, dest_hex: str, callsign: str, audio_dev: str) -> dict:
        clean_dest = dest_hex.strip().strip("<>")
        if not HAS_RNS or self.identity is None:
            return {"ok": False, "err": "RNS offline"}
        try:
            dest_b = bytes.fromhex(clean_dest)
        except Exception:
            return {"ok": False, "err": "invalid destination hex hash"}

        with self.lock:
            if self.voice_call_state != "IDLE":
                return {"ok": False, "err": f"call already {self.voice_call_state}"}
            self.voice_call_state = "CALLING"
            self.voice_peer_hash = clean_dest
            self.voice_peer_alias = clean_dest[:12] + "..."
            self.voice_audio_dev = audio_dev
            self.voice_rx_frames = 0
            self.voice_tx_frames = 0
            self.voice_peer_codecs = set()
            self.voice_tx_codec = ""
            self.voice_status_note = f"DIALING {clean_dest[:12]}..."

        def _dial_worker():
            try:
                if not RNS.Transport.has_path(dest_b):
                    RNS.Transport.request_path(dest_b)
                    for _ in range(30):
                        if RNS.Transport.has_path(dest_b):
                            break
                        time.sleep(0.2)
                rem_id = RNS.Identity.recall(dest_b)
                if rem_id is None:
                    self._teardown_voice_call("identity/path not found")
                    return
                # Note: `rem_id` is recalled by destination hash (`lxmf_dest` or `voice_dest`),
                # so constructing `RNS.Destination(rem_id, OUT, SINGLE, "retic_de", "voice")` targets the peer's voice endpoint directly!
                out_voice = RNS.Destination(
                    rem_id,
                    RNS.Destination.OUT,
                    RNS.Destination.SINGLE,
                    "retic_de",
                    "voice",
                )
                lnk = RNS.Link(out_voice)
                with self.lock:
                    if self.voice_call_state != "CALLING":
                        try:
                            lnk.teardown()
                        except Exception:
                            pass
                        return
                    self.voice_link = lnk
                self._voice_attach_link_callbacks(lnk)
                for _ in range(45):
                    if lnk.status == RNS.Link.ACTIVE:
                        break
                    if hasattr(RNS.Link, "CLOSED") and lnk.status == RNS.Link.CLOSED:
                        break
                    time.sleep(0.2)
                if lnk.status != RNS.Link.ACTIVE:
                    self._teardown_voice_call("no answer / link timeout")
                    return
                if hasattr(lnk, "identify"):
                    try:
                        lnk.identify(self.identity)
                    except Exception:
                        pass
                RNS.Packet(lnk, f"VCTL:CALL:{callsign}".encode("utf-8")).send()
                RNS.Packet(lnk, self._voice_codecs_packet()).send()
                with self.lock:
                    if self.voice_call_state == "CALLING":
                        self.voice_status_note = f"RINGING {clean_dest[:12]}..."
            except Exception as exc:
                self._teardown_voice_call(str(exc))

        threading.Thread(target=_dial_worker, daemon=True).start()
        return {"ok": True, "note": f"dialing {clean_dest[:12]}..."}

    def _append_rnsh_output(self, text: str):
        if not text:
            return
        clean = text.replace("\r\n", "\n").replace("\r", "\n")
        with self.lock:
            for ln in clean.split("\n"):
                s = ln.rstrip()
                if s != "":
                    self.rnsh_output_lines.append(s[:220])
            if len(self.rnsh_output_lines) > 300:
                self.rnsh_output_lines = self.rnsh_output_lines[-300:]

    def _load_positions(self):
        try:
            with open(self.positions_path, "r", encoding="utf-8") as pf:
                raw = json.load(pf)
            cutoff = time.time() - PEER_POSITION_MAX_AGE_S
            if isinstance(raw, dict):
                for h, pos in raw.items():
                    if isinstance(pos, dict) and len(clean_hash(h)) == RNS_HASH_HEX_LEN and float(pos.get("ts") or 0) >= cutoff:
                        self.peer_positions[clean_hash(h)] = pos
        except FileNotFoundError:
            pass
        except Exception as exc:
            self._log(f"positions load warning: {exc}")

    def _record_position(self, dest_hex: str, pos: dict, via: str = ""):
        h = clean_hash(dest_hex)
        if len(h) != RNS_HASH_HEX_LEN or not is_hex(h) or not pos:
            return
        entry = dict(pos)
        if via and via != h:
            entry["via"] = via
        with self.lock:
            old = self.peer_positions.get(h)
            if old and int(old.get("ts") or 0) > entry["ts"]:
                return  # keep the newer report
            self.peer_positions[h] = entry
            if len(self.peer_positions) > MAX_PEER_POSITIONS:
                oldest = sorted(self.peer_positions, key=lambda k: self.peer_positions[k].get("ts") or 0)
                for k in oldest[: len(self.peer_positions) - MAX_PEER_POSITIONS]:
                    del self.peer_positions[k]
            snap = dict(self.peer_positions)
        try:
            tmp = self.positions_path + ".tmp"
            with open(tmp, "w", encoding="utf-8") as pf:
                json.dump(snap, pf)
            os.replace(tmp, self.positions_path)
        except Exception as exc:
            self._log(f"positions save warning: {exc}")

    def _absorb_telemetry(self, src_hash: str, fields) -> bool:
        """Pick Sideband locations out of an LXMF message. True if any found."""
        found = False
        if not isinstance(fields, dict):
            return False
        packed = fields.get(SB_FIELD_TELEMETRY)
        if packed is not None:
            pos = parse_sideband_location(packed)
            if pos:
                self._record_position(src_hash, pos)
                found = True
        stream = fields.get(SB_FIELD_TELEMETRY_STREAM)
        if isinstance(stream, (list, tuple)):
            for entry in stream[:64]:
                try:
                    source, tpacked = entry[0], entry[2]
                    src = source.hex() if isinstance(source, (bytes, bytearray)) else str(source or "")
                    pos = parse_sideband_location(tpacked)
                    if pos:
                        self._record_position(src, pos, via=src_hash)
                        found = True
                except Exception:
                    continue
        return found

    def _load_groups(self):
        try:
            with open(self.groups_path, "r", encoding="utf-8") as gf:
                raw = json.load(gf)
            if isinstance(raw, dict):
                for ch, members in raw.items():
                    c = clean_channel(ch)
                    if c:
                        self.groups[c] = clean_member_list(members)
        except FileNotFoundError:
            pass
        except Exception as exc:
            self._log(f"groups load warning: {exc}")

    def _save_groups_locked(self):
        try:
            os.makedirs(os.path.dirname(self.groups_path), exist_ok=True)
            tmp = self.groups_path + ".tmp"
            with open(tmp, "w", encoding="utf-8") as gf:
                json.dump(self.groups, gf, indent=1, sort_keys=True)
            os.replace(tmp, self.groups_path)
        except Exception as exc:
            self._log(f"groups save warning: {exc}")

    def _my_lxmf_hex(self) -> str:
        try:
            return self.lxmf_dest.hexhash.lower() if self.lxmf_dest is not None else ""
        except Exception:
            return ""

    def _handle_group_message(self, src_hash: str, msg_id: str, content: str, data) -> None:
        """A message tagged as group chat: show it in its channel, not the inbox."""
        if not isinstance(data, dict):
            return
        ch = clean_channel(data.get("ch"))
        if not ch:
            return
        nick = str(data.get("nick") or "").strip()[:24] or (src_hash[:8] if src_hash else "peer")
        me = self._my_lxmf_hex()
        with self.lock:
            if msg_id in self._seen_group_msgs:
                return
            if len(self._seen_group_msgs) > 4096:
                self._seen_group_msgs.clear()
            self._seen_group_msgs.add(msg_id)
            if ch not in self.groups:
                # First message of a group we did not know: take its member list.
                self.groups[ch] = clean_member_list(list(data.get("m") or []) + [src_hash], exclude={me})
            elif src_hash and src_hash != me and src_hash not in self.groups[ch]:
                # Known group: a message can add its sender, never rewrite the list.
                if len(self.groups[ch]) < MAX_GROUP_MEMBERS:
                    self.groups[ch].append(src_hash)
            self._save_groups_locked()
        self._append_rrc(ch, nick, content)
        self._append_event("rrc", src_hash, -1, f"{ch} <{nick}> {content[:80]}")

    def _send_group(self, ch: str, nick: str, text: str):
        with self.lock:
            members = list(self.groups.get(ch) or [])
        if not members:
            return {"ok": False, "err": f"{ch} has no members; add some with /add"}
        me = self._my_lxmf_hex()
        group_meta = {"ch": ch, "nick": nick[:24], "m": members + ([me] if me else [])}
        self._append_rrc(ch, nick, text)
        stamp = int(time.time() * 1000)
        sent = queued = 0
        for i, member in enumerate(members):
            ok, _err = self._send_lxmf_internal(
                dest_hex=member, subject=ch, body=text, msg_id=f"grp-{stamp}-{i}", group=group_meta,
            )
            if ok:
                sent += 1
            else:
                queued += 1
        note = f"{ch}: sent to {sent}" + (f", {queued} queued until a path is known" if queued else "")
        return {"ok": True, "note": note}

    def _set_prop_host(self, enabled: bool, store_mb: int, name: str):
        """Start or stop hosting a propagation node on our LXMF router."""
        with self.lock:
            self.prop_host = enabled
            self.prop_store_mb = store_mb
            self.prop_name = name
        router = self.lxmf_router
        if not HAS_RNS or router is None:
            # Remembered; applied when the router exists (the UI also sends it
            # again whenever it reconnects to a new bridge).
            return {"ok": True, "note": "PROP HOST:" + ("ON" if enabled else "OFF") + " (applies when online)"}
        try:
            if enabled:
                if name:
                    router.name = name  # shown to clients in the node announce
                router.set_message_storage_limit(megabytes=store_mb)
                if not getattr(router, "propagation_node", False):
                    router.enable_propagation()
                router.announce_propagation_node()
                self._log(f"propagation node hosting ON (store limit {store_mb} MB)")
                pdest = getattr(router, "propagation_destination", None)
                where = pdest.hash.hex() if pdest is not None else ""
                return {"ok": True, "note": f"PROP HOST:ON {where[:16]}", "lines": [where] if where else []}
            if getattr(router, "propagation_node", False):
                router.disable_propagation()  # announces that we stopped
            self._log("propagation node hosting OFF")
            return {"ok": True, "note": "PROP HOST:OFF"}
        except Exception as exc:
            with self.lock:
                self.prop_host = False
            return {"ok": False, "err": f"could not change propagation hosting: {exc}"}

    def _prop_host_stats_locked(self):
        """Small summary for the UI; cheap enough for every poll."""
        router = self.lxmf_router
        on = bool(router is not None and getattr(router, "propagation_node", False))
        stats = {"on": on, "wanted": self.prop_host, "limit_mb": self.prop_store_mb}
        if not on:
            return stats
        try:
            entries = getattr(router, "propagation_entries", {}) or {}
            stats["count"] = len(entries)
            stats["bytes"] = int(sum(e[3] for e in list(entries.values())))
            stats["peers"] = len(getattr(router, "peers", {}) or {})
            stats["served"] = int(getattr(router, "client_propagation_messages_served", 0) or 0)
            stats["received"] = int(getattr(router, "client_propagation_messages_received", 0) or 0)
            pdest = getattr(router, "propagation_destination", None)
            stats["dest"] = pdest.hash.hex() if pdest is not None else ""
        except Exception:
            pass
        return stats

    def _rnsh_peer_allowed(self, rem_identity) -> bool:
        """Remote shell access is fail-closed: the peer must have identified
        itself and one of its hashes must match the allowlist exactly.

        Contacts are stored by LXMF delivery address, while a link identifies
        the peer by identity hash, so both (and the peer's rnsh address) are
        derived from the identity and compared.
        """
        with self.lock:
            allow = set(self.rnsh_allowed_hashes)
        if rem_identity is None or not allow:
            return False
        cands = set()
        try:
            cands.add(rem_identity.hexhash.lower())
        except Exception:
            pass
        for aspects in (("lxmf", "delivery"), ("retic_de", "rnsh")):
            try:
                cands.add(RNS.Destination.hash(rem_identity, *aspects).hex())
            except Exception:
                pass
        return any(c in allow for c in cands)

    def _on_rnsh_server_link(self, link):
        link_id = link.link_id.hex() if getattr(link, "link_id", None) else str(id(link))

        def _cleanup_server_proc():
            with self.lock:
                proc = self.rnsh_server_procs.pop(link_id, None)
            if proc is not None:
                try:
                    proc.terminate()
                    proc.wait(timeout=1)
                except Exception:
                    try:
                        proc.kill()
                    except Exception:
                        pass

        def _on_pkt(data, packet):
            try:
                if not data:
                    return
                if not self.rnsh_host_enabled:
                    RNS.Packet(link, b"RERR:remote shell host disabled on target\n").send()
                    link.teardown()
                    return
                rem = link.get_remote_identity() if hasattr(link, "get_remote_identity") else None
                rem_hex = rem.hexhash.lower() if rem is not None else ""
                if not rem_hex:
                    RNS.Packet(link, b"RERR:client identity required (identify link)\n").send()
                    link.teardown()
                    return
                if not self._rnsh_peer_allowed(rem):
                    self._log(f"rnsh host denied unauthorized peer {rem_hex[:12]}...")
                    RNS.Packet(link, b"RERR:peer identity not in saved contacts allowlist\n").send()
                    link.teardown()
                    return

                with self.lock:
                    proc = self.rnsh_server_procs.get(link_id)
                if proc is None or proc.poll() is not None:
                    shell_bin = "/bin/sh"
                    for cand in ("/bin/bash", "/bin/zsh", "/bin/sh"):
                        if os.path.exists(cand):
                            shell_bin = cand
                            break
                    proc = subprocess.Popen(
                        [shell_bin, "-i"],
                        stdin=subprocess.PIPE,
                        stdout=subprocess.PIPE,
                        stderr=subprocess.STDOUT,
                        cwd=str(Path.home()),
                        env={**os.environ, "TERM": "dumb", "PS1": ""},
                    )
                    with self.lock:
                        self.rnsh_server_procs[link_id] = proc
                    self._log(f"rnsh host started shell session for {rem_hex[:12]}...")

                    def _reader(p=proc):
                        try:
                            while p.poll() is None and p.stdout is not None:
                                chunk = os.read(p.stdout.fileno(), 360)
                                if not chunk:
                                    break
                                RNS.Packet(link, b"ROUT:" + chunk).send()
                        except Exception:
                            pass
                        finally:
                            _cleanup_server_proc()

                    threading.Thread(target=_reader, daemon=True).start()

                if data.startswith(b"RINP:"):
                    cmd_bytes = data[5:]
                else:
                    cmd_bytes = data
                if proc.stdin is not None:
                    proc.stdin.write(cmd_bytes)
                    proc.stdin.flush()
            except Exception as exc:
                self._log(f"rnsh server packet err: {exc}")

        link.set_packet_callback(_on_pkt)
        if hasattr(link, "set_link_closed_callback"):
            link.set_link_closed_callback(lambda _l: _cleanup_server_proc())

    def _rnsh_disconnect_client(self, reason: str = "disconnected"):
        with self.lock:
            lnk = self.rnsh_client_link
            self.rnsh_client_link = None
            self.rnsh_client_state = "DISCONNECTED"
            self.rnsh_client_note = reason
        if lnk is not None:
            try:
                lnk.teardown()
            except Exception:
                pass
        self._append_rnsh_output(f"[RNSH {reason}]")

    def _rnsh_connect_client(self, dest_hex: str, alias: str = "") -> dict:
        clean_dest = dest_hex.strip().strip("<>").lower()
        if not HAS_RNS or self.identity is None:
            return {"ok": False, "err": "RNS offline"}
        try:
            dest_b = bytes.fromhex(clean_dest)
        except Exception:
            return {"ok": False, "err": "invalid destination hex hash"}

        self._rnsh_disconnect_client("reconnecting")
        lbl = alias.strip() or (clean_dest[:12] + "...")
        with self.lock:
            self.rnsh_client_state = "CONNECTING"
            self.rnsh_client_peer = clean_dest
            self.rnsh_client_alias = lbl
            self.rnsh_client_note = f"connecting to {lbl}..."
            self.rnsh_output_lines = [f"[RNSH] Dialing encrypted shell link -> {lbl} ({clean_dest[:16]}...)"]

        def _connect_worker():
            try:
                if not RNS.Transport.has_path(dest_b):
                    RNS.Transport.request_path(dest_b)
                    for _ in range(30):
                        if RNS.Transport.has_path(dest_b):
                            break
                        time.sleep(0.2)
                rem_id = RNS.Identity.recall(dest_b)
                if rem_id is None:
                    self._rnsh_disconnect_client("path/identity not found (announce peer first)")
                    return
                out_d = RNS.Destination(
                    rem_id,
                    RNS.Destination.OUT,
                    RNS.Destination.SINGLE,
                    "retic_de",
                    "rnsh",
                )
                lnk = RNS.Link(out_d)
                with self.lock:
                    if self.rnsh_client_state != "CONNECTING":
                        try:
                            lnk.teardown()
                        except Exception:
                            pass
                        return
                    self.rnsh_client_link = lnk

                def _on_client_pkt(data, packet):
                    if not data:
                        return
                    if data.startswith(b"ROUT:"):
                        self._append_rnsh_output(data[5:].decode("utf-8", errors="replace"))
                    elif data.startswith(b"RERR:"):
                        msg = data[5:].decode("utf-8", errors="replace").strip()
                        self._append_rnsh_output("ERR: " + msg)
                        self._rnsh_disconnect_client(msg)
                    else:
                        self._append_rnsh_output(data.decode("utf-8", errors="replace"))

                lnk.set_packet_callback(_on_client_pkt)
                if hasattr(lnk, "set_link_closed_callback"):
                    lnk.set_link_closed_callback(lambda _l: self._rnsh_disconnect_client("remote closed link"))

                for _ in range(45):
                    if lnk.status == RNS.Link.ACTIVE:
                        break
                    if hasattr(RNS.Link, "CLOSED") and lnk.status == RNS.Link.CLOSED:
                        break
                    time.sleep(0.2)
                if lnk.status != RNS.Link.ACTIVE:
                    self._rnsh_disconnect_client("link timeout (ensure peer has RNSH HOST:ON)")
                    return
                if hasattr(lnk, "identify"):
                    try:
                        lnk.identify(self.identity)
                    except Exception:
                        pass
                with self.lock:
                    self.rnsh_client_state = "CONNECTED"
                    self.rnsh_client_note = f"CONNECTED -> {lbl}"
                self._append_rnsh_output(f"[RNSH CONNECTED to {lbl} - type commands below]")
                RNS.Packet(lnk, b"RINP:uname -a; pwd\n").send()
            except Exception as exc:
                self._rnsh_disconnect_client(str(exc))

        threading.Thread(target=_connect_worker, daemon=True).start()
        return {"ok": True, "note": f"connecting to {lbl}..."}

    def _on_rrc_packet(self, data, packet):
        try:
            payload = json.loads(data.decode("utf-8", errors="ignore"))
            ch = payload.get("channel") or "#mesh"
            nick = payload.get("nick") or "peer"
            text = payload.get("text") or ""
            if text:
                self._append_rrc(ch, nick, text)
                self._append_event("rrc", packet.get_hash().hex() if packet else "", -1, f"{ch} <{nick}> {text}")
        except Exception:
            raw_txt = data.decode("utf-8", errors="ignore").strip()
            if raw_txt:
                self._append_rrc("#mesh", "peer", raw_txt)

    def _save_dead_drop(self, slot: str, meta: dict):
        slot_name = safe_slot(slot)
        fp = os.path.join(self.drops_dir, f"{slot_name}.json")
        try:
            # Enforce bounded drop store (max 64 slots); overwriting an
            # existing slot must not evict somebody else's drop.
            existing = sorted(
                (p for p in Path(self.drops_dir).glob("*.json") if p.name != f"{slot_name}.json"),
                key=lambda p: p.stat().st_mtime,
            )
            while len(existing) >= 64:
                victim = existing.pop(0)
                try:
                    victim.unlink()
                except Exception:
                    pass
            with open(fp, "w", encoding="utf-8") as df:
                json.dump(meta, df, indent=2)
            self._log(f"dead-drop saved slot={slot_name} ({len(meta.get('text', ''))}B)")
        except Exception as exc:
            self._log(f"dead-drop save error ({slot_name}): {exc}")

    def _load_dead_drop(self, slot: str):
        fp = os.path.join(self.drops_dir, f"{safe_slot(slot)}.json")
        if not os.path.isfile(fp):
            return None
        try:
            with open(fp, "r", encoding="utf-8") as df:
                return json.load(df)
        except Exception:
            return None

    def _list_dead_drops(self):
        items = []
        try:
            for p in sorted(Path(self.drops_dir).glob("*.json"), key=lambda x: x.stat().st_mtime, reverse=True):
                try:
                    with open(p, "r", encoding="utf-8") as df:
                        obj = json.load(df)
                    slot = obj.get("slot") or p.stem
                    ts = obj.get("ts") or ""
                    frm = obj.get("from") or "local"
                    txt = (obj.get("text") or "").replace("\n", " ")
                    items.append(f"{slot}|{ts}|{frm}|{txt[:140]}")
                except Exception:
                    pass
        except Exception:
            pass
        return items

    def _on_lxmf_delivery(self, message):
        try:
            src_hash = message.source_hash.hex() if getattr(message, "source_hash", None) else ""
            dst_hash = message.destination_hash.hex() if getattr(message, "destination_hash", None) else ""
            raw_title = getattr(message, "title", None)
            if isinstance(raw_title, (bytes, bytearray)):
                raw_title = raw_title.decode("utf-8", errors="replace")
            title = (str(raw_title) if raw_title is not None else "").strip()
            raw_content = getattr(message, "content", None)
            if isinstance(raw_content, (bytes, bytearray)):
                raw_content = raw_content.decode("utf-8", errors="replace")
            content = (str(raw_content) if raw_content is not None else "").strip()
            msg_id = message.hash.hex() if getattr(message, "hash", None) else f"rx-{int(time.time() * 1000)}"
            att_path = ""
            att_fname = ""
            msg_fields = getattr(message, "fields", None)
            if isinstance(msg_fields, dict) and HAS_LXMF_CONST(msg_fields):
                ftype = msg_fields.get(LXMF.FIELD_CUSTOM_TYPE)
                if isinstance(ftype, (bytes, bytearray)):
                    ftype = ftype.decode("utf-8", errors="replace")
                if ftype == GROUP_FIELD_TYPE:
                    self._handle_group_message(src_hash, msg_id, content, msg_fields.get(LXMF.FIELD_CUSTOM_DATA))
                    return
            if self._absorb_telemetry(src_hash, msg_fields):
                has_attachment = isinstance(msg_fields, dict) and any(
                    k in msg_fields for k in (getattr(LXMF, "FIELD_FILE_ATTACHMENTS", -1), getattr(LXMF, "FIELD_IMAGE", -1), getattr(LXMF, "FIELD_AUDIO", -1))
                )
                if not content and not title and not has_attachment:
                    # A position-only report (Sideband sends these): update
                    # the map, do not add an empty message to the inbox.
                    self._append_event("position", src_hash, -1, "location update")
                    return
            if isinstance(msg_fields, dict) and LXMF.FIELD_FILE_ATTACHMENTS in msg_fields:
                atts = msg_fields[LXMF.FIELD_FILE_ATTACHMENTS]
                if isinstance(atts, (list, tuple)) and len(atts) > 0:
                    entry = atts[0]
                    is_pair = isinstance(entry, (list, tuple)) and len(entry) > 0
                    # The sender controls this name: never use it as a path.
                    att_fname = safe_filename(entry[0] if is_pair else "")
                    raw_bytes = entry[1] if is_pair and len(entry) > 1 else b""
                    if isinstance(raw_bytes, (bytes, bytearray)) and 0 < len(raw_bytes) <= MAX_ATTACHMENT_BYTES:
                        try:
                            att_path = os.path.join(self.downloads_dir, f"{int(time.time())}_{att_fname}")
                            with open(att_path, "wb") as af:
                                af.write(raw_bytes)
                        except Exception as att_exc:
                            att_path = ""
                            self._log(f"attachment save warning: {att_exc}")
                    elif isinstance(raw_bytes, (bytes, bytearray)) and len(raw_bytes) > MAX_ATTACHMENT_BYTES:
                        self._log(f"attachment {att_fname!r} dropped: {len(raw_bytes)}B exceeds limit")
            if not content:
                if att_fname:
                    content = f"[Attachment: {att_fname}]"
                elif isinstance(msg_fields, dict) and len(msg_fields) > 0:
                    field_keys = ", ".join(str(k) for k in msg_fields.keys())
                    content = f"[LXMF fields: {field_keys}]"
                else:
                    content = f"({title})"
            self._log(f"lxmf incoming id={msg_id[:12]}... from={src_hash[:12]}... to={dst_hash[:12]}... title={title!r} len={len(content)} att={att_fname!r}")

            sender_lbl = src_hash[:12] + "..." if len(src_hash) > 12 else (src_hash or "unknown")
            if RNS and src_hash:
                try:
                    ident = RNS.Identity.recall(bytes.fromhex(src_hash))
                    if ident:
                        sender_lbl = src_hash[:12] + "..."
                except Exception:
                    pass

            rec = {
                "id": msg_id,
                "from": sender_lbl,
                "dest_hash": src_hash or dst_hash,
                "timestamp": time.strftime("%Y-%m-%d %H:%M"),
                "subject": title,
                "body": content,
                "verified": bool(getattr(message, "signature_validated", False)),
                "delivery_state": "DELIVERED",
                "attachment_path": att_path,
            }

            upper_body = content.upper()
            if upper_body.startswith("ALERT:") or upper_body.startswith("SOS:") or upper_body.startswith("DISTRESS:"):
                parts = content.split(":", 2)
                cat = parts[1].strip().upper() if len(parts) >= 3 else "DISASTER"
                al_txt = parts[2].strip() if len(parts) >= 3 else content
                self._append_alert(cat, al_txt, sender=sender_lbl, dest_hash=src_hash, verified=bool(getattr(message, "signature_validated", False)))

            with self.lock:
                is_new = not any(m.get("id") == msg_id for m in self.messages)
                if is_new:
                    self.messages.append(rec)
            if not is_new:
                # Redelivery of something already handled: do not store it
                # twice or run its commands / auto-replies again.
                return
            self._persist_jsonl(self.inbox_history_path, rec)

            low_content = content.lower()
            if low_content.startswith("/drop ") and src_hash:
                rest_drop = content[6:].strip()
                parts_d = rest_drop.split(None, 1)
                if len(parts_d) == 2:
                    slot = safe_slot(parts_d[0])
                    payload_txt = parts_d[1].strip()[:4096]
                    if payload_txt:
                        meta = {
                            "slot": slot,
                            "from": sender_lbl,
                            "src_hash": src_hash,
                            "ts": time.strftime("%Y-%m-%d %H:%M"),
                            "text": payload_txt,
                        }
                        self._save_dead_drop(slot, meta)
                        self._send_lxmf_internal(
                            dest_hex=src_hash,
                            subject=f"Drop Stored [{slot}]",
                            body=f"[DROP OK] slot={slot} ({len(payload_txt)}B) stored on {self.lxmf_dest.hexhash[:12]}...",
                            msg_id=f"drp-{int(time.time() * 1000)}",
                        )
            elif low_content.startswith("/pickup ") and src_hash:
                slot = safe_slot(content[8:].strip())
                meta = self._load_dead_drop(slot)
                if meta:
                    self._send_lxmf_internal(
                        dest_hex=src_hash,
                        subject=f"Drop Pickup [{slot}]",
                        body=f"[{meta.get('ts', '')}] from {meta.get('from', 'peer')}: {meta.get('text', '')}",
                        msg_id=f"pck-{int(time.time() * 1000)}",
                    )
                else:
                    self._send_lxmf_internal(
                        dest_hex=src_hash,
                        subject=f"Drop Empty [{slot}]",
                        body=f"[DROP EMPTY] no payload in slot '{slot}'",
                        msg_id=f"pck-{int(time.time() * 1000)}",
                    )

            if content.lower().startswith("/post ") and self.micron_host and src_hash:
                raw_post = content[6:].strip()
                if "|" in raw_post:
                    b_title, b_body = raw_post.split("|", 1)
                else:
                    b_title, b_body = "Field Bulletin", raw_post
                b_title = " ".join(b_title.split())[:80] or "Field Bulletin"
                b_body = b_body.strip()[:MAX_BULLETIN_BYTES]
                safe_slug = "".join(ch if (ch.isalnum() and ch.isascii()) or ch in "-_" else "_" for ch in b_title.lower()).strip("_")[:48] or "bulletin"
                b_file = os.path.join(self.pages_dir, f"bbs_{safe_slug}.mu")
                try:
                    # Bulletins come from the mesh, so keep the board bounded:
                    # the oldest ones make room for new ones.
                    board = sorted(
                        (p for p in Path(self.pages_dir).glob("bbs_*.mu") if p.name != os.path.basename(b_file)),
                        key=lambda p: p.stat().st_mtime,
                    )
                    while len(board) >= MAX_BULLETINS:
                        try:
                            board.pop(0).unlink()
                        except Exception:
                            pass
                    mu_doc = (
                        f">>> {b_title.upper()} <<<\n"
                        f"========================================\n"
                        f"`F2a8`!Posted By:`! {sender_lbl} @ {time.strftime('%Y-%m-%d %H:%M')}\n\n"
                        f"{b_body}\n\n"
                        f"  -> [Index] :/page/index.mu\n"
                    )
                    with open(b_file, "w", encoding="utf-8") as bf:
                        bf.write(mu_doc)
                    self._register_local_micron_handlers()
                    self._log(f"published Micron bulletin {os.path.basename(b_file)} from {src_hash[:12]}...")
                except Exception as b_exc:
                    self._log(f"bulletin write warning: {b_exc}")

            # Automated responder (ACK:ON): /ping, /status, or a plain receipt.
            # Machine-generated replies are never answered, and each sender is
            # rate limited, so two responders cannot ping-pong and nobody can
            # use this node to burn airtime.
            is_auto_reply = content.startswith(("[ACK]", "[PONG]", "[STATUS]", "[DROP "))
            is_command = low_content.startswith(("/drop ", "/pickup ", "/post "))
            if self.auto_ack and src_hash and not is_auto_reply and not is_command:
                now_t = time.time()
                with self.lock:
                    last_t = self._auto_reply_last.get(src_hash, 0.0)
                    allowed_now = now_t - last_t >= AUTO_REPLY_MIN_INTERVAL_S
                    if allowed_now:
                        if len(self._auto_reply_last) > 512:
                            self._auto_reply_last.clear()
                        self._auto_reply_last[src_hash] = now_t
                    peer_cnt = len(self.peer_metrics)
                    msg_cnt = len(self.messages)
                    ob_cnt = len(self.outbox)
                if allowed_now:
                    word = low_content.split(None, 1)[0] if low_content else ""
                    stamp = time.strftime("%H:%M:%S")
                    if word == "/ping":
                        re_subject, re_body = "PONG", f"[PONG] {stamp}"
                    elif word == "/status":
                        up_min = int((now_t - self.started_at) // 60)
                        re_subject = "STATUS"
                        re_body = f"[STATUS] up={up_min}m peers={peer_cnt} inbox={msg_cnt} outbox={ob_cnt} @ {stamp}"
                    else:
                        re_subject, re_body = "Re: " + title, f"[ACK] received at {stamp}"
                    self._send_lxmf_internal(
                        dest_hex=src_hash,
                        subject=re_subject,
                        body=re_body,
                        msg_id=f"ack-{int(now_t * 1000)}",
                    )
        except Exception as exc:
            self._log(f"lxmf delivery error: {exc}")

    def _send_lxmf_internal(self, dest_hex: str, subject: str, body: str, msg_id: str = "", attach_path: str = "", from_retry: bool = False, via_prop: bool = False, group=None):
        clean_dest = dest_hex.strip().strip("<>")
        if not HAS_RNS or self.lxmf_router is None or self.lxmf_dest is None:
            return False, "RNS/LXMF router not active"
        try:
            dest_bytes = bytes.fromhex(clean_dest)
        except Exception:
            return False, "invalid destination hex hash"

        if not RNS.Transport.has_path(dest_bytes):
            RNS.Transport.request_path(dest_bytes)
            if not from_retry:
                self._queue_outbox(clean_dest, subject, body, msg_id=msg_id, attach_path=attach_path, via_prop=via_prop, group=group)
            return False, "path_requested"

        remote_id = RNS.Identity.recall(dest_bytes)
        if remote_id is None:
            if not from_retry:
                self._queue_outbox(clean_dest, subject, body, msg_id=msg_id, attach_path=attach_path, via_prop=via_prop, group=group)
            return False, "unknown remote identity (wait for announce)"

        out_dest = RNS.Destination(
            remote_id,
            RNS.Destination.OUT,
            RNS.Destination.SINGLE,
            "lxmf",
            "delivery",
        )
        method = LXMF.LXMessage.OPPORTUNISTIC
        if via_prop and self.propagation_node and hasattr(LXMF.LXMessage, "PROPAGATED"):
            try:
                self.lxmf_router.set_outbound_propagation_node(bytes.fromhex(self.propagation_node.strip()))
                method = LXMF.LXMessage.PROPAGATED
            except Exception:
                method = LXMF.LXMessage.DIRECT if hasattr(LXMF.LXMessage, "DIRECT") else LXMF.LXMessage.OPPORTUNISTIC
        elif attach_path or len(body.encode("utf-8")) > 240:
            if hasattr(LXMF.LXMessage, "DIRECT"):
                method = LXMF.LXMessage.DIRECT
        stamp_cost = None
        try:
            if hasattr(self.lxmf_router, "get_outbound_stamp_cost"):
                stamp_cost = self.lxmf_router.get_outbound_stamp_cost(dest_bytes)
        except Exception:
            stamp_cost = None
        try:
            lxm = LXMF.LXMessage(
                out_dest,
                self.lxmf_dest,
                body,
                title=subject,
                desired_method=method,
                stamp_cost=stamp_cost,
            )
        except TypeError:
            lxm = LXMF.LXMessage(
                out_dest,
                self.lxmf_dest,
                body,
                title=subject,
                desired_method=method,
            )
        if attach_path and os.path.isfile(attach_path):
            sz = os.path.getsize(attach_path)
            if sz > 65536:
                return False, f"file exceeds 64KB limit ({sz} bytes)"
            with open(attach_path, "rb") as fp:
                raw_data = fp.read()
            lxm.fields = {
                LXMF.FIELD_FILE_ATTACHMENTS: [[os.path.basename(attach_path), raw_data]]
            }
        if group:
            fields = dict(getattr(lxm, "fields", None) or {})
            fields[LXMF.FIELD_CUSTOM_TYPE] = GROUP_FIELD_TYPE
            fields[LXMF.FIELD_CUSTOM_DATA] = group
            lxm.fields = fields

        def _on_sent(msg):
            # This callback is registered for both outcomes; report failures
            # as failures instead of "SENT".
            bad_states = {getattr(LXMF.LXMessage, n, None) for n in ("FAILED", "REJECTED", "CANCELLED")}
            bad_states.discard(None)
            if msg.state == LXMF.LXMessage.DELIVERED:
                st = "DELIVERED"
            elif msg.state in bad_states:
                st = "FAILED"
            else:
                st = "SENT"
            self._append_receipt(msg_id or (msg.hash.hex() if msg.hash else ""), clean_dest, st)

        lxm.register_failed_callback(_on_sent)
        lxm.register_delivery_callback(_on_sent)
        self.lxmf_router.handle_outbound(lxm)
        return True, ""

    def _handle_announce(self, req: dict) -> dict:
        callsign = (req.get("callsign") or req.get("name") or "RETIC-DE").strip()
        app_data = callsign.encode("utf-8")
        announced = False
        if HAS_RNS:
            try:
                if self.lxmf_dest is not None:
                    if hasattr(self.lxmf_router, "announce"):
                        self.lxmf_router.announce(self.lxmf_dest.hash)
                    else:
                        self.lxmf_dest.announce(app_data=app_data)
                    announced = True
                if self.rrc_dest is not None:
                    self.rrc_dest.announce(app_data=app_data)
                    announced = True
                if self.micron_dest is not None and self.micron_host:
                    self.micron_dest.announce(app_data=app_data)
                    announced = True
                if self.voice_dest is not None:
                    self.voice_dest.announce(app_data=app_data)
                    announced = True
                if self.rnsh_dest is not None and self.rnsh_host_enabled:
                    self.rnsh_dest.announce(app_data=app_data)
                    announced = True
            except Exception as exc:
                self._log(f"announce error: {exc}")
                return {"ok": False, "err": str(exc)}

        dest_hex = self.lxmf_dest.hexhash if self.lxmf_dest is not None else ""
        if dest_hex:
            self._log(f"announcing lxmf_dest={dest_hex} as {callsign!r}")
        self._append_event("announce", dest_hex, 0, callsign)
        if not announced:
            return {"ok": True, "note": f"local announce logged for {callsign} (RNS offline)"}
        return {"ok": True, "note": f"{callsign} ({dest_hex[:12]}...)"}

    def handle_command(self, req: dict) -> dict:
        cmd = (req.get("cmd") or "").strip().lower()

        if cmd == "poll":
            since_ev = int(req.get("since_event") or 0)
            since_msg = int(req.get("since_msg") or 0)
            since_al = int(req.get("since_alert") or 0)
            since_rc = int(req.get("since_receipt") or 0)
            rrc_ch = (req.get("rrc_channel") or "#mesh").strip()
            if not rrc_ch.startswith("#"):
                rrc_ch = "#" + rrc_ch
            since_rrc = int(req.get("since_rrc") or 0)

            with self.lock:
                evs, next_ev = self.events.since(since_ev)
                msgs, next_msg = self.messages.since(since_msg)
                als, next_al = self.alerts.since(since_al)
                rcpts, next_rc = self.receipts.since(since_rc)
                rrc_buf = self.rrc_channels.get(rrc_ch)
                if rrc_buf is not None:
                    rrc_slice, next_rrc = rrc_buf.since(since_rrc)
                else:
                    rrc_slice, next_rrc = [], 0

                pnodes = list(self.prop_nodes)
                pnode_cur = self.propagation_node
                outbox_cnt = len(self.outbox)
                prop_stats = self._prop_host_stats_locked()
                groups_snap = {ch: list(m) for ch, m in self.groups.items()}
                positions_snap = [dict(dest=h, **p) for h, p in self.peer_positions.items()]
                metrics = dict(self.peer_metrics)
                rnsh_lines = list(self.rnsh_output_lines[-120:])

            lxmf_hex = self.lxmf_dest.hexhash if self.lxmf_dest is not None else ""
            id_hex = self.identity.hexhash if self.identity is not None else ""
            return {
                "ok": True,
                "session": self.session,
                "events": evs,
                "next_event": next_ev,
                "messages": msgs,
                "next_msg": next_msg,
                "alerts": als,
                "next_alert": next_al,
                "receipts": rcpts,
                "next_receipt": next_rc,
                "prop_nodes": pnodes,
                "rrc_channel": rrc_ch,
                "rrc_messages": rrc_slice,
                "next_rrc": next_rrc,
                "lxmf_dest": lxmf_hex,
                "identity_hash": id_hex,
                "propagation_node": pnode_cur,
                "outbox_count": outbox_cnt,
                "peer_metrics": metrics,
                "voice_state": self.voice_call_state,
                "voice_peer": self.voice_peer_hash,
                "voice_alias": self.voice_peer_alias,
                "voice_muted": self.voice_muted,
                "voice_rx": self.voice_rx_frames,
                "voice_tx": self.voice_tx_frames,
                "voice_note": self.voice_status_note,
                "rnsh_state": self.rnsh_client_state,
                "rnsh_peer": self.rnsh_client_peer,
                "rnsh_alias": self.rnsh_client_alias,
                "rnsh_note": self.rnsh_client_note,
                "rnsh_host": self.rnsh_host_enabled,
                "rnsh_lines": rnsh_lines,
                "prop_host": prop_stats,
                "groups": groups_snap,
                "positions": positions_snap,
            }

        if cmd == "shutdown":
            # Clean stop requested by the local UI (used for "restart bridge");
            # the reply goes out first, then the main thread unwinds.
            self._log("shutdown requested over control socket")
            threading.Timer(0.2, lambda: os.kill(os.getpid(), signal.SIGTERM)).start()
            return {"ok": True, "pid": os.getpid(), "note": "bridge shutting down"}

        if cmd == "retry_outbox":
            with self.lock:
                empty = not self.outbox
            if empty:
                return {"ok": True, "note": "outbox empty"}
            sent, waiting = self._retry_outbox_once(force=True)
            return {"ok": True, "note": f"retried: {sent} sent, {waiting} waiting path"}

        if cmd == "get_identity":
            lxmf_hex = self.lxmf_dest.hexhash if self.lxmf_dest is not None else ""
            id_hex = self.identity.hexhash if self.identity is not None else ""
            return {
                "ok": True,
                "lxmf_dest": lxmf_hex,
                "identity_hash": id_hex,
                "note": lxmf_hex,
            }

        if cmd == "announce":
            return self._handle_announce(req)

        if cmd == "send_lxmf":
            ok, err = self._send_lxmf_internal(
                dest_hex=req.get("dest") or "",
                subject=req.get("subject") or "",
                body=req.get("body") or "",
                msg_id=req.get("msg_id") or "",
                via_prop=bool(req.get("via_prop", False)),
            )
            return {"ok": ok, "err": "" if ok else err, "note": "queued" if ok else err}

        if cmd == "delete_msg":
            msg_id = (req.get("msg_id") or "").strip()
            with self.lock:
                self.messages.remove_if(lambda m: m.get("id") == msg_id)
                snap_msgs = list(self.messages)
            try:
                tmp_path = self.inbox_history_path + ".tmp"
                with open(tmp_path, "w", encoding="utf-8") as hf:
                    for item in snap_msgs:
                        hf.write(json.dumps(item, separators=(",", ":")) + "\n")
                os.replace(tmp_path, self.inbox_history_path)
            except Exception as exc:
                self._log(f"rewrite inbox history warning: {exc}")
            return {"ok": True, "note": "deleted"}

        if cmd == "set_propagation":
            node = (req.get("node") or "").strip().strip("<>")
            with self.lock:
                self.propagation_node = node
                if node and node not in self.prop_nodes:
                    self.prop_nodes.append(node)
            if HAS_RNS and self.lxmf_router is not None and len(node) >= 16:
                try:
                    self.lxmf_router.set_outbound_propagation_node(bytes.fromhex(node))
                except Exception as exc:
                    return {"ok": False, "err": str(exc)}
            return {"ok": True, "propagation_node": node, "note": node}

        if cmd == "sync_propagation":
            node = (req.get("node") or self.propagation_node or "").strip().strip("<>")
            if not node:
                return {"ok": False, "err": "no propagation node configured"}
            if HAS_RNS and self.lxmf_router is not None:
                try:
                    node_b = bytes.fromhex(node)
                    self.lxmf_router.set_outbound_propagation_node(node_b)
                    if hasattr(self.lxmf_router, "request_messages_from_propagation_node"):
                        self.lxmf_router.request_messages_from_propagation_node(self.identity)
                    else:
                        self.lxmf_router.get_outbound_propagation_node()
                except Exception as exc:
                    return {"ok": False, "err": str(exc)}
            return {"ok": True, "note": f"requested inbox sync from {node[:12]}..."}

        if cmd == "send_rrc":
            ch = (req.get("channel") or "#mesh").strip()
            if not ch.startswith("#"):
                ch = "#" + ch
            nick = (req.get("nick") or "local").strip()
            text = (req.get("text") or "").strip()
            target = (req.get("dest") or "").strip().strip("<>")
            self._append_rrc(ch, nick, text)
            if HAS_RNS and target and self.rrc_dest is not None:
                try:
                    dest_b = bytes.fromhex(target)
                    if not RNS.Transport.has_path(dest_b):
                        RNS.Transport.request_path(dest_b)
                    rem_id = RNS.Identity.recall(dest_b)
                    if rem_id is not None:
                        out_d = RNS.Destination(rem_id, RNS.Destination.OUT, RNS.Destination.SINGLE, "retic_de", "rrc")
                        pkt = RNS.Packet(out_d, json.dumps({"channel": ch, "nick": nick, "text": text}).encode("utf-8"))
                        pkt.send()
                except Exception as exc:
                    self._log(f"rrc send warn: {exc}")
            return {"ok": True, "note": ch}

        if cmd == "fetch_micron":
            dest_hex = (req.get("dest") or "").strip().strip("<>").lower()
            path = (req.get("path") or "/page/index.mu").strip()
            if not path.startswith("/"):
                path = "/" + path
            form_data = req.get("form_data")
            if not isinstance(form_data, dict) or len(form_data) == 0:
                form_data = None
            if dest_hex and not is_hex(dest_hex):
                # dest can come from a link inside a fetched page; it is used
                # as a cache directory name, so it must be a plain hash.
                return {"ok": False, "err": "invalid destination hex hash"}
            safe_rel = "".join(
                ch if (ch.isalnum() and ch.isascii()) or ch in "._-" else "_" for ch in path.lstrip("/")
            ).lstrip(".")[:120] or "index.mu"
            cache_file = os.path.join(self.micron_cache_dir, dest_hex or "local", safe_rel)

            def _read_cached_mu():
                if os.path.isfile(cache_file):
                    try:
                        with open(cache_file, "r", encoding="utf-8", errors="replace") as cf:
                            txt = cf.read()
                        if txt.strip():
                            return txt.splitlines()
                    except Exception:
                        pass
                return None

            def _write_cached_mu(raw_text: str):
                if not raw_text.strip() or form_data is not None:
                    return
                try:
                    os.makedirs(os.path.dirname(cache_file), exist_ok=True)
                    with open(cache_file, "w", encoding="utf-8") as cf:
                        cf.write(raw_text)
                except Exception as exc:
                    self._log(f"micron cache write warning: {exc}")

            if not HAS_RNS or len(dest_hex) < 16:
                cached = _read_cached_mu()
                if cached:
                    return {"ok": True, "lines": cached, "note": path, "err": "CACHED (RNS offline)"}
                return {
                    "ok": True,
                    "note": "preview",
                    "lines": [
                        ">>> MICRON PREVIEW (RNS offline / no dest) <<<",
                        f"Target: {dest_hex or 'none'} | Path: {path}",
                        "  -> [Index] :/page/index.mu",
                    ],
                }
            try:
                dest_b = bytes.fromhex(dest_hex)
                if self.micron_dest is not None and self.micron_host and dest_b == self.micron_dest.hash:
                    body = self._build_local_micron_page(path)
                    _write_cached_mu(body)
                    return {"ok": True, "lines": body.splitlines(), "note": path}
                if not RNS.Transport.has_path(dest_b):
                    RNS.Transport.request_path(dest_b)
                    for _ in range(30):
                        if RNS.Transport.has_path(dest_b):
                            break
                        time.sleep(0.2)
                rem_id = RNS.Identity.recall(dest_b)
                if rem_id is None:
                    cached = _read_cached_mu()
                    if cached:
                        return {"ok": True, "lines": cached, "note": path, "err": "CACHED (path unresolved)"}
                    return {"ok": False, "err": "path not yet resolved (retry FETCH)"}
                out_d = RNS.Destination(rem_id, RNS.Destination.OUT, RNS.Destination.SINGLE, "nomadnetwork", "node")
                link = RNS.Link(out_d)
                received = []
                done_evt = threading.Event()
                try:
                    def _link_pkt(data, pkt):
                        self._log(f"micron link packet ({len(data)}B) from {dest_hex[:12]}...")
                        received.append(data.decode("utf-8", errors="replace"))
                        done_evt.set()

                    def _link_res_started(resource):
                        sz = getattr(resource, "size", "?")
                        self._log(f"micron incoming resource ({sz}B) from {dest_hex[:12]}...")
                        return True

                    def _link_res_done(resource):
                        try:
                            data = getattr(resource, "data", None)
                            if data is None and getattr(resource, "file", None):
                                with open(resource.file.name, "rb") as rf:
                                    data = rf.read()
                            if isinstance(data, (bytes, bytearray)):
                                self._log(f"micron resource concluded ({len(data)}B) from {dest_hex[:12]}...")
                                received.append(data.decode("utf-8", errors="replace"))
                            elif data is not None:
                                received.append(str(data))
                        except Exception as rex:
                            self._log(f"micron resource read err: {rex}")
                            received.append(f"[resource read err: {rex}]")
                        finally:
                            done_evt.set()

                    link.set_packet_callback(_link_pkt)
                    link.set_resource_callback(_link_res_started)
                    link.set_resource_concluded_callback(_link_res_done)
                    for _ in range(40):
                        if link.status == RNS.Link.ACTIVE:
                            break
                        if hasattr(RNS.Link, "CLOSED") and link.status == RNS.Link.CLOSED:
                            break
                        time.sleep(0.2)
                    if link.status != RNS.Link.ACTIVE:
                        self._log(f"micron link timeout/closed (status={link.status}) to {dest_hex[:12]}...")
                        return {
                            "ok": False,
                            "err": "link timeout (check node is a NomadNet node & has an active RNS path)",
                        }
                    req_err = []

                    def _on_req_resp(request_receipt):
                        try:
                            resp_data = getattr(request_receipt, "response", None)
                            if isinstance(resp_data, (bytes, bytearray)):
                                self._log(f"micron request response ({len(resp_data)}B) on {path}")
                                received.append(resp_data.decode("utf-8", errors="replace"))
                            elif resp_data is not None:
                                received.append(str(resp_data))
                        except Exception as r_exc:
                            self._log(f"micron response decode err: {r_exc}")
                            req_err.append(str(r_exc))
                        finally:
                            done_evt.set()

                    def _on_req_fail(request_receipt):
                        self._log(f"micron request failed/denied on {path} from {dest_hex[:12]}...")
                        req_err.append("request failed or denied by remote node")
                        done_evt.set()

                    if hasattr(link, "request"):
                        link.request(
                            path,
                            data=form_data,
                            response_callback=_on_req_resp,
                            failed_callback=_on_req_fail,
                        )
                    else:
                        RNS.Packet(link, path.encode("utf-8")).send()
                    if not done_evt.wait(timeout=10.0):
                        self._log(f"micron response timeout after 10s on {path} from {dest_hex[:12]}...")
                finally:
                    try:
                        link.teardown()
                    except Exception:
                        pass
                raw_mu = "\n".join(received) if received else ""
                if raw_mu:
                    _write_cached_mu(raw_mu)
                    return {"ok": True, "lines": raw_mu.splitlines(), "note": path}
                cached = _read_cached_mu()
                if cached:
                    return {"ok": True, "lines": cached, "note": path, "err": "CACHED (no live reply)"}
                err_hint = f" ({req_err[0]})" if req_err else ""
                lines = [
                    f"[NO .MU PAGE RETURNED from {dest_hex[:12]}... on {path}{err_hint}]",
                    "Tip: Ensure target is a NomadNet node (nomadnetwork.node) hosting " + path,
                ]
                return {"ok": True, "lines": lines, "note": path}
            except Exception as exc:
                return {"ok": False, "err": str(exc)}

        if cmd == "set_group":
            ch = clean_channel(req.get("channel"))
            if not ch:
                return {"ok": False, "err": "channel name needed, like #team"}
            members = clean_member_list(req.get("members"), exclude={self._my_lxmf_hex()})
            with self.lock:
                if members:
                    self.groups[ch] = members
                else:
                    self.groups.pop(ch, None)
                self._save_groups_locked()
            return {"ok": True, "note": f"{ch}: {len(members)} members" if members else f"{ch} removed", "lines": members}

        if cmd == "send_group":
            ch = clean_channel(req.get("channel"))
            text = str(req.get("text") or "").strip()
            nick = str(req.get("nick") or "").strip() or "local"
            if not ch or not text:
                return {"ok": False, "err": "channel and text needed"}
            return self._send_group(ch, nick, text)

        if cmd == "set_prop_host":
            enabled = bool(req.get("enabled", False))
            try:
                store_mb = int(req.get("store_mb") or self.prop_store_mb)
            except (TypeError, ValueError):
                store_mb = self.prop_store_mb
            store_mb = max(1, min(store_mb, 1_000_000))
            name = str(req.get("name") or "").strip()[:64]
            return self._set_prop_host(enabled, store_mb, name)

        if cmd == "set_micron_host":
            enabled = bool(req.get("enabled", False))
            with self.lock:
                self.micron_host = enabled
            if enabled and HAS_RNS and self.micron_dest is not None:
                self._register_local_micron_handlers()
                try:
                    self.micron_dest.announce(app_data=b"RETIC-DE Micron Node")
                except Exception:
                    pass
            return {"ok": True, "note": "HOST:ON" if enabled else "HOST:OFF"}

        if cmd == "set_auto_ack":
            enabled = bool(req.get("enabled", False))
            with self.lock:
                self.auto_ack = enabled
            return {"ok": True, "note": "ACK:ON" if enabled else "ACK:OFF"}

        if cmd in ("send_alert", "send_distress"):
            cat = "DISTRESS" if cmd == "send_distress" else (req.get("category") or "DISASTER").upper()
            text = (req.get("text") or "").strip()
            coords = (req.get("coords") or "").strip()
            callsign = (req.get("callsign") or "OPERATOR").strip()
            if cmd == "send_distress" and coords and coords not in text:
                body_txt = f"{text} [{coords}]"
            else:
                body_txt = text
            target = (req.get("dest") or "").strip()
            peers = req.get("peers") or []
            targets = [target] if target else [p for p in peers if isinstance(p, str) and p.strip()]
            wire_body = f"ALERT:{cat}:{body_txt}"
            queued_cnt = 0
            path_req_cnt = 0
            for t in targets:
                ok_s, err_s = self._send_lxmf_internal(t, f"[{cat}] {callsign}", wire_body)
                if ok_s:
                    queued_cnt += 1
                elif err_s == "path_requested":
                    path_req_cnt += 1
            return {
                "ok": True,
                "note": f"{cat}: {queued_cnt} queued, {path_req_cnt} path_requested (of {len(targets)})",
            }

        if cmd == "get_gps":
            try:
                with socket.create_connection(("127.0.0.1", 2947), timeout=1.5) as gsock:
                    gsock.sendall(b'?WATCH={"enable":true,"json":true}\n')
                    fobj = gsock.makefile("r", encoding="utf-8", errors="ignore")
                    for _ in range(12):
                        ln = fobj.readline()
                        if not ln:
                            break
                        obj = json.loads(ln)
                        if obj.get("class") == "TPV" and "lat" in obj and "lon" in obj:
                            lat, lon = float(obj["lat"]), float(obj["lon"])
                            return {"ok": True, "note": f"{lat:.4f}, {lon:.4f}"}
            except Exception:
                pass
            return {"ok": False, "note": "no gpsd fix on 127.0.0.1:2947"}

        if cmd == "get_topology":
            lines = []
            if HAS_RNS:
                try:
                    tbl = getattr(RNS.Transport, "path_table", {}) or {}
                    for k, v in list(tbl.items()):
                        h = k.hex() if isinstance(k, (bytes, bytearray)) else str(k)
                        hops = 1
                        if isinstance(v, (list, tuple)) and len(v) > 2:
                            try:
                                hops = int(v[2])
                            except Exception:
                                hops = 1
                        lines.append(f"{h}|{hops}")
                except Exception:
                    pass
            return {"ok": True, "lines": lines, "note": f"{len(lines)} routes"}

        if cmd == "prune_peers":
            max_age = int(req.get("max_age_s") or 3600)
            cutoff = time.time() - max_age
            with self.lock:
                removed = self.events.remove_if(
                    lambda ev: ev.get("type") == "announce" and float(ev.get("t") or 0) < cutoff
                )
            return {"ok": True, "note": f"pruned {removed} stale"}

        if cmd == "list_serial_ports":
            return {"ok": True, "lines": list_serial_ports()}

        if cmd == "set_lora_region":
            # Writes a real RNode interface for the chosen band into the
            # Reticulum config (region OFF removes it again).
            reg = (req.get("region") or "US915").strip().upper()
            port = (req.get("port") or "").strip()
            cfg_file = os.path.join(self.rns_dir, "config")
            try:
                if reg != LORA_OFF:
                    if reg not in LORA_PRESETS:
                        raise LoraConfigError(f"unknown LoRa region {reg!r}")
                    if not port or port.lower() == "auto":
                        found = list_serial_ports()
                        if not found:
                            raise LoraConfigError("no USB serial port found - plug in the RNode, then press SER")
                        if len(found) > 1:
                            raise LoraConfigError(f"{len(found)} serial ports found - pick the RNode with SER first")
                        port = found[0]
                    if not port.startswith("/dev/") or not os.path.exists(port):
                        raise LoraConfigError(f"serial port {port} not found")
                    port = stable_serial_path(port)
                changed = write_rnode_config(cfg_file, reg, port)
            except LoraConfigError as exc:
                return {"ok": False, "err": str(exc)}
            except Exception as exc:
                return {"ok": False, "err": f"could not update Reticulum config: {exc}"}

            # Reticulum reads its config at start-up. Whoever owns the radio
            # has to restart: us, or a separate rnsd we are only a client of.
            restart = "bridge"
            try:
                if HAS_RNS and getattr(getattr(self, "rns", None), "is_connected_to_shared_instance", False):
                    restart = "rnsd"
            except Exception:
                pass
            if not changed:
                restart = ""
            if reg == LORA_OFF:
                note = "RNode interface removed" if changed else "no RNode interface to remove"
            else:
                note = f"{lora_preset_summary(reg)} on {port}" + ("" if changed else " (already set)")
            self._log(f"lora config: {note} (restart={restart or 'none'})")
            return {"ok": True, "note": note, "restart": restart, "lines": [port] if reg != LORA_OFF else []}

        if cmd == "list_cams":
            devs = [f"{p}|{p}" for p in sorted(Path("/dev").glob("video*"))]
            return {"ok": True, "lines": devs}

        def _burn_stamp_if_needed(img_path: str, stamp_txt: str, compact_mode: bool) -> str:
            has_ffmpeg = subprocess.call(["which", "ffmpeg"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0
            if not has_ffmpeg:
                return img_path
            filters = []
            if stamp_txt:
                esc = stamp_txt.replace("\\", "\\\\").replace(":", "\\:").replace("'", "\\'").replace("[", "\\[").replace("]", "\\]")
                filters.append(f"drawtext=text='{esc}':x=8:y=h-th-8:fontsize=14:fontcolor=white:box=1:boxcolor=black@0.65:boxborderw=4")
            if compact_mode:
                filters.append("scale=320:240:force_original_aspect_ratio=decrease,format=gray")
            if not filters:
                return img_path
            target = img_path
            if compact_mode and img_path.lower().endswith(".png"):
                target = os.path.splitext(img_path)[0] + "_rf.jpg"
            tmp_out = os.path.splitext(target)[0] + "_stamped" + os.path.splitext(target)[1]
            cmd_ff = ["ffmpeg", "-y", "-i", img_path, "-vf", ",".join(filters)]
            if target.lower().endswith(".jpg") or target.lower().endswith(".jpeg"):
                cmd_ff.extend(["-q:v", "8"])
            cmd_ff.append(tmp_out)
            if subprocess.call(cmd_ff, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0 and os.path.exists(tmp_out):
                try:
                    os.replace(tmp_out, target)
                    if target != img_path and os.path.exists(img_path):
                        os.unlink(img_path)
                except Exception:
                    return tmp_out
                return target
            return img_path

        if cmd == "capture_screen":
            compact = bool(req.get("lora_compact", True))
            stamp_txt = (req.get("stamp_text") or "").strip()
            out_path = os.path.join(self.captures_dir, f"screen_{int(time.time())}.png")
            captured = False
            for tool in (
                ["grim", out_path],
                ["scrot", out_path],
                ["import", "-window", "root", out_path],
            ):
                if subprocess.call(["which", tool[0]], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
                    if subprocess.call(tool, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0 and os.path.exists(out_path):
                        captured = True
                        break
            if not captured:
                return {"ok": False, "note": "no screenshot tool (grim/scrot/import) available", "lines": []}
            out_path = _burn_stamp_if_needed(out_path, stamp_txt, compact)
            return {"ok": True, "note": os.path.basename(out_path), "lines": [out_path]}

        if cmd == "capture_cam":
            dev = (req.get("device") or "/dev/video0").strip()
            compact = bool(req.get("lora_compact", True))
            stamp_txt = (req.get("stamp_text") or "").strip()
            ext = "jpg" if compact else "png"
            out_path = os.path.join(self.captures_dir, f"cam_{int(time.time())}.{ext}")
            if subprocess.call(["which", "ffmpeg"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) != 0:
                return {"ok": False, "note": "ffmpeg not installed for webcam capture", "lines": []}
            vf_arg = "scale=320:240:force_original_aspect_ratio=decrease,format=gray" if compact else "null"
            rc = subprocess.call(
                ["ffmpeg", "-y", "-f", "v4l2", "-i", dev, "-frames:v", "1", "-vf", vf_arg, out_path],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            if rc != 0 or not os.path.exists(out_path):
                return {"ok": False, "note": f"failed capturing from {dev}", "lines": []}
            out_path = _burn_stamp_if_needed(out_path, stamp_txt, False)
            return {"ok": True, "note": os.path.basename(out_path), "lines": [out_path]}

        if cmd == "list_audio_inputs":
            sources = default_audio_sources()
            if IS_FREEBSD:
                for dev in oss_devices():
                    if dev != "/dev/dsp":
                        sources.append(f"oss:{dev}|OSS {os.path.basename(dev)}")
            try:
                if subprocess.call(["which", "pactl"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
                    out = subprocess.check_output(["pactl", "list", "short", "sources"], stderr=subprocess.DEVNULL).decode("utf-8", errors="ignore")
                    for ln in out.splitlines():
                        cols = ln.split("	")
                        if len(cols) >= 2 and ".monitor" not in cols[1]:
                            sources.append(f"pulse:{cols[1]}|{cols[1][:36]}")
            except Exception:
                pass
            try:
                if subprocess.call(["which", "arecord"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0:
                    out = subprocess.check_output(["arecord", "-l"], stderr=subprocess.DEVNULL).decode("utf-8", errors="ignore")
                    for ln in out.splitlines():
                        if ln.startswith("card "):
                            # e.g. card 1: Device [USB Audio], device 0: USB Audio [USB Audio]
                            parts = ln.split(":")
                            card_num = parts[0].replace("card", "").strip()
                            dev_num = "0"
                            if "device " in ln:
                                dev_num = ln.split("device ")[1].split(":")[0].strip()
                            label = parts[1].split(",")[0].strip() if len(parts) > 1 else f"Card {card_num}"
                            sources.append(f"alsa:plughw:{card_num},{dev_num}|ALSA {card_num},{dev_num} ({label[:22]})")
            except Exception:
                pass
            return {"ok": True, "lines": sources}

        if cmd == "record_voice":
            secs = int(req.get("seconds") or 8)
            if secs < 1:
                secs = 1
            elif secs > 30:
                secs = 30
            audio_dev = (req.get("audio_device") or "").strip()
            out_path = os.path.join(self.voice_dir, f"vox_{int(time.time())}.ogg")
            if subprocess.call(["which", "ffmpeg"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) != 0:
                return {"ok": False, "note": "ffmpeg not installed for voice recording", "lines": []}
            candidates = []
            if audio_dev.startswith("pulse:"):
                dev_name = audio_dev.split(":", 1)[1] or "default"
                candidates.append(["ffmpeg", "-y", "-f", "pulse", "-i", dev_name, "-t", str(secs), "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "12k", out_path])
            elif audio_dev.startswith("alsa:"):
                dev_name = audio_dev.split(":", 1)[1] or "default"
                candidates.append(["ffmpeg", "-y", "-f", "alsa", "-i", dev_name, "-t", str(secs), "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "12k", out_path])
            elif audio_dev.startswith("oss:"):
                dev_name = audio_dev.split(":", 1)[1] or "/dev/dsp"
                candidates.append(["ffmpeg", "-y", "-f", "oss", "-i", dev_name, "-t", str(secs), "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "12k", out_path])
            if IS_FREEBSD:
                candidates.append(["ffmpeg", "-y", "-f", "oss", "-i", "/dev/dsp", "-t", str(secs), "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "12k", out_path])
            candidates.extend([
                ["ffmpeg", "-y", "-f", "pulse", "-i", "default", "-t", str(secs), "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "12k", out_path],
                ["ffmpeg", "-y", "-f", "alsa", "-i", "default", "-t", str(secs), "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "12k", out_path],
            ])
            recorded = False
            for inp in candidates:
                if subprocess.call(inp, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) == 0 and os.path.exists(out_path):
                    recorded = True
                    break
            if not recorded:
                return {"ok": False, "note": "audio input capture failed", "lines": []}
            return {"ok": True, "note": os.path.basename(out_path), "lines": [out_path]}

        if cmd == "list_drops":
            return {"ok": True, "lines": self._list_dead_drops()}

        if cmd == "put_drop":
            slot = safe_slot((req.get("slot") or "general").strip())
            text = (req.get("text") or "").strip()[:4096]
            if not text:
                return {"ok": False, "err": "drop text required"}
            sender = (req.get("callsign") or "LOCAL").strip()
            self._save_dead_drop(slot, {
                "slot": slot,
                "from": sender,
                "src_hash": self.lxmf_dest.hexhash if self.lxmf_dest else "",
                "ts": time.strftime("%Y-%m-%d %H:%M"),
                "text": text,
            })
            return {"ok": True, "note": f"stored drop [{slot}]", "lines": self._list_dead_drops()}

        if cmd == "del_drop":
            slot = safe_slot((req.get("slot") or "").strip(), default="")
            fp = os.path.join(self.drops_dir, f"{slot}.json")
            if slot and os.path.isfile(fp):
                try:
                    os.unlink(fp)
                except Exception as exc:
                    return {"ok": False, "err": str(exc)}
            return {"ok": True, "note": f"removed [{slot}]", "lines": self._list_dead_drops()}

        if cmd == "voice_call":
            dest = (req.get("dest") or "").strip()
            callsign = (req.get("callsign") or "OPERATOR").strip()
            audio_dev = (req.get("audio_device") or "").strip()
            return self._start_outbound_voice_call(dest, callsign, audio_dev)

        if cmd == "voice_answer":
            audio_dev = (req.get("audio_device") or "").strip()
            with self.lock:
                lnk = self.voice_link
                st = self.voice_call_state
                if audio_dev:
                    self.voice_audio_dev = audio_dev
            if lnk is None or st != "RINGING":
                return {"ok": False, "err": "no incoming call to answer"}
            try:
                # Codecs first, so the caller knows them when ACCEPT starts
                # its audio.
                RNS.Packet(lnk, self._voice_codecs_packet()).send()
                RNS.Packet(lnk, b"VCTL:ACCEPT").send()
            except Exception as exc:
                return {"ok": False, "err": str(exc)}
            with self.lock:
                self.voice_call_state = "ACTIVE"
                self.voice_status_note = "CONNECTED (live audio)"
            self._start_voice_media_workers(lnk)
            return {"ok": True, "note": "call answered"}

        if cmd == "voice_hangup":
            self._teardown_voice_call("local hangup")
            return {"ok": True, "note": "call ended"}

        if cmd == "voice_mute":
            with self.lock:
                if "muted" in req:
                    self.voice_muted = bool(req.get("muted"))
                else:
                    self.voice_muted = not self.voice_muted
                m = self.voice_muted
            return {"ok": True, "muted": m, "note": "MIC MUTED" if m else "MIC LIVE"}

        if cmd == "set_rnsh_host":
            enabled = bool(req.get("enabled", False))
            allowed = req.get("allowed_hashes") or []
            if not isinstance(allowed, (list, tuple, set)):
                allowed = []
            # Only complete hashes count: a truncated entry could match more
            # than one peer, and this list hands out a shell.
            allow_set = {clean_hash(h) for h in allowed}
            allow_set = {h for h in allow_set if len(h) == RNS_HASH_HEX_LEN and is_hex(h)}
            with self.lock:
                self.rnsh_host_enabled = enabled
                self.rnsh_allowed_hashes = allow_set
            if enabled and HAS_RNS and self.rnsh_dest is not None:
                try:
                    self.rnsh_dest.announce(app_data=b"RETIC-DE RNSH Host")
                except Exception:
                    pass
            if not enabled:
                return {"ok": True, "note": "RNSH HOST:OFF"}
            if not allow_set:
                return {"ok": True, "note": "RNSH HOST:ON (no trusted contacts with full hashes - all peers denied)"}
            return {"ok": True, "note": f"RNSH HOST:ON ({len(allow_set)} trusted)"}

        if cmd == "rnsh_connect":
            dest = (req.get("dest") or "").strip()
            alias = (req.get("alias") or "").strip()
            return self._rnsh_connect_client(dest, alias)

        if cmd == "rnsh_send":
            line = (req.get("line") or "")
            with self.lock:
                lnk = self.rnsh_client_link
                st = self.rnsh_client_state
            if lnk is None or st != "CONNECTED":
                return {"ok": False, "err": "not connected to remote shell"}
            try:
                payload = (line.rstrip("\r\n") + "\n").encode("utf-8")
                RNS.Packet(lnk, b"RINP:" + payload).send()
                self._append_rnsh_output("$ " + line.rstrip("\r\n"))
                return {"ok": True, "note": "sent"}
            except Exception as exc:
                self._rnsh_disconnect_client(str(exc))
                return {"ok": False, "err": str(exc)}

        if cmd == "rnsh_disconnect":
            self._rnsh_disconnect_client("local disconnect")
            return {"ok": True, "note": "disconnected"}

        if cmd == "rnsh_cli_exec":
            # Interop wrapper for external `rnsh` CLI if installed
            dest = (req.get("dest") or "").strip().strip("<>")
            cmdline = (req.get("line") or "").strip()
            if not dest or not cmdline:
                return {"ok": False, "err": "dest and command required"}
            if subprocess.call(["which", "rnsh"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) != 0:
                return {"ok": False, "err": "rnsh CLI not installed in PATH"}
            try:
                out = subprocess.check_output(
                    ["rnsh", "-n", dest, "--", "/bin/sh", "-c", cmdline],
                    stderr=subprocess.STDOUT,
                    timeout=20,
                ).decode("utf-8", errors="replace")
                lines = [ln for ln in out.splitlines() if ln.strip()] or ["(no output)"]
                return {"ok": True, "lines": lines}
            except Exception as exc:
                return {"ok": False, "err": str(exc)}

        if cmd == "send_file":
            dest = (req.get("dest") or "").strip()
            fpath = (req.get("path") or "").strip()
            msg_id = (req.get("msg_id") or "").strip()
            if not fpath or not os.path.isfile(fpath):
                return {"ok": False, "err": "file not found"}
            sz = os.path.getsize(fpath)
            if sz > 65536:
                return {"ok": False, "err": f"file too large ({sz}B > 65536B)"}
            ok, err = self._send_lxmf_internal(
                dest_hex=dest,
                subject=f"File: {os.path.basename(fpath)}",
                body=f"Attached {os.path.basename(fpath)} ({sz} bytes)",
                msg_id=msg_id,
                attach_path=fpath,
            )
            return {"ok": ok, "err": "" if ok else err, "note": f"queued {os.path.basename(fpath)} ({sz}B)"}

        return {"ok": False, "err": f"unknown cmd: {cmd}"}

    def _client_worker(self, conn: socket.socket):
        with conn:
            try:
                fobj = conn.makefile("rwb", buffering=0)
                while True:
                    raw_line = fobj.readline()
                    if not raw_line:
                        break
                    line_str = raw_line.decode("utf-8", errors="replace").strip()
                    if not line_str:
                        continue
                    try:
                        req = json.loads(line_str)
                        if not isinstance(req, dict):
                            resp = {"ok": False, "err": "request must be a JSON object"}
                        else:
                            resp = self.handle_command(req)
                    except Exception as exc:
                        resp = {"ok": False, "err": str(exc)}
                    out_bytes = (json.dumps(resp, separators=(",", ":")) + "\n").encode("utf-8")
                    fobj.write(out_bytes)
            except Exception as exc:
                self._log(f"client connection error: {exc}")

    def serve_forever(self):
        sock_dir = os.path.dirname(self.sock_path)
        if sock_dir:
            os.makedirs(sock_dir, exist_ok=True)
        if os.path.exists(self.sock_path):
            try:
                os.unlink(self.sock_path)
            except OSError:
                pass

        # Anyone who can talk to this socket can send messages as the operator
        # and read files through send_file, so it is owner-only from the
        # instant it exists (umask, not a chmod after the fact).
        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        old_umask = os.umask(0o177)
        try:
            srv.bind(self.sock_path)
        finally:
            os.umask(old_umask)
        os.chmod(self.sock_path, 0o600)
        srv.listen(32)

        # LXMF forks worker processes (stamp generation).  A fork copies every
        # open descriptor and our signal handlers, so without this a worker
        # that outlives the bridge keeps the control socket "connectable" and
        # shrugs off SIGTERM.  Children drop the socket and go back to the
        # default signal behaviour.
        def _after_fork_in_child():
            try:
                srv.close()
            except Exception:
                pass
            for sig in (signal.SIGTERM, signal.SIGINT):
                try:
                    signal.signal(sig, signal.SIG_DFL)
                except Exception:
                    pass

        if hasattr(os, "register_at_fork"):
            os.register_at_fork(after_in_child=_after_fork_in_child)
        self._log(f"listening on unix socket {self.sock_path}")

        def _handle_sig(signum, _frame):
            self._log(f"received signal {signum}, shutting down bridge...")
            raise SystemExit(0)

        try:
            signal.signal(signal.SIGTERM, _handle_sig)
            signal.signal(signal.SIGINT, _handle_sig)
        except Exception:
            pass

        try:
            while True:
                conn, _ = srv.accept()
                th = threading.Thread(target=self._client_worker, args=(conn,), daemon=True)
                th.start()
        finally:
            srv.close()
            if os.path.exists(self.sock_path):
                try:
                    os.unlink(self.sock_path)
                except OSError:
                    pass


if HAS_RNS:
    class _BridgeAnnounceHandler:
        aspect_filter = None

        def __init__(self, bridge: ReticBridge):
            self.bridge = bridge

        def received_announce(self, destination_hash, announced_identity, app_data):
            try:
                dest_hex = destination_hash.hex() if hasattr(destination_hash, "hex") else str(destination_hash)
                hops = -1
                try:
                    hops = int(RNS.Transport.hops_to(destination_hash))
                except Exception:
                    hops = -1
                rssi = None
                snr = None
                try:
                    if announced_identity is not None:
                        rssi = getattr(announced_identity, "rssi", None)
                        snr = getattr(announced_identity, "snr", None)
                    if rssi is None and hasattr(RNS.Transport, "get_packet_rssi") and hasattr(destination_hash, "hex"):
                        rssi = RNS.Transport.get_packet_rssi(destination_hash)
                    if snr is None and hasattr(RNS.Transport, "get_packet_snr") and hasattr(destination_hash, "hex"):
                        snr = RNS.Transport.get_packet_snr(destination_hash)
                except Exception:
                    pass
                with self.bridge.lock:
                    self.bridge.peer_metrics[dest_hex.lower()] = {
                        "hops": hops,
                        "rssi": rssi,
                        "snr": snr,
                        "ts": time.strftime("%H:%M:%S"),
                    }
                label = ""
                if isinstance(app_data, (bytes, bytearray)):
                    raw_s = app_data.decode("utf-8", errors="ignore")
                    label = "".join(ch for ch in raw_s if 32 <= ord(ch) <= 126 and ch != "?").strip()
                elif app_data is not None:
                    raw_s = str(app_data)
                    label = "".join(ch for ch in raw_s if 32 <= ord(ch) <= 126 and ch != "?").strip()
                self.bridge._append_event("announce", dest_hex, hops, label)
            except Exception as exc:
                self.bridge._log(f"announce handler error: {exc}")
else:
    _BridgeAnnounceHandler = None


def bridge_already_running(sock_path: str) -> bool:
    """True when another bridge is answering requests on sock_path.

    Connecting is not enough: a worker process forked by a bridge that was
    since killed can keep the listening socket open without ever serving it.
    Only a real reply counts.
    """
    if not os.path.exists(sock_path):
        return False
    probe = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    probe.settimeout(2.0)
    try:
        probe.connect(sock_path)
        probe.sendall(b'{"cmd":"get_identity"}\n')
        reply = probe.makefile("rb").readline()
        return isinstance(json.loads(reply.decode("utf-8", errors="replace")), dict)
    except (OSError, ValueError):
        return False
    finally:
        probe.close()


def _finish_process(grace_s: float = 8.0):
    """Make sure the process really ends once the server loop has stopped.

    LXMF forks worker processes for stamp generation; interpreter shutdown
    waits for them (and for any non-daemon thread), which used to leave a
    "stopped" bridge hanging around for minutes holding the radio interface.
    Stop the workers, let the normal exit handlers run (Reticulum saves its
    path table there), and force the exit if that still does not finish.
    """
    try:
        import multiprocessing
        for child in multiprocessing.active_children():
            child.kill()
    except Exception:
        pass
    killer = threading.Timer(grace_s, lambda: os._exit(0))
    killer.daemon = True
    killer.start()


def main():
    sock_path = default_sock_path()
    if bridge_already_running(sock_path):
        # A second bridge would steal the socket from the first one and run
        # the same Reticulum identity twice (the UI auto-starts a bridge and
        # so does the systemd unit).  Leave the running one alone.
        print(f"[bridge] another bridge is already serving {sock_path}; exiting", file=sys.stderr, flush=True)
        return 0
    bridge = ReticBridge(sock_path)
    try:
        bridge.serve_forever()
    finally:
        _finish_process()
    return 0


if __name__ == "__main__":
    sys.exit(main())
