package com.vairag.tabletmonitor;

import android.app.Activity;
import android.graphics.Color;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.WindowManager;
import android.widget.FrameLayout;
import android.widget.TextView;

import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Full-screen receiver. Shows the address to open on the computer, then
 * renders the incoming H.264 stream with the hardware decoder.
 */
public class MainActivity extends Activity implements SurfaceHolder.Callback, StreamServer.Listener {
    static final int PORT = 8443;

    private SurfaceView surface;
    private TextView overlay;
    private ClockView clock;
    private boolean streaming, infoShown;
    private CursorLayer cursorView;
    private StreamServer server;
    private Beacon beacon;
    private VideoDecoder decoder;
    private final Handler ui = new Handler(Looper.getMainLooper());

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON
                | WindowManager.LayoutParams.FLAG_FULLSCREEN
                | WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED
                | WindowManager.LayoutParams.FLAG_DISMISS_KEYGUARD
                | WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON);

        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(Color.BLACK);
        surface = new SurfaceView(this);
        surface.getHolder().addCallback(this);
        surface.setOnTouchListener((v, e) -> { onTouch(v, e); return true; });
        root.addView(surface, new FrameLayout.LayoutParams(-1, -1));

        // Cursor drawn here (not in the video) when the computer asks for it: it moves the moment
        // a position arrives, and follows the finger with no delay at all.
        cursorView = new CursorLayer(this);
        cursorView.setVisibility(View.GONE);
        setCursorBitmap(defaultCursor(), 0, 0);
        root.addView(cursorView, new FrameLayout.LayoutParams(-1, -1));

        overlay = new TextView(this);
        overlay.setTextColor(Color.WHITE);
        overlay.setTextSize(17);
        overlay.setGravity(Gravity.CENTER);
        overlay.setBackgroundColor(0xEE101418);
        overlay.setPadding(40, 40, 40, 40);
        overlay.setOnLongClickListener(v -> {
            if (server == null || pairingPin != null) return false;
            new android.app.AlertDialog.Builder(this)
                    .setMessage("Forget all paired computers? They will need the pairing code again.")
                    .setPositiveButton("Forget", (d, w) -> { server.forgetPaired(); showWaiting(null); })
                    .setNegativeButton("Cancel", null).show();
            return true;
        });
        root.addView(overlay, new FrameLayout.LayoutParams(-1, -1));

        // Desk clock: the idle screen while no computer is connected. Tap = next theme, hold = menu.
        clock = new ClockView(this);
        clock.setOnClickListener(v -> clock.nextTheme());
        clock.setOnLongClickListener(v -> { showMenu(); return true; });
        clock.setListener(t -> applyBrightness());
        root.addView(clock, root.indexOfChild(overlay), new FrameLayout.LayoutParams(-1, -1));
        overlay.setOnClickListener(v -> { if (infoShown) { infoShown = false; showWaiting(null); } });
        android.content.Intent bat = registerReceiver(batteryReceiver,
                new android.content.IntentFilter(android.content.Intent.ACTION_BATTERY_CHANGED));
        if (bat != null) batteryReceiver.onReceive(this, bat);
        setContentView(root);
        showWaiting("Starting...");
    }

    @Override
    protected void onResume() {
        super.onResume();
        hideBars();
    }

    @Override
    public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus) hideBars();
    }

    private void hideBars() {
        getWindow().getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY | View.SYSTEM_UI_FLAG_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION | View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                        | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION);
    }

    // ---- Touch → computer mouse ----
    // tap = left click · drag = hold left button and move · long-press = right click
    // two-finger drag = scroll · two-finger tap = right click

    private static final int SLOP_PX = 14;
    private static final long LONG_PRESS_MS = 550;
    private float downX, downY, lastCx, lastCy;
    private long downTime, lastMoveSent;
    private boolean dragging, longFired, twoFinger, twoMoved;

    private final Runnable longPress = () -> {
        if (!dragging && !twoFinger) {
            longFired = true;
            click(3);
            surface.performHapticFeedback(android.view.HapticFeedbackConstants.LONG_PRESS);
        }
    };

    private void onTouch(View v, android.view.MotionEvent e) {
        if (server == null) return;
        int w = v.getWidth(), h = v.getHeight();
        if (w == 0 || h == 0) return;
        switch (e.getActionMasked()) {
            case android.view.MotionEvent.ACTION_DOWN:
                fingerCursor(e.getX(), e.getY());
                downX = e.getX(); downY = e.getY(); downTime = e.getEventTime();
                dragging = longFired = twoFinger = twoMoved = false;
                move(downX, downY, w, h, true);
                ui.postDelayed(longPress, LONG_PRESS_MS);
                break;
            case android.view.MotionEvent.ACTION_POINTER_DOWN:
                ui.removeCallbacks(longPress);
                if (dragging) { server.sendInput("u:1"); dragging = false; }
                twoFinger = true;
                lastCx = centroid(e, true); lastCy = centroid(e, false);
                break;
            case android.view.MotionEvent.ACTION_MOVE:
                if (twoFinger && e.getPointerCount() >= 2) {
                    float cx = centroid(e, true), cy = centroid(e, false);
                    float dx = cx - lastCx, dy = cy - lastCy;
                    if (Math.abs(dx) + Math.abs(dy) >= 6) {
                        twoMoved = true;
                        // finger up = content up (natural scrolling)
                        server.sendInput("s:" + Math.round(-dx) + ":" + Math.round(-dy));
                        lastCx = cx; lastCy = cy;
                    }
                } else if (!twoFinger && !longFired) {
                    float x = e.getX(), y = e.getY();
                    if (!dragging && Math.hypot(x - downX, y - downY) > SLOP_PX) {
                        ui.removeCallbacks(longPress);
                        dragging = true;
                        move(downX, downY, w, h, true);   // press where the finger started
                        server.sendInput("d:1");
                    }
                    if (dragging) { fingerCursor(x, y); move(x, y, w, h, false); }
                }
                break;
            case android.view.MotionEvent.ACTION_UP:
                ui.removeCallbacks(longPress);
                if (twoFinger) {
                    if (!twoMoved && e.getEventTime() - downTime < 350) click(3);
                } else if (dragging) {
                    fingerCursor(e.getX(), e.getY());
                    move(e.getX(), e.getY(), w, h, true);
                    server.sendInput("u:1");
                } else if (!longFired) {
                    click(1);
                }
                dragging = twoFinger = false;
                break;
            case android.view.MotionEvent.ACTION_CANCEL:
                ui.removeCallbacks(longPress);
                if (dragging) server.sendInput("u:1");
                dragging = twoFinger = false;
                break;
        }
    }

    // ---- Cursor drawn by the tablet ----
    private volatile boolean cursorLocal;
    private volatile int streamW = 1280, streamH = 720;
    private int hotX, hotY, curW, curH;
    private volatile long fingerUntil;          // while the finger leads, ignore the computer's (older) positions
    private boolean cursorHidden = true;

    private void fingerCursor(float x, float y) {
        if (!cursorLocal) return;
        fingerUntil = android.os.SystemClock.uptimeMillis() + 300;
        placeCursor(x, y);
        cursorView.setVisibility(curW > 0 ? View.VISIBLE : View.GONE);
    }

    private void placeCursor(float x, float y) {
        cursorView.moveTo(x, y);
    }

    private void setCursorBitmap(android.graphics.Bitmap b, int hx, int hy) {
        hotX = hx; hotY = hy;
        curW = b == null ? 0 : b.getWidth(); curH = b == null ? 0 : b.getHeight();
        cursorView.setCursor(b, hx, hy);
    }

    /** Full-screen transparent layer that draws the cursor bitmap (scaled like the video). */
    private final class CursorLayer extends View {
        private android.graphics.Bitmap bmp;
        private int hx, hy;
        private float x, y;
        private final android.graphics.RectF dst = new android.graphics.RectF();
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.FILTER_BITMAP_FLAG);

        CursorLayer(android.content.Context c) { super(c); }

        void setCursor(android.graphics.Bitmap b, int hotX, int hotY) { bmp = b; hx = hotX; hy = hotY; invalidate(); }

        void moveTo(float nx, float ny) {
            if (nx == x && ny == y) return;
            x = nx; y = ny;
            invalidate();
        }

        @Override
        protected void onDraw(android.graphics.Canvas c) {
            if (bmp == null) return;
            float sx = getWidth() / (float) streamW, sy = getHeight() / (float) streamH;
            dst.set(x - hx * sx, y - hy * sy, x + (bmp.getWidth() - hx) * sx, y + (bmp.getHeight() - hy) * sy);
            c.drawBitmap(bmp, null, dst, paint);
        }
    }

    /** Simple white arrow, used until the computer sends its real cursor shape. */
    private static android.graphics.Bitmap defaultCursor() {
        android.graphics.Bitmap b = android.graphics.Bitmap.createBitmap(16, 24, android.graphics.Bitmap.Config.ARGB_8888);
        android.graphics.Canvas c = new android.graphics.Canvas(b);
        android.graphics.Path p = new android.graphics.Path();
        p.moveTo(1, 1); p.lineTo(1, 20); p.lineTo(6, 15); p.lineTo(10, 23); p.lineTo(13, 22);
        p.lineTo(9, 14); p.lineTo(15, 14); p.close();
        android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        paint.setColor(Color.WHITE); c.drawPath(p, paint);
        paint.setStyle(android.graphics.Paint.Style.STROKE); paint.setColor(Color.BLACK); paint.setStrokeWidth(1.2f);
        c.drawPath(p, paint);
        return b;
    }

    @Override
    public void onCursorText(String t) {
        String[] p = t.split(":");
        ui.post(() -> {
            if (t.startsWith("cur:local") && p.length == 4) {
                try { streamW = Integer.parseInt(p[2]); streamH = Integer.parseInt(p[3]); } catch (NumberFormatException ignored) { }
                cursorLocal = true;
                setCursorBitmap(defaultCursor(), 0, 0);
            } else if (t.equals("cur:off")) {
                cursorLocal = false;
                cursorView.setVisibility(View.GONE);
            } else if (!cursorLocal) {
                return;
            } else if (t.equals("c:-")) {
                cursorHidden = true;
                if (android.os.SystemClock.uptimeMillis() > fingerUntil) cursorView.setVisibility(View.GONE);
            } else if (p.length == 3) {
                cursorHidden = false;
                if (android.os.SystemClock.uptimeMillis() < fingerUntil) return;
                try {
                    float x = Integer.parseInt(p[1]) / 65535f * surface.getWidth();
                    float y = Integer.parseInt(p[2]) / 65535f * surface.getHeight();
                    placeCursor(x, y);
                    cursorView.setVisibility(curW > 0 ? View.VISIBLE : View.GONE);
                } catch (NumberFormatException ignored) { }
            }
        });
    }

    @Override
    public void onCursorImage(byte[] m) {
        int w = ((m[1] & 0xff) << 8) | (m[2] & 0xff), h = ((m[3] & 0xff) << 8) | (m[4] & 0xff);
        int hx = ((m[5] & 0xff) << 8) | (m[6] & 0xff), hy = ((m[7] & 0xff) << 8) | (m[8] & 0xff);
        android.graphics.Bitmap b = null;
        if (w > 0 && h > 0 && w <= 256 && h <= 256 && m.length >= 9 + w * h * 4) {
            int[] px = new int[w * h];
            for (int i = 0, o = 9; i < px.length; i++, o += 4)       // RGBA -> ARGB
                px[i] = ((m[o + 3] & 0xff) << 24) | ((m[o] & 0xff) << 16) | ((m[o + 1] & 0xff) << 8) | (m[o + 2] & 0xff);
            b = android.graphics.Bitmap.createBitmap(px, w, h, android.graphics.Bitmap.Config.ARGB_8888);
        }
        final android.graphics.Bitmap bm = b;
        ui.post(() -> {
            setCursorBitmap(bm, hx, hy);                                // null = invisible cursor (e.g. while typing)
            if (bm == null) cursorView.setVisibility(View.GONE);
            else if (!cursorHidden && cursorLocal) cursorView.setVisibility(View.VISIBLE);
        });
    }

    private void click(int button) {
        server.sendInput("d:" + button);
        server.sendInput("u:" + button);
    }

    /** Sends an absolute position, normalized to 0..65535 of the video area. Moves are throttled to ~90/s. */
    private void move(float x, float y, int w, int h, boolean force) {
        long now = android.os.SystemClock.uptimeMillis();
        if (!force && now - lastMoveSent < 11) return;
        lastMoveSent = now;
        int nx = Math.max(0, Math.min(65535, Math.round(x / w * 65535f)));
        int ny = Math.max(0, Math.min(65535, Math.round(y / h * 65535f)));
        server.sendInput("m:" + nx + ":" + ny);
    }

    private static float centroid(android.view.MotionEvent e, boolean xAxis) {
        float s = 0;
        int n = Math.min(2, e.getPointerCount());
        for (int i = 0; i < n; i++) s += xAxis ? e.getX(i) : e.getY(i);
        return s / n;
    }

    // ---- Surface lifecycle: decoder lives exactly as long as the surface ----

    @Override
    public void surfaceCreated(SurfaceHolder h) {
        decoder = new VideoDecoder(h.getSurface());
        if (server == null) {
            try {
                server = new StreamServer(this, PORT, this);
                server.start();
                beacon = new Beacon(PORT, android.os.Build.MODEL);
                beacon.start();
                showWaiting(null);
            } catch (Exception e) {
                showWaiting("Server failed to start:\n" + e);
            }
        }
        server.setDecoder(decoder);
    }

    @Override
    public void surfaceChanged(SurfaceHolder h, int f, int w, int hh) { }

    @Override
    public void surfaceDestroyed(SurfaceHolder h) {
        if (server != null) server.setDecoder(null);
        if (decoder != null) decoder.release();
        decoder = null;
    }

    @Override
    protected void onDestroy() {
        if (server != null) server.shutdown();
        if (beacon != null) beacon.shutdown();
        try { unregisterReceiver(batteryReceiver); } catch (IllegalArgumentException ignored) { }
        super.onDestroy();
    }

    // ---- StreamServer.Listener ----

    private android.net.wifi.WifiManager.WifiLock wifiLock;

    @Override
    public void onStreaming(boolean active) {
        ui.post(() -> {
            // While streaming, stop Wi-Fi power saving: it adds 100-400 ms random delays.
            if (wifiLock == null) {
                android.net.wifi.WifiManager wm = (android.net.wifi.WifiManager)
                        getApplicationContext().getSystemService(WIFI_SERVICE);
                wifiLock = wm.createWifiLock(android.net.wifi.WifiManager.WIFI_MODE_FULL_HIGH_PERF, "tabmon");
                wifiLock.setReferenceCounted(false);
            }
            streaming = active;
            if (active) {
                wifiLock.acquire(); overlay.setVisibility(View.GONE);
                infoShown = false; clock.setVisibility(View.GONE); applyBrightness();
            } else { wifiLock.release(); cursorView.setVisibility(View.GONE); showWaiting(null); }
        });
    }

    private String pairingPin, pairingName;

    @Override
    public void onPairing(String pin, String deviceName) {
        ui.post(() -> {
            pairingPin = pin; pairingName = deviceName;
            showWaiting(null);
        });
    }

    @Override
    public void onStatus(String msg) {
        ui.post(() -> { if (!streaming) showWaiting(msg); });
    }

    private final android.content.BroadcastReceiver batteryReceiver = new android.content.BroadcastReceiver() {
        @Override public void onReceive(android.content.Context c, android.content.Intent i) {
            int level = i.getIntExtra(android.os.BatteryManager.EXTRA_LEVEL, -1);
            int scale = i.getIntExtra(android.os.BatteryManager.EXTRA_SCALE, 100);
            int st = i.getIntExtra(android.os.BatteryManager.EXTRA_STATUS, 0);
            boolean ch = st == android.os.BatteryManager.BATTERY_STATUS_CHARGING || st == android.os.BatteryManager.BATTERY_STATUS_FULL;
            if (level >= 0 && clock != null) clock.setBattery(level * 100 / Math.max(1, scale), ch);
        }
    };

    private void showMenu() {
        new android.app.AlertDialog.Builder(this)
                .setItems(new String[]{"Next theme", "Choose theme / layout…", "Time zones…", "Connection info",
                        "Forget all paired computers"}, (d, which) -> {
                    if (which == 0) clock.nextTheme();
                    else if (which == 1) chooseTheme();
                    else if (which == 2) timeZoneMenu();
                    else if (which == 3) { infoShown = true; showWaiting(null); }
                    else new android.app.AlertDialog.Builder(this)
                            .setMessage("Forget all paired computers? They will need the pairing code again.")
                            .setPositiveButton("Forget", (d2, w2) -> { server.forgetPaired(); showWaiting(null); })
                            .setNegativeButton("Cancel", null).show();
                }).show();
    }

    private void chooseTheme() {
        String[] names = new String[ClockView.THEMES.length];
        String[] styles = {"digital", "analog", "big date", "flip cards", "minimal", "stacked", "world clocks", "world dials"};
        for (int i = 0; i < names.length; i++) names[i] = ClockView.THEMES[i].name + "  (" + styles[ClockView.THEMES[i].style] + ")";
        int cur = java.util.Arrays.asList(ClockView.THEMES).indexOf(clock.theme());
        new android.app.AlertDialog.Builder(this).setTitle("Theme")
                .setSingleChoiceItems(names, cur, (d, i) -> { clock.setTheme(i); d.dismiss(); }).show();
    }

    private void timeZoneMenu() {
        String main = clock.mainZone().isEmpty() ? "tablet's own (" + ClockView.zoneName(java.util.TimeZone.getDefault().getID()) + ")"
                : ClockView.zoneName(clock.mainZone());
        new android.app.AlertDialog.Builder(this).setTitle("Time zones")
                .setItems(new String[]{"Main clock: " + main, "World clocks (" + clock.worldZones().size() + " of "
                        + ClockView.MAX_WORLD + ")…", "Remove all world clocks"}, (d, which) -> {
                    if (which == 0) chooseMainZone();
                    else if (which == 1) chooseWorldZones();
                    else clock.setWorldZones(new ArrayList<>());
                }).show();
    }

    private void chooseMainZone() {
        int n = ClockView.ZONES.length;
        String[] names = new String[n + 1];
        names[0] = "Tablet's own time zone";
        int cur = 0;
        for (int i = 0; i < n; i++) {
            names[i + 1] = ClockView.ZONES[i][0];
            if (ClockView.ZONES[i][1].equals(clock.mainZone())) cur = i + 1;
        }
        new android.app.AlertDialog.Builder(this).setTitle("Main clock")
                .setSingleChoiceItems(names, cur, (d, i) -> {
                    clock.setMainZone(i == 0 ? "" : ClockView.ZONES[i - 1][1]);
                    d.dismiss();
                }).show();
    }

    private void chooseWorldZones() {
        int n = ClockView.ZONES.length;
        String[] names = new String[n];
        boolean[] on = new boolean[n];
        List<String> sel = clock.worldZones();
        for (int i = 0; i < n; i++) { names[i] = ClockView.ZONES[i][0]; on[i] = sel.contains(ClockView.ZONES[i][1]); }
        new android.app.AlertDialog.Builder(this).setTitle("World clocks (up to " + ClockView.MAX_WORLD + ")")
                .setMultiChoiceItems(names, on, (d, i, checked) -> {
                    String id = ClockView.ZONES[i][1];
                    if (checked && !sel.contains(id)) {
                        if (sel.size() >= ClockView.MAX_WORLD) {
                            ((android.app.AlertDialog) d).getListView().setItemChecked(i, false);
                            on[i] = false;
                            android.widget.Toast.makeText(this, "Up to " + ClockView.MAX_WORLD + " world clocks",
                                    android.widget.Toast.LENGTH_SHORT).show();
                            return;
                        }
                        sel.add(id);
                    } else if (!checked) sel.remove(id);
                })
                .setPositiveButton("OK", (d, w) -> clock.setWorldZones(sel))
                .setNegativeButton("Cancel", null).show();
    }

    /** Night theme dims the screen while the clock is showing; otherwise the system brightness is used. */
    private void applyBrightness() {
        WindowManager.LayoutParams lp = getWindow().getAttributes();
        float want = clock != null && clock.getVisibility() == View.VISIBLE && !streaming ? clock.theme().brightness : -1f;
        if (lp.screenBrightness != want) { lp.screenBrightness = want; getWindow().setAttributes(lp); }
    }

    private void showWaiting(String extra) {
        if (pairingPin != null) {
            overlay.setText("Pair with \"" + pairingName + "\"?\n\nType this code on the computer:\n\n"
                    + pairingPin.substring(0, 3) + " " + pairingPin.substring(3)
                    + "\n\nOnly do this for your own computer.");
            overlay.setTextSize(30);
            overlay.setVisibility(View.VISIBLE);
            return;
        }
        if (!infoShown && clock != null) {
            overlay.setVisibility(View.GONE);
            List<String> ips = localIps();
            int n = server != null ? server.pairedCount() : 0;
            clock.setStatus("Ready for your computer (USB cable" + (ips.isEmpty() ? "" : " or Wi-Fi " + ips.get(0)) + ")  ·  "
                    + n + " paired  ·  tap: theme  ·  hold: menu" + (extra != null ? "  ·  " + extra : ""));
            clock.setVisibility(streaming ? View.GONE : View.VISIBLE);
            applyBrightness();
            return;
        }
        overlay.setTextSize(17);
        StringBuilder s = new StringBuilder("Tablet Monitor\n\n"
                + "Extra screen: run the Tablet Monitor app on your computer (USB cable or same Wi-Fi).\n\n"
                + "Mirror only: open this in Chrome, Edge or Safari:\n");
        List<String> ips = localIps();
        if (ips.isEmpty()) s.append("(connect the tablet to Wi-Fi)\n");
        for (String ip : ips) s.append("https://").append(ip).append(':').append(PORT).append('\n');
        s.append("\nOver USB (with adb): https://localhost:").append(PORT);
        s.append("\n\nThe first time, click \"Advanced\" → \"Proceed\" on the warning page.");
        int n = server != null ? server.pairedCount() : 0;
        s.append("\n\n").append(n == 0 ? "No computers paired yet." : n + " paired computer(s). Long-press here to forget them.");
        s.append("\n\nTap to go back to the clock.");
        if (extra != null) s.append("\n\n").append(extra);
        overlay.setText(s.toString());
        overlay.setVisibility(View.VISIBLE);
    }

    static List<String> localIps() {
        List<String> out = new ArrayList<>();
        try {
            for (NetworkInterface ni : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!ni.isUp() || ni.isLoopback()) continue;
                for (InetAddress a : Collections.list(ni.getInetAddresses())) {
                    if (a instanceof Inet4Address) out.add(a.getHostAddress());
                }
            }
        } catch (Exception ignored) { }
        return out;
    }
}
