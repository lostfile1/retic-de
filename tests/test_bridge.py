"""Tests for cmd/retic-bridge/bridge.py.

They run without a radio or a Reticulum network: the bridge is started in
"RNS offline" mode inside a throw-away HOME.  Tests that need the real RNS /
LXMF libraries are skipped when those are not installed.

    python3 -m unittest discover -s tests -v
"""
import importlib.util
import json
import os
import re
import shutil
import socket
import stat
import tempfile
import threading
import time
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
_spec = importlib.util.spec_from_file_location("retic_bridge", REPO / "cmd" / "retic-bridge" / "bridge.py")
bridge = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(bridge)

REAL_RNS = bridge.RNS
REAL_LXMF = bridge.LXMF


class OfflineBridgeCase(unittest.TestCase):
    """A ReticBridge with RNS disabled and HOME pointed at a temp dir."""

    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="retic-test-")
        self._old_home = os.environ.get("HOME")
        os.environ["HOME"] = self.tmp
        self._old_has = bridge.HAS_RNS
        bridge.HAS_RNS = False
        bridge._RNS_IMPORT_ERR = "disabled for tests"
        self.sock_path = os.path.join(self.tmp, "b.sock")
        self.b = bridge.ReticBridge(self.sock_path)
        self.b._log = lambda msg: None

    def tearDown(self):
        bridge.HAS_RNS = self._old_has
        if self._old_home is None:
            os.environ.pop("HOME", None)
        else:
            os.environ["HOME"] = self._old_home
        shutil.rmtree(self.tmp, ignore_errors=True)

    def poll(self, **cursors):
        return self.b.handle_command({"cmd": "poll", **cursors})


class SeqLogTests(unittest.TestCase):
    def test_cursor_keeps_advancing_past_the_cap(self):
        log = bridge.SeqLog(3)
        for i in range(10):
            log.append(i)
        self.assertEqual(list(log), [7, 8, 9])
        items, nxt = log.since(9)
        self.assertEqual((items, nxt), ([9], 10))
        log.append(10)
        items, nxt = log.since(nxt)
        self.assertEqual((items, nxt), ([10], 11))

    def test_cursor_older_than_buffer_returns_what_is_left(self):
        log = bridge.SeqLog(3)
        for i in range(10):
            log.append(i)
        self.assertEqual(log.since(2)[0], [7, 8, 9])

    def test_cursor_from_another_run_starts_over(self):
        log = bridge.SeqLog(5)
        log.append("a")
        self.assertEqual(log.since(999), (["a"], 1))

    def test_remove_does_not_shift_cursors(self):
        log = bridge.SeqLog(10)
        for i in range(5):
            log.append(i)
        _, cur = log.since(0)
        self.assertEqual(log.remove_if(lambda v: v == 1), 1)
        log.append(5)
        self.assertEqual(log.since(cur), ([5], 6))


class SanitizerTests(unittest.TestCase):
    def test_safe_filename(self):
        self.assertEqual(bridge.safe_filename("../../etc/passwd"), "passwd")
        self.assertEqual(bridge.safe_filename("..\\..\\x.bat"), "x.bat")
        self.assertEqual(bridge.safe_filename(b"photo 1.jpg"), "photo_1.jpg")
        self.assertEqual(bridge.safe_filename(".bashrc"), "bashrc")
        self.assertEqual(bridge.safe_filename(""), "attachment.bin")
        self.assertEqual(bridge.safe_filename("a\x00b/.."), "attachment.bin")
        self.assertLessEqual(len(bridge.safe_filename("x" * 500)), 80)

    def test_safe_slot(self):
        self.assertEqual(bridge.safe_slot("../Alpha-1!"), "alpha-1")
        self.assertEqual(bridge.safe_slot("///"), "general")


class PollCursorTests(OfflineBridgeCase):
    def test_events_still_arrive_after_more_than_200(self):
        cur = self.poll()["next_event"]
        for i in range(450):
            self.b._append_event("announce", f"{i:032x}", 1, "node")
        r = self.poll(since_event=cur)
        self.assertEqual(len(r["events"]), 200)  # capped backlog
        cur = r["next_event"]
        self.assertEqual(cur, 450)
        self.b._append_event("announce", "ab" * 16, 2, "late")
        r = self.poll(since_event=cur)
        self.assertEqual([e["data"] for e in r["events"]], ["late"])
        self.assertEqual(self.poll(since_event=r["next_event"])["events"], [])

    def test_rrc_and_alert_cursors_past_cap(self):
        for i in range(130):
            self.b._append_rrc("#mesh", "n", f"m{i}")
            self.b._append_alert("WEATHER", f"a{i}")
        r = self.poll()
        self.b._append_rrc("mesh", "n", "new")
        self.b._append_alert("SOS", "new")
        r2 = self.poll(since_rrc=r["next_rrc"], since_alert=r["next_alert"])
        self.assertEqual([m["text"] for m in r2["rrc_messages"]], ["new"])
        self.assertEqual([a["text"] for a in r2["alerts"]], ["new"])

    def test_session_id_is_reported(self):
        self.assertTrue(self.poll()["session"])

    def test_delete_msg_keeps_later_messages_visible(self):
        for i in range(3):
            self.b.messages.append({"id": f"m{i}", "body": str(i)})
        cur = self.poll()["next_msg"]
        self.b.handle_command({"cmd": "delete_msg", "msg_id": "m0"})
        self.b.messages.append({"id": "m3", "body": "3"})
        r = self.poll(since_msg=cur)
        self.assertEqual([m["id"] for m in r["messages"]], ["m3"])

    def test_prune_uses_real_time_not_clock_strings(self):
        self.b._append_event("announce", "aa" * 16, 1, "old")
        self.b.events.items[0]["t"] = time.time() - 7200
        self.b.events.items[0]["ts"] = "23:59:59"  # would never sort as "old"
        self.b._append_event("announce", "bb" * 16, 1, "fresh")
        r = self.b.handle_command({"cmd": "prune_peers", "max_age_s": 3600})
        self.assertIn("pruned 1", r["note"])
        self.assertEqual([e["data"] for e in self.b.events], ["fresh"])


