#!/usr/bin/env python3
"""RNS + LXMF + NomadNet .mu + RRC Unix socket bridge for retic-de."""
import json
import os
import socket
import threading
import time
import RNS
import LXMF

SOCK_PATH = os.path.expanduser(os.environ.get("RETIC_BRIDGE_SOCK") or "~/.reticulum/retic-de.sock")
state_lock = threading.Lock()
events = []
inbox = []
rrc_messages = {}  # channel -> list of {"ts": ..., "nick": ..., "text": ...}
micron_cache = {}  # "dest_hex:/path.mu" -> list of lines
alerts = []        # list of {"id": ..., "ts": ..., "from": ..., "dest_hash": ..., "category": ..., "text": ..., "verified": ...}
alert_sender_cooldowns = {}  # sender_hex -> last_accepted_unix_ts
known_lxmf_peers = set()
known_peer_last_seen = {}     # dest_hex -> unix_ts
known_propagation_nodes = {}  # dest_hex -> {"ts": ..., "hops": ..., "label": ..., "last_seen": unix_ts}
PEER_STALE_TTL_S = 3600.0
receipts = []                 # list of {"id": ..., "ts": ..., "dest": ..., "status": "DELIVERED"|"FAILED"|"PROPAGATED"}
transfers = []
DOWNLOADS_DIR = os.path.expanduser("~/.local/share/retic-de/downloads")

HISTORY_DIR = os.path.expanduser("~/.local/share/retic-de/history")
INBOX_LOG_PATH = os.path.join(HISTORY_DIR, "inbox.jsonl")
RRC_LOG_PATH = os.path.join(HISTORY_DIR, "rrc_history.jsonl")


def _persist_jsonl(path, obj):
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "a", encoding="utf-8") as f:
            f.write(json.dumps(obj, ensure_ascii=False) + "\n")
    except Exception:
        pass


def _load_persisted_history():
    if os.path.isfile(INBOX_LOG_PATH):
        try:
            with open(INBOX_LOG_PATH, "r", encoding="utf-8", errors="replace") as f:
                lines = f.read().splitlines()[-60:]
            for ln in lines:
                if ln.strip():
                    inbox.append(json.loads(ln))
        except Exception:
            pass
    if os.path.isfile(RRC_LOG_PATH):
        try:
            with open(RRC_LOG_PATH, "r", encoding="utf-8", errors="replace") as f:
                lines = f.read().splitlines()[-120:]
            for ln in lines:
                if ln.strip():
                    rec = json.loads(ln)
                    ch = rec.get("channel") or "#mesh"
                    rrc_messages.setdefault(ch, []).append({
                        "ts": rec.get("ts", ""),
                        "nick": rec.get("nick", "peer"),
                        "text": rec.get("text", ""),
                    })
        except Exception:
            pass


import subprocess

CAPTURES_DIR = os.path.expanduser("~/.local/share/retic-de/captures")

VOICE_DIR = os.path.expanduser("~/.local/share/retic-de/voice")
NOMAD_PAGES_DIR = os.path.expanduser("~/.nomadnet/pages")
auto_ack_enabled = False
micron_host_dest = None
micron_host_active = False


def _record_voice_memo(seconds=8):
    os.makedirs(VOICE_DIR, exist_ok=True)
    dur = max(3, min(20, int(seconds or 8)))
    ts = time.strftime("%Y%m%d_%H%M%S")
    out_opus = os.path.join(VOICE_DIR, f"vox_{ts}.ogg")
    # Record mono 8kHz low-bitrate Opus (~8-14 kbps) so 8s fits comfortably under 15KB for LoRa LXMF
    candidates = [
        ["ffmpeg", "-y", "-loglevel", "error", "-f", "alsa", "-i", "default",
         "-t", str(dur), "-ac", "1", "-ar", "8000", "-c:a", "libopus", "-b:a", "10k", out_opus],
        ["ffmpeg", "-y", "-loglevel", "error", "-f", "pulse", "-i", "default",
         "-t", str(dur), "-ac", "1", "-ar", "8000", "-c:a", "libopus", "-b:a", "10k", out_opus],
    ]
    for cmd_args in candidates:
        try:
            res = subprocess.run(cmd_args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=dur + 5)
            if res.returncode == 0 and os.path.isfile(out_opus) and os.path.getsize(out_opus) > 0:
                return True, out_opus, f"vox {dur}s -> {os.path.basename(out_opus)} ({os.path.getsize(out_opus)}B)"
        except Exception:
            pass
    # Fallback: record raw WAV via arecord and compress with ffmpeg if available
    tmp_wav = os.path.join(VOICE_DIR, f"tmp_{ts}.wav")
    try:
        r1 = subprocess.run(["arecord", "-d", str(dur), "-f", "S16_LE", "-r", "8000", "-c", "1", tmp_wav],
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=dur + 4)
        if r1.returncode == 0 and os.path.isfile(tmp_wav):
            r2 = subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-i", tmp_wav,
                                 "-c:a", "libopus", "-b:a", "10k", out_opus],
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=5)
            try:
                os.unlink(tmp_wav)
            except Exception:
                pass
            if r2.returncode == 0 and os.path.isfile(out_opus) and os.path.getsize(out_opus) > 0:
                return True, out_opus, f"vox {dur}s -> {os.path.basename(out_opus)} ({os.path.getsize(out_opus)}B)"
    except Exception:
        pass
    return False, "", "voice_record_failed (check mic/alsa/pulse)"


