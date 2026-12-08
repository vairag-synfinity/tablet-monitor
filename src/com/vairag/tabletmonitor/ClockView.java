package com.vairag.tabletmonitor;

import android.content.Context;
import android.content.SharedPreferences;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.RectF;
import android.graphics.Shader;
import android.graphics.Typeface;
import android.os.SystemClock;
import android.text.TextUtils;
import android.view.View;

import java.text.DateFormatSymbols;
import java.text.SimpleDateFormat;
import java.util.Calendar;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.TimeZone;

/**
 * Full-screen desk clock shown while no computer is connected: time, date, month calendar and
 * battery, in several themes. Everything is drawn here (no layouts), updated once a second.
 */
final class ClockView extends View {
    static final int DIGITAL = 0, ANALOG = 1, BIG_DATE = 2, FLIP = 3, MINIMAL = 4, STACKED = 5, WORLD = 6, WORLD_ANALOG = 7;

    static final class Theme {
        final String name;
        final int bgTop, bgBottom, text, accent, dim, style;
        final Typeface face;
        final boolean glow;
        final float brightness;          // window brightness while shown (-1 = system setting)

        Theme(String name, int bgTop, int bgBottom, int text, int accent, int dim, int style,
              Typeface face, boolean glow, float brightness) {
            this.name = name; this.bgTop = bgTop; this.bgBottom = bgBottom; this.text = text;
            this.accent = accent; this.dim = dim; this.style = style; this.face = face;
            this.glow = glow; this.brightness = brightness;
        }
    }

    static final Theme[] THEMES = {
        new Theme("Midnight", 0xFF000000, 0xFF0B1220, 0xFFFFFFFF, 0xFF4FC3F7, 0xFF7A8699, DIGITAL,
                Typeface.create("sans-serif-thin", Typeface.NORMAL), false, -1),
        new Theme("Analog", 0xFF11161C, 0xFF1E2833, 0xFFF2F2F2, 0xFFFFB74D, 0xFF8A96A3, ANALOG,
                Typeface.create("sans-serif-light", Typeface.NORMAL), false, -1),
        new Theme("Paper", 0xFFF7F3EA, 0xFFEDE6D6, 0xFF262626, 0xFFC0392B, 0xFF8C8577, DIGITAL,
                Typeface.create("sans-serif-light", Typeface.NORMAL), false, -1),
        new Theme("Neon", 0xFF1A0033, 0xFF002B3D, 0xFFFFFFFF, 0xFF00E5FF, 0xFFB388FF, DIGITAL,
                Typeface.create("sans-serif-medium", Typeface.NORMAL), true, -1),
        new Theme("Ocean", 0xFF0F2027, 0xFF2C5364, 0xFFFFFFFF, 0xFF7FDBDA, 0xFFA7C4CF, BIG_DATE,
                Typeface.create("sans-serif-light", Typeface.NORMAL), false, -1),
        new Theme("Night", 0xFF000000, 0xFF000000, 0xFF7A1A1A, 0xFF9C2222, 0xFF4A1010, DIGITAL,
                Typeface.create("sans-serif-thin", Typeface.NORMAL), false, 0.02f),
        new Theme("Flip", 0xFF101010, 0xFF1C1C1C, 0xFFF5F5F5, 0xFFFF7043, 0xFF8D8D8D, FLIP,
                Typeface.create("sans-serif-condensed", Typeface.BOLD), false, -1),
        new Theme("Minimal", 0xFFFFFFFF, 0xFFF0F0F0, 0xFF111111, 0xFF2962FF, 0xFF9E9E9E, MINIMAL,
                Typeface.create("sans-serif-thin", Typeface.NORMAL), false, -1),
        new Theme("Stacked", 0xFF2B1055, 0xFF5B5FC7, 0xFFFFFFFF, 0xFFFFD54F, 0xFFD1C4E9, STACKED,
                Typeface.create("sans-serif-black", Typeface.NORMAL), false, -1),
        new Theme("World", 0xFF0D1B2A, 0xFF1B263B, 0xFFE0E1DD, 0xFF4CC9F0, 0xFF778DA9, WORLD,
                Typeface.create("sans-serif-light", Typeface.NORMAL), false, -1),
        new Theme("World Analog", 0xFF1F1B16, 0xFF2E2A24, 0xFFF4EDE4, 0xFFE9A23B, 0xFF9C8F80, WORLD_ANALOG,
                Typeface.create("sans-serif-light", Typeface.NORMAL), false, -1),
        new Theme("Forest", 0xFF0B2E1F, 0xFF14532D, 0xFFECFDF5, 0xFF86EFAC, 0xFF7FB79A, DIGITAL,
                Typeface.create("sans-serif-thin", Typeface.NORMAL), false, -1),
        new Theme("Sunset", 0xFF3A1C71, 0xFFB24F6E, 0xFFFFFFFF, 0xFFFFE082, 0xFFF8BBD0, ANALOG,
                Typeface.create("sans-serif-light", Typeface.NORMAL), false, -1),
    };

