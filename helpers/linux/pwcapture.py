"""
Minimal PipeWire video consumer (ctypes, no extra packages) for GNOME's screen-cast stream.

Why not GStreamer's pipewiresrc: GNOME sends pointer-only updates as buffers with no image and the
cursor position in metadata (SPA_META_Cursor). pipewiresrc drops those buffers and doesn't expose
the metadata, so the cursor on the tablet would only move when something else repaints. Here we
read the cursor metadata ourselves (sent to the tablet, which draws the cursor) and hand the
pixels of real frames to the encoder.
"""
import ctypes
import ctypes.util
import struct
import threading

# ---- constants from the PipeWire / SPA headers (1.x ABI) ----
T_ID, T_INT, T_RECT, T_FRACTION, T_OBJECT, T_CHOICE = 3, 4, 10, 11, 15, 19
OBJ_FORMAT, OBJ_BUFFERS, OBJ_META = 0x40003, 0x40004, 0x40005
PARAM_ENUMFORMAT, PARAM_FORMAT, PARAM_BUFFERS, PARAM_META = 3, 4, 5, 6
FMT_MEDIATYPE, FMT_MEDIASUBTYPE = 1, 2
FMT_VIDEO_FORMAT, FMT_VIDEO_SIZE, FMT_VIDEO_FRAMERATE, FMT_VIDEO_MAXFRAMERATE = 0x20001, 0x20003, 0x20004, 0x20005
MEDIA_VIDEO, SUBTYPE_RAW = 2, 1
VIDEO_RGBx, VIDEO_BGRx, VIDEO_xRGB, VIDEO_xBGR, VIDEO_RGBA, VIDEO_BGRA = 7, 8, 9, 10, 11, 12
GST_NAMES = {VIDEO_RGBx: "RGBx", VIDEO_BGRx: "BGRx", VIDEO_xRGB: "xRGB", VIDEO_xBGR: "xBGR",
             VIDEO_RGBA: "RGBA", VIDEO_BGRA: "BGRA"}
BUF_BUFFERS, BUF_BLOCKS, BUF_DATATYPE = 1, 2, 6
META_TYPE, META_SIZE = 1, 2
META_HEADER, META_CURSOR = 1, 5
DATA_MEMPTR, DATA_MEMFD = 1, 2
CHOICE_NONE, CHOICE_RANGE, CHOICE_ENUM, CHOICE_FLAGS = 0, 1, 3, 4
CHUNK_CORRUPTED = 1
STREAM_AUTOCONNECT, STREAM_MAP_BUFFERS = 1 << 0, 1 << 2
DIRECTION_INPUT = 0
PW_ID_ANY = 0xFFFFFFFF
CURSOR_MAX = 256           # largest cursor bitmap we pass on to the tablet (pixels per side)
CURSOR_META_MAX = 384      # GNOME offers room for 384x384 cursor bitmaps; our range must include it


def _cursor_meta_size(w, h):
    return 28 + 20 + w * h * 4   # spa_meta_cursor + spa_meta_bitmap + RGBA pixels


# ---- tiny SPA pod builder ----
def _pad(b):
    return b + b"\0" * (-len(b) % 8)


def _pod(t, body):
    return _pad(struct.pack("<II", len(body), t) + body)


def _id(v):
    return _pod(T_ID, struct.pack("<I", v))


def _int(v):
    return _pod(T_INT, struct.pack("<i", v))


def _rect(w, h):
    return _pod(T_RECT, struct.pack("<II", w, h))


def _frac(n, d):
    return _pod(T_FRACTION, struct.pack("<II", n, d))


def _choice(kind, child_type, child_size, values):
    body = struct.pack("<IIII", kind, 0, child_size, child_type) + b"".join(values)
    return _pod(T_CHOICE, body)


def _object(otype, oid, props):
    body = struct.pack("<II", otype, oid)
    for key, value in props:
        body += struct.pack("<II", key, 0) + value
    return _pod(T_OBJECT, body)


def _parse_format(raw):
    """Returns (video_format, width, height) from a negotiated Format pod."""
    size, typ = struct.unpack_from("<II", raw, 0)
    fmt, w, h = None, None, None
    off, end = 16, 8 + size
    while off + 16 <= end:
        key, _flags, vsize, vtype = struct.unpack_from("<IIII", raw, off)
        body = off + 16
        if vtype == T_CHOICE:       # take the default value of a choice
            _k, _f, csize, ctype = struct.unpack_from("<IIII", raw, body)
            vtype, body = ctype, body + 16
        if key == FMT_VIDEO_FORMAT and vtype == T_ID:
            fmt = struct.unpack_from("<I", raw, body)[0]
        elif key == FMT_VIDEO_SIZE and vtype == T_RECT:
            w, h = struct.unpack_from("<II", raw, body)
        off += 16 + vsize + (-vsize % 8)
    return fmt, w, h


