package com.vairag.tabletmonitor;

import android.content.Context;
import android.content.SharedPreferences;

import java.security.SecureRandom;
import java.util.HashSet;
import java.util.Set;

/**
 * Remembers which computers are allowed to use this tablet.
 * A computer pairs once by typing the 6-digit code shown on the tablet; it then
 * receives a random token and uses it for every later connection.
 */
class Pairing {
    private static final String PREFS = "pairing", KEY = "devices";
    private static final SecureRandom RNG = new SecureRandom();
    private final SharedPreferences prefs;

    Pairing(Context c) { prefs = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE); }

    /** @return the device name for a valid token, or null. */
    synchronized String check(String token) {
        if (token == null || token.length() < 32) return null;
        for (String e : prefs.getStringSet(KEY, new HashSet<>())) {
            int bar = e.indexOf('|');
            if (bar > 0 && constantTimeEquals(e.substring(0, bar), token)) return e.substring(bar + 1);
        }
        return null;
    }

    synchronized String add(String name) {
        byte[] b = new byte[24];
        RNG.nextBytes(b);
        StringBuilder t = new StringBuilder();
        for (byte x : b) t.append(String.format("%02x", x));
        Set<String> s = new HashSet<>(prefs.getStringSet(KEY, new HashSet<>()));
        s.add(t + "|" + name.replace('|', ' '));
        prefs.edit().putStringSet(KEY, s).apply();
        return t.toString();
    }

    synchronized int count() { return prefs.getStringSet(KEY, new HashSet<>()).size(); }

    synchronized void forgetAll() { prefs.edit().remove(KEY).apply(); }

    static String newPin() { return String.format("%06d", RNG.nextInt(1_000_000)); }

    private static boolean constantTimeEquals(String a, String b) {
        if (a.length() != b.length()) return false;
        int r = 0;
        for (int i = 0; i < a.length(); i++) r |= a.charAt(i) ^ b.charAt(i);
        return r == 0;
    }
}