    /** Cities offered for the main clock and the world clocks. */
    static final String[][] ZONES = {
        {"India", "Asia/Kolkata"}, {"London", "Europe/London"}, {"New York", "America/New_York"},
        {"Chicago", "America/Chicago"}, {"Denver", "America/Denver"}, {"Los Angeles", "America/Los_Angeles"},
        {"Toronto", "America/Toronto"}, {"Mexico City", "America/Mexico_City"}, {"São Paulo", "America/Sao_Paulo"},
        {"Honolulu", "Pacific/Honolulu"}, {"Paris", "Europe/Paris"}, {"Berlin", "Europe/Berlin"},
        {"Istanbul", "Europe/Istanbul"}, {"Moscow", "Europe/Moscow"}, {"Cairo", "Africa/Cairo"},
        {"Nairobi", "Africa/Nairobi"}, {"Johannesburg", "Africa/Johannesburg"}, {"Dubai", "Asia/Dubai"},
        {"Riyadh", "Asia/Riyadh"}, {"Karachi", "Asia/Karachi"}, {"Kathmandu", "Asia/Kathmandu"},
        {"Dhaka", "Asia/Dhaka"}, {"Bangkok", "Asia/Bangkok"}, {"Jakarta", "Asia/Jakarta"},
        {"Singapore", "Asia/Singapore"}, {"Hong Kong", "Asia/Hong_Kong"}, {"Shanghai", "Asia/Shanghai"},
        {"Seoul", "Asia/Seoul"}, {"Tokyo", "Asia/Tokyo"}, {"Sydney", "Australia/Sydney"},
        {"Auckland", "Pacific/Auckland"}, {"UTC", "UTC"},
    };
    static final int MAX_WORLD = 6;

    static String zoneName(String id) {
        if (id.equals("Asia/Calcutta")) return "India";
        for (String[] z : ZONES) if (z[1].equals(id)) return z[0];
        String n = id.substring(id.lastIndexOf('/') + 1).replace('_', ' ');
        return n;
    }

    interface Listener { void onThemeChanged(Theme t); }

    private int theme;
    private Listener listener;
    private String status = "";
    private int battery = -1;
    private boolean charging;
    private long themeLabelUntil;
    private final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final RectF rect = new RectF();
    private boolean running;
    private String mainZone = "";                  // "" = the tablet's own time zone
    private final List<String> world = new ArrayList<>();

    ClockView(Context c) {
        super(c);
        SharedPreferences sp = prefs();
        theme = sp.getInt("theme", 0) % THEMES.length;
        mainZone = sp.getString("main_tz", "");
        for (String z : sp.getString("world", "").split(",")) if (!z.isEmpty()) world.add(z);
    }

    private SharedPreferences prefs() { return getContext().getSharedPreferences("clock", Context.MODE_PRIVATE); }

    String mainZone() { return mainZone; }
    List<String> worldZones() { return new ArrayList<>(world); }

    void setMainZone(String id) {
        mainZone = id == null ? "" : id;
        prefs().edit().putString("main_tz", mainZone).apply();
        invalidate();
    }

    void setWorldZones(List<String> ids) {
        world.clear();
        for (String z : ids) if (world.size() < MAX_WORLD && !world.contains(z)) world.add(z);
        prefs().edit().putString("world", TextUtils.join(",", world)).apply();
        invalidate();
    }

    void setTheme(int i) {
        theme = (i % THEMES.length + THEMES.length) % THEMES.length;
        prefs().edit().putInt("theme", theme).apply();
        themeLabelUntil = SystemClock.uptimeMillis() + 1500;
        if (listener != null) listener.onThemeChanged(THEMES[theme]);
        invalidate();
    }