class OutboxTests(OfflineBridgeCase):
    def test_message_queued_during_a_retry_pass_is_not_lost(self):
        self.b._queue_outbox("aa" * 16, "s", "first", msg_id="one")

        def fake_send(**kw):
            if kw["msg_id"] == "one":
                # a new message is queued while the retry pass is running
                self.b._queue_outbox("bb" * 16, "s", "second", msg_id="two")
                return True, ""
            return False, "path_requested"

        self.b._send_lxmf_internal = fake_send
        sent, waiting = self.b._retry_outbox_once(force=True)
        self.assertEqual((sent, waiting), (1, 1))
        self.assertEqual([x["msg_id"] for x in self.b.outbox], ["two"])

    def test_backoff_and_expiry(self):
        self.b._queue_outbox("aa" * 16, "s", "body", msg_id="x")
        calls = []
        self.b._send_lxmf_internal = lambda **kw: (calls.append(1), (False, "path_requested"))[1]
        self.b._retry_outbox_once()            # not due yet
        self.assertEqual(len(calls), 0)
        self.b._retry_outbox_once(force=True)  # manual RETRY ignores backoff
        self.assertEqual(len(calls), 1)
        self.assertGreater(self.b.outbox[0]["next_try"], time.time() + 10)
        self.b.outbox[0]["queued_at"] = time.time() - bridge.OUTBOX_TTL_S - 1
        self.b._retry_outbox_once(force=True)
        self.assertEqual(self.b.outbox, [])
        self.assertEqual([(r["id"], r["status"]) for r in self.b.receipts], [("x", "FAILED")])

    def test_outbox_survives_restart(self):
        self.b._queue_outbox("aa" * 16, "s", "body", msg_id="keep", via_prop=True)
        again = bridge.ReticBridge(self.sock_path)
        self.assertEqual(again.outbox[0]["msg_id"], "keep")
        self.assertTrue(again.outbox[0]["via_prop"])


class DropAndPageTests(OfflineBridgeCase):
    def test_drop_roundtrip_and_slot_sanitising(self):
        self.b.handle_command({"cmd": "put_drop", "slot": "../../evil", "text": "hi"})
        self.assertEqual(os.listdir(self.b.drops_dir), ["evil.json"])
        self.assertEqual(self.b._load_dead_drop("EVIL")["text"], "hi")
        self.b.handle_command({"cmd": "del_drop", "slot": "evil"})
        self.assertEqual(os.listdir(self.b.drops_dir), [])

    def test_drop_store_is_bounded(self):
        for i in range(70):
            self.b._save_dead_drop(f"s{i}", {"slot": f"s{i}", "text": "x"})
        self.assertEqual(len(os.listdir(self.b.drops_dir)), 64)

    def test_micron_pages_cannot_escape_pages_dir(self):
        secret = os.path.join(self.tmp, "secret.txt")
        Path(secret).write_text("TOP SECRET")
        Path(self.b.pages_dir, "hello.mu").write_text("hello page")
        os.symlink(secret, os.path.join(self.b.pages_dir, "link.mu"))
        self.assertEqual(self.b._build_local_micron_page("/page/hello.mu"), "hello page")
        for evil in ("/page/../../secret.txt", "/page/link.mu", "/../secret.txt"):
            self.assertNotIn("TOP SECRET", self.b._build_local_micron_page(evil))

    def test_fetch_micron_rejects_non_hex_destination(self):
        r = self.b.handle_command({"cmd": "fetch_micron", "dest": "../../../etc", "path": "/passwd"})
        self.assertFalse(r["ok"])


class FakeMessage:
    def __init__(self, content, title="", fields=None, mid=b"\x01" * 16, src=b"\xaa" * 16):
        self.source_hash = src
        self.destination_hash = b"\xbb" * 16
        self.title = title
        self.content = content
        self.hash = mid
        self.fields = fields
        self.signature_validated = True


@unittest.skipIf(REAL_LXMF is None, "LXMF not installed")
class IncomingMessageTests(OfflineBridgeCase):
    def setUp(self):
        super().setUp()
        self.sent = []
        self.b._send_lxmf_internal = lambda **kw: (self.sent.append(kw), (True, ""))[1]
        self.b.lxmf_dest = type("D", (), {"hexhash": "cc" * 16})()

    def test_attachment_name_from_peer_is_never_a_path(self):
        fields = {REAL_LXMF.FIELD_FILE_ATTACHMENTS: [["../../../.bashrc", b"payload"]]}
        self.b._on_lxmf_delivery(FakeMessage("see file", fields=fields))
        saved = os.listdir(self.b.downloads_dir)
        self.assertEqual(len(saved), 1)
        self.assertTrue(saved[0].endswith("_bashrc"))
        self.assertFalse(os.path.exists(os.path.join(self.tmp, ".bashrc")))
        self.assertTrue(self.b.messages.items[0]["attachment_path"].startswith(self.b.downloads_dir))

    def test_bad_attachment_does_not_lose_the_message(self):
        fields = {REAL_LXMF.FIELD_FILE_ATTACHMENTS: [[b"\x00\xff", b"x"], "junk"]}
        self.b._on_lxmf_delivery(FakeMessage("text survives", fields=fields))
        self.assertEqual(self.b.messages.items[0]["body"], "text survives")

    def test_redelivery_is_ignored(self):
        self.b.auto_ack = True
        for _ in range(3):
            self.b._on_lxmf_delivery(FakeMessage("hello"))
        self.assertEqual(len(self.b.messages), 1)
        self.assertEqual(len(self.sent), 1)
        lines = Path(self.b.inbox_history_path).read_text().strip().splitlines()
        self.assertEqual(len(lines), 1)

    def test_ping_status_and_ack_replies(self):
        self.b.auto_ack = True
        self.b._on_lxmf_delivery(FakeMessage("/ping", mid=b"\x01" * 16, src=b"\x01" * 16))
        self.b._on_lxmf_delivery(FakeMessage("/status", mid=b"\x02" * 16, src=b"\x02" * 16))
        self.b._on_lxmf_delivery(FakeMessage("hi there", mid=b"\x03" * 16, src=b"\x03" * 16))
        bodies = [m["body"] for m in self.sent]
        self.assertTrue(bodies[0].startswith("[PONG]"))
        self.assertTrue(bodies[1].startswith("[STATUS] up="))
        self.assertTrue(bodies[2].startswith("[ACK]"))

    def test_auto_replies_do_not_loop_and_are_rate_limited(self):
        self.b.auto_ack = True
        for i, text in enumerate(["[ACK] received", "[PONG] 12:00:00", "[STATUS] up=1m", "[DROP OK] slot=a"]):
            self.b._on_lxmf_delivery(FakeMessage(text, mid=bytes([i + 1]) * 16))
        self.assertEqual(self.sent, [])
        for i in range(5):
            self.b._on_lxmf_delivery(FakeMessage("/ping", mid=bytes([i + 50]) * 16))
        self.assertEqual(len(self.sent), 1)

    def test_responder_is_off_by_default(self):
        self.b._on_lxmf_delivery(FakeMessage("/ping"))
        self.assertEqual(self.sent, [])

    def test_bulletin_board_is_bounded(self):
        self.b.micron_host = True
        for i in range(bridge.MAX_BULLETINS + 10):
            self.b._on_lxmf_delivery(FakeMessage(f"/post Title {i} | body", mid=i.to_bytes(16, "big")))
        self.assertEqual(len(list(Path(self.b.pages_dir).glob("bbs_*.mu"))), bridge.MAX_BULLETINS)
        self.b._on_lxmf_delivery(FakeMessage("/post " + "T" * 500 + " | " + "B" * 100000, mid=b"\xfe" * 16))
        newest = max(Path(self.b.pages_dir).glob("bbs_*.mu"), key=lambda p: p.stat().st_mtime)
        self.assertLess(len(newest.name), 64)
        self.assertLess(newest.stat().st_size, bridge.MAX_BULLETIN_BYTES + 1024)

    def test_bulletins_ignored_unless_hosting(self):
        self.b._on_lxmf_delivery(FakeMessage("/post T | body"))
        self.assertEqual(list(Path(self.b.pages_dir).glob("bbs_*.mu")), [])


