#!/usr/bin/env python3
"""
Tablet Monitor helper for Ubuntu / GNOME (Wayland).

Creates a real extra monitor with GNOME's built-in Mutter APIs, encodes it with
hardware H.264, streams it to the Tablet Monitor app, and turns tablet touches
into mouse input on that monitor.

  tabmon.py                    # auto: USB (adb) if connected, else asks for --host
  tabmon.py --host 192.168.7.69
  tabmon.py --size 1280x720 --fps 30 --bitrate 4000
"""
import argparse
import hashlib
import os
import shutil
import socket
import ssl
import struct
import subprocess
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pwcapture  # noqa: E402

import gi
gi.require_version("Gst", "1.0")
from gi.repository import Gio, GLib, Gst  # noqa: E402

PORT = 8443
DEBUG = bool(os.environ.get("TABMON_DEBUG"))
# SHA-256 of the certificate built into the Tablet Monitor app (assets/server.p12).
TABLET_CERT_SHA256 = "3D5675ED35D2AF8E29FBC5ED071E4A29A013E5B053826F5AF5CE92A635F9DE5E"

RD_BUS, RD_PATH, RD_IFACE = "org.gnome.Mutter.RemoteDesktop", "/org/gnome/Mutter/RemoteDesktop", "org.gnome.Mutter.RemoteDesktop"
SC_BUS, SC_PATH, SC_IFACE = "org.gnome.Mutter.ScreenCast", "/org/gnome/Mutter/ScreenCast", "org.gnome.Mutter.ScreenCast"
BTN = {1: 272, 2: 274, 3: 273}  # evdev BTN_LEFT / BTN_MIDDLE / BTN_RIGHT


def log(*a):
    print(time.strftime("%H:%M:%S"), *a, flush=True)


# --gui: started by the Tablet Monitor window. Its lines on stdin are the pairing code or "quit";
# stdin closing (the window went away) also means quit.
GUI = {"on": False, "lines": None, "quit": None}


def start_gui_input():
    import queue
    GUI["on"], GUI["lines"] = True, queue.Queue()

    def reader():
        for line in sys.stdin:
            line = line.strip()
            if line == "quit":
                break
            GUI["lines"].put(line)
        q = GUI["quit"]
        if q:
            q()
        else:
            os._exit(0)                  # nothing to clean up yet (the virtual screen dies with us)
    threading.Thread(target=reader, daemon=True).start()


def read_pin():
    prompt = "Type the 6-digit code shown on the tablet: "
    if GUI["on"]:
        print(prompt, flush=True)
        return GUI["lines"].get()
    if not sys.stdin.isatty():
        raise RuntimeError("pairing needed: run tablet-monitor in a terminal once")
    return input(prompt)


def screen_stream_serial(node_id):
    """Map Mutter's PipeWire node *id* to the node's object.serial (what pipewiresrc target-object expects).

    Safety: ids and serials are different number spaces, so passing the id directly can select an
    unrelated device such as a webcam. We only accept GNOME Shell's own screen-cast output stream.
    """
    import json
    for _ in range(50):
        try:
            nodes = json.loads(subprocess.run(["pw-dump"], capture_output=True, text=True, timeout=5).stdout or "[]")
        except Exception:
            nodes = []
        for o in nodes:
            if o.get("id") == node_id and o.get("type", "").endswith(":Node"):
                p = o.get("info", {}).get("props", {})
                if p.get("media.class") != "Stream/Output/Video" or p.get("node.name") != "gnome-shell":
                    raise RuntimeError("refusing PipeWire node %d: not a GNOME screen stream (%s, %s)"
                                       % (node_id, p.get("node.name"), p.get("media.class")))
                return p["object.serial"]
        time.sleep(0.1)
    raise RuntimeError("screen stream %d did not appear in PipeWire" % node_id)


# --------------------------------------------------------------------------- virtual monitor + input