    private TimeZone mainTz() { return mainZone.isEmpty() ? TimeZone.getDefault() : TimeZone.getTimeZone(mainZone); }

    void setListener(Listener l) { listener = l; }
    Theme theme() { return THEMES[theme]; }
    void setStatus(String s) { status = s == null ? "" : s; invalidate(); }
    void setBattery(int level, boolean isCharging) { battery = level; charging = isCharging; invalidate(); }

    void nextTheme() { setTheme(theme + 1); }

    // ---- once-a-second refresh, only while visible ----
    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if (!running) return;
            invalidate();
            postDelayed(this, 1000 - System.currentTimeMillis() % 1000 + 5);
        }
    };

    @Override protected void onAttachedToWindow() { super.onAttachedToWindow(); updateRunning(); }
    @Override protected void onDetachedFromWindow() { super.onDetachedFromWindow(); running = false; removeCallbacks(tick); }
    @Override protected void onVisibilityChanged(View v, int visibility) { super.onVisibilityChanged(v, visibility); updateRunning(); }

    private void updateRunning() {
        boolean want = isShown();
        if (want == running) return;
        running = want;
        removeCallbacks(tick);
        if (running) post(tick);
    }

    // ---- drawing ----
    @Override
    protected void onDraw(Canvas c) {
        Theme t = THEMES[theme];
        int w = getWidth(), h = getHeight();
        p.setShader(new LinearGradient(0, 0, 0, h, t.bgTop, t.bgBottom, Shader.TileMode.CLAMP));
        c.drawRect(0, 0, w, h, p);
        p.setShader(null);

        Calendar now = Calendar.getInstance(mainTz());
        // Move everything a few pixels each minute so nothing stays in exactly the same place.
        int m = now.get(Calendar.MINUTE);
        c.save();
        c.translate((m % 5 - 2) * 2, (m / 5 % 5 - 2) * 2);

        boolean worldLayout = t.style == WORLD || t.style == WORLD_ANALOG;
        boolean strip = !world.isEmpty() && !worldLayout;
        int ch = strip ? (int) (h * 0.76f) : h;        // room left for the main layout
        float split = w * 0.60f;
        switch (t.style) {
            case ANALOG: drawAnalog(c, t, now, split, ch); drawCalendar(c, t, now, split, w, ch); break;
            case BIG_DATE: drawBigDate(c, t, now, split, ch); drawCalendar(c, t, now, split, w, ch); break;
            case FLIP: drawFlip(c, t, now, split, ch); drawCalendar(c, t, now, split, w, ch); break;
            case STACKED: drawStacked(c, t, now, split, ch); drawCalendar(c, t, now, split, w, ch); break;
            case MINIMAL: drawMinimal(c, t, now, w, ch); break;
            case WORLD: drawWorld(c, t, now, w, h); break;
            case WORLD_ANALOG: drawWorldAnalog(c, t, now, w, h); break;
            default: drawDigital(c, t, now, split, ch); drawCalendar(c, t, now, split, w, ch); break;
        }
        if (strip) drawStrip(c, t, now, w, ch, h);
        c.restore();

        drawBattery(c, t, w, h);
        p.setShadowLayer(0, 0, 0, 0);
        p.setTypeface(Typeface.DEFAULT);
        p.setTextAlign(Paint.Align.CENTER);
        p.setColor(t.dim);
        p.setTextSize(h * 0.028f);
        c.drawText(status, w / 2f, h - h * 0.035f, p);

        if (SystemClock.uptimeMillis() < themeLabelUntil) {
            p.setTextSize(h * 0.05f);
            p.setColor(t.accent);
            c.drawText(t.name, w / 2f, h * 0.10f, p);
            postInvalidateDelayed(themeLabelUntil - SystemClock.uptimeMillis() + 10);
        }
    }

    private boolean is24h() { return android.text.format.DateFormat.is24HourFormat(getContext()); }

    private void text(Canvas c, Theme t, String s, float x, float y, float size, int color, Typeface face, Paint.Align a) {
        p.setTextAlign(a);
        p.setTypeface(face);
        p.setTextSize(size);
        p.setColor(color);
        if (t.glow) p.setShadowLayer(size * 0.12f, 0, 0, t.accent); else p.setShadowLayer(0, 0, 0, 0);
        c.drawText(s, x, y, p);
    }

    private String hhmm(Calendar now) {
        int hr = now.get(is24h() ? Calendar.HOUR_OF_DAY : Calendar.HOUR);
        if (!is24h() && hr == 0) hr = 12;
        return String.format(Locale.getDefault(), is24h() ? "%02d:%02d" : "%d:%02d", hr, now.get(Calendar.MINUTE));
    }

    private void drawDigital(Canvas c, Theme t, Calendar now, float right, int h) {
        float cx = right / 2f;
        String time = hhmm(now);
        float size = Math.min(h * 0.34f, right * 0.36f);
        p.setTypeface(t.face);
        p.setTextSize(size);
        float tw = p.measureText(time);
        float baseY = h * 0.52f;
        text(c, t, time, cx - size * 0.12f, baseY, size, t.text, t.face, Paint.Align.CENTER);
        // seconds (and AM/PM) to the right of the time
        float sx = cx - size * 0.12f + tw / 2f + size * 0.06f;
        text(c, t, String.format(Locale.getDefault(), "%02d", now.get(Calendar.SECOND)), sx, baseY,
                size * 0.28f, t.accent, t.face, Paint.Align.LEFT);
        if (!is24h()) {
            text(c, t, now.get(Calendar.AM_PM) == Calendar.AM ? "AM" : "PM", sx, baseY - size * 0.48f,
                    size * 0.18f, t.dim, t.face, Paint.Align.LEFT);
        }
        text(c, t, fmt("EEEE", now), cx, baseY + h * 0.13f,
                h * 0.065f, t.accent, t.face, Paint.Align.CENTER);
        text(c, t, fmt("d MMMM yyyy", now), cx, baseY + h * 0.215f,
                h * 0.055f, t.text, t.face, Paint.Align.CENTER);
    }

    private void drawAnalog(Canvas c, Theme t, Calendar now, float right, int h) {
        float cx = right / 2f, cy = h * 0.40f, r = Math.min(right, h) * 0.31f;
        dial(c, t, now, cx, cy, r, true);
        text(c, t, fmt("EEEE, d MMMM", now), cx, cy + r + h * 0.10f,
                h * 0.055f, t.text, t.face, Paint.Align.CENTER);
        text(c, t, hhmm(now), cx, cy + r + h * 0.18f, h * 0.045f, t.accent, t.face, Paint.Align.CENTER);
    }

    private void dial(Canvas c, Theme t, Calendar now, float cx, float cy, float r, boolean minuteTicks) {
        p.setShadowLayer(0, 0, 0, 0);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(r * 0.025f);
        p.setColor(t.dim);
        c.drawCircle(cx, cy, r, p);
        for (int i = 0; i < 60; i++) {                       // tick marks
            boolean hour = i % 5 == 0;
            if (!hour && !minuteTicks) continue;
            double a = Math.PI * 2 * i / 60;
            float in = r * (hour ? 0.84f : 0.92f);
            p.setStrokeWidth(r * (hour ? 0.03f : 0.012f));
            p.setColor(hour ? t.text : t.dim);
            c.drawLine(cx + (float) Math.sin(a) * in, cy - (float) Math.cos(a) * in,
                    cx + (float) Math.sin(a) * r * 0.97f, cy - (float) Math.cos(a) * r * 0.97f, p);
        }
        float sec = now.get(Calendar.SECOND), min = now.get(Calendar.MINUTE) + sec / 60f;
        float hr = now.get(Calendar.HOUR) + min / 60f;
        p.setStrokeCap(Paint.Cap.ROUND);
        hand(c, cx, cy, hr / 12f, r * 0.52f, r * 0.06f, t.text);
        hand(c, cx, cy, min / 60f, r * 0.78f, r * 0.04f, t.text);
        hand(c, cx, cy, sec / 60f, r * 0.86f, r * 0.015f, t.accent);
        p.setStyle(Paint.Style.FILL);
        p.setColor(t.accent);
        c.drawCircle(cx, cy, r * 0.05f, p);
        p.setStrokeCap(Paint.Cap.BUTT);
    }

    private void hand(Canvas c, float cx, float cy, float turn, float len, float width, int color) {
        double a = Math.PI * 2 * turn;
        p.setStrokeWidth(width);
        p.setColor(color);
        c.drawLine(cx - (float) Math.sin(a) * len * 0.12f, cy + (float) Math.cos(a) * len * 0.12f,
                cx + (float) Math.sin(a) * len, cy - (float) Math.cos(a) * len, p);
    }

    private void drawBigDate(Canvas c, Theme t, Calendar now, float right, int h) {
        float cx = right / 2f;
        text(c, t, fmt("EEEE", now).toUpperCase(Locale.getDefault()),
                cx, h * 0.20f, h * 0.06f, t.accent, t.face, Paint.Align.CENTER);
        text(c, t, String.valueOf(now.get(Calendar.DAY_OF_MONTH)), cx, h * 0.58f, h * 0.40f, t.text, t.face, Paint.Align.CENTER);
        text(c, t, fmt("MMMM yyyy", now), cx, h * 0.70f,
                h * 0.06f, t.text, t.face, Paint.Align.CENTER);
        text(c, t, hhmm(now) + String.format(Locale.getDefault(), ":%02d", now.get(Calendar.SECOND)),
                cx, h * 0.83f, h * 0.075f, t.accent, t.face, Paint.Align.CENTER);
    }

    private String fmt(String pattern, Calendar cal) {
        SimpleDateFormat f = new SimpleDateFormat(pattern, Locale.getDefault());
        f.setTimeZone(cal.getTimeZone());
        return f.format(cal.getTime());
    }

    private String ampm(Calendar cal) { return cal.get(Calendar.AM_PM) == Calendar.AM ? "AM" : "PM"; }

    private int cardColor(Theme t) { return (t.text & 0x00FFFFFF) | 0x1C000000; }

    /** Draws s centered on (cx, cy) vertically as well as horizontally. */
    private void centered(Canvas c, Theme t, String s, float cx, float cy, float size, int color, Typeface face) {
        p.setTypeface(face);
        p.setTextSize(size);
        Paint.FontMetrics fm = p.getFontMetrics();
        text(c, t, s, cx, cy - (fm.ascent + fm.descent) / 2f, size, color, face, Paint.Align.CENTER);
    }

    private void drawFlip(Canvas c, Theme t, Calendar now, float right, int h) {
        int hr = now.get(is24h() ? Calendar.HOUR_OF_DAY : Calendar.HOUR);
        if (!is24h() && hr == 0) hr = 12;
        String[] parts = {String.format(Locale.getDefault(), "%02d", hr),
                String.format(Locale.getDefault(), "%02d", now.get(Calendar.MINUTE))};
        float cardH = h * 0.44f, cardW = Math.min(right * 0.40f, cardH * 0.92f), gap = right * 0.04f;
        float top = h * 0.14f, cx = right / 2f;
        for (int i = 0; i < 2; i++) {
            float x0 = cx - gap / 2f - cardW + i * (cardW + gap);
            p.setShadowLayer(0, 0, 0, 0);
            p.setStyle(Paint.Style.FILL);
            p.setColor(cardColor(t));
            rect.set(x0, top, x0 + cardW, top + cardH);
            c.drawRoundRect(rect, cardW * 0.08f, cardW * 0.08f, p);
            centered(c, t, parts[i], x0 + cardW / 2f, top + cardH / 2f, cardH * 0.70f, t.text, t.face);
            p.setShadowLayer(0, 0, 0, 0);
            p.setColor(t.bgBottom);
            p.setStrokeWidth(Math.max(2f, h * 0.006f));
            c.drawLine(x0, top + cardH / 2f, x0 + cardW, top + cardH / 2f, p);
        }
        if (!is24h()) text(c, t, ampm(now), cx - gap / 2f - cardW + cardW * 0.07f, top + cardH * 0.15f,
                h * 0.035f, t.accent, t.face, Paint.Align.LEFT);
        text(c, t, fmt("EEEE, d MMMM", now), cx, top + cardH + h * 0.11f, h * 0.055f, t.text, t.face, Paint.Align.CENTER);
        text(c, t, String.format(Locale.getDefault(), "%02d", now.get(Calendar.SECOND)), cx, top + cardH + h * 0.19f,
                h * 0.05f, t.accent, t.face, Paint.Align.CENTER);
    }

    private void drawStacked(Canvas c, Theme t, Calendar now, float right, int h) {
        int hr = now.get(is24h() ? Calendar.HOUR_OF_DAY : Calendar.HOUR);
        if (!is24h() && hr == 0) hr = 12;
        float size = h * 0.40f, x = right * 0.38f;
        centered(c, t, String.format(Locale.getDefault(), "%02d", hr), x, h * 0.30f, size, t.text, t.face);
        centered(c, t, String.format(Locale.getDefault(), "%02d", now.get(Calendar.MINUTE)), x, h * 0.66f, size, t.accent, t.face);
        Typeface light = Typeface.create("sans-serif-light", Typeface.NORMAL);
        float dx = right * 0.80f;
        text(c, t, fmt("EEE", now).toUpperCase(Locale.getDefault()), dx, h * 0.30f, h * 0.06f, t.dim, light, Paint.Align.CENTER);
        text(c, t, String.valueOf(now.get(Calendar.DAY_OF_MONTH)), dx, h * 0.47f, h * 0.15f, t.text, t.face, Paint.Align.CENTER);
        text(c, t, fmt("MMM", now).toUpperCase(Locale.getDefault()), dx, h * 0.56f, h * 0.06f, t.dim, light, Paint.Align.CENTER);
        String sec = String.format(Locale.getDefault(), ":%02d", now.get(Calendar.SECOND)) + (is24h() ? "" : " " + ampm(now));
        text(c, t, sec, dx, h * 0.70f, h * 0.05f, t.accent, light, Paint.Align.CENTER);
    }

    private void drawMinimal(Canvas c, Theme t, Calendar now, int w, int h) {
        float cx = w / 2f;
        float size = Math.min(h * 0.46f, w * 0.30f);
        centered(c, t, hhmm(now), cx, h * 0.42f, size, t.text, t.face);
        p.setShadowLayer(0, 0, 0, 0);
        p.setColor(t.accent);
        p.setStrokeWidth(Math.max(2f, h * 0.004f));
        c.drawLine(cx - w * 0.06f, h * 0.66f, cx + w * 0.06f, h * 0.66f, p);
        String d = fmt("EEEE  ·  d MMMM yyyy", now) + (is24h() ? "" : "  ·  " + ampm(now));
        text(c, t, d, cx, h * 0.76f, h * 0.05f, t.dim, t.face, Paint.Align.CENTER);
    }

    private static final class Zone {
        final String name; final Calendar cal; final String day, diff;
        Zone(String name, Calendar cal, String day, String diff) { this.name = name; this.cal = cal; this.day = day; this.diff = diff; }
    }

    /** The world clocks, each with "Today/Tomorrow/Yesterday" and the difference to the main clock. */
    private List<Zone> zones(Calendar main) {
        List<Zone> out = new ArrayList<>();
        long ms = main.getTimeInMillis();
        int mainOff = main.getTimeZone().getOffset(ms);
        int mainDay = main.get(Calendar.YEAR) * 400 + main.get(Calendar.DAY_OF_YEAR);
        for (String id : world) {
            TimeZone tz = TimeZone.getTimeZone(id);
            Calendar cal = Calendar.getInstance(tz);
            cal.setTimeInMillis(ms);
            int day = cal.get(Calendar.YEAR) * 400 + cal.get(Calendar.DAY_OF_YEAR);
            String dayS = day == mainDay ? "Today" : day > mainDay ? "Tomorrow" : "Yesterday";
            int mins = (tz.getOffset(ms) - mainOff) / 60000;
            String diff;
            if (mins == 0) diff = "same time";
            else {
                int a = Math.abs(mins);
                diff = (mins > 0 ? "+" : "−") + (a / 60) + (a % 60 != 0 ? String.format(Locale.US, ":%02d", a % 60) : "") + " h";
            }
            out.add(new Zone(zoneName(id), cal, dayS, diff));
        }
        return out;
    }

    private String hhmmA(Calendar cal) { return hhmm(cal) + (is24h() ? "" : " " + ampm(cal)); }

    /** A row of small world clocks along the bottom of the other layouts. */
    private void drawStrip(Canvas c, Theme t, Calendar now, int w, int top, int h) {
        List<Zone> zs = zones(now);
        float cw = (float) w / zs.size();
        p.setShadowLayer(0, 0, 0, 0);
        p.setColor(cardColor(t));
        p.setStrokeWidth(Math.max(1.5f, h * 0.0025f));
        c.drawLine(w * 0.05f, top, w * 0.95f, top, p);
        Typeface light = Typeface.create("sans-serif-light", Typeface.NORMAL);
        for (int i = 0; i < zs.size(); i++) {
            Zone z = zs.get(i);
            float cx = cw * (i + 0.5f);
            text(c, t, z.name.toUpperCase(Locale.getDefault()), cx, top + h * 0.045f, h * 0.026f, t.dim, light, Paint.Align.CENTER);
            text(c, t, hhmmA(z.cal), cx, top + h * 0.095f, h * 0.045f, t.text, t.face, Paint.Align.CENTER);
            text(c, t, z.day.equals("Today") ? z.diff : z.day + ", " + z.diff, cx, top + h * 0.13f, h * 0.024f,
                    t.accent, light, Paint.Align.CENTER);
        }
    }

    private void hint(Canvas c, Theme t, float cx, float cy, int h) {
        text(c, t, "Hold the screen  →  Time zones", cx, cy, h * 0.04f, t.dim, t.face, Paint.Align.CENTER);
        text(c, t, "to add world clocks", cx, cy + h * 0.055f, h * 0.04f, t.dim, t.face, Paint.Align.CENTER);
    }

    /** Main time on the left, a card for each world clock on the right. */
    private void drawWorld(Canvas c, Theme t, Calendar now, int w, int h) {
        float left = w * 0.42f;
        drawDigital(c, t, now, left, h);
        text(c, t, zoneName(mainTz().getID()).toUpperCase(Locale.getDefault()), left / 2f, h * 0.20f, h * 0.035f,
                t.dim, t.face, Paint.Align.CENTER);
        List<Zone> zs = zones(now);
        float x0 = left + w * 0.02f, x1 = w - w * 0.03f, y0 = h * 0.12f, y1 = h * 0.88f;
        if (zs.isEmpty()) { hint(c, t, (x0 + x1) / 2f, h * 0.48f, h); return; }
        int cols = zs.size() <= 3 ? 1 : 2, rows = (zs.size() + cols - 1) / cols;
        float gap = h * 0.025f, cw = (x1 - x0 - gap * (cols - 1)) / cols, rh = Math.min(h * 0.24f, (y1 - y0 - gap * (rows - 1)) / rows);
        float yStart = (y0 + y1) / 2f - (rh * rows + gap * (rows - 1)) / 2f;
        Typeface light = Typeface.create("sans-serif-light", Typeface.NORMAL);
        for (int i = 0; i < zs.size(); i++) {
            Zone z = zs.get(i);
            float cx0 = x0 + (i % cols) * (cw + gap), cy0 = yStart + (i / cols) * (rh + gap);
            p.setShadowLayer(0, 0, 0, 0);
            p.setStyle(Paint.Style.FILL);
            p.setColor(cardColor(t));
            rect.set(cx0, cy0, cx0 + cw, cy0 + rh);
            c.drawRoundRect(rect, rh * 0.12f, rh * 0.12f, p);
            float pad = cw * 0.06f;
            text(c, t, z.name, cx0 + pad, cy0 + rh * 0.27f, rh * 0.16f, t.text, light, Paint.Align.LEFT);
            text(c, t, z.diff, cx0 + cw - pad, cy0 + rh * 0.27f, rh * 0.13f, t.dim, light, Paint.Align.RIGHT);
            text(c, t, hhmmA(z.cal), cx0 + pad, cy0 + rh * 0.66f, rh * 0.32f, t.accent, t.face, Paint.Align.LEFT);
            text(c, t, z.day + ", " + fmt("EEE d MMM", z.cal), cx0 + pad, cy0 + rh * 0.88f, rh * 0.12f, t.dim, light, Paint.Align.LEFT);
        }
    }

    /** A row (or two) of analog dials: the main clock first, then the world clocks. */
    private void drawWorldAnalog(Canvas c, Theme t, Calendar now, int w, int h) {
        List<Zone> zs = zones(now);
        List<Zone> all = new ArrayList<>();
        all.add(new Zone(zoneName(mainTz().getID()), now, "", ""));
        all.addAll(zs);
        int n = all.size(), cols = n <= 4 ? n : (n + 1) / 2, rows = (n + cols - 1) / cols;
        float top = h * 0.08f, bottom = h * 0.92f, cellW = (float) w / cols, cellH = (bottom - top) / rows;
        float r = Math.min(cellW * 0.36f, cellH * 0.30f);
        Typeface light = Typeface.create("sans-serif-light", Typeface.NORMAL);
        for (int i = 0; i < n; i++) {
            Zone z = all.get(i);
            float cx = cellW * (i % cols + 0.5f), cy = top + cellH * (i / cols) + cellH * 0.42f;
            dial(c, t, z.cal, cx, cy, r, n <= 2);
            float ty = cy + r + cellH * 0.12f;
            text(c, t, z.name, cx, ty, Math.min(h * 0.05f, cellH * 0.09f), i == 0 ? t.accent : t.text, light, Paint.Align.CENTER);
            String sub = i == 0 ? fmt("EEE, d MMM", now) + "  ·  " + hhmmA(now) : hhmmA(z.cal) + "  ·  " + z.day + ", " + z.diff;
            text(c, t, sub, cx, ty + cellH * 0.08f, Math.min(h * 0.035f, cellH * 0.06f), t.dim, light, Paint.Align.CENTER);
        }
        if (zs.isEmpty()) text(c, t, "Hold the screen  →  Time zones  to add world clocks", w / 2f, h * 0.05f,
                h * 0.03f, t.dim, light, Paint.Align.CENTER);
    }

    private void drawCalendar(Canvas c, Theme t, Calendar now, float left, int w, int h) {
        float pad = w * 0.03f;
        float x0 = left + pad * 0.5f, x1 = w - pad, cw = (x1 - x0) / 7f;
        float y = h * 0.22f;
        text(c, t, fmt("MMMM yyyy", now), (x0 + x1) / 2f, y,
                h * 0.05f, t.text, t.face, Paint.Align.CENTER);

        Calendar cal = (Calendar) now.clone();
        int first = cal.getFirstDayOfWeek();
        String[] names = new DateFormatSymbols(Locale.getDefault()).getShortWeekdays();
        float rowH = h * 0.075f;
        y += rowH;
        for (int i = 0; i < 7; i++) {
            int dow = (first - 1 + i) % 7 + 1;
            String n = names[dow];
            n = n.length() > 2 ? n.substring(0, 2) : n;
            text(c, t, n, x0 + cw * (i + 0.5f), y, h * 0.032f,
                    dow == Calendar.SUNDAY ? t.accent : t.dim, t.face, Paint.Align.CENTER);
        }
        cal.set(Calendar.DAY_OF_MONTH, 1);
        int offset = (cal.get(Calendar.DAY_OF_WEEK) - first + 7) % 7;
        int days = cal.getActualMaximum(Calendar.DAY_OF_MONTH);
        int today = now.get(Calendar.DAY_OF_MONTH);
        float size = h * 0.036f;
        for (int day = 1; day <= days; day++) {
            int idx = offset + day - 1;
            float cx = x0 + cw * (idx % 7 + 0.5f), cy = y + rowH * (idx / 7 + 1);
            int dow = (first - 1 + idx % 7) % 7 + 1;
            int color = t.text;
            if (day == today) {
                p.setShadowLayer(0, 0, 0, 0);
                p.setStyle(Paint.Style.FILL);
                p.setColor(t.accent);
                c.drawCircle(cx, cy - size * 0.35f, size * 0.95f, p);
                color = Color.luminance(t.accent) > 0.5f ? Color.BLACK : Color.WHITE;
            } else if (dow == Calendar.SUNDAY) {
                color = t.accent;
            }
            text(c, t, String.valueOf(day), cx, cy, size, color, t.face, Paint.Align.CENTER);
        }
    }

    private void drawBattery(Canvas c, Theme t, int w, int h) {
        if (battery < 0) return;
        float bw = h * 0.05f, bh = h * 0.025f, x = w - h * 0.04f - bw, y = h * 0.04f;
        p.setShadowLayer(0, 0, 0, 0);
        p.setStyle(Paint.Style.STROKE);
        p.setStrokeWidth(Math.max(1.5f, h * 0.0025f));
        p.setColor(t.dim);
        rect.set(x, y, x + bw, y + bh);
        c.drawRoundRect(rect, bh * 0.2f, bh * 0.2f, p);
        p.setStyle(Paint.Style.FILL);
        c.drawRect(x + bw, y + bh * 0.3f, x + bw + bh * 0.15f, y + bh * 0.7f, p);
        p.setColor(battery <= 15 && !charging ? 0xFFE53935 : t.accent);
        float inset = bh * 0.18f;
        c.drawRect(x + inset, y + inset, x + inset + (bw - 2 * inset) * battery / 100f, y + bh - inset, p);
        text(c, t, (charging ? "⚡ " : "") + battery + "%", x - h * 0.012f, y + bh * 0.85f, h * 0.03f,
                t.dim, Typeface.DEFAULT, Paint.Align.RIGHT);
    }
}