@unittest.skipIf(REAL_RNS is None, "RNS not installed")
class RemoteShellAuthTests(OfflineBridgeCase):
    def set_allowed(self, hashes, enabled=True):
        return self.b.handle_command({"cmd": "set_rnsh_host", "enabled": enabled, "allowed_hashes": hashes})

    def test_empty_allowlist_denies_everyone(self):
        peer = REAL_RNS.Identity()
        note = self.set_allowed([])["note"]
        self.assertIn("denied", note)
        self.assertFalse(self.b._rnsh_peer_allowed(peer))
        self.assertFalse(self.b._rnsh_peer_allowed(None))

    def test_contact_lxmf_address_authorises_that_peer_only(self):
        friend, stranger = REAL_RNS.Identity(), REAL_RNS.Identity()
        friend_lxmf = REAL_RNS.Destination.hash(friend, "lxmf", "delivery").hex()
        self.set_allowed(["<" + friend_lxmf.upper() + ">"])
        self.assertTrue(self.b._rnsh_peer_allowed(friend))
        self.assertFalse(self.b._rnsh_peer_allowed(stranger))

    def test_identity_hash_also_accepted(self):
        friend = REAL_RNS.Identity()
        self.set_allowed([friend.hexhash])
        self.assertTrue(self.b._rnsh_peer_allowed(friend))

    def test_truncated_hashes_are_not_trusted(self):
        friend = REAL_RNS.Identity()
        self.set_allowed([friend.hexhash[:12], "", "zz" * 16, friend.hexhash[:1]])
        self.assertEqual(self.b.rnsh_allowed_hashes, set())
        self.assertFalse(self.b._rnsh_peer_allowed(friend))


class VoiceControlTests(OfflineBridgeCase):
    class FakeLink:
        def __init__(self):
            self.cb = None

        def set_packet_callback(self, cb):
            self.cb = cb

        def set_link_closed_callback(self, cb):
            pass

    def test_remote_accept_cannot_open_the_microphone(self):
        started = []
        self.b._start_voice_media_workers = lambda link: started.append(link)
        link = self.FakeLink()
        self.b._voice_attach_link_callbacks(link)
        # incoming call that the operator has not answered
        self.b.voice_link, self.b.voice_call_state = link, "RINGING"
        link.cb(b"VCTL:ACCEPT", None)
        self.assertEqual(started, [])
        self.assertEqual(self.b.voice_call_state, "RINGING")
        # idle node
        self.b.voice_link, self.b.voice_call_state = None, "IDLE"
        link.cb(b"VCTL:ACCEPT", None)
        self.assertEqual(started, [])
        # a call we placed ourselves being answered is fine
        self.b.voice_link, self.b.voice_call_state = link, "CALLING"
        link.cb(b"VCTL:ACCEPT", None)
        self.assertEqual(started, [link])
        self.assertEqual(self.b.voice_call_state, "ACTIVE")


USER_CONFIG = """\
# my hand-written config
[reticulum]
  enable_transport = False
  share_instance = Yes

[interfaces]
  [[Default Interface]]
    type = AutoInterface
    enabled = Yes

  # a TCP uplink I added myself
  [[Home Server]]
    type = TCPClientInterface
    enabled = yes
    target_host = example.org
    target_port = 4242

[logging]
  loglevel = 4
"""

HAS_CONFIGOBJ = bridge._load_configobj() is not None


def without_managed_block(text):
    lines = bridge._strip_managed_lora_blocks(text.splitlines())
    return [ln for ln in lines if ln.strip()]


