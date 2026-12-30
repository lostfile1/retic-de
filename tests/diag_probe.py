# temporary FreeBSD diagnostic
import importlib.util, os, socket, sys, tempfile, threading, time, traceback, json
try:
    import RNS, LXMF  # noqa
    print("RNS ok", RNS.__file__)
except Exception:
    traceback.print_exc()
spec = importlib.util.spec_from_file_location("bridge", "cmd/retic-bridge/bridge.py")
bridge = importlib.util.module_from_spec(spec); spec.loader.exec_module(bridge)
bridge.HAS_RNS = False
tmp = tempfile.mkdtemp(prefix="retic-test-")
os.environ["HOME"] = tmp
p = os.path.join(tmp, "b.sock"); print("sock", p, len(p))
b = bridge.ReticBridge(p); b._log = print
threading.Thread(target=b.serve_forever if hasattr(b, "serve_forever") else b.run, daemon=True).start()
time.sleep(1)
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM); s.settimeout(2.0)
try:
    s.connect(p); s.sendall(b'{"cmd":"get_identity"}\n')
    r = s.makefile("rb").readline(); print("reply", repr(r[:200]))
except Exception:
    traceback.print_exc()
