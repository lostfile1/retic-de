"""Tests for cmd/retic-bridge/bridge.py.

They run without a radio or a Reticulum network: the bridge is started in
"RNS offline" mode inside a throw-away HOME.  Tests that need the real RNS /
LXMF libraries are skipped when those are not installed.

    python3 -m unittest discover -s tests -v
"""
import importlib.util
import json
import os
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


class SocketServerTests(OfflineBridgeCase):
    def setUp(self):
        super().setUp()
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()
        for _ in range(100):
            if os.path.exists(self.sock_path):
                break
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


if __name__ == "__main__":
    unittest.main()