class LoraPresetTests(unittest.TestCase):
    def test_presets_match_the_summaries_shown_in_the_ui(self):
        go_src = "\n".join(f.read_text() for f in sorted((REPO / "cmd" / "retic-de").glob("*.go")))
        shown = dict(re.findall(r'return "([A-Z0-9_]+): (\d[^"]*dBm)"', go_src))
        self.assertEqual(set(shown), set(bridge.LORA_PRESETS))
        for region in bridge.LORA_PRESETS:
            self.assertEqual(bridge.lora_preset_summary(region), f"{region}: {shown[region]}")

    def test_presets_are_valid_rnode_settings(self):
        for region, pr in bridge.LORA_PRESETS.items():
            self.assertTrue(137_000_000 <= pr["frequency"] <= 1_020_000_000, region)
            self.assertIn(pr["bandwidth"], (125000, 250000, 500000), region)
            self.assertTrue(7 <= pr["spreadingfactor"] <= 12, region)
            self.assertTrue(5 <= pr["codingrate"] <= 8, region)
            self.assertTrue(0 <= pr["txpower"] <= 22, region)

    def test_stable_serial_path_prefers_by_id_link(self):
        tmp = tempfile.mkdtemp(prefix="retic-serial-")
        try:
            dev = os.path.join(tmp, "ttyUSB0")
            Path(dev).write_text("")
            by_id = os.path.join(tmp, "by-id")
            os.mkdir(by_id)
            os.symlink(dev, os.path.join(by_id, "usb-RNode_1234-if00"))
            self.assertEqual(bridge.stable_serial_path(dev, by_id), os.path.join(by_id, "usb-RNode_1234-if00"))
            self.assertEqual(bridge.stable_serial_path(dev, os.path.join(tmp, "missing")), dev)
        finally:
            shutil.rmtree(tmp, ignore_errors=True)


@unittest.skipUnless(HAS_CONFIGOBJ, "Reticulum config parser not installed")
class LoraConfigRenderTests(unittest.TestCase):
    PORT = "/dev/ttyUSB0"

    def parse(self, text):
        return bridge._load_configobj()(text.splitlines())

    def test_adds_a_real_rnode_interface_inside_interfaces(self):
        out = bridge.render_rnode_config(USER_CONFIG, "EU868", self.PORT)
        cfg = self.parse(out)
        sect = cfg["interfaces"][bridge.RNODE_SECTION]
        self.assertEqual(sect["type"], "RNodeInterface")
        self.assertEqual(sect["enabled"], "yes")
        self.assertEqual(sect["port"], self.PORT)
        self.assertEqual(int(sect["frequency"]), 869525000)
        self.assertEqual(int(sect["bandwidth"]), 125000)
        self.assertEqual(int(sect["spreadingfactor"]), 8)
        self.assertEqual(int(sect["codingrate"]), 5)
        self.assertEqual(int(sect["txpower"]), 14)
        self.assertEqual(int(sect["airtime_limit_long"]), 10)
        # [interfaces] is not the last section here: the others must survive
        self.assertEqual(cfg["logging"]["loglevel"], "4")
        self.assertEqual(list(cfg["interfaces"].keys()), ["Default Interface", "Home Server", bridge.RNODE_SECTION])
        self.assertNotIn(bridge.RNODE_SECTION, cfg["logging"])

    def test_every_other_line_is_left_exactly_as_written(self):
        out = bridge.render_rnode_config(USER_CONFIG, "US915", self.PORT)
        self.assertEqual(without_managed_block(out), [ln for ln in USER_CONFIG.splitlines() if ln.strip()])

    def test_changing_region_replaces_the_block_and_off_removes_it(self):
        once = bridge.render_rnode_config(USER_CONFIG, "US915", self.PORT)
        twice = bridge.render_rnode_config(once, "AU915", "/dev/ttyACM0")
        self.assertEqual(twice.count(bridge.RNODE_BLOCK_BEGIN), 1)
        sect = self.parse(twice)["interfaces"][bridge.RNODE_SECTION]
        self.assertEqual((sect["port"], int(sect["frequency"]), int(sect["bandwidth"])), ("/dev/ttyACM0", 925875000, 250000))
        self.assertEqual(bridge.render_rnode_config(twice, "AU915", "/dev/ttyACM0"), twice)  # idempotent
        off = bridge.render_rnode_config(twice, "OFF", "")
        self.assertNotIn("RNodeInterface", off)
        self.assertEqual(off.strip(), USER_CONFIG.strip())

    def test_works_on_reticulums_default_config(self):
        try:
            import importlib
            default_cfg = "\n".join(importlib.import_module("RNS.Reticulum").__default_rns_config__) + "\n"
        except Exception:
            self.skipTest("RNS not installed")
        out = bridge.render_rnode_config(default_cfg, "US915_LR", self.PORT)
        sect = self.parse(out)["interfaces"][bridge.RNODE_SECTION]
        self.assertEqual(int(sect["spreadingfactor"]), 10)
        self.assertEqual(without_managed_block(out), [ln for ln in default_cfg.splitlines() if ln.strip()])

    def test_creates_interfaces_section_when_missing(self):
        out = bridge.render_rnode_config("[reticulum]\n  share_instance = Yes\n", "CN470", self.PORT)
        self.assertEqual(self.parse(out)["interfaces"][bridge.RNODE_SECTION]["port"], self.PORT)

    def test_old_comment_only_block_is_cleaned_up(self):
        legacy = USER_CONFIG + "\n# RETIC-DE LORA REGION\n# region=US915 port=auto\n"
        out = bridge.render_rnode_config(legacy, "US915", self.PORT)
        self.assertNotIn("RETIC-DE LORA REGION", out)
        self.assertNotIn("region=US915", out)

    def test_refuses_to_fight_an_interface_the_operator_wrote(self):
        mine = USER_CONFIG.replace("[logging]", "  [[My RNode]]\n    type = RNodeInterface\n    port = /dev/ttyUSB0\n    frequency = 867200000\n\n[logging]")
        with self.assertRaises(bridge.LoraConfigError) as ctx:
            bridge.render_rnode_config(mine, "EU868", self.PORT)
        self.assertIn("My RNode", str(ctx.exception))
        # a different port is fine
        bridge.render_rnode_config(mine, "EU868", "/dev/ttyACM3")
        clash = USER_CONFIG.replace("[logging]", f"  [[{bridge.RNODE_SECTION}]]\n    type = RNodeInterface\n\n[logging]")
        with self.assertRaises(bridge.LoraConfigError):
            bridge.render_rnode_config(clash, "EU868", self.PORT)

    def test_bad_input_is_rejected(self):
        for region, port in (("MOON1", self.PORT), ("US915", ""), ("", self.PORT)):
            with self.assertRaises(bridge.LoraConfigError):
                bridge.render_rnode_config(USER_CONFIG, region, port)
        with self.assertRaises(bridge.LoraConfigError):
            bridge.render_rnode_config(USER_CONFIG + f"\n  {bridge.RNODE_BLOCK_BEGIN}\n", "US915", self.PORT)


