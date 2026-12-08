package com.vairag.tabletmonitor;

import android.media.MediaCodec;
import android.media.MediaFormat;
import android.util.Log;
import android.view.Surface;

import java.nio.ByteBuffer;

/**
 * Hardware H.264 decoder that renders straight to a Surface.
 * Input is Annex B access units (start-code delimited). The decoder is
 * (re)configured on each keyframe whose size differs from the current one.
 */
class VideoDecoder {
    private static final String TAG = "TabletMonitor";
    private final Surface surface;
    private MediaCodec codec;
    private Thread drainThread;
    private volatile boolean running;
    private int width, height;
    private long pts;
    volatile int framesRendered;
    // Latency measurement: when each frame went into the decoder (indexed by pts slot).
    private final long[] queuedAt = new long[128];
    private volatile long decodeSumUs, decodeMaxUs, decodeCount;
    volatile int inFlight;

    /** Returns "avgMs:maxMs:inFlight" for the last interval and resets the counters. */
    String takeDecodeStats() {
        long n = decodeCount, sum = decodeSumUs, mx = decodeMaxUs;
        decodeCount = 0; decodeSumUs = 0; decodeMaxUs = 0;
        return (n == 0 ? 0 : sum / n / 1000) + ":" + (mx / 1000) + ":" + inFlight;
    }

    VideoDecoder(Surface s) { surface = s; }

    /** @return false if the frame could not be queued and a keyframe is needed. */
    synchronized boolean feed(byte[] data, int off, int len, boolean key, int w, int h) {
        if (codec == null || w != width || h != height) {
            if (!key) return false;          // can only start on a keyframe
            if (!configure(data, off, len, w, h)) return false;
        }
        try {
            int idx = codec.dequeueInputBuffer(200_000);
            if (idx < 0) return false;
            ByteBuffer in = codec.getInputBuffer(idx);
            in.clear();
            if (len > in.capacity()) { codec.queueInputBuffer(idx, 0, 0, 0, 0); return false; }
            in.put(data, off, len);
            pts += 16_666;
            queuedAt[(int) ((pts / 16_666) & 127)] = System.nanoTime();
            inFlight++;
            codec.queueInputBuffer(idx, 0, len, pts, key ? MediaCodec.BUFFER_FLAG_KEY_FRAME : 0);
            return true;
        } catch (Exception e) {
            Log.w(TAG, "feed failed, resetting", e);
            stopCodec();
            return false;
        }
    }

    private boolean configure(byte[] data, int off, int len, int w, int h) {
        stopCodec();
        try {
            byte[][] spsPps = findSpsPps(data, off, len);
            MediaFormat f = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, w, h);
            if (spsPps[0] != null) f.setByteBuffer("csd-0", ByteBuffer.wrap(spsPps[0]));
            if (spsPps[1] != null) f.setByteBuffer("csd-1", ByteBuffer.wrap(spsPps[1]));
            f.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, Math.max(w * h, 1 << 20));
            f.setInteger(MediaFormat.KEY_PRIORITY, 0);           // realtime
            // Ask the decoder to output each frame immediately (vendor keys; ignored if unknown).
            f.setInteger("low-latency", 1);                        // Android 11+ name, some vendors earlier
            f.setInteger("vdec-lowlatency", 1);                    // MediaTek
            f.setInteger("vendor.mtk.vdec.lowlatency", 1);
            codec = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC);
            Log.i(TAG, "decoder " + codec.getName() + " " + w + "x" + h);
            codec.configure(f, surface, null, 0);
            codec.start();
            width = w; height = h;
            running = true;
            final MediaCodec c = codec;
            drainThread = new Thread(() -> drain(c), "drain");
            drainThread.start();
            return true;
        } catch (Exception e) {
            Log.e(TAG, "configure failed", e);
            stopCodec();
            return false;
        }
    }

    private void drain(MediaCodec c) {
        MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
        while (running) {
            try {
                int idx = c.dequeueOutputBuffer(info, 20_000);
                if (idx >= 0) {
                    long t = queuedAt[(int) ((info.presentationTimeUs / 16_666) & 127)];
                    c.releaseOutputBuffer(idx, true);   // render immediately, no vsync wait
                    framesRendered++;
                    inFlight = Math.max(0, inFlight - 1);
                    if (t != 0) {
                        long us = (System.nanoTime() - t) / 1000;
                        decodeSumUs += us; decodeCount++;
                        if (us > decodeMaxUs) decodeMaxUs = us;
                    }
                }
            } catch (Exception e) {
                break;
            }
        }
    }

    private void stopCodec() {
        running = false;
        if (drainThread != null) {
            try { drainThread.join(300); } catch (InterruptedException ignored) { }
            drainThread = null;
        }
        if (codec != null) {
            try { codec.stop(); } catch (Exception ignored) { }
            try { codec.release(); } catch (Exception ignored) { }
            codec = null;
        }
        width = height = 0;
    }

    synchronized void release() { stopCodec(); }

    /** Extracts SPS (type 7) and PPS (type 8) NAL units, start codes included. */
    static byte[][] findSpsPps(byte[] d, int off, int len) {
        byte[][] r = new byte[2][];
        int end = off + len;
        int i = nextStart(d, off, end);
        while (i >= 0 && i < end) {
            int sc = (d[i + 2] == 1) ? 3 : 4;
            int nalStart = i + sc;
            int next = nextStart(d, nalStart, end);
            int nalEnd = next < 0 ? end : next;
            if (nalStart < end) {
                int type = d[nalStart] & 0x1f;
                if (type == 7 || type == 8) {
                    byte[] nal = new byte[4 + (nalEnd - nalStart)];
                    nal[3] = 1;
                    System.arraycopy(d, nalStart, nal, 4, nalEnd - nalStart);
                    r[type == 7 ? 0 : 1] = nal;
                }
            }
            i = next;
        }
        return r;
    }

    private static int nextStart(byte[] d, int from, int end) {
        for (int i = from; i + 3 <= end; i++) {
            if (d[i] == 0 && d[i + 1] == 0) {
                if (d[i + 2] == 1) return i;
                if (i + 4 <= end && d[i + 2] == 0 && d[i + 3] == 1) return i;
            }
        }
        return -1;
    }
}