class VirtualMonitor:
    """A GNOME virtual monitor plus a remote-desktop session for injecting pointer input."""

    def __init__(self):
        self.bus = Gio.bus_get_sync(Gio.BusType.SESSION)
        self.node_id = None
        self._ready = threading.Event()

    def _call(self, bus, path, iface, method, params=None, reply=None):
        return self.bus.call_sync(bus, path, iface, method, params,
                                  GLib.VariantType(reply) if reply else None,
                                  Gio.DBusCallFlags.NONE, 5000, None)

    def start(self, cursor_mode=1):
        """cursor_mode 1 = cursor drawn into the video; 2 = sent as metadata (the tablet draws it)."""
        self.rd_session = self._call(RD_BUS, RD_PATH, RD_IFACE, "CreateSession", None, "(o)").unpack()[0]
        sid = self.bus.call_sync(RD_BUS, self.rd_session, "org.freedesktop.DBus.Properties", "Get",
                                 GLib.Variant("(ss)", (RD_IFACE + ".Session", "SessionId")),
                                 GLib.VariantType("(v)"), Gio.DBusCallFlags.NONE, 5000, None).unpack()[0]
        self.sc_session = self._call(SC_BUS, SC_PATH, SC_IFACE, "CreateSession",
                                     GLib.Variant("(a{sv})", ({"remote-desktop-session-id": GLib.Variant("s", sid)},)),
                                     "(o)").unpack()[0]
        self.stream = self._call(SC_BUS, self.sc_session, SC_IFACE + ".Session", "RecordVirtual",
                                 GLib.Variant("(a{sv})", ({"cursor-mode": GLib.Variant("u", cursor_mode),
                                    "is-platform": GLib.Variant("b", True)},)),
                                 "(o)").unpack()[0]
        self.bus.signal_subscribe(SC_BUS, SC_IFACE + ".Stream", "PipeWireStreamAdded", self.stream, None,
                                  Gio.DBusSignalFlags.NONE, self._on_stream_added)
        self._call(RD_BUS, self.rd_session, RD_IFACE + ".Session", "Start")
        # D-Bus signals are delivered through the GLib main context, so pump it while waiting.
        ctx, deadline = GLib.MainContext.default(), time.time() + 10
        while not self._ready.is_set() and time.time() < deadline:
            if not ctx.iteration(False):
                time.sleep(0.01)
        if not self._ready.is_set():
            raise RuntimeError("GNOME did not create the virtual monitor")
        serial = screen_stream_serial(self.node_id)
        log("virtual monitor created (PipeWire node %d, serial %s)" % (self.node_id, serial))
        return serial

    def _on_stream_added(self, conn, sender, path, iface, signal, params):
        self.node_id = params.unpack()[0]
        self._ready.set()

    def stop(self):
        try:
            self._call(RD_BUS, self.rd_session, RD_IFACE + ".Session", "Stop")
        except Exception:
            pass

    # Input (called from the network thread)
    def _notify(self, method, params):
        try:
            self.bus.call_sync(RD_BUS, self.rd_session, RD_IFACE + ".Session", method, params,
                               None, Gio.DBusCallFlags.NONE, 1000, None)
        except Exception as e:
            log("input failed:", method, e)

    def move(self, x, y):
        self._notify("NotifyPointerMotionAbsolute", GLib.Variant("(sdd)", (self.stream, x, y)))

    def button(self, b, pressed):
        self._notify("NotifyPointerButton", GLib.Variant("(ib)", (BTN.get(b, 272), pressed)))

    def scroll(self, dx, dy):
        # flags: 1<<2 = finger source (smooth, touchpad-like scrolling)
        self._notify("NotifyPointerAxis", GLib.Variant("(ddu)", (dx, dy, 1 << 2)))

    def scroll_end(self):
        self._notify("NotifyPointerAxis", GLib.Variant("(ddu)", (0.0, 0.0, (1 << 2) | 1)))


# --------------------------------------------------------------------------- encoder