@unittest.skipUnless(HAS_CONFIGOBJ, "Reticulum config parser not installed")
class LoraCommandTests(OfflineBridgeCase):
    def setUp(self):
        super().setUp()
        self.cfg = os.path.join(self.b.rns_dir, "config")
        os.makedirs(self.b.rns_dir, exist_ok=True)
        Path(self.cfg).write_text(USER_CONFIG)
        os.chmod(self.cfg, 0o600)
        self._old_list = bridge.list_serial_ports
        self.ports = []
        bridge.list_serial_ports = lambda: list(self.ports)

    def tearDown(self):
        bridge.list_serial_ports = self._old_list
        super().tearDown()

    def set_region(self, region, port=""):
        return self.b.handle_command({"cmd": "set_lora_region", "region": region, "port": port})

    def test_writes_config_keeps_backup_and_asks_for_restart(self):
        r = self.set_region("us915", "/dev/null")  # any existing /dev node stands in for the radio
        self.assertTrue(r["ok"], r)
        self.assertEqual(r["restart"], "bridge")
        self.assertIn("914.875 MHz", r["note"])
        text = Path(self.cfg).read_text()
        self.assertIn("port = /dev/null", text)
        self.assertIn("frequency = 914875000", text)
        self.assertEqual(Path(self.cfg + ".retic-de.bak").read_text(), USER_CONFIG)
        self.assertEqual(stat.S_IMODE(os.stat(self.cfg).st_mode), 0o600)
        self.assertFalse(os.path.exists(self.cfg + ".retic-de.tmp"))
        again = self.set_region("US915", "/dev/null")
        self.assertEqual((again["ok"], again["restart"]), (True, ""))
        off = self.set_region("OFF")
        self.assertEqual((off["ok"], off["restart"]), (True, "bridge"))
        self.assertEqual(Path(self.cfg).read_text().strip(), USER_CONFIG.strip())

    def test_auto_port_needs_exactly_one_candidate(self):
        r = self.set_region("EU868")
        self.assertFalse(r["ok"])
        self.assertIn("no USB serial port", r["err"])
        self.ports = ["/dev/null", "/dev/zero"]
        r = self.set_region("EU868", "auto")
        self.assertFalse(r["ok"])
        self.assertIn("pick", r["err"])
        self.ports = ["/dev/null"]
        self.assertTrue(self.set_region("EU868")["ok"])
        self.assertEqual(Path(self.cfg).read_text().count("port = /dev/null"), 1)

    def test_errors_leave_the_config_untouched(self):
        for region, port in (("US915", "/dev/does-not-exist"), ("US915", "/etc/passwd"), ("NOPE", "/dev/null")):
            r = self.set_region(region, port)
            self.assertFalse(r["ok"], (region, port))
        self.assertEqual(Path(self.cfg).read_text(), USER_CONFIG)
        self.assertFalse(os.path.exists(self.cfg + ".retic-de.bak"))
        os.unlink(self.cfg)
        r = self.set_region("US915", "/dev/null")
        self.assertFalse(r["ok"])
        self.assertIn("does not exist", r["err"])


