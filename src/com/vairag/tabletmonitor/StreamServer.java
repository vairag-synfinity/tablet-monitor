package com.vairag.tabletmonitor;

import android.content.Context;
import android.util.Base64;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.util.HashMap;
import java.util.Locale;
import java.util.Map;

import javax.net.ssl.KeyManagerFactory;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLServerSocket;

/**
 * Minimal HTTPS + WebSocket server.
 *   GET /        -> the sender web page (assets/index.html)
 *   GET /ws      -> WebSocket; binary messages carry encoded video:
 *                   [flags:1][width:2][height:2][Annex B H.264 ...]
 * HTTPS is required because browsers only allow screen capture on secure pages.
 */
class StreamServer extends Thread {
    interface Listener {
        void onStreaming(boolean active);
        void onStatus(String msg);
        /** pin == null hides the pairing prompt. */
        void onPairing(String pin, String deviceName);
        /** Cursor drawn by the tablet: "cur:local:W:H", "cur:off", "c:x:y" (0..65535) or "c:-". */
        void onCursorText(String t);
        /** Cursor shape: [flags=2][w:2][h:2][hotX:2][hotY:2][RGBA pixels]. */
        void onCursorImage(byte[] msg);
    }

    private static final String TAG = "TabletMonitor";
    private static final String WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";

    private final Context ctx;
    private final Listener listener;
    private final SSLServerSocket serverSocket;
    private volatile VideoDecoder decoder;
    private volatile Socket activeStreamer;
    private volatile boolean stopped;
    private final Pairing pairing;
    private final Object pairingLock = new Object();