def _ensure_default_micron_pages():
    os.makedirs(NOMAD_PAGES_DIR, exist_ok=True)
    idx_file = os.path.join(NOMAD_PAGES_DIR, "index.mu")
    if not os.path.isfile(idx_file):
        with open(idx_file, "w", encoding="utf-8") as f:
            f.write(
                ">>> RETIC-DE OFF-GRID NODE <<<\n"
                "========================================\n"
                "[#] LOCAL NOMADNET / MICRON HOST\n\n"
                "`F2a8`!Node Status:`! ONLINE\n"
                "Pages:\n"
                "  -> [Live Telemetry & Alerts] :/page/status.mu\n"
            )
    status_file = os.path.join(NOMAD_PAGES_DIR, "status.mu")
    with state_lock:
        recent_alerts = list(alerts[-5:])
    lines = [
        ">>> RETIC-DE LIVE STATUS BOARD <<<",
        "========================================",
        f"Updated: {time.strftime('%Y-%m-%d %H:%M:%S')}",
        f"Known Peers: {len(known_lxmf_peers)} | Inbox: {len(inbox)}",
        "",
        "[#] RECENT EMERGENCY / ADVISORY ALERTS:",
    ]
    if not recent_alerts:
        lines.append("  (no active alerts)")
    else:
        for a in recent_alerts:
            lines.append(f"  [{a.get('ts','')}] [{a.get('category','')}] {a.get('text','')}")
    with open(status_file, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")


def _serve_micron_request(req_bytes, link):
    try:
        req_path = req_bytes.decode("utf-8", errors="replace").strip() or "/page/index.mu"
    except Exception:
        req_path = "/page/index.mu"
    _ensure_default_micron_pages()
    rel = req_path.lstrip("/")
    if rel.startswith("page/"):
        rel = rel[5:]
    safe_rel = os.path.normpath(rel).lstrip("./")
    target_fp = os.path.join(NOMAD_PAGES_DIR, safe_rel)
    if not os.path.isfile(target_fp):
        body = f">>> 404 NOT FOUND: {req_path} <<<\nAvailable: :/page/index.mu, :/page/status.mu\n".encode("utf-8")
    else:
        with open(target_fp, "rb") as pf:
            body = pf.read()
    try:
        if len(body) <= 380:
            link.send(body)
        else:
            import tempfile
            tf = tempfile.NamedTemporaryFile(delete=False)
            tf.write(body)
            tf.close()
            RNS.Resource(open(tf.name, "rb"), link, callback=lambda r: os.unlink(tf.name))
    except Exception:
        pass


def _toggle_micron_host(enable):
    global micron_host_dest, micron_host_active
    if not enable:
        micron_host_active = False
        return True, "Micron .mu host OFF"
    _ensure_default_micron_pages()
    if micron_host_dest is None and local_dest is not None:
        micron_host_dest = RNS.Destination(
            local_dest.identity,
            RNS.Destination.IN,
            RNS.Destination.SINGLE,
            "nomadnet",
            "node",
        )
        def on_link(lk):
            lk.set_packet_callback(lambda data, pkt: _serve_micron_request(data, lk))
        micron_host_dest.set_link_established_callback(on_link)
    micron_host_active = True
    try:
        if micron_host_dest is not None:
            micron_host_dest.announce(app_data=b"RETIC-DE Micron Node")
    except Exception:
        pass
    h_hex = RNS.prettyhexrep(micron_host_dest.hash).strip("<>") if micron_host_dest is not None else "local"
    return True, f"HOSTING .mu @ {h_hex[:16]}..."


RNS_CONFIG_PATH = os.path.expanduser("~/.reticulum/config")

LORA_REGIONS = {
    "US915": {
        "label": "US / North America (914.875 MHz, BW 125kHz, SF8, CR5, 22dBm)",
        "frequency": 914875000,
        "bandwidth": 125000,
        "spreadingfactor": 8,
        "codingrate": 5,
        "txpower": 22,
    },
    "US915_LR": {
        "label": "US Long-Range (915.000 MHz, BW 125kHz, SF10, CR5, 22dBm)",
        "frequency": 915000000,
        "bandwidth": 125000,
        "spreadingfactor": 10,
        "codingrate": 5,
        "txpower": 22,
    },
    "EU868": {
        "label": "EU / UK 868 ISM (869.525 MHz, BW 125kHz, SF8, CR5, 14dBm)",
        "frequency": 869525000,
        "bandwidth": 125000,
        "spreadingfactor": 8,
        "codingrate": 5,
        "txpower": 14,
    },
    "EU433": {
        "label": "EU / Asia 433 ISM (433.600 MHz, BW 125kHz, SF8, CR5, 10dBm)",
        "frequency": 433600000,
        "bandwidth": 125000,
        "spreadingfactor": 8,
        "codingrate": 5,
        "txpower": 10,
    },
    "AU915": {
        "label": "Australia / NZ (925.875 MHz, BW 250kHz, SF9, CR5, 20dBm)",
        "frequency": 925875000,
        "bandwidth": 250000,
        "spreadingfactor": 9,
        "codingrate": 5,
        "txpower": 20,
    },
    "AS923": {
        "label": "Southeast Asia AS923 (920.500 MHz, BW 125kHz, SF8, CR5, 16dBm)",
        "frequency": 920500000,
        "bandwidth": 125000,
        "spreadingfactor": 8,
        "codingrate": 5,
        "txpower": 16,
    },
    "CN470": {
        "label": "China CN470 (470.300 MHz, BW 125kHz, SF9, CR5, 17dBm)",
        "frequency": 470300000,
        "bandwidth": 125000,
        "spreadingfactor": 9,
        "codingrate": 5,
        "txpower": 17,
    },
}


def _detect_serial_port():
    import glob
    for pat in ["/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cu.usb*"]:
        matches = sorted(glob.glob(pat))
        if matches:
            return matches[0]
    return "/dev/ttyACM0"


def _apply_lora_region_config(region_code, port_override="", freq_hz=0, bw_hz=0, sf=0, cr=0, txp=0):
    code = (region_code or "US915").strip().upper()
    preset = dict(LORA_REGIONS.get(code, LORA_REGIONS["US915"]))
    if freq_hz > 0:
        preset["frequency"] = int(freq_hz)
    if bw_hz > 0:
        preset["bandwidth"] = int(bw_hz)
    if sf > 0:
        preset["spreadingfactor"] = int(sf)
    if cr > 0:
        preset["codingrate"] = int(cr)
    if txp > 0:
        preset["txpower"] = int(txp)
    port = (port_override or "").strip() or _detect_serial_port()

    os.makedirs(os.path.dirname(RNS_CONFIG_PATH), exist_ok=True)
    if os.path.isfile(RNS_CONFIG_PATH):
        with open(RNS_CONFIG_PATH, "r", encoding="utf-8", errors="replace") as f:
            lines = f.read().splitlines()
    else:
        lines = [
            "[reticulum]",
            "  enable_transport = False",
            "  share_instance = True",
            "",
            "[interfaces]",
        ]

    # Locate existing RNodeInterface section or append [[RNode LoRa]] under [interfaces]
    in_interfaces = False
    rnode_start = -1
    rnode_end = len(lines)
    for idx, ln in enumerate(lines):
        st = ln.strip()
        if st == "[interfaces]":
            in_interfaces = True
            continue
        if st.startswith("[") and not st.startswith("[["):
            if in_interfaces and rnode_start != -1:
                rnode_end = idx
                break
            in_interfaces = False
        if in_interfaces and st.startswith("[[") and st.endswith("]]"):
            if rnode_start != -1:
                rnode_end = idx
                break
            # Check if this subsection has type = RNodeInterface
            for look in range(idx + 1, min(len(lines), idx + 18)):
                lst = lines[look].strip()
                if lst.startswith("["):
                    break
                if lst.replace(" ", "").lower() == "type=rnodeinterface":
                    rnode_start = idx
                    break

    block = [
        "  [[RNode LoRa]]",
        "    type = RNodeInterface",
        "    enabled = yes",
        f"    port = {port}",
        f"    frequency = {preset['frequency']}",
        f"    bandwidth = {preset['bandwidth']}",
        f"    txpower = {preset['txpower']}",
        f"    spreadingfactor = {preset['spreadingfactor']}",
        f"    codingrate = {preset['codingrate']}",
    ]

    if rnode_start != -1:
        # Preserve existing port if port_override wasn't passed and existing port is valid
        if not port_override:
            for look in range(rnode_start + 1, rnode_end):
                lst = lines[look].strip()
                if lst.startswith("port") and "=" in lst:
                    existing_p = lst.split("=", 1)[1].strip()
                    if existing_p:
                        block[3] = f"    port = {existing_p}"
                    break
        new_lines = lines[:rnode_start] + block + lines[rnode_end:]
    else:
        if "[interfaces]" not in [l.strip() for l in lines]:
            lines.extend(["", "[interfaces]"])
        new_lines = lines + [""] + block

    with open(RNS_CONFIG_PATH, "w", encoding="utf-8") as f:
        f.write("\n".join(new_lines) + "\n")

    summary = (
        f"{code} -> {preset['frequency']/1e6:.3f}MHz BW{preset['bandwidth']//1000}k "
        f"SF{preset['spreadingfactor']} CR{preset['codingrate']} TX{preset['txpower']}dBm ({block[3].strip()})"
    )
    return True, summary



def _list_video_devices():
    import glob
    devs = sorted(glob.glob("/dev/video*"))
    out = []
    for dpath in devs:
        base = os.path.basename(dpath)
        sys_name = os.path.join("/sys/class/video4linux", base, "name")
        label = dpath
        if os.path.isfile(sys_name):
            try:
                with open(sys_name, "r", encoding="utf-8", errors="replace") as nf:
                    n = nf.read().strip()
                if n:
                    label = f"{dpath} ({n})"
            except Exception:
                pass
        out.append(f"{dpath}|{label}")
    return out


def _take_screenshot(lora_compact=False):
    os.makedirs(CAPTURES_DIR, exist_ok=True)
    ts = time.strftime("%Y%m%d_%H%M%S")
    ext = "jpg" if lora_compact else "png"
    out_path = os.path.join(CAPTURES_DIR, f"screen_{ts}.{ext}")
    display = os.environ.get("DISPLAY", ":0.0")
    if lora_compact:
        candidates = [
            ["ffmpeg", "-y", "-loglevel", "error", "-f", "x11grab", "-i", display,
             "-vf", "scale=320:-1,format=gray", "-frames:v", "1", "-q:v", "16", out_path],
            ["scrot", "-z", "-q", "20", out_path],
        ]
    else:
        candidates = [
            ["scrot", "-z", out_path],
            ["import", "-window", "root", out_path],
            ["grim", out_path],
            ["ffmpeg", "-y", "-loglevel", "error", "-f", "x11grab", "-i", display, "-frames:v", "1", out_path],
        ]
    for cmd_args in candidates:
        try:
            res = subprocess.run(cmd_args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=6)
            if res.returncode == 0 and os.path.isfile(out_path) and os.path.getsize(out_path) > 0:
                mode_tag = "LORA" if lora_compact else "FULL"
                return True, out_path, f"[{mode_tag}] {os.path.basename(out_path)} ({os.path.getsize(out_path)}B)"
        except Exception:
            pass
    return False, "", "no_screenshot_tool_or_display"


def _take_webcam_photo(device="/dev/video0", lora_compact=False):
    os.makedirs(CAPTURES_DIR, exist_ok=True)
    ts = time.strftime("%Y%m%d_%H%M%S")
    out_path = os.path.join(CAPTURES_DIR, f"cam_{ts}.jpg")
    dev = (device or "/dev/video0").strip()
    if not os.path.exists(dev):
        for fallback in ["/dev/video0", "/dev/video1", "/dev/video2"]:
            if os.path.exists(fallback):
                dev = fallback
                break
    if lora_compact:
        candidates = [
            ["ffmpeg", "-y", "-loglevel", "error", "-f", "v4l2", "-video_size", "320x240",
             "-i", dev, "-vf", "scale=320:240,format=gray", "-frames:v", "1", "-q:v", "16", out_path],
            ["fswebcam", "-r", "320x240", "-d", dev, "--no-banner", "--jpeg", "35", out_path],
        ]
    else:
        candidates = [
            ["ffmpeg", "-y", "-loglevel", "error", "-f", "v4l2", "-video_size", "640x480",
             "-i", dev, "-frames:v", "1", "-q:v", "5", out_path],
            ["fswebcam", "-r", "640x480", "-d", dev, "--no-banner", out_path],
        ]
    for cmd_args in candidates:
        try:
            res = subprocess.run(cmd_args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=7)
            if res.returncode == 0 and os.path.isfile(out_path) and os.path.getsize(out_path) > 0:
                mode_tag = "LORA" if lora_compact else "FULL"
                return True, out_path, f"[{mode_tag}] {os.path.basename(out_path)} ({os.path.getsize(out_path)}B)"
        except Exception:
            pass
    return False, "", f"webcam_capture_failed ({dev})"

ALERT_RECV_COOLDOWN_S = 60.0
router = None
local_dest = None
alert_announce_dest = None
propagation_node_hex = "" 


def _apply_propagation_node(node_hex):
    global propagation_node_hex
    clean = str(node_hex or "").strip().replace("<", "").replace(">", "")
    propagation_node_hex = clean
    if not clean or router is None:
        return False, "cleared"
    try:
        dest_bytes = bytes.fromhex(clean)
        if hasattr(router, "set_outbound_propagation_node"):
            router.set_outbound_propagation_node(dest_bytes)
            return True, clean
    except Exception as exc:
        return False, str(exc)
    return False, "unsupported"


def _record_receipt(msg_id, dest_hex, status):
    with state_lock:
        receipts.append({
            "id": str(msg_id),
            "ts": time.strftime("%H:%M:%S"),
            "dest": dest_hex,
            "status": status,
        })
        if len(receipts) > 60:
            receipts.pop(0)
        _append_event({
            "type": "lxmf_receipt",
            "ts": time.strftime("%H:%M:%S"),
            "dest": dest_hex,
            "hops": -1,
            "data": f"LXMF {status} -> {dest_hex[:14]}...",
        })


def _dispatch_lxmf(out_dest, body, title, msg_id=""):
    dest_hex = RNS.prettyhexrep(out_dest.hash).strip("<>") if getattr(out_dest, "hash", None) else "unknown"
    tracking_id = str(msg_id or f"{int(time.time() * 1000)}")
    msg = LXMF.LXMessage(
        out_dest,
        local_dest,
        body,
        title=title,
        desired_method=LXMF.LXMessage.OPPORTUNISTIC,
    )
    if propagation_node_hex and hasattr(msg, "try_propagation_on_fail"):
        try:
            msg.try_propagation_on_fail = True
        except Exception:
            pass
    try:
        if hasattr(msg, "register_delivery_callback"):
            msg.register_delivery_callback(lambda m: _record_receipt(tracking_id, dest_hex, "DELIVERED"))
        if hasattr(msg, "register_failed_callback"):
            msg.register_failed_callback(lambda m: _record_receipt(tracking_id, dest_hex, "FAILED"))
    except Exception:
        pass
    router.handle_outbound(msg)
    return msg, tracking_id


def _append_event(ev):
    events.append(ev)
    if len(events) > 120:
        events.pop(0)


def _append_rrc(channel, nick, text):
    ch = channel.strip() if channel and channel.strip() else "#mesh"
    if not ch.startswith("#"):
        ch = "#" + ch
    entry = {
        "ts": time.strftime("%H:%M"),
        "nick": nick or "remote",
        "text": text,
    }
    rrc_messages.setdefault(ch, []).append(entry)
    if len(rrc_messages[ch]) > 80:
        rrc_messages[ch] = rrc_messages[ch][-80:]
    _persist_jsonl(RRC_LOG_PATH, {"channel": ch, **entry})
    return ch, entry


def _record_alert(src_hash, category, text, verified=False, enforce_cooldown=True):
    now = time.time()
    key = (src_hash or "broadcast").lower().strip("<>")
    if enforce_cooldown:
        last_ts = alert_sender_cooldowns.get(key, 0.0)
        if now - last_ts < ALERT_RECV_COOLDOWN_S:
            return False, int(ALERT_RECV_COOLDOWN_S - (now - last_ts))
    alert_sender_cooldowns[key] = now
    cat = (category or "DISASTER").strip().upper()
    item = {
        "id": f"{int(now * 1000)}-{len(alerts) + 1}",
        "ts": time.strftime("%H:%M:%S"),
        "from": src_hash or "MESH-BROADCAST",
        "dest_hash": key,
        "category": cat,
        "text": (text or "Emergency Mesh Alert").strip(),
        "verified": bool(verified),
    }
    alerts.append(item)
    if len(alerts) > 40:
        alerts.pop(0)
    _append_event({
        "type": "alert_recv",
        "ts": item["ts"],
        "dest": src_hash or "broadcast",
        "hops": -1,
        "data": f"[{cat}] {item['text'][:48]}",
    })
    return True, 0


class AnnounceWatcher:
    aspect_filter = None

    def received_announce(self, destination_hash, announced_identity, app_data):
        hops = RNS.Transport.hops_to(destination_hash)
        hex_dest = RNS.prettyhexrep(destination_hash).strip("<>")
        data_str = ""
        if app_data:
            try:
                data_str = app_data.decode("utf-8", errors="replace")
            except Exception:
                data_str = repr(app_data)
        entry = {
            "type": "announce",
            "ts": time.strftime("%H:%M:%S"),
            "dest": RNS.prettyhexrep(destination_hash),
            "hops": hops if hops is not None else -1,
            "data": data_str,
        }
        now_ts = time.time()
        with state_lock:
            known_lxmf_peers.add(hex_dest)
            known_peer_last_seen[hex_dest] = now_ts
            lower_d = data_str.lower()
            if "propagation" in lower_d or "lxmf.propagation" in lower_d or "prop" in lower_d:
                known_propagation_nodes[hex_dest] = {
                    "ts": entry["ts"],
                    "hops": entry["hops"],
                    "label": data_str or f"prop:{hex_dest[:10]}",
                    "last_seen": now_ts,
                }
            _append_event(entry)
            # Also ingest emergency mesh broadcasts carried in app_data ("RETIC_ALERT|CATEGORY|MESSAGE")
            if data_str.startswith("RETIC_ALERT|"):
                parts = data_str.split("|", 2)
                cat = parts[1] if len(parts) > 1 else "DISASTER"
                msg_txt = parts[2] if len(parts) > 2 else "Emergency Alert"
                _record_alert(hex_dest, cat, msg_txt, verified=bool(announced_identity), enforce_cooldown=True)
            elif data_str.startswith("RETIC_DISTRESS|"):
                parts = data_str.split("|", 3)
                callsign = parts[1] if len(parts) > 1 else "PEER"
                coords = parts[2] if len(parts) > 2 else ""
                d_txt = parts[3] if len(parts) > 3 else "Distress signal"
                coord_part = f" @ {coords}" if coords else ""
                full_d = f"DISTRESS [{callsign}{coord_part}]: {d_txt}"
                _record_alert(hex_dest, "DISTRESS", full_d, verified=bool(announced_identity), enforce_cooldown=True)


def lxmf_delivery_callback(message):
    try:
        src_hash = RNS.prettyhexrep(message.source_hash) if message.source_hash else "unknown"
        title = message.title_as_string() if hasattr(message, "title_as_string") else (
            message.title.decode("utf-8", errors="replace") if isinstance(message.title, (bytes, bytearray)) else str(message.title or "")
        )
        content = message.content_as_string() if hasattr(message, "content_as_string") else (
            message.content.decode("utf-8", errors="replace") if isinstance(message.content, (bytes, bytearray)) else str(message.content or "")
        )
        verified = bool(getattr(message, "signature_validated", False))

        title_upper = title.strip().upper()
        if title_upper.startswith("DISTRESS") or title_upper.startswith("[DISTRESS"):
            with state_lock:
                known_lxmf_peers.add(src_hash.strip("<>"))
                _record_alert(src_hash, "DISTRESS", content, verified=verified, enforce_cooldown=True)
            return

        if title_upper.startswith("ALERT:") or title_upper.startswith("[ALERT"):
            cat = "DISASTER"
            if ":" in title:
                cat = title.split(":", 1)[1].strip().upper() or "DISASTER"
            with state_lock:
                known_lxmf_peers.add(src_hash.strip("<>"))
                _record_alert(src_hash, cat, content, verified=verified, enforce_cooldown=True)
            return

        if title_upper.startswith("RRC:") or title_upper.startswith("[RRC"):
            ch = "#mesh"
            if ":" in title:
                ch = title.split(":", 1)[1].strip() or "#mesh"
            nick = src_hash[:10]
            body_text = content
            if "|" in content:
                p0, p1, p2 = (content.split("|", 2) + ["", ""])[:3]
                if p0.startswith("#"):
                    ch, nick, body_text = p0.strip(), p1.strip() or nick, p2
            with state_lock:
                ch_norm, _ = _append_rrc(ch, nick, body_text)
                _append_event({
                    "type": "rrc_recv",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": src_hash,
                    "hops": -1,
                    "data": f"RRC {ch_norm} <{nick}> {body_text[:40]}",
                })
            return

        attach_note = ""
        fields = getattr(message, "fields", None)
        if isinstance(fields, dict):
            file_field = fields.get(5) or fields.get(LXMF.FIELD_FILE_ATTACHMENTS if hasattr(LXMF, "FIELD_FILE_ATTACHMENTS") else 5)
            if isinstance(file_field, (list, tuple)) and len(file_field) > 0:
                os.makedirs(DOWNLOADS_DIR, exist_ok=True)
                for entry_f in file_field[:5]:
                    fname = "attachment.bin"
                    fbytes = b""
                    if isinstance(entry_f, (list, tuple)) and len(entry_f) >= 2:
                        fname = os.path.basename(str(entry_f[0] or "attachment.bin"))
                        raw_d = entry_f[1]
                        fbytes = raw_d if isinstance(raw_d, (bytes, bytearray)) else str(raw_d).encode("utf-8", errors="replace")
                    elif isinstance(entry_f, dict):
                        fname = os.path.basename(str(entry_f.get("name") or "attachment.bin"))
                        raw_d = entry_f.get("data") or b""
                        fbytes = raw_d if isinstance(raw_d, (bytes, bytearray)) else str(raw_d).encode("utf-8", errors="replace")
                    if fbytes:
                        out_fp = os.path.join(DOWNLOADS_DIR, f"{int(time.time())}_{fname}")
                        try:
                            with open(out_fp, "wb") as af:
                                af.write(fbytes)
                            attach_note += f" [SAVED: {os.path.basename(out_fp)} ({len(fbytes)}B)]"
                            transfers.append({
                                "ts": time.strftime("%H:%M:%S"),
                                "dir": "RX",
                                "peer": src_hash[:14],
                                "file": os.path.basename(out_fp),
                                "size": len(fbytes),
                            })
                            if len(transfers) > 40:
                                transfers.pop(0)
                        except Exception as aex:
                            attach_note += f" [SAVE_ERR: {aex}]"
        if attach_note:
            content = (content + attach_note).strip()

        first_saved_path = ""
        if attach_note and transfers:
            last_tr = transfers[-1]
            if last_tr.get("dir") == "RX" and last_tr.get("file"):
                first_saved_path = os.path.join(DOWNLOADS_DIR, last_tr["file"])

        item = {
            "id": f"{int(time.time() * 1000)}-{len(inbox) + 1}",
            "from": src_hash,
            "dest_hash": src_hash,
            "timestamp": time.strftime("%Y-%m-%d %H:%M:%S"),
            "subject": title or "LXMF Dispatch",
            "body": content,
            "verified": verified,
            "attachment_path": first_saved_path,
        }
        _persist_jsonl(INBOX_LOG_PATH, item)
        with state_lock:
            inbox.append(item)
        # Inbound Auto-Ack responder for unattended base/vehicle nodes
        cmd_lower = content.strip().lower()
        if auto_ack_enabled and (cmd_lower.startswith("/ping") or cmd_lower.startswith("/status")) and message.source_hash:
            try:
                reply_id = RNS.Identity.recall(message.source_hash)
                if reply_id:
                    r_dest = RNS.Destination(
                        reply_id,
                        RNS.Destination.OUT,
                        RNS.Destination.SINGLE,
                        "lxmf",
                        "delivery",
                    )
                    ack_txt = f"AUTO-ACK [RETIC-DE] ONLINE @ {time.strftime('%H:%M:%S')} | PEERS:{len(known_lxmf_peers)}"
                    _dispatch_lxmf(r_dest, ack_txt, "AUTO-ACK")
            except Exception:
                pass
            if len(inbox) > 100:
                inbox.pop(0)
            _append_event({
                "type": "lxmf_recv",
                "ts": time.strftime("%H:%M:%S"),
                "dest": src_hash,
                "hops": -1,
                "data": f"LXMF from {src_hash}: {item['subject']}",
            })
    except Exception as exc:
        with state_lock:
            _append_event({
                "type": "error",
                "ts": time.strftime("%H:%M:%S"),
                "dest": "bridge",
                "hops": -1,
                "data": f"lxmf callback error: {exc}",
            })


def _fetch_micron_page(dest_hex, page_path, timeout_s=4.0):
    clean_hex = dest_hex.strip().replace("<", "").replace(">", "")
    clean_path = page_path.strip()
    if not clean_path.startswith("/"):
        clean_path = "/" + clean_path

    cache_key = f"{clean_hex}:{clean_path}"
    with state_lock:
        cached = list(micron_cache[cache_key]) if cache_key in micron_cache and micron_cache[cache_key] else None

    try:
        dest_bytes = bytes.fromhex(clean_hex)
    except ValueError:
        return False, "invalid_hex_dest", [f"ERR: invalid destination hex: {clean_hex}"]

    dest_id = RNS.Identity.recall(dest_bytes)
    if not dest_id:
        RNS.Transport.request_path(dest_bytes)
        return False, "path_requested", [
            f">>> NOMADNET FETCH // {clean_hex[:16]}... <<<",
            f"Requested RNS path for {clean_path}.",
            "Wait for node announce and retry fetch.",
        ]

    aspects_to_try = [
        ("nomadnet", "node"),
        ("micron", "page"),
        ("rnide", "node"),
    ]
    result_holder = {"lines": None, "err": None}
    done_ev = threading.Event()

    for app_name, aspect in aspects_to_try:
        out_dest = RNS.Destination(
            dest_id,
            RNS.Destination.OUT,
            RNS.Destination.SINGLE,
            app_name,
            aspect,
        )
        link = RNS.Link(out_dest)
        result_holder["lines"] = None
        result_holder["err"] = None
        done_ev.clear()

        def on_established(lk):
            def on_packet(data, packet):
                try:
                    txt = data.decode("utf-8", errors="replace")
                except Exception:
                    txt = repr(data)
                result_holder["lines"] = txt.splitlines() if txt else ["(empty .mu page)"]
                done_ev.set()

            def on_resource_done(resource):
                try:
                    with open(resource.data_file, "rb") as rf:
                        raw_mu = rf.read().decode("utf-8", errors="replace")
                    result_holder["lines"] = raw_mu.splitlines() if raw_mu else ["(empty .mu resource)"]
                except Exception as rex:
                    result_holder["err"] = str(rex)
                done_ev.set()

            lk.set_packet_callback(on_packet)
            if hasattr(lk, "set_resource_callback"):
                try:
                    lk.set_resource_callback(on_resource_done)
                except Exception:
                    pass
            try:
                lk.send(clean_path.encode("utf-8"))
            except Exception as sx:
                result_holder["err"] = str(sx)
                done_ev.set()

        link.set_link_established_callback(on_established)
        if done_ev.wait(timeout=timeout_s):
            try:
                link.teardown()
            except Exception:
                pass
            if result_holder["lines"] is not None:
                lines = result_holder["lines"]
                with state_lock:
                    micron_cache[cache_key] = list(lines)
                    _append_event({
                        "type": "micron_fetch",
                        "ts": time.strftime("%H:%M:%S"),
                        "dest": clean_hex,
                        "hops": RNS.Transport.hops_to(dest_bytes) or -1,
                        "data": f"Fetched {clean_path} ({len(lines)} lines)",
                    })
                return True, "", lines
        else:
            try:
                link.teardown()
            except Exception:
                pass

    local_mu = os.path.expanduser(os.path.join("~/.nomadnet/pages", clean_path.lstrip("/")))
    if os.path.isfile(local_mu):
        try:
            with open(local_mu, "r", encoding="utf-8", errors="replace") as lf:
                lines = lf.read().splitlines()
            with state_lock:
                micron_cache[cache_key] = list(lines)
            return True, "local_cache", lines
        except Exception as lx:
            return False, str(lx), [f"ERR reading local page: {lx}"]

    if cached is not None:
        return True, "stale_cache", cached

    return False, "timeout_or_unreachable", [
        f">>> NOMADNET FETCH // {clean_path} <<<",
        f"Node {clean_hex[:16]}... did not respond within {timeout_s:.1f}s.",
        "Ensure target node advertises a NomadNet/Micron link endpoint,",
        "or place cached .mu files in ~/.nomadnet/pages/.",
    ]


def _send_rrc_message(channel, nick, text, target_dest_hex=""):
    ch_norm, entry = _append_rrc(channel, nick or "local", text)
    sent_network = False
    note = "local_only"

    clean_dest = target_dest_hex.strip().replace("<", "").replace(">", "")
    if clean_dest:
        try:
            dest_bytes = bytes.fromhex(clean_dest)
            dest_id = RNS.Identity.recall(dest_bytes)
            if not dest_id:
                RNS.Transport.request_path(dest_bytes)
                note = "path_requested"
            else:
                out_dest = RNS.Destination(
                    dest_id,
                    RNS.Destination.OUT,
                    RNS.Destination.SINGLE,
                    "lxmf",
                    "delivery",
                )
                payload = f"{ch_norm}|{entry['nick']}|{text}"
                msg = LXMF.LXMessage(
                    out_dest,
                    local_dest,
                    payload,
                    title=f"RRC:{ch_norm}",
                    desired_method=LXMF.LXMessage.OPPORTUNISTIC,
                )
                router.handle_outbound(msg)
                sent_network = True
                note = "lxmf_routed"
        except ValueError:
            note = "invalid_dest_hex"
        except Exception as exc:
            note = f"send_err:{exc}"

    _append_event({
        "type": "rrc_send",
        "ts": time.strftime("%H:%M:%S"),
        "dest": clean_dest or ch_norm,
        "hops": -1,
        "data": f"RRC {ch_norm} <{entry['nick']}> {text[:36]} [{note}]",
    })
    return ch_norm, entry, sent_network, note


def handle_client(conn):
    try:
        conn.settimeout(6.0)
        chunks = []
        while True:
            data = conn.recv(4096)
            if not data:
                break
            chunks.append(data)
            if b"\n" in data:
                break
        raw = b"".join(chunks).decode("utf-8", errors="replace").strip()
        req = json.loads(raw) if raw else {"cmd": "poll"}
        cmd = req.get("cmd", "poll")

        if cmd == "prune_peers":
            max_age = float(req.get("max_age_s") or PEER_STALE_TTL_S)
            cutoff = time.time() - max_age
            pruned = 0
            with state_lock:
                for p_hex in list(known_lxmf_peers):
                    if known_peer_last_seen.get(p_hex, 0.0) < cutoff:
                        known_lxmf_peers.discard(p_hex)
                        known_peer_last_seen.pop(p_hex, None)
                        pruned += 1
                for p_hex in list(known_propagation_nodes.keys()):
                    if known_propagation_nodes[p_hex].get("last_seen", 0.0) < cutoff:
                        known_propagation_nodes.pop(p_hex, None)
                        pruned += 1
            conn.sendall((json.dumps({"ok": True, "note": f"pruned {pruned} stale peers"}) + "\n").encode("utf-8"))

        elif cmd == "poll":
            since_idx = int(req.get("since_event", 0) or 0)
            since_msg = int(req.get("since_msg", 0) or 0)
            since_alert = int(req.get("since_alert", 0) or 0)
            since_rcpt = int(req.get("since_receipt", 0) or 0)
            rrc_ch = str(req.get("rrc_channel") or "#mesh").strip()
            if not rrc_ch.startswith("#"):
                rrc_ch = "#" + rrc_ch
            since_rrc = int(req.get("since_rrc", 0) or 0)

            with state_lock:
                ev_slice = events[since_idx:] if 0 <= since_idx <= len(events) else list(events)
                next_ev = len(events)
                msg_slice = inbox[since_msg:] if 0 <= since_msg <= len(inbox) else list(inbox)
                next_msg = len(inbox)
                alert_slice = alerts[since_alert:] if 0 <= since_alert <= len(alerts) else list(alerts)
                next_alert = len(alerts)
                rcpt_slice = receipts[since_rcpt:] if 0 <= since_rcpt <= len(receipts) else list(receipts)
                next_rcpt = len(receipts)
                prop_list = [f"{h}|{meta['label']}|{meta['hops']}" for h, meta in known_propagation_nodes.items()]
                ch_list = list(rrc_messages.get(rrc_ch, []))
                rrc_slice = ch_list[since_rrc:] if 0 <= since_rrc <= len(ch_list) else ch_list
                next_rrc = len(ch_list)

            payload = {
                "ok": True,
                "events": ev_slice,
                "next_event": next_ev,
                "messages": msg_slice,
                "next_msg": next_msg,
                "alerts": alert_slice,
                "next_alert": next_alert,
                "receipts": rcpt_slice,
                "next_receipt": next_rcpt,
                "prop_nodes": prop_list,
                "rrc_channel": rrc_ch,
                "rrc_messages": rrc_slice,
                "next_rrc": next_rrc,
            }
            conn.sendall((json.dumps(payload) + "\n").encode("utf-8"))

        elif cmd == "send_lxmf":
            dest_hex = str(req.get("dest", "")).strip().replace("<", "").replace(">", "")
            subject = str(req.get("subject", "")).strip()
            body = str(req.get("body", ""))
            if not dest_hex or not body:
                conn.sendall(b'{"ok":false,"err":"missing_dest_or_body"}\n')
                return
            try:
                dest_bytes = bytes.fromhex(dest_hex)
            except ValueError:
                conn.sendall(b'{"ok":false,"err":"invalid_hex_dest"}\n')
                return

            dest_id = RNS.Identity.recall(dest_bytes)
            if not dest_id:
                RNS.Transport.request_path(dest_bytes)
                conn.sendall(b'{"ok":false,"err":"path_requested"}\n')
                return

            out_dest = RNS.Destination(
                dest_id,
                RNS.Destination.OUT,
                RNS.Destination.SINGLE,
                "lxmf",
                "delivery",
            )
            req_mid = str(req.get("msg_id") or "")
            _, tid = _dispatch_lxmf(out_dest, body, subject, msg_id=req_mid)
            with state_lock:
                _append_event({
                    "type": "lxmf_send",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": dest_hex,
                    "hops": RNS.Transport.hops_to(dest_bytes) or -1,
                    "data": f"Queued LXMF [{tid}] -> {dest_hex[:16]}...: {subject or body[:32]}",
                })
            conn.sendall((json.dumps({"ok": True, "note": tid}) + "\n").encode("utf-8"))

        elif cmd == "fetch_micron":
            dest_hex = str(req.get("dest", "")).strip()
            page_path = str(req.get("path", "/page/index.mu")).strip()
            ok, err_code, lines = _fetch_micron_page(dest_hex, page_path)
            resp = {
                "ok": ok,
                "err": err_code,
                "dest": dest_hex,
                "path": page_path,
                "lines": lines,
            }
            conn.sendall((json.dumps(resp) + "\n").encode("utf-8"))

        elif cmd == "send_rrc":
            channel = str(req.get("channel") or "#mesh").strip()
            nick = str(req.get("nick") or "local").strip()
            text = str(req.get("text") or "").strip()
            target_dest = str(req.get("dest") or "").strip()
            if not text:
                conn.sendall(b'{"ok":false,"err":"empty_rrc_message"}\n')
                return
            with state_lock:
                ch_norm, entry, sent_net, note = _send_rrc_message(channel, nick, text, target_dest)
            resp = {
                "ok": True,
                "channel": ch_norm,
                "entry": entry,
                "sent_network": sent_net,
                "note": note,
            }
            conn.sendall((json.dumps(resp) + "\n").encode("utf-8"))

        elif cmd == "send_distress":
            callsign = str(req.get("callsign") or "OPERATOR").strip()
            coords = str(req.get("coords") or "").strip()
            text = str(req.get("text") or "MAYDAY / DISTRESS SIGNAL").strip()
            target_hex = str(req.get("dest") or "").strip().replace("<", "").replace(">", "")
            extra_peers = req.get("peers") or []

            coord_suffix = f" @ {coords}" if coords else ""
            formatted_body = f"MAYDAY [{callsign}{coord_suffix}]: {text}"

            sent_count = 0
            targets = set()
            if target_hex:
                targets.add(target_hex)
            else:
                with state_lock:
                    targets.update(known_lxmf_peers)
                for p in extra_peers:
                    cp = str(p).strip().replace("<", "").replace(">", "")
                    if cp:
                        targets.add(cp)

            for dest_hex in targets:
                try:
                    dest_bytes = bytes.fromhex(dest_hex)
                    dest_id = RNS.Identity.recall(dest_bytes)
                    if not dest_id:
                        RNS.Transport.request_path(dest_bytes)
                        continue
                    out_dest = RNS.Destination(
                        dest_id,
                        RNS.Destination.OUT,
                        RNS.Destination.SINGLE,
                        "lxmf",
                        "delivery",
                    )
                    _dispatch_lxmf(out_dest, formatted_body, "DISTRESS:SOS")
                    sent_count += 1
                except Exception:
                    pass

            try:
                if alert_announce_dest is not None:
                    wire_tag = f"RETIC_DISTRESS|{callsign[:24]}|{coords[:32]}|{text[:110]}".encode("utf-8")
                    alert_announce_dest.announce(app_data=wire_tag)
            except Exception:
                pass

            with state_lock:
                _append_event({
                    "type": "distress_send",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": target_hex or "ALL-PEERS",
                    "hops": -1,
                    "data": f"Sent DISTRESS beacon ({sent_count} LXMF + mesh announce)",
                })
            conn.sendall((json.dumps({"ok": True, "sent": sent_count}) + "\n").encode("utf-8"))

        elif cmd == "send_alert":
            category = str(req.get("category") or "DISASTER").strip().upper()
            text = str(req.get("text") or "").strip()
            target_hex = str(req.get("dest") or "").strip().replace("<", "").replace(">", "")
            extra_peers = req.get("peers") or []
            if not text:
                conn.sendall(b'{"ok":false,"err":"empty_alert_text"}\n')
                return

            sent_count = 0
            targets = set()
            if target_hex:
                targets.add(target_hex)
            else:
                with state_lock:
                    targets.update(known_lxmf_peers)
                for p in extra_peers:
                    cp = str(p).strip().replace("<", "").replace(">", "")
                    if cp:
                        targets.add(cp)

            for dest_hex in targets:
                try:
                    dest_bytes = bytes.fromhex(dest_hex)
                    dest_id = RNS.Identity.recall(dest_bytes)
                    if not dest_id:
                        RNS.Transport.request_path(dest_bytes)
                        continue
                    out_dest = RNS.Destination(
                        dest_id,
                        RNS.Destination.OUT,
                        RNS.Destination.SINGLE,
                        "lxmf",
                        "delivery",
                    )
                    _dispatch_lxmf(out_dest, text, f"ALERT:{category}")
                    sent_count += 1
                except Exception:
                    pass

            # Also broadcast over RNS announce app_data so any nearby retic-de node receives it without prior path
            try:
                if alert_announce_dest is not None:
                    wire_tag = f"RETIC_ALERT|{category}|{text[:140]}".encode("utf-8")
                    alert_announce_dest.announce(app_data=wire_tag)
            except Exception:
                pass

            with state_lock:
                _append_event({
                    "type": "alert_send",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": target_hex or "ALL-PEERS",
                    "hops": -1,
                    "data": f"Sent [{category}] alert ({sent_count} LXMF + mesh announce)",
                })
            resp = {"ok": True, "sent": sent_count}
            conn.sendall((json.dumps(resp) + "\n").encode("utf-8"))

        elif cmd == "get_identity":
            lxmf_hex = RNS.prettyhexrep(local_dest.hash).strip("<>") if local_dest is not None else ""
            rns_hex = RNS.prettyhexrep(local_dest.identity.hash).strip("<>") if (local_dest is not None and local_dest.identity is not None) else ""
            conn.sendall((json.dumps({
                "ok": True,
                "lxmf_dest": lxmf_hex,
                "identity_hash": rns_hex,
                "propagation_node": propagation_node_hex,
            }) + "\n").encode("utf-8"))

        elif cmd == "set_propagation":
            node_hex = str(req.get("node") or "").strip()
            ok, info = _apply_propagation_node(node_hex)
            with state_lock:
                _append_event({
                    "type": "prop_cfg",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": node_hex or "none",
                    "hops": -1,
                    "data": f"Propagation node -> {info}",
                })
            conn.sendall((json.dumps({"ok": ok, "note": info}) + "\n").encode("utf-8"))

        elif cmd == "sync_propagation":
            node_hex = str(req.get("node") or propagation_node_hex or "").strip().replace("<", "").replace(">", "")
            if node_hex and node_hex != propagation_node_hex:
                _apply_propagation_node(node_hex)
            if not propagation_node_hex:
                conn.sendall(b'{"ok":false,"err":"no_propagation_node_configured"}\n')
                return
            try:
                if hasattr(router, "request_messages_from_propagation_node"):
                    router.request_messages_from_propagation_node(local_dest.identity)
                with state_lock:
                    _append_event({
                        "type": "prop_sync",
                        "ts": time.strftime("%H:%M:%S"),
                        "dest": propagation_node_hex,
                        "hops": -1,
                        "data": f"Requested LXMF sync from {propagation_node_hex[:16]}...",
                    })
                conn.sendall((json.dumps({"ok": True, "note": f"sync requested ({propagation_node_hex[:16]}...)"}) + "\n").encode("utf-8"))
            except Exception as sync_exc:
                conn.sendall((json.dumps({"ok": False, "err": str(sync_exc)}) + "\n").encode("utf-8"))

        elif cmd == "send_file":
            dest_hex = str(req.get("dest") or "").strip().replace("<", "").replace(">", "")
            fpath = os.path.expanduser(str(req.get("path") or "").strip())
            if not dest_hex or not fpath or not os.path.isfile(fpath):
                conn.sendall(b'{"ok":false,"err":"missing_dest_or_file"}\n')
                return
            fsize = os.path.getsize(fpath)
            if fsize > 65536:
                conn.sendall(b'{"ok":false,"err":"file_exceeds_64kb_limit"}\n')
                return
            try:
                dest_bytes = bytes.fromhex(dest_hex)
            except ValueError:
                conn.sendall(b'{"ok":false,"err":"invalid_hex_dest"}\n')
                return
            dest_id = RNS.Identity.recall(dest_bytes)
            if not dest_id:
                RNS.Transport.request_path(dest_bytes)
                conn.sendall(b'{"ok":false,"err":"path_requested"}\n')
                return
            with open(fpath, "rb") as ff:
                fbytes = ff.read()
            bname = os.path.basename(fpath)
            out_dest = RNS.Destination(
                dest_id,
                RNS.Destination.OUT,
                RNS.Destination.SINGLE,
                "lxmf",
                "delivery",
            )
            msg = LXMF.LXMessage(
                out_dest,
                local_dest,
                f"FILE ATTACHED: {bname} ({len(fbytes)} bytes)",
                title=f"FILE:{bname}",
                desired_method=LXMF.LXMessage.OPPORTUNISTIC,
            )
            try:
                f_idx = LXMF.FIELD_FILE_ATTACHMENTS if hasattr(LXMF, "FIELD_FILE_ATTACHMENTS") else 5
                msg.fields = {f_idx: [[bname, fbytes]]}
            except Exception:
                pass
            router.handle_outbound(msg)
            with state_lock:
                transfers.append({
                    "ts": time.strftime("%H:%M:%S"),
                    "dir": "TX",
                    "peer": dest_hex[:14],
                    "file": bname,
                    "size": len(fbytes),
                })
                if len(transfers) > 40:
                    transfers.pop(0)
                _append_event({
                    "type": "file_send",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": dest_hex,
                    "hops": RNS.Transport.hops_to(dest_bytes) or -1,
                    "data": f"Sent file {bname} ({len(fbytes)}B) -> {dest_hex[:12]}...",
                })
            conn.sendall((json.dumps({"ok": True, "note": f"queued {bname} ({len(fbytes)}B)"}) + "\n").encode("utf-8"))

        elif cmd == "get_gps":
            coords_out = ""
            src_used = "none"
            try:
                gs = socket.create_connection(("127.0.0.1", 2947), timeout=1.0)
                gs.settimeout(1.0)
                gs.sendall(b'?WATCH={"enable":true,"json":true}\n')
                gfile = gs.makefile("r", encoding="utf-8", errors="replace")
                for _ in range(12):
                    line = gfile.readline()
                    if not line:
                        break
                    obj = json.loads(line)
                    if obj.get("class") == "TPV" and ("lat" in obj and "lon" in obj):
                        lat = float(obj["lat"])
                        lon = float(obj["lon"])
                        alt = obj.get("alt")
                        if alt is not None:
                            coords_out = f"{lat:.4f}, {lon:.4f} ({float(alt):.0f}m)"
                        else:
                            coords_out = f"{lat:.4f}, {lon:.4f}"
                        src_used = "gpsd"
                        break
                gs.close()
            except Exception:
                pass
            conn.sendall((json.dumps({
                "ok": coords_out != "",
                "note": coords_out if coords_out else f"no GPS fix ({src_used})",
            }) + "\n").encode("utf-8"))

        elif cmd == "get_topology":
            nodes = []
            seen = set()
            try:
                pt = getattr(RNS.Transport, "path_table", None) or {}
                for dest_b, entry in list(pt.items())[:40]:
                    d_hex = RNS.prettyhexrep(dest_b).strip("<>")
                    if not d_hex or d_hex in seen:
                        continue
                    seen.add(d_hex)
                    hops = -1
                    if isinstance(entry, dict):
                        hops = int(entry.get("hops", -1) or -1)
                    elif isinstance(entry, (list, tuple)) and len(entry) >= 3:
                        try:
                            hops = int(entry[2])
                        except Exception:
                            hops = -1
                    nodes.append({"dest": d_hex, "hops": hops})
            except Exception:
                pass
            with state_lock:
                for p_hex in sorted(known_lxmf_peers):
                    if p_hex and p_hex not in seen:
                        seen.add(p_hex)
                        h = RNS.Transport.hops_to(bytes.fromhex(p_hex)) if len(p_hex) == 32 else -1
                        nodes.append({"dest": p_hex, "hops": h if h is not None else -1})
            conn.sendall((json.dumps({"ok": True, "lines": [f"{n['dest']}|{n['hops']}" for n in nodes]}) + "\n").encode("utf-8"))

        elif cmd == "list_cams":
            devs = _list_video_devices()
            conn.sendall((json.dumps({"ok": True, "lines": devs, "note": f"{len(devs)} video devs"}) + "\n").encode("utf-8"))

        elif cmd == "capture_screen":
            compact = bool(req.get("lora_compact", False))
            ok, cap_path, info = _take_screenshot(lora_compact=compact)
            with state_lock:
                _append_event({
                    "type": "capture_screen",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": "local",
                    "hops": -1,
                    "data": info,
                })
            conn.sendall((json.dumps({"ok": ok, "note": info, "lines": [cap_path] if cap_path else []}) + "\n").encode("utf-8"))

        elif cmd == "capture_cam":
            dev = str(req.get("device") or "/dev/video0").strip()
            compact = bool(req.get("lora_compact", False))
            ok, cap_path, info = _take_webcam_photo(dev, lora_compact=compact)
            with state_lock:
                _append_event({
                    "type": "capture_cam",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": dev,
                    "hops": -1,
                    "data": info,
                })
            conn.sendall((json.dumps({"ok": ok, "note": info, "lines": [cap_path] if cap_path else []}) + "\n").encode("utf-8"))

        elif cmd == "list_serial_ports":
            import glob
            ports = []
            for pat in ["/dev/ttyACM*", "/dev/ttyUSB*", "/dev/cu.usb*"]:
                ports.extend(sorted(glob.glob(pat)))
            conn.sendall((json.dumps({"ok": True, "lines": ports, "note": f"{len(ports)} serial ports"}) + "\n").encode("utf-8"))

        elif cmd == "record_voice":
            secs = int(req.get("seconds") or 8)
            ok, vpath, info = _record_voice_memo(secs)
            with state_lock:
                _append_event({
                    "type": "voice_rec",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": "local",
                    "hops": -1,
                    "data": info,
                })
            conn.sendall((json.dumps({"ok": ok, "note": info, "lines": [vpath] if vpath else []}) + "\n").encode("utf-8"))

        elif cmd == "set_micron_host":
            en = bool(req.get("enabled", False))
            ok, info = _toggle_micron_host(en)
            with state_lock:
                _append_event({
                    "type": "micron_host",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": "local",
                    "hops": -1,
                    "data": info,
                })
            conn.sendall((json.dumps({"ok": ok, "note": info}) + "\n").encode("utf-8"))

        elif cmd == "set_auto_ack":
            global auto_ack_enabled
            auto_ack_enabled = bool(req.get("enabled", False))
            conn.sendall((json.dumps({"ok": True, "note": f"auto_ack={auto_ack_enabled}"}) + "\n").encode("utf-8"))

        elif cmd == "set_lora_region":
            reg = str(req.get("region") or "US915").strip().upper()
            port = str(req.get("port") or "").strip()
            freq = int(req.get("frequency") or 0)
            bw = int(req.get("bandwidth") or 0)
            sf = int(req.get("spreadingfactor") or 0)
            cr = int(req.get("codingrate") or 0)
            txp = int(req.get("txpower") or 0)
            ok, info = _apply_lora_region_config(reg, port_override=port, freq_hz=freq, bw_hz=bw, sf=sf, cr=cr, txp=txp)
            with state_lock:
                _append_event({
                    "type": "lora_cfg",
                    "ts": time.strftime("%H:%M:%S"),
                    "dest": reg,
                    "hops": -1,
                    "data": info,
                })
            conn.sendall((json.dumps({"ok": ok, "note": info}) + "\n").encode("utf-8"))

        else:
            conn.sendall(b'{"ok":false,"err":"unknown_cmd"}\n')
    except Exception as exc:
        err_obj = {"ok": False, "err": str(exc)}
        try:
            conn.sendall((json.dumps(err_obj) + "\n").encode("utf-8"))
        except Exception:
            pass
    finally:
        conn.close()


if __name__ == "__main__":
    os.makedirs(os.path.dirname(SOCK_PATH), exist_ok=True)
    if os.path.exists(SOCK_PATH):
        os.unlink(SOCK_PATH)

    reticulum = RNS.Reticulum()
    id_path = os.path.expanduser("~/.reticulum/retic_de_identity")
    identity = RNS.Identity.from_file(id_path) if os.path.exists(id_path) else RNS.Identity()
    if not os.path.exists(id_path):
        identity.to_file(id_path)

    router = LXMF.LXMRouter(
        identity=identity,
        storagepath=os.path.expanduser("~/.reticulum/lxmf_storage"),
    )
    local_dest = router.register_delivery_identity(identity, display_name="RETIC-DE")
    alert_announce_dest = RNS.Destination(
        identity,
        RNS.Destination.IN,
        RNS.Destination.SINGLE,
        "retic_de",
        "alert",
    )
    router.register_delivery_callback(lxmf_delivery_callback)
    RNS.Transport.register_announce_handler(AnnounceWatcher())

    with state_lock:
        _load_persisted_history()
        if not rrc_messages.get("#mesh"):
            _append_rrc("#mesh", "sys", "Joined #mesh on Reticulum Relay Chat")
        _append_rrc("#ops", "sys", "Joined #ops channel")

    srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    srv.bind(SOCK_PATH)
    os.chmod(SOCK_PATH, 0o660)
    srv.listen(16)
    while True:
        conn, _ = srv.accept()
        threading.Thread(target=handle_client, args=(conn,), daemon=True).start()