class VoiceCodecTests(unittest.TestCase):
    def test_ogg_pages_round_trip_through_the_reader(self):
        packets = [b"OpusHead" + bytes(11), b"\x08" + os.urandom(59), os.urandom(255), os.urandom(600), b"x"]
        stream = b"".join(bridge.ogg_page(7, i, i * 2880, p) for i, p in enumerate(packets))
        reader = bridge.OggPacketReader()
        got = []
        for i in range(0, len(stream), 37):  # arbitrary chunking, as from a pipe
            got += reader.feed(stream[i:i + 37])
        self.assertEqual(got, packets)

    def test_ogg_crc_matches_the_reference_value(self):
        # Page checksum is CRC-32 with polynomial 0x04c11db7, no reflection,
        # zero init: the standard check string gives 0x89a1897f.
        self.assertEqual(bridge.ogg_crc(b"123456789"), 0x89A1897F)

    def test_reader_resyncs_after_garbage(self):
        page = bridge.ogg_page(1, 0, 0, b"hello")
        reader = bridge.OggPacketReader()
        self.assertEqual(reader.feed(b"\x00\xffjunkOgg" + page + b"tail"), [b"hello"])

    def test_writer_emits_headers_then_one_page_per_frame(self):
        w = bridge.OggOpusWriter()
        reader = bridge.OggPacketReader()
        pkts = reader.feed(w.headers() + w.frame(b"\x08abc") + w.frame(b"\x08def"))
        self.assertTrue(pkts[0].startswith(b"OpusHead"))
        self.assertTrue(pkts[1].startswith(b"OpusTags"))
        self.assertEqual(pkts[2:], [b"\x08abc", b"\x08def"])
        self.assertEqual(w.granule, 2 * 48 * bridge.VOICE_OPUS_FRAME_MS)

    def test_frame_bundles_round_trip_and_fit_one_link_packet(self):
        frames = [os.urandom(60) for _ in range(bridge.VOICE_OPUS_FRAMES_PER_PACKET)]
        payload = bridge.pack_opus_frames(65535, frames)
        self.assertLessEqual(len(payload) + 5, bridge.VOICE_OPUS_MAX_PAYLOAD)
        self.assertEqual(bridge.unpack_opus_frames(payload), (65535, frames))

    def test_malformed_bundles_from_the_network_are_rejected(self):
        for bad in (b"", b"\x00", b"\x00\x01", b"\x00\x01\x00", b"\x00\x01\x05ab", b"\x00\x01" + b"\x01a" * 17):
            self.assertIsNone(bridge.unpack_opus_frames(bad), bad)

    def test_sequence_order_handles_wrap_around(self):
        self.assertTrue(bridge.opus_seq_newer(0, -1))
        self.assertTrue(bridge.opus_seq_newer(6, 3))
        self.assertFalse(bridge.opus_seq_newer(3, 3))
        self.assertFalse(bridge.opus_seq_newer(3, 6))
        self.assertTrue(bridge.opus_seq_newer(2, 65533))
        self.assertFalse(bridge.opus_seq_newer(65533, 2))

    def test_real_encoder_and_decoder_agree_with_our_framing(self):
        if shutil.which("ffmpeg") is None or not bridge.voice_opus_available():
            self.skipTest("ffmpeg with libopus not installed")
        import math
        import struct as st
        import subprocess
        pcm = b"".join(st.pack("<h", int(12000 * math.sin(2 * math.pi * 440 * n / 8000))) for n in range(8000 * 2))
        enc = subprocess.run(bridge.voice_opus_encode_cmd(), input=pcm, stdout=subprocess.PIPE, timeout=60)
        frames = [p for p in bridge.OggPacketReader().feed(enc.stdout) if not p.startswith(b"Opus")]
        self.assertGreaterEqual(len(frames), 30)           # 2 s of 60 ms frames
        self.assertLessEqual(max(len(f) for f in frames), 80)  # ~8 kbit/s
        writer = bridge.OggOpusWriter()
        stream = writer.headers()
        for i in range(0, len(frames), 3):
            if i == 9:
                continue  # a lost packet must not break the stream
            seq, bundle = bridge.unpack_opus_frames(bridge.pack_opus_frames(i, frames[i:i + 3]))
            stream += b"".join(writer.frame(f) for f in bundle)
        dec = subprocess.run(bridge.voice_opus_decode_cmd(), input=stream, stdout=subprocess.PIPE, timeout=60)
        samples = st.unpack("<%dh" % (len(dec.stdout) // 2), dec.stdout[:len(dec.stdout) // 2 * 2])
        self.assertGreater(len(samples), 8000)             # more than a second came back
        mid = samples[len(samples) // 4: 3 * len(samples) // 4]
        crossings = sum(1 for a, b in zip(mid, mid[1:]) if (a < 0) != (b < 0))
        self.assertAlmostEqual(crossings / 2 / (len(mid) / 8000), 440, delta=25)


class VoiceNegotiationTests(OfflineBridgeCase):
    def attach(self):
        link = VoiceControlTests.FakeLink()
        self.b._voice_attach_link_callbacks(link)
        self.b.voice_link, self.b.voice_call_state = link, "ACTIVE"
        return link

    def test_peer_codec_list_is_recorded(self):
        link = self.attach()
        link.cb(b"VCTL:CODECS:opus, PCM ,", None)
        self.assertEqual(self.b.voice_peer_codecs, {"opus", "pcm"})

    def test_codec_list_from_a_stale_link_is_ignored(self):
        self.attach()
        other = VoiceControlTests.FakeLink()
        self.b._voice_attach_link_callbacks(other)
        other.cb(b"VCTL:CODECS:opus", None)
        self.assertEqual(self.b.voice_peer_codecs, set())

    def test_both_audio_formats_are_queued_and_bad_opus_is_dropped(self):
        link = self.attach()
        link.cb(b"VAUD:" + b"\x01\x02" * 160, None)
        link.cb(b"VOPA:" + bridge.pack_opus_frames(5, [b"abc", b"de"]), None)
        link.cb(b"VOPA:\x00", None)
        self.assertEqual([q[0] for q in self.b.voice_rx_queue], ["pcm", "opus"])
        self.assertEqual(self.b.voice_rx_queue[1][1:], (5, [b"abc", b"de"]))

    def test_we_only_offer_opus_when_we_can_do_it(self):
        old = os.environ.get("RETIC_VOICE_CODEC")
        os.environ["RETIC_VOICE_CODEC"] = "pcm"
        try:
            self.assertEqual(self.b._voice_codecs_packet(), b"VCTL:CODECS:pcm")
        finally:
            if old is None:
                os.environ.pop("RETIC_VOICE_CODEC", None)
            else:
                os.environ["RETIC_VOICE_CODEC"] = old

    def test_hangup_forgets_the_peer_codecs(self):
        link = self.attach()
        link.cb(b"VCTL:CODECS:opus", None)
        self.b._teardown_voice_call("test")
        self.assertEqual(self.b.voice_peer_codecs, set())


class PropHostTests(OfflineBridgeCase):
    def test_setting_is_remembered_while_offline(self):
        r = self.b.handle_command({"cmd": "set_prop_host", "enabled": True, "store_mb": 64, "name": "ALPHA"})
        self.assertTrue(r["ok"])
        self.assertIn("applies when online", r["note"])
        stats = self.poll()["prop_host"]
        self.assertEqual((stats["on"], stats["wanted"], stats["limit_mb"]), (False, True, 64))

    def test_store_limit_is_clamped_and_kept_when_switching_off(self):
        self.b.handle_command({"cmd": "set_prop_host", "enabled": True, "store_mb": -5})
        self.assertEqual(self.b.prop_store_mb, 1)
        self.b.handle_command({"cmd": "set_prop_host", "enabled": True, "store_mb": "junk"})
        self.assertEqual(self.b.prop_store_mb, 1)
        self.b.handle_command({"cmd": "set_prop_host", "enabled": True, "store_mb": 200})
        self.b.handle_command({"cmd": "set_prop_host", "enabled": False})
        self.assertEqual((self.b.prop_host, self.b.prop_store_mb), (False, 200))


A1, A2, A3 = "aa" * 16, "bb" * 16, "cc" * 16
ME = "ee" * 16


class GroupChannelTests(OfflineBridgeCase):
    def setUp(self):
        super().setUp()
        self.b.lxmf_dest = type("D", (), {"hexhash": ME})()

    def test_channel_and_member_cleaning(self):
        self.assertEqual(bridge.clean_channel("Team!"), "#team")
        self.assertEqual(bridge.clean_channel("#a b"), "#ab")
        self.assertEqual(bridge.clean_channel("##"), "")
        self.assertEqual(bridge.clean_member_list([A1, "<" + A2.upper() + ">", "short", A1, ME], exclude={ME}), [A1, A2])
        self.assertEqual(len(bridge.clean_member_list([f"{i:032x}" for i in range(40)])), bridge.MAX_GROUP_MEMBERS)

    def test_set_group_persists_across_restart(self):
        r = self.b.handle_command({"cmd": "set_group", "channel": "Team", "members": [A1, A2, ME]})
        self.assertEqual(r["note"], "#team: 2 members")
        self.assertEqual(self.poll()["groups"], {"#team": [A1, A2]})
        again = bridge.ReticBridge(self.sock_path)
        self.assertEqual(again.groups, {"#team": [A1, A2]})
        self.b.handle_command({"cmd": "set_group", "channel": "#team", "members": []})
        self.assertEqual(self.poll()["groups"], {})

    def test_send_needs_members_and_fans_out_with_the_tag(self):
        self.assertFalse(self.b.handle_command({"cmd": "send_group", "channel": "#x", "text": "hi"})["ok"])
        sent = []
        self.b._send_lxmf_internal = lambda **kw: (sent.append(kw), (True, ""))[1]
        self.b.handle_command({"cmd": "set_group", "channel": "#team", "members": [A1, A2]})
        r = self.b.handle_command({"cmd": "send_group", "channel": "#team", "nick": "ME", "text": "hello all"})
        self.assertEqual(r["note"], "#team: sent to 2")
        self.assertEqual([k["dest_hex"] for k in sent], [A1, A2])
        self.assertEqual(sent[0]["group"], {"ch": "#team", "nick": "ME", "m": [A1, A2, ME]})
        self.assertEqual(len({k["msg_id"] for k in sent}), 2)
        lines, _ = self.b.rrc_channels["#team"].since(0)
        self.assertEqual([(x["nick"], x["text"]) for x in lines], [("ME", "hello all")])

    def test_queued_group_message_keeps_its_tag_in_the_outbox(self):
        self.b._queue_outbox(A1, "#team", "later", msg_id="g1", group={"ch": "#team", "nick": "ME", "m": [A1]})
        again = bridge.ReticBridge(self.sock_path)
        self.assertEqual(again.outbox[0]["group"]["ch"], "#team")


@unittest.skipIf(REAL_LXMF is None, "LXMF not installed")
class GroupReceiveTests(GroupChannelTests):
    def deliver(self, text, data, src=A1, mid=b"\x01" * 16):
        fields = {REAL_LXMF.FIELD_CUSTOM_TYPE: bridge.GROUP_FIELD_TYPE, REAL_LXMF.FIELD_CUSTOM_DATA: data}
        self.b._on_lxmf_delivery(FakeMessage(text, title="#team", fields=fields, mid=mid, src=bytes.fromhex(src)))

    def test_message_goes_to_its_channel_not_the_inbox(self):
        self.b.auto_ack = True
        sent = []
        self.b._send_lxmf_internal = lambda **kw: (sent.append(kw), (True, ""))[1]
        self.deliver("hi team", {"ch": "#Team", "nick": "ALICE", "m": [A1, A2, ME]})
        self.assertEqual(len(self.b.messages), 0)
        self.assertEqual(sent, [])  # no auto-ack for group chat
        lines, _ = self.b.rrc_channels["#team"].since(0)
        self.assertEqual([(x["nick"], x["text"]) for x in lines], [("ALICE", "hi team")])
        self.assertEqual(self.b.groups["#team"], [A1, A2])  # learned, minus ourselves
        self.deliver("hi team", {"ch": "#team", "nick": "ALICE", "m": [A1]})  # same id again
        self.assertEqual(len(self.b.rrc_channels["#team"].since(0)[0]), 1)

    def test_known_group_list_cannot_be_rewritten_by_a_message(self):
        self.b.handle_command({"cmd": "set_group", "channel": "#team", "members": [A1]})
        evil = [f"{i:032x}" for i in range(1, 15)]
        self.deliver("join me", {"ch": "#team", "nick": "MALLORY", "m": evil}, src=A3, mid=b"\x02" * 16)
        self.assertEqual(self.b.groups["#team"], [A1, A3])  # only the sender was added

    def test_garbage_group_data_is_ignored(self):
        self.deliver("x", "not a dict")
        self.deliver("x", {"ch": "!!!", "m": []}, mid=b"\x03" * 16)
        self.assertEqual(self.b.groups, {})
        self.assertEqual(len(self.b.messages), 0)


SIDEBAND_PACKET = (REPO / "tests" / "data" / "sideband_location.bin").read_bytes()  # made by Sideband 2.3.2's Telemeter


def sideband_packed(lat, lon, ts=1767100000):
    """Same layout as Sideband's Location.pack, for building variants."""
    import struct as st
    from RNS.vendor import umsgpack
    loc = [st.pack("!i", int(round(lat, 6) * 1e6)), st.pack("!i", int(round(lon, 6) * 1e6)), st.pack("!i", 0),
           st.pack("!I", 0), st.pack("!i", 0), st.pack("!H", 500), ts]
    return umsgpack.packb({1: ts, 2: loc})


@unittest.skipIf(REAL_RNS is None, "RNS not installed")
class SidebandLocationTests(OfflineBridgeCase):
    def test_decodes_a_packet_made_by_sideband(self):
        pos = bridge.parse_sideband_location(SIDEBAND_PACKET)
        self.assertEqual((pos["lat"], pos["lon"], pos["alt"], pos["speed"], pos["bearing"], pos["acc"], pos["ts"]),
                         (40.712776, -74.005974, 10.5, 1.25, 270.0, 4.2, 1767100000))

    def test_rejects_garbage_and_impossible_positions(self):
        for bad in (b"", b"\x00\x01", b"not msgpack", sideband_packed(0, 0), 12345):
            self.assertIsNone(bridge.parse_sideband_location(bad), bad)
        from RNS.vendor import umsgpack
        self.assertIsNone(bridge.parse_sideband_location(umsgpack.packb({1: 5})))  # no location sensor

    def test_positions_persist_and_newer_wins(self):
        self.b._record_position(A1, bridge.parse_sideband_location(sideband_packed(51.5, -0.12, ts=2000)))
        self.b._record_position(A1, bridge.parse_sideband_location(sideband_packed(10.0, 10.0, ts=1000)))  # older
        self.assertEqual(self.b.peer_positions[A1]["lat"], 51.5)
        self.assertEqual(self.poll()["positions"][0]["dest"], A1)
        again = bridge.ReticBridge(self.sock_path)
        self.assertEqual(again.peer_positions, {})  # ts=2000 is far older than a week
        self.b._record_position(A2, bridge.parse_sideband_location(sideband_packed(51.5, -0.12, ts=int(time.time()))))
        again = bridge.ReticBridge(self.sock_path)
        self.assertIn(A2, again.peer_positions)


@unittest.skipIf(REAL_LXMF is None, "LXMF not installed")
class SidebandDeliveryTests(OfflineBridgeCase):
    def test_position_only_report_updates_map_not_inbox(self):
        self.b.auto_ack = True
        self.b._send_lxmf_internal = lambda **kw: self.fail("must not auto-reply to a position report")
        self.b._on_lxmf_delivery(FakeMessage("", fields={0x02: SIDEBAND_PACKET}, src=bytes.fromhex(A1)))
        self.assertEqual(len(self.b.messages), 0)
        self.assertEqual(self.b.peer_positions[A1]["lat"], 40.712776)

    def test_message_with_text_keeps_both(self):
        self.b._on_lxmf_delivery(FakeMessage("I am here", fields={0x02: SIDEBAND_PACKET}, src=bytes.fromhex(A1)))
        self.assertEqual(self.b.messages.items[0]["body"], "I am here")
        self.assertIn(A1, self.b.peer_positions)

    def test_collector_stream_records_each_source(self):
        now = int(time.time())
        stream = [[bytes.fromhex(A2), now, sideband_packed(48.85, 2.35, now), None],
                  [bytes.fromhex(A3), now, b"junk", None], "not a list"]
        self.b._on_lxmf_delivery(FakeMessage("", fields={0x03: stream}, src=bytes.fromhex(A1)))
        self.assertEqual(self.b.peer_positions[A2]["via"], A1)
        self.assertNotIn(A3, self.b.peer_positions)
        self.assertEqual(len(self.b.messages), 0)


class SocketServerTests(OfflineBridgeCase):
    def setUp(self):
        super().setUp()
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()
        # The socket file appears at bind(), before listen(); wait until a
        # connection is actually accepted (slow CI VMs hit that gap).
        deadline = time.time() + 20
        while time.time() < deadline:
            try:
                with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as c:
                    c.connect(self.sock_path)
                break
            except OSError:
                time.sleep(0.02)

    def _serve(self):
        try:
            self.b.serve_forever()
        except BaseException:
            pass

    def request(self, obj):
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as c:
            c.settimeout(3)
            c.connect(self.sock_path)
            c.sendall(json.dumps(obj).encode() + b"\n")
            return json.loads(c.makefile("r").readline())

    def test_socket_is_owner_only(self):
        mode = stat.S_IMODE(os.stat(self.sock_path).st_mode)
        self.assertEqual(mode, 0o600)

    def test_json_protocol(self):
        self.assertTrue(self.request({"cmd": "poll"})["ok"])
        self.assertFalse(self.request({"cmd": "nope"})["ok"])
        self.assertFalse(self.request([1, 2])["ok"])

    def test_running_bridge_is_detected(self):
        self.assertTrue(bridge.bridge_already_running(self.sock_path))
        self.assertFalse(bridge.bridge_already_running(self.sock_path + ".missing"))
        stale = os.path.join(self.tmp, "stale.sock")
        s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        s.bind(stale)
        s.close()  # socket file left behind by a crashed bridge
        self.assertFalse(bridge.bridge_already_running(stale))


class PlatformAudioTests(OfflineBridgeCase):
    """OSS (FreeBSD) audio selection and serial port patterns."""

    def setUp(self):
        super().setUp()
        self._env = {k: os.environ.pop(k, None) for k in ("RETIC_VOICE_CAPTURE_CMD", "RETIC_VOICE_PLAYBACK_CMD")}
        self._old_freebsd = bridge.IS_FREEBSD
        self._old_have = bridge.have_tool
        self._old_oss = bridge.oss_devices

    def tearDown(self):
        bridge.IS_FREEBSD = self._old_freebsd
        bridge.have_tool = self._old_have
        bridge.oss_devices = self._old_oss
        for k, v in self._env.items():
            if v is not None:
                os.environ[k] = v
        super().tearDown()

    def test_oss_device_is_captured_with_ffmpeg(self):
        self.b.voice_audio_dev = "oss:/dev/dsp1"
        cmd = self.b._voice_build_capture_cmd()
        self.assertEqual(cmd[:6], ["ffmpeg", "-loglevel", "quiet", "-f", "oss", "-i"])
        self.assertEqual(cmd[6], "/dev/dsp1")
        self.assertEqual(cmd[-3:], ["-f", "s16le", "-"])

    def test_freebsd_defaults_to_oss(self):
        bridge.IS_FREEBSD = True
        bridge.have_tool = lambda name: name == "ffmpeg"
        bridge.oss_devices = lambda: ["/dev/dsp", "/dev/dsp0"]
        self.b.voice_audio_dev = ""
        self.assertIn("oss", self.b._voice_build_capture_cmd())
        play = self.b._voice_build_playback_cmd()
        # pacat/aplay are looked up with `which`; on a box without them the
        # OSS player must be chosen.
        if play[0] == "ffmpeg":
            self.assertEqual(play[-2:], ["oss", "/dev/dsp"])
        self.assertEqual(bridge.default_audio_sources(), ["oss:/dev/dsp|OSS Default"])
        lines = self.b.handle_command({"cmd": "list_audio_inputs"})["lines"]
        self.assertEqual(lines[:2], ["oss:/dev/dsp|OSS Default", "oss:/dev/dsp0|OSS dsp0"])

    def test_linux_defaults_unchanged(self):
        bridge.IS_FREEBSD = False
        self.assertEqual(bridge.default_audio_sources()[0], "pulse:default|Pulse Default")

    def test_serial_patterns_include_freebsd(self):
        src = Path(bridge.__file__).read_text()
        self.assertIn('"/dev/cuaU*"', src)


if __name__ == "__main__":
    unittest.main()
