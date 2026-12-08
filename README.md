# Tablet Monitor (private)

Use the Lenovo TB-7504X tablet (Android 7) as an extra screen with touch control.

| Part | Folder | Status |
|---|---|---|
| Tablet app (receiver: HW H.264 decode, touch, pairing, beacon) | `src/`, `assets/`, `AndroidManifest.xml`, `build.sh` | tested |
| Ubuntu / GNOME helper (virtual monitor, VA-API, tablet-drawn cursor, cable+Wi-Fi failover) | `helpers/linux/` | tested |
| Windows helper (Go; auto-installs Virtual Display Driver, ffmpeg capture, SendInput) | `helpers/windows/` | built, not yet tested on Windows |
| Mac helper (Swift; CGVirtualDisplay, ScreenCaptureKit, VideoToolbox) | `helpers/mac/` | not yet built on a Mac |

## Build

- **Tablet app:** `./build.sh` (Android SDK build-tools, JDK). Needs `signing.p12` and `assets/server.p12`
  (not in git). If they are missing, `build.sh` creates new ones: then the tablet certificate changes and
  `TABLET_CERT_SHA256` in all three helpers must be updated, and the app must be uninstalled first.
- **Ubuntu:** `python3 helpers/linux/tabmon.py` (needs `gstreamer1.0-plugins-bad`, adb for USB).
- **Windows:** `cd helpers/windows && GOOS=windows GOARCH=amd64 go build -o build/tabmon.exe .`
  Package with ffmpeg.exe + platform-tools (adb) next to it.
- **Mac:** `cd helpers/mac && bash build.sh` (Xcode Command Line Tools).

## Protocol (WSS on :8443)

- Video: binary `[flags:1][w:2][h:2][Annex B]` (flags bit 0 = keyframe). Cursor shape: flags bit 1, `[w:2][h:2][hotX:2][hotY:2][RGBA]`.
- Tablet → computer: `m:x:y` (0..65535), `d:b`, `u:b`, `s:dx:dy`, `key`, `pong`, `fps:n:avg:max:inflight`.
- Computer → tablet: `hello:name:token[:standby]`, `activate`, `ping`, `cur:local:W:H`, `c:x:y` / `c:-`.
- UDP beacon `TABMON1 8443 <model>` on port 8444.