# ---- ctypes structures ----
class SpaChunk(ctypes.Structure):
    _fields_ = [("offset", ctypes.c_uint32), ("size", ctypes.c_uint32),
                ("stride", ctypes.c_int32), ("flags", ctypes.c_int32)]


class SpaData(ctypes.Structure):
    _fields_ = [("type", ctypes.c_uint32), ("flags", ctypes.c_uint32), ("fd", ctypes.c_int64),
                ("mapoffset", ctypes.c_uint32), ("maxsize", ctypes.c_uint32),
                ("data", ctypes.c_void_p), ("chunk", ctypes.POINTER(SpaChunk))]


class SpaMeta(ctypes.Structure):
    _fields_ = [("type", ctypes.c_uint32), ("size", ctypes.c_uint32), ("data", ctypes.c_void_p)]


class SpaBuffer(ctypes.Structure):
    _fields_ = [("n_metas", ctypes.c_uint32), ("n_datas", ctypes.c_uint32),
                ("metas", ctypes.POINTER(SpaMeta)), ("datas", ctypes.POINTER(SpaData))]


class PwBuffer(ctypes.Structure):
    _fields_ = [("buffer", ctypes.POINTER(SpaBuffer)), ("user_data", ctypes.c_void_p),
                ("size", ctypes.c_uint64), ("requested", ctypes.c_uint64), ("time", ctypes.c_uint64)]


class SpaMetaCursor(ctypes.Structure):
    _fields_ = [("id", ctypes.c_uint32), ("flags", ctypes.c_uint32),
                ("x", ctypes.c_int32), ("y", ctypes.c_int32),
                ("hot_x", ctypes.c_int32), ("hot_y", ctypes.c_int32),
                ("bitmap_offset", ctypes.c_uint32)]


class SpaMetaBitmap(ctypes.Structure):
    _fields_ = [("format", ctypes.c_uint32), ("width", ctypes.c_uint32), ("height", ctypes.c_uint32),
                ("stride", ctypes.c_int32), ("offset", ctypes.c_uint32)]


VOIDF = ctypes.CFUNCTYPE(None, ctypes.c_void_p)
STATEF = ctypes.CFUNCTYPE(None, ctypes.c_void_p, ctypes.c_int, ctypes.c_int, ctypes.c_char_p)
PARAMF = ctypes.CFUNCTYPE(None, ctypes.c_void_p, ctypes.c_uint32, ctypes.c_void_p)


class StreamEvents(ctypes.Structure):
    _fields_ = [("version", ctypes.c_uint32), ("destroy", VOIDF), ("state_changed", STATEF),
                ("control_info", ctypes.c_void_p), ("io_changed", ctypes.c_void_p),
                ("param_changed", PARAMF), ("add_buffer", ctypes.c_void_p), ("remove_buffer", ctypes.c_void_p),
                ("process", VOIDF), ("drained", ctypes.c_void_p), ("command", ctypes.c_void_p),
                ("trigger_done", ctypes.c_void_p)]


def _load():
    name = ctypes.util.find_library("pipewire-0.3") or "libpipewire-0.3.so.0"
    lib = ctypes.CDLL(name)
    vp, u32 = ctypes.c_void_p, ctypes.c_uint32
    sigs = {
        "pw_init": (None, [vp, vp]),
        "pw_thread_loop_new": (vp, [ctypes.c_char_p, vp]),
        "pw_thread_loop_get_loop": (vp, [vp]),
        "pw_thread_loop_start": (ctypes.c_int, [vp]),
        "pw_thread_loop_stop": (None, [vp]),
        "pw_thread_loop_lock": (None, [vp]),
        "pw_thread_loop_unlock": (None, [vp]),
        "pw_stream_new_simple": (vp, [vp, ctypes.c_char_p, vp, vp, vp]),
        "pw_stream_connect": (ctypes.c_int, [vp, ctypes.c_int, u32, ctypes.c_int, vp, u32]),
        "pw_stream_update_params": (ctypes.c_int, [vp, vp, u32]),
        "pw_stream_dequeue_buffer": (vp, [vp]),
        "pw_stream_queue_buffer": (ctypes.c_int, [vp, vp]),
        "pw_stream_destroy": (None, [vp]),
    }
    for fn, (res, args) in sigs.items():
        f = getattr(lib, fn)
        f.restype, f.argtypes = res, args
    lib.pw_properties_new.restype = vp          # variadic: (key, value, ..., NULL)
    return lib