    StreamServer(Context ctx, int port, Listener l) throws Exception {
        super("https-server");
        this.ctx = ctx;
        this.listener = l;
        this.pairing = new Pairing(ctx);
        KeyStore ks = KeyStore.getInstance("PKCS12");
        char[] pw = "tabletmonitor".toCharArray();
        try (InputStream in = ctx.getAssets().open("server.p12")) { ks.load(in, pw); }
        KeyManagerFactory kmf = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm());
        kmf.init(ks, pw);
        SSLContext ssl = SSLContext.getInstance("TLS");
        ssl.init(kmf.getKeyManagers(), null, null);
        serverSocket = (SSLServerSocket) ssl.getServerSocketFactory().createServerSocket(port);
        serverSocket.setReuseAddress(true);
    }

    void setDecoder(VideoDecoder d) { decoder = d; }

    int pairedCount() { return pairing.count(); }

    /** Forget every paired computer and disconnect the current one. */
    void forgetPaired() {
        pairing.forgetAll();
        Socket s = activeStreamer;
        if (s != null) try { s.close(); } catch (IOException ignored) { }
    }

    // Input events back to the connected computer (helpers act on them; the browser page ignores them).
    private volatile OutputStream activeOut;
    private volatile Object activeLock;
    private final java.util.concurrent.ExecutorService inputSender =
            java.util.concurrent.Executors.newSingleThreadExecutor();

    /** Queue a text input event ("m:x:y", "d:1", "u:1", "s:dx:dy") for the active sender. Safe from the UI thread. */
    void sendInput(final String event) {
        final OutputStream out = activeOut;
        final Object lock = activeLock;
        if (out == null || lock == null) return;
        inputSender.execute(() -> sendText(out, lock, event));
    }

    void shutdown() {
        stopped = true;
        try { serverSocket.close(); } catch (IOException ignored) { }
    }

    @Override
    public void run() {
        while (!stopped) {
            try {
                final Socket s = serverSocket.accept();
                new Thread(() -> handle(s), "conn").start();
            } catch (IOException e) {
                if (!stopped) Log.w(TAG, "accept", e);
            }
        }
    }

    private void handle(Socket s) {
        try {
            s.setTcpNoDelay(true);
            InputStream in = s.getInputStream();
            OutputStream out = s.getOutputStream();
            // Browsers may keep a connection alive for several HTTP requests.
            while (true) {
                Map<String, String> hdr = new HashMap<>();
                String reqLine = readHeaders(in, hdr);
                if (reqLine == null) break;
                String[] parts = reqLine.split(" ");
                String path = parts.length > 1 ? parts[1] : "/";
                if (path.startsWith("/ws") && "websocket".equalsIgnoreCase(hdr.get("upgrade"))) {
                    webSocket(s, in, out, hdr.get("sec-websocket-key"));
                    return;
                }
                if (path.equals("/") || path.startsWith("/?") || path.equals("/index.html")) {
                    sendAsset(out, "index.html", "text/html; charset=utf-8");
                } else {
                    byte[] body = "Not found".getBytes(StandardCharsets.UTF_8);
                    out.write(("HTTP/1.1 404 Not Found\r\nContent-Length: " + body.length
                            + "\r\nContent-Type: text/plain\r\n\r\n").getBytes(StandardCharsets.US_ASCII));
                    out.write(body);
                    out.flush();
                }
            }
        } catch (Exception e) {
            Log.i(TAG, "connection ended: " + e);
        } finally {
            try { s.close(); } catch (IOException ignored) { }
        }
    }

    private void sendAsset(OutputStream out, String name, String type) throws IOException {
        byte[] body;
        try (InputStream a = ctx.getAssets().open(name)) { body = readAll(a); }
        out.write(("HTTP/1.1 200 OK\r\nContent-Type: " + type + "\r\nContent-Length: " + body.length
                + "\r\nCache-Control: no-store\r\n\r\n").getBytes(StandardCharsets.US_ASCII));
        out.write(body);
        out.flush();
    }

    // ---------------------------------------------------------------- WebSocket

    private void webSocket(Socket s, InputStream in, OutputStream out, String key) throws Exception {
        if (key == null) throw new IOException("missing websocket key");
        String accept = Base64.encodeToString(MessageDigest.getInstance("SHA-1")
                .digest((key.trim() + WS_GUID).getBytes(StandardCharsets.US_ASCII)), Base64.NO_WRAP);
        out.write(("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                + "Sec-WebSocket-Accept: " + accept + "\r\n\r\n").getBytes(StandardCharsets.US_ASCII));
        out.flush();

        final Object sendLock = new Object();
        // ---- 1. Only paired computers may stream (and receive touch input) ----
        s.setSoTimeout(15_000);
        boolean[] standby = new boolean[1];
        String who = authenticate(s, in, out, sendLock, standby);
        if (who == null) return;
        listener.onStatus(null);

        // ---- 1b. Standby link: stays connected and ready, takes over instantly on "activate" ----
        if (standby[0]) {
            s.setSoTimeout(10_000);
            while (true) {
                Msg m = readMessage(in, out, sendLock);
                if (m == null) return;
                if (!m.text) continue;
                String t = new String(m.data, StandardCharsets.UTF_8);
                if (t.equals("ping")) sendText(out, sendLock, "pong");
                else if (t.equals("activate")) break;
            }
        }

        // ---- 2. Only one sender at a time: a new one replaces the old one ----
        Socket prev = activeStreamer;
        activeStreamer = s;
        if (prev != null) try { prev.close(); } catch (IOException ignored) { }
        listener.onCursorText("cur:off");             // the new sender turns it on if it wants it
        s.setSoTimeout(10_000);                       // senders talk at least every 2 s (video or "ping")

        activeOut = out;
        activeLock = sendLock;
        boolean needKey = true;
        long lastStats = System.currentTimeMillis();
        int lastRendered = 0;
        boolean announced = false;
        sendText(out, sendLock, "key");
        try {
            while (true) {
                Msg m = readMessage(in, out, sendLock);
                if (m == null) break;                 // close frame
                if (m.text) {                         // keep-alive: answer so the sender can detect dead links
                    String t = new String(m.data, StandardCharsets.UTF_8);
                    if ("ping".equals(t)) sendText(out, sendLock, "pong");
                    else if (t.startsWith("c:") || t.startsWith("cur:")) listener.onCursorText(t);
                    continue;
                }
                byte[] msg = m.data;
                if (msg.length < 6) continue;
                if ((msg[0] & 2) != 0) {              // cursor shape, not video
                    if (msg.length >= 9) listener.onCursorImage(msg);
                    continue;
                }
                boolean isKey = (msg[0] & 1) != 0;
                int w = ((msg[1] & 0xff) << 8) | (msg[2] & 0xff);
                int h = ((msg[3] & 0xff) << 8) | (msg[4] & 0xff);
                VideoDecoder d = decoder;
                if (d == null) continue;              // screen off; keep connection
                if (needKey && !isKey) continue;
                boolean ok = d.feed(msg, 5, msg.length - 5, isKey, w, h);
                if (ok) {
                    needKey = false;
                    if (!announced) { announced = true; listener.onStreaming(true); }
                } else {
                    needKey = true;
                    sendText(out, sendLock, "key");
                }
                long now = System.currentTimeMillis();
                if (now - lastStats >= 1000) {
                    int r = d.framesRendered;
                    sendText(out, sendLock, "fps:" + (r - lastRendered) * 1000 / (now - lastStats) + ":" + d.takeDecodeStats());
                    lastRendered = r;
                    lastStats = now;
                }
            }
        } finally {
            if (activeStreamer == s) {
                activeStreamer = null;
                activeOut = null;
                listener.onStreaming(false);
            }
        }
    }

    /**
     * Pairing handshake. Client sends "hello:&lt;name&gt;:&lt;token&gt;".
     *   known token  -> "ok"
     *   unknown      -> tablet shows a 6-digit code, replies "pin?", client sends "pin:&lt;code&gt;",
     *                   correct -> "paired:&lt;token&gt;", wrong 3x -> "denied".
     * @return the paired device name, or null if refused.
     */
    private String authenticate(Socket sock, InputStream in, OutputStream out, Object lock, boolean[] standbyOut) throws IOException {
        Msg hello = readMessage(in, out, lock);
        if (hello == null || !hello.text) return null;
        String[] p = new String(hello.data, StandardCharsets.UTF_8).split(":", 4);   // hello:name:token[:standby]
        if (p.length < 2 || !p[0].equals("hello")) return null;
        String name = p[1].isEmpty() ? "Computer" : p[1];
        if (name.length() > 40) name = name.substring(0, 40);
        String known = pairing.check(p.length > 2 ? p[2] : null);
        if (known != null) {
            standbyOut[0] = p.length > 3 && p[3].equals("standby");
            sendText(out, lock, "ok");
            return known;
        }
        if (p.length > 3 && p[3].equals("standby")) return null;   // standby links never trigger pairing

        synchronized (pairingLock) {                  // one pairing prompt at a time
            String pin = Pairing.newPin();
            listener.onPairing(pin, name);
            try {
                sendText(out, lock, "pin?");
                for (int attempt = 0; attempt < 3; attempt++) {
                    sock.setSoTimeout(180_000);   // time for the user to type
                    Msg m = readMessage(in, out, lock);
                    if (m == null) return null;
                    String t = new String(m.data, StandardCharsets.UTF_8);
                    if (m.text && t.equals("pin:" + pin)) {
                        String token = pairing.add(name);
                        sendText(out, lock, "paired:" + token);
                        return name;
                    }
                    sendText(out, lock, attempt < 2 ? "pin?" : "denied");
                }
                return null;
            } finally {
                listener.onPairing(null, null);
            }
        }
    }

    static final class Msg {
        final boolean text;
        final byte[] data;
        Msg(boolean text, byte[] data) { this.text = text; this.data = data; }
    }

    /** Reads one complete (possibly fragmented) data message; answers pings. Returns null on close. */
    private Msg readMessage(InputStream in, OutputStream out, Object lock) throws IOException {
        ByteArrayOutputStream buf = null;
        boolean bufText = false;
        while (true) {
            int b0 = readByte(in), b1 = readByte(in);
            boolean fin = (b0 & 0x80) != 0;
            int op = b0 & 0x0f;
            boolean masked = (b1 & 0x80) != 0;
            long len = b1 & 0x7f;
            if (len == 126) len = ((long) readByte(in) << 8) | readByte(in);
            else if (len == 127) { len = 0; for (int i = 0; i < 8; i++) len = (len << 8) | readByte(in); }
            if (len > 32L << 20) throw new IOException("frame too large");
            byte[] mask = new byte[4];
            if (masked) readFully(in, mask, 4);
            byte[] p = new byte[(int) len];
            readFully(in, p, p.length);
            if (masked) for (int i = 0; i < p.length; i++) p[i] ^= mask[i & 3];

            if (op == 0x8) {                                  // close
                synchronized (lock) { writeFrame(out, 0x8, new byte[0]); }
                return null;
            } else if (op == 0x9) {                           // ping
                synchronized (lock) { writeFrame(out, 0xA, p); }
                continue;
            } else if (op == 0xA) {                           // pong
                continue;
            }
            if (op == 0x1 || op == 0x2) {
                if (fin) return new Msg(op == 0x1, p);
                buf = new ByteArrayOutputStream();
                bufText = op == 0x1;
                buf.write(p);
            } else if (op == 0x0 && buf != null) {
                buf.write(p);
                if (buf.size() > 32 << 20) throw new IOException("message too large");
                if (fin) return new Msg(bufText, buf.toByteArray());
            }
        }
    }

    private void sendText(OutputStream out, Object lock, String t) {
        try {
            synchronized (lock) { writeFrame(out, 0x1, t.getBytes(StandardCharsets.UTF_8)); }
        } catch (IOException ignored) { }
    }

    private static void writeFrame(OutputStream out, int op, byte[] p) throws IOException {
        ByteArrayOutputStream f = new ByteArrayOutputStream(p.length + 10);
        f.write(0x80 | op);
        if (p.length < 126) f.write(p.length);
        else if (p.length < 65536) { f.write(126); f.write(p.length >> 8); f.write(p.length & 0xff); }
        else { f.write(127); for (int i = 7; i >= 0; i--) f.write((int) (((long) p.length >> (8 * i)) & 0xff)); }
        f.write(p);
        out.write(f.toByteArray());
        out.flush();
    }

    // ---------------------------------------------------------------- helpers

    private static String readHeaders(InputStream in, Map<String, String> hdr) throws IOException {
        String first = readLine(in);
        if (first == null || first.isEmpty()) return null;
        String line;
        while ((line = readLine(in)) != null && !line.isEmpty()) {
            int c = line.indexOf(':');
            if (c > 0) hdr.put(line.substring(0, c).trim().toLowerCase(Locale.ROOT), line.substring(c + 1).trim());
        }
        return first;
    }

    private static String readLine(InputStream in) throws IOException {
        StringBuilder sb = new StringBuilder();
        int c;
        while ((c = in.read()) != -1) {
            if (c == '\n') break;
            if (c != '\r') sb.append((char) c);
            if (sb.length() > 8192) throw new IOException("header too long");
        }
        if (c == -1 && sb.length() == 0) return null;
        return sb.toString();
    }

    private static int readByte(InputStream in) throws IOException {
        int b = in.read();
        if (b < 0) throw new EOFException();
        return b;
    }

    private static void readFully(InputStream in, byte[] b, int n) throws IOException {
        int o = 0;
        while (o < n) {
            int r = in.read(b, o, n - o);
            if (r < 0) throw new EOFException();
            o += r;
        }
    }

    private static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream o = new ByteArrayOutputStream();
        byte[] b = new byte[8192];
        int r;
        while ((r = in.read(b)) > 0) o.write(b, 0, r);
        return o.toByteArray();
    }
}