class Encoder:
    """PipeWire → hardware H.264 (VA-API) or x264 fallback → Annex B access units."""

    def __init__(self, node_id, w, h, fps, kbps, on_frame, raw_format=None):
        """raw_format set = frames come from push() (our own PipeWire reader) instead of pipewiresrc."""
        self.node_id, self.w, self.h, self.on_frame = node_id, w, h, on_frame
        self.raw_format = raw_format
        self.kind = "hardware (VA-API)" if Gst.ElementFactory.find("vah264enc") else "software (x264)"
        self.lock = threading.RLock()
        self.pipeline = None
        self.appsrc = None
        self.last = None                  # newest frame (re-sent for keyframes and as keep-alive)
        self.last_push = 0.0
        self.pending = None
        self.timer = None
        self._build(fps, kbps)
        if raw_format:
            threading.Thread(target=self._keepalive, daemon=True).start()

    def _build(self, fps, kbps):
        self.fps, self.kbps = fps, kbps
        w, h = self.w, self.h
        if self.raw_format:
            src = (f"appsrc name=src is-live=true do-timestamp=true format=time block=false max-buffers=1 leaky-type=upstream "
                   f"caps=video/x-raw,format={self.raw_format},width={w},height={h},framerate=0/1 ! "
                   f"queue max-size-buffers=1 leaky=downstream ! ")
        else:
            src = (f"pipewiresrc target-object={self.node_id} keepalive-time=1000 do-timestamp=true ! "
                   f"video/x-raw,width={w},height={h},max-framerate={fps}/1 ! queue max-size-buffers=1 leaky=downstream ! ")
        sink = ("h264parse config-interval=-1 ! video/x-h264,stream-format=byte-stream,alignment=au ! "
                "appsink name=out emit-signals=true sync=false max-buffers=2 drop=true")
        hw = (f"vapostproc ! video/x-raw(memory:VAMemory),format=NV12 ! "
              f"vah264enc rate-control=cbr bitrate={kbps} key-int-max={fps * 3} b-frames=0 target-usage=7 ! "
              f"video/x-h264,profile=main ! ")
        sw = (f"videoconvert ! video/x-raw,format=I420 ! "
              f"x264enc tune=zerolatency speed-preset=ultrafast bitrate={kbps} key-int-max={fps * 3} ! "
              f"video/x-h264,profile=baseline ! ")
        self.pipeline = Gst.parse_launch(src + (hw if "hardware" in self.kind else sw) + sink)
        self.sink = self.pipeline.get_by_name("out")
        self.sink.connect("new-sample", self._sample)
        self.appsrc = self.pipeline.get_by_name("src")
        bus = self.pipeline.get_bus()
        bus.add_signal_watch()
        bus.connect("message::error", lambda b, m: log("encoder error:", m.parse_error()[0].message))

    def start(self):
        self.pipeline.set_state(Gst.State.PLAYING)
        log("encoder:", self.kind)

    def stop(self):
        with self.lock:
            self.pipeline.set_state(Gst.State.NULL)

    def reconfigure(self, fps, kbps):
        """Switch frame rate / bitrate (e.g. cable <-> Wi-Fi). The extra screen stays; ~0.1 s pause."""
        with self.lock:
            old = self.pipeline
            old.set_state(Gst.State.NULL)
            old.get_bus().remove_signal_watch()
            self._build(fps, kbps)
            self.pipeline.set_state(Gst.State.PLAYING)   # a new encoder starts with a keyframe
        self._push_last()

    # ---- frames from our own PipeWire reader (appsrc mode) ----
    def push(self, data, stride):
        """New screen image. Frames are limited to the current frame rate, but the newest one is
        always sent (a little later if needed), so the picture never stays stale."""
        row = self.w * 4
        if stride != row:                        # repack padded rows
            data = b"".join(data[r * stride: r * stride + row] for r in range(self.h))
        with self.lock:
            self.last = data
            wait = self.last_push + 1.0 / self.fps - time.monotonic()
            if wait > 0:
                self.pending = data
                if self.timer is None:
                    self.timer = threading.Timer(wait, self._flush)
                    self.timer.daemon = True
                    self.timer.start()
                return
            self._send(data)

    def _flush(self):
        with self.lock:
            self.timer = None
            data, self.pending = self.pending, None
            if data is not None:
                self._send(data)

    def _send(self, data):
        self.last_push = time.monotonic()
        if self.appsrc is not None:
            self.appsrc.emit("push-buffer", Gst.Buffer.new_wrapped(data))

    def _push_last(self):
        with self.lock:
            if self.raw_format and self.last is not None:
                self._send(self.last)

    def _keepalive(self):
        while True:                              # a still screen sends no frames; resend once a second
            time.sleep(0.25)
            if self.last is not None and time.monotonic() - self.last_push > 1.0:
                self._push_last()

    def force_keyframe(self):
        # Same event GstVideo builds for "force key unit"; built by hand to avoid an extra dependency.
        s = Gst.Structure.new_from_string("GstForceKeyUnit, all-headers=(boolean)true, count=(uint)0")
        self.sink.send_event(Gst.Event.new_custom(Gst.EventType.CUSTOM_UPSTREAM, s))
        self._push_last()                        # the keyframe needs an input frame

    lat_sum = lat_max = lat_n = 0

    def take_stats(self):
        n, sm, mx = self.lat_n, self.lat_sum, self.lat_max
        self.lat_n = self.lat_sum = self.lat_max = 0
        return "avg %d ms, max %d ms" % ((sm / n if n else 0), mx)

    def _sample(self, sink):
        sample = sink.emit("pull-sample")
        buf = sample.get_buffer()
        clock = self.pipeline.get_clock()
        if clock and buf.pts != Gst.CLOCK_TIME_NONE:
            ms = (clock.get_time() - self.pipeline.get_base_time() - buf.pts) / 1e6
            if 0 <= ms < 5000:
                self.lat_sum += ms; self.lat_n += 1; self.lat_max = max(self.lat_max, ms)
        key = not buf.has_flags(Gst.BufferFlags.DELTA_UNIT)
        ok, info = buf.map(Gst.MapFlags.READ)
        if ok:
            try:
                self.on_frame(bytes(info.data), key)
            finally:
                buf.unmap(info)
        return Gst.FlowReturn.OK