def available():
    try:
        _load()
        return True
    except OSError:
        return False


class PipeWireCapture:
    """Consumes one PipeWire video node (by object.serial).

    on_frame(bytes, gst_format, width, height, stride) -- a new screen image
    on_cursor(x, y)       -- pointer position in stream pixels, or (None, None) when it isn't on this screen
    on_cursor_image(rgba_bytes, w, h, hot_x, hot_y) -- new cursor shape (RGBA, tightly packed)
    """

    def __init__(self, serial, width, height, max_fps, on_frame, on_cursor, on_cursor_image, log=print):
        self.on_frame, self.on_cursor, self.on_cursor_image, self.log = on_frame, on_cursor, on_cursor_image, log
        self.w, self.h = width, height
        self.format = None                      # GStreamer name of the negotiated pixel format
        self.negotiated = threading.Event()
        self.failed = None
        self._last_pos = None
        self.pw = pw = _load()
        pw.pw_init(None, None)
        self.loop = pw.pw_thread_loop_new(b"tabmon-capture", None)
        props = pw.pw_properties_new(b"media.type", b"Video", b"media.category", b"Capture",
                                     b"media.role", b"Screen", b"target.object", str(serial).encode(),
                                     ctypes.c_void_p(None))
        self._events = StreamEvents(version=2, destroy=VOIDF(0), state_changed=STATEF(self._state),
                                    param_changed=PARAMF(self._param), process=VOIDF(self._process))
        self.stream = pw.pw_stream_new_simple(pw.pw_thread_loop_get_loop(self.loop), b"tabmon",
                                              props, ctypes.byref(self._events), None)
        if not self.stream:
            raise OSError("could not create a PipeWire stream")
        fmt_ids = [VIDEO_BGRx, VIDEO_BGRx, VIDEO_BGRA, VIDEO_RGBx, VIDEO_RGBA, VIDEO_xRGB, VIDEO_xBGR]
        enum_format = _object(OBJ_FORMAT, PARAM_ENUMFORMAT, [
            (FMT_MEDIATYPE, _id(MEDIA_VIDEO)),
            (FMT_MEDIASUBTYPE, _id(SUBTYPE_RAW)),
            (FMT_VIDEO_FORMAT, _choice(CHOICE_ENUM, T_ID, 4, [struct.pack("<I", f) for f in fmt_ids])),
            (FMT_VIDEO_SIZE, _rect(width, height)),           # this size also sets the virtual monitor size
            (FMT_VIDEO_FRAMERATE, _frac(0, 1)),
            (FMT_VIDEO_MAXFRAMERATE, _choice(CHOICE_RANGE, T_FRACTION, 8,
                                             [struct.pack("<II", max_fps, 1), struct.pack("<II", 1, 1),
                                              struct.pack("<II", max_fps, 1)])),
        ])
        self._keep = [enum_format]
        params = (ctypes.c_void_p * 1)(ctypes.cast(ctypes.c_char_p(enum_format), ctypes.c_void_p))
        self._keep.append(params)
        pw.pw_thread_loop_lock(self.loop)
        try:
            r = pw.pw_stream_connect(self.stream, DIRECTION_INPUT, PW_ID_ANY,
                                     STREAM_AUTOCONNECT | STREAM_MAP_BUFFERS, params, 1)
            if r < 0:
                raise OSError("PipeWire connect failed (%d)" % r)
        finally:
            pw.pw_thread_loop_unlock(self.loop)
        if pw.pw_thread_loop_start(self.loop) < 0:
            raise OSError("could not start the PipeWire thread")

    # ---- callbacks (PipeWire thread) ----
    def _state(self, _data, old, state, error):
        if state == -1:
            self.failed = (error or b"").decode(errors="replace") or "stream error"
            self.log("screen capture error:", self.failed)
            self.negotiated.set()

    def _param(self, _data, pid, pod):
        if pid != PARAM_FORMAT or not pod:
            return
        size = struct.unpack("<I", ctypes.string_at(pod, 4))[0]
        fmt, w, h = _parse_format(ctypes.string_at(pod, 8 + size))
        self.format = GST_NAMES.get(fmt, "BGRx")
        if w and h:
            self.w, self.h = w, h
        buffers = _object(OBJ_BUFFERS, PARAM_BUFFERS, [
            (BUF_BUFFERS, _choice(CHOICE_RANGE, T_INT, 4, [struct.pack("<i", v) for v in (4, 2, 16)])),
            (BUF_BLOCKS, _int(1)),
            (BUF_DATATYPE, _choice(CHOICE_FLAGS, T_INT, 4, [struct.pack("<i", (1 << DATA_MEMFD) | (1 << DATA_MEMPTR))])),
        ])
        header = _object(OBJ_META, PARAM_META, [(META_TYPE, _id(META_HEADER)), (META_SIZE, _int(32))])
        cursor = _object(OBJ_META, PARAM_META, [
            (META_TYPE, _id(META_CURSOR)),
            (META_SIZE, _choice(CHOICE_RANGE, T_INT, 4, [struct.pack("<i", v) for v in (
                _cursor_meta_size(CURSOR_META_MAX, CURSOR_META_MAX), _cursor_meta_size(1, 1),
                _cursor_meta_size(CURSOR_META_MAX, CURSOR_META_MAX))])),
        ])
        pods = [buffers, header, cursor]
        arr = (ctypes.c_void_p * len(pods))(*[ctypes.cast(ctypes.c_char_p(p), ctypes.c_void_p) for p in pods])
        self._keep += [pods, arr]
        self.pw.pw_stream_update_params(self.stream, arr, len(pods))
        self.negotiated.set()

    def _process(self, _data):
        pw = self.pw
        newest = None
        while True:                              # keep only the newest buffer: lowest latency
            b = pw.pw_stream_dequeue_buffer(self.stream)
            if not b:
                break
            if newest:
                self._handle(newest, image=False)
                pw.pw_stream_queue_buffer(self.stream, newest)
            newest = b
        if newest:
            try:
                self._handle(newest, image=True)
            except Exception as e:               # never let an exception escape into C
                self.log("capture:", e)
            pw.pw_stream_queue_buffer(self.stream, newest)

    def _handle(self, b, image):
        sb = ctypes.cast(b, ctypes.POINTER(PwBuffer)).contents.buffer.contents
        for i in range(sb.n_metas):
            m = sb.metas[i]
            if m.type == META_CURSOR and m.data and m.size >= ctypes.sizeof(SpaMetaCursor):
                self._cursor(m.data, m.size)
        if not image or sb.n_datas < 1:
            return
        d = sb.datas[0]
        if not d.data or not d.chunk:
            return
        c = d.chunk.contents
        if c.size == 0 or c.flags & CHUNK_CORRUPTED:
            return                               # pointer-only update: no new pixels
        stride = c.stride or self.w * 4
        size = min(c.size, d.maxsize - c.offset) if d.maxsize else c.size
        self.on_frame(ctypes.string_at(d.data + c.offset, size), self.format, self.w, self.h, stride)

    def _cursor(self, ptr, msize):
        cur = SpaMetaCursor.from_address(ptr)
        if cur.id == 0:
            if self._last_pos is not None:
                self._last_pos = None
                self.on_cursor(None, None)       # pointer left this screen
            return
        if cur.bitmap_offset and cur.bitmap_offset + ctypes.sizeof(SpaMetaBitmap) <= msize:
            bm = SpaMetaBitmap.from_address(ptr + cur.bitmap_offset)
            if bm.format and bm.offset and 0 < bm.width <= CURSOR_MAX and 0 < bm.height <= CURSOR_MAX:
                stride = bm.stride or bm.width * 4
                start = ptr + cur.bitmap_offset + bm.offset
                if cur.bitmap_offset + bm.offset + stride * bm.height <= msize:
                    raw = ctypes.string_at(start, stride * bm.height)
                    rows = [raw[r * stride: r * stride + bm.width * 4] for r in range(bm.height)]
                    px = b"".join(rows)
                    if bm.format in (VIDEO_BGRA, VIDEO_BGRx):              # -> RGBA
                        a = bytearray(px)
                        a[0::4], a[2::4] = px[2::4], px[0::4]
                        px = bytes(a)
                    self.on_cursor_image(px, bm.width, bm.height, cur.hot_x, cur.hot_y)
            elif bm.format and not bm.offset:
                self.on_cursor_image(b"", 0, 0, 0, 0)                      # invisible cursor
        pos = (cur.x, cur.y)
        if pos != self._last_pos:
            self._last_pos = pos
            self.on_cursor(cur.x, cur.y)

    def stop(self):
        try:
            self.pw.pw_thread_loop_lock(self.loop)
            self.pw.pw_stream_destroy(self.stream)
            self.pw.pw_thread_loop_unlock(self.loop)
            self.pw.pw_thread_loop_stop(self.loop)
        except Exception:
            pass