# --------------------------------------------------------------------------- WebSocket client

CONFIG_DIR = os.path.join(os.environ.get("XDG_CONFIG_HOME", os.path.expanduser("~/.config")), "tabmon")


def _cfg(name, value=None):
    """Tiny config store: ~/.config/tabmon/<name> (token is private to this user)."""
    path = os.path.join(CONFIG_DIR, name)
    if value is None:
        try:
            with open(path) as f:
                return f.read().strip()
        except OSError:
            return ""
    os.makedirs(CONFIG_DIR, mode=0o700, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(value)


class TabletLink:
    """One secure WebSocket connection to the tablet app (over the USB cable or over Wi-Fi)."""

    def __init__(self, host, w, h):
        self.host, self.w, self.h = host, w, h
        self.usb = host == "127.0.0.1"
        self.how = "USB cable" if self.usb else "Wi-Fi " + host
        self.sock = None
        self.lock = threading.Lock()
        self.alive = False
        self.tablet_fps = 0

    def connect(self, standby=False):
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        ctx.check_hostname = False
        ctx.verify_mode = ssl.CERT_NONE          # self-signed: verified by pinning below
        raw = socket.create_connection((self.host, PORT), timeout=3 if standby else 5)
        raw.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        s = ctx.wrap_socket(raw)
        try:
            fp = hashlib.sha256(s.getpeercert(binary_form=True)).hexdigest().upper()
            if fp != TABLET_CERT_SHA256:
                raise RuntimeError("certificate mismatch: this is not your Tablet Monitor app")
            key = "dGFibW9uLWhlbHBlci0xMg=="
            s.sendall((f"GET /ws HTTP/1.1\r\nHost: {self.host}:{PORT}\r\nUpgrade: websocket\r\n"
                       f"Connection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n").encode())
            resp = b""
            while b"\r\n\r\n" not in resp:
                chunk = s.recv(1024)
                if not chunk:
                    raise RuntimeError("tablet closed the connection")
                resp += chunk
            if b" 101 " not in resp.split(b"\r\n")[0]:
                raise RuntimeError("handshake refused: " + resp.split(b"\r\n")[0].decode())
            self.sock = s
            self._pair(standby)
        except BaseException:
            s.close()
            raise
        # We ping every 0.5 s and the tablet answers at once, so silence this long means the link is dead.
        # Wi-Fi gets more slack: this tablet's Wi-Fi sometimes stalls for ~0.5 s.
        s.settimeout(1.5 if self.usb else 3.0)
        self.alive = True

    def _pair(self, standby):
        name = socket.gethostname() + " (Ubuntu)"
        self._send(0x1, f"hello:{name}:{_cfg('token')}{':standby' if standby else ''}".encode())
        self.sock.settimeout(5 if standby else 200)
        while True:
            op, payload = self._recv_msg()
            t = payload.decode("utf-8", "replace") if op == 0x1 else ""
            if t == "ok":
                return
            if t.startswith("paired:"):
                _cfg("token", t[7:])
                log("paired with the tablet; you won't be asked again")
                return
            if t == "pin?":
                pin = "".join(ch for ch in read_pin() if ch.isdigit())
                self._send(0x1, f"pin:{pin}".encode())
            elif t == "denied":
                raise RuntimeError("wrong pairing code")

    def _frame(self, opcode, payload):
        # Client frames must be masked; an all-zero mask key keeps payload bytes as-is (no CPU cost).
        n = len(payload)
        if n < 126:
            hdr = struct.pack("!BB", 0x80 | opcode, 0x80 | n)
        elif n < 65536:
            hdr = struct.pack("!BBH", 0x80 | opcode, 0x80 | 126, n)
        else:
            hdr = struct.pack("!BBQ", 0x80 | opcode, 0x80 | 127, n)
        return hdr + b"\0\0\0\0" + payload

    def _send(self, opcode, payload):
        with self.lock:
            self.sock.sendall(self._frame(opcode, payload))

    def send_text(self, text):
        self._send(0x1, text.encode())

    def send_video(self, data, key):
        self._send(0x2, struct.pack("!BHH", 1 if key else 0, self.w, self.h) + data)

    def drop(self):
        self.alive = False
        try:
            self.sock.close()
        except (OSError, AttributeError):
            pass

    def _recv_exact(self, n):
        b = b""
        while len(b) < n:
            c = self.sock.recv(n - len(b))
            if not c:
                raise ConnectionError("closed")
            b += c
        return b

    def _recv_msg(self):
        while True:
            b0, b1 = self._recv_exact(2)
            op, n = b0 & 0x0F, b1 & 0x7F
            if n == 126:
                n = struct.unpack("!H", self._recv_exact(2))[0]
            elif n == 127:
                n = struct.unpack("!Q", self._recv_exact(8))[0]
            payload = self._recv_exact(n) if n else b""
            if op == 0x9:
                self._send(0xA, payload)
                continue
            if op == 0x8:
                raise ConnectionError("tablet closed the connection")
            return op, payload

    def read_loop(self, on_text):
        """Handles messages from the tablet until the connection drops or goes silent."""
        try:
            while self.alive:
                op, payload = self._recv_msg()
                if op == 0x1:
                    on_text(payload.decode("utf-8", "replace"))
        except (OSError, ConnectionError) as e:
            if DEBUG and self.alive:
                log("debug: %s receive ended: %r" % (self.how, e))
        finally:
            self.drop()


class Links:
    """The active link (gets video, sends touch) plus a standby link on the other path, kept warm
    so a pulled cable or a Wi-Fi drop switches over in well under a second."""

    def __init__(self, on_text, on_switch):
        self.on_text, self.on_switch = on_text, on_switch
        self.active = self.standby = None
        self.lock = threading.RLock()

    def add(self, link, active):
        with self.lock:
            if active:
                self.active = link
            else:
                self.standby = link
        threading.Thread(target=self._reader, args=(link,), daemon=True).start()
        if active:
            self._switched(link)

    def _reader(self, link):
        link.read_loop(lambda t: self.on_text(link, t) if link is self.active else None)
        self.lost(link)

    def _switched(self, link):
        # Run outside the lock and off the video thread: on_switch may rebuild the encoder.
        threading.Thread(target=self.on_switch, args=(link,), daemon=True).start()

    def send_video(self, data, key):
        a = self.active
        if a is None:
            return
        try:
            a.send_video(data, key)
        except OSError as e:
            if DEBUG and a.alive:
                log("debug: %s send failed: %r" % (a.how, e))
            self.lost(a)

    def send_to_active(self, opcode, payload, link=None):
        """Small control messages (cursor) to the active link, or to the given link."""
        a = link or self.active
        if a is None:
            return
        try:
            a._send(opcode, payload)
        except OSError:
            self.lost(a)

    def ping(self):
        for link in (self.active, self.standby):
            if link is not None:
                try:
                    link.send_text("ping")
                except OSError:
                    self.lost(link)

    def promote(self, why):
        """Makes the standby link the active one. Returns True on success."""
        with self.lock:
            sb, old = self.standby, self.active
            if sb is None:
                return False
            self.standby = None
            try:
                sb.send_text("activate")
            except OSError:
                sb.drop()
                return False
            self.active = sb
            if old is not None:
                old.drop()
            log("%s - switched to %s" % (why, sb.how))
        self._switched(sb)
        return True

    def lost(self, link):
        with self.lock:
            link.drop()
            if link is self.standby:
                self.standby = None
                log("backup link over %s lost (still streaming over %s)"
                    % (link.how, self.active.how if self.active else "nothing"))
                return
            if link is not self.active:
                return
            self.active = None
            if not self.promote("lost the %s link" % ("USB" if link.usb else "Wi-Fi")):
                log("connection lost - keeping the extra screen and reconnecting")


# --------------------------------------------------------------------------- finding the tablet

def usb_ready():
    """True if adb sees the tablet over the USB cable."""
    adb = shutil.which("adb")
    if not adb:
        return False
    try:
        return subprocess.run([adb, "get-state"], capture_output=True, text=True, timeout=3).stdout.strip() == "device"
    except Exception:
        return False


def prepare_usb(open_app=True):
    """Forward the tablet port through adb (USB cable) and bring the app to the front."""
    adb = shutil.which("adb")
    try:
        subprocess.run([adb, "forward", f"tcp:{PORT}", f"tcp:{PORT}"], capture_output=True, timeout=5)
        if open_app:
            subprocess.run([adb, "shell", "-n", "input", "keyevent", "KEYCODE_WAKEUP"], capture_output=True, timeout=5)
            subprocess.run([adb, "shell", "-n", "am", "start", "-n", "com.vairag.tabletmonitor/.MainActivity"],
                           capture_output=True, timeout=5)
        return True
    except Exception:
        return False


class BeaconListener:
    """Remembers the tablet's Wi-Fi address from its UDP beacon ("TABMON1 <port> <name>", port 8444)."""

    def __init__(self):
        self.ip, self.seen = None, 0.0
        threading.Thread(target=self._run, daemon=True).start()

    def _run(self):
        try:
            s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind(("", 8444))
        except OSError:
            return
        while True:
            try:
                data, (ip, _) = s.recvfrom(256)
            except OSError:
                time.sleep(1)
                continue
            if data.startswith(b"TABMON1 ") and not ip.startswith("127."):
                self.ip, self.seen = ip, time.time()

    def wait(self, secs):
        end = time.time() + secs
        while time.time() < end and not self.fresh():
            time.sleep(0.1)
        return self.ip if self.fresh() else None

    def fresh(self):
        return self.ip is not None and time.time() - self.seen < 10


# --------------------------------------------------------------------------- main

def main():
    ap = argparse.ArgumentParser(description="Use the tablet as an extra screen with touch control.")
    ap.add_argument("--host", help="tablet Wi-Fi address (default: found automatically); the USB cable is still preferred")
    ap.add_argument("--size", default="1280x720")
    ap.add_argument("--fps", type=int, default=None, help="default: 60 over USB, 30 over Wi-Fi")
    ap.add_argument("--bitrate", type=int, default=None, help="kbit/s (default: 6000 over USB, 3000 over Wi-Fi)")
    ap.add_argument("--no-backup", action="store_true", help="don't keep a standby link on the other path")
    ap.add_argument("--embedded-cursor", action="store_true",
                    help="draw the cursor into the video (old way) instead of on the tablet")
    ap.add_argument("--stats", action="store_true", help="print latency numbers every second")
    ap.add_argument("--gui", action="store_true", help=argparse.SUPPRESS)
    args = ap.parse_args()
    if args.gui:
        start_gui_input()
    w, h = map(int, args.size.lower().split("x"))

    Gst.init(None)
    mon = VirtualMonitor()
    beacon = BeaconListener()
    scroll_state = {"t": 0.0}
    state = {"enc": None}

    def wifi_ip():
        return args.host or (beacon.ip if beacon.fresh() else None) or _cfg("last_host") or None

    def quality(usb):
        # This tablet's 2.4 GHz Wi-Fi can't carry 60 fps smoothly; the cable can.
        return (args.fps or (60 if usb else 30)), (args.bitrate or (6000 if usb else 3000))

    def on_message(link, text):
        enc = state["enc"]
        if text == "key":
            if enc:
                enc.force_keyframe()
        elif text == "pong":
            pass
        elif text.startswith("fps:"):
            f = text.split(":")                     # fps:<n>:<decode avg ms>:<decode max ms>:<in flight>
            link.tablet_fps = int(f[1] or 0)
            if args.stats and len(f) >= 5 and link.tablet_fps:
                log("tablet %2d fps over %s | tablet decoder avg %s ms, max %s ms, frames waiting %s"
                    % (link.tablet_fps, "USB" if link.usb else "Wi-Fi", f[2], f[3], f[4]))
        elif text.startswith("m:"):
            _, x, y = text.split(":")
            mon.move(int(x) / 65535 * w, int(y) / 65535 * h)
        elif text.startswith("d:"):
            mon.button(int(text[2:]), True)
        elif text.startswith("u:"):
            mon.button(int(text[2:]), False)
        elif text.startswith("s:"):
            _, dx, dy = text.split(":")
            mon.scroll(float(dx) / 4, float(dy) / 4)
            scroll_state["t"] = time.time()

    def on_switch(link):
        enc = state["enc"]
        if enc is None:
            return
        send_cursor_state(link)
        fps, kbps = quality(link.usb)
        if (fps, kbps) != (enc.fps, enc.kbps):
            enc.reconfigure(fps, kbps)
            log("quality: %d fps, %d kbit/s" % (fps, kbps))
        else:
            enc.force_keyframe()

    links = Links(on_message, on_switch)

    # ---- cursor drawn by the tablet: position "c:x:y" (0..65535), "c:-" = not on this screen,
    #      shape = binary [flags=2][w:2][h:2][hot x:2][hot y:2][RGBA pixels] ----
    cursor = {"local": False, "img": None, "pos": "c:-"}

    def on_cursor(x, y):
        if x is None:
            t = "c:-"
        else:
            t = "c:%d:%d" % (max(0, min(65535, round(x / w * 65535))), max(0, min(65535, round(y / h * 65535))))
        cursor["pos"] = t
        links.send_to_active(0x1, t.encode())

    def on_cursor_image(rgba, cw, ch, hx, hy):
        cursor["img"] = struct.pack("!BHHHH", 2, cw, ch, max(0, hx), max(0, hy)) + rgba
        links.send_to_active(0x2, cursor["img"])

    def send_cursor_state(link):
        if link is None or not cursor["local"]:
            return
        links.send_to_active(0x1, ("cur:local:%d:%d" % (w, h)).encode(), link)
        if cursor["img"]:
            links.send_to_active(0x2, cursor["img"], link)
        links.send_to_active(0x1, cursor["pos"].encode(), link)

    def try_connect(host, standby):
        link = TabletLink(host, w, h)
        link.connect(standby)
        if not link.usb:
            _cfg("last_host", host)
        links.add(link, active=not standby)
        return link

    def connect_active(quiet=False):
        """Connect over the cable if it's plugged in, else over Wi-Fi. Exits on pairing problems."""
        candidates = []
        if usb_ready() and prepare_usb():
            candidates.append("127.0.0.1")
        ip = wifi_ip() or (None if candidates else beacon.wait(3))
        if ip:
            candidates.append(ip)
        if not candidates and not quiet:
            log("looking for the tablet... connect the USB cable or join the same Wi-Fi, and open Tablet Monitor")
        for host in candidates:
            try:
                return try_connect(host, standby=False)
            except RuntimeError as e:
                if "pairing" in str(e) or "wrong" in str(e) or "certificate" in str(e):
                    sys.exit(str(e))
                if not quiet:
                    log("can't reach the tablet over %s: %s" % (TabletLink(host, w, h).how, e))
            except OSError as e:
                if not quiet:
                    log("can't reach the tablet over %s: %s" % (TabletLink(host, w, h).how, e))
        return None

    # Connect (and pair if needed) before creating the screen, so windows only move once it works.
    while True:
        first = connect_active()
        if first:
            break
        time.sleep(2)
    log("connected over", first.how)
    fps, kbps = quality(first.usb)
    log("quality: %d fps, %d kbit/s%s" % (fps, kbps, "" if first.usb else " (plug in the USB cable for 60 fps)"))
    # Preferred: our own PipeWire reader, so pointer movement reaches the tablet at once (the tablet
    # draws the cursor). Fallback: GStreamer's pipewiresrc with the cursor drawn into the video.
    cap = None
    if not args.embedded_cursor and pwcapture.available():
        node = mon.start(cursor_mode=2)
        try:
            cap = pwcapture.PipeWireCapture(
                node, w, h, 60,
                on_frame=lambda data, fmt, fw, fh, stride: state["enc"] and state["enc"].push(data, stride),
                on_cursor=on_cursor, on_cursor_image=on_cursor_image, log=log)
            if not cap.negotiated.wait(10) or cap.failed or not cap.format:
                raise RuntimeError(cap.failed or "no video format agreed")
        except Exception as e:
            log("own screen reader failed (%s); using the standard one" % e)
            if cap:
                cap.stop()
            cap = None
            mon.stop()
            mon = VirtualMonitor()
    if cap is None:
        node = mon.start(cursor_mode=1)
    cursor["local"] = cap is not None
    enc = Encoder(node, w, h, fps, kbps, links.send_video, raw_format=cap.format if cap else None)
    state["enc"] = enc
    enc.start()
    enc.force_keyframe()
    if cap:
        log("cursor: drawn by the tablet (follows your finger instantly)")
        send_cursor_state(links.active)
    log("ready - drag windows onto the new screen, or use touch on the tablet")

    def maintain():
        """Reconnects, keeps the standby link warm, and moves back to the cable when it returns."""
        next_standby = 0.0
        while True:
            time.sleep(0.5)
            if links.active is None:
                if connect_active(quiet=True) is None:
                    time.sleep(1)
                continue
            a, sb = links.active, links.standby
            usb = usb_ready()
            if sb is not None:
                if not a.usb and sb.usb:
                    links.promote("USB cable is back")
                continue
            if args.no_backup or time.time() < next_standby:
                continue
            # Open a standby link on the other path.
            host = None
            if not a.usb:
                if usb and prepare_usb(open_app=False):
                    host = "127.0.0.1"
            else:
                host = wifi_ip()
            if host is None:
                next_standby = time.time() + 2
                continue
            try:
                link = try_connect(host, standby=True)
                log("backup link ready over", link.how)
            except (OSError, RuntimeError):
                next_standby = time.time() + 3      # e.g. Wi-Fi off: try again a little later

    def heartbeat():
        while True:
            time.sleep(0.5)
            links.ping()

    def housekeeping():
        if scroll_state["t"] and time.time() - scroll_state["t"] > 0.15:
            mon.scroll_end()             # tell apps the finger scroll finished (enables kinetic scroll)
            scroll_state["t"] = 0.0
        return True

    def stats():
        a = links.active
        if a is not None:
            log("tablet showing %d fps over %s" % (a.tablet_fps, a.how))
        return True

    threading.Thread(target=maintain, daemon=True).start()
    threading.Thread(target=heartbeat, daemon=True).start()
    GLib.timeout_add(50, housekeeping)
    GLib.timeout_add_seconds(30, stats)
    loop = GLib.MainLoop()
    GUI["quit"] = lambda: GLib.idle_add(loop.quit)
    import signal
    GLib.unix_signal_add(GLib.PRIORITY_DEFAULT, signal.SIGTERM, lambda: loop.quit() or False)
    try:
        loop.run()
    except KeyboardInterrupt:
        pass
    finally:
        enc.stop()
        mon.stop()
        log("stopped; the extra screen was removed")


if __name__ == "__main__":
    main()
