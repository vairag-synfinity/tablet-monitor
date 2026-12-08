TABLET MONITOR FOR MAC  (macOS 13 Ventura or newer)
Use your Lenovo tablet as an extra screen with touch control. No driver needed:
macOS creates the extra screen itself.

ONE-TIME SETUP
1. Open Terminal in this folder and install Apple's build tools (if not already):
       xcode-select --install
2. Build the app:
       ./build.sh
3. Open the "Tablet Monitor" app on the tablet, then run:
       ./tabmon
   - The tablet shows a 6-digit code. Type it in Terminal and press Enter.
   - macOS asks for two permissions for Terminal - allow both, then run ./tabmon again:
       System Settings > Privacy & Security > Screen Recording   (to show the screen)
       System Settings > Privacy & Security > Accessibility      (so touch moves the mouse)
4. Arrange the new "Tablet" screen in System Settings > Displays.

EVERY DAY
  ./tabmon   - uses the USB cable if plugged in, otherwise finds the tablet on Wi-Fi.
  Cable AND Wi-Fi: while one is in use, the other is kept connected as a backup.
  Unplug the cable and the picture continues over Wi-Fi within about a second;
  plug it back in and it moves back to the cable by itself. The extra screen stays.
  Press Ctrl+C to stop (the extra screen disappears).

TOUCH ON THE TABLET
  Tap = click   Drag = drag windows/files   Long-press or two-finger tap = right-click
  Two-finger drag = scroll

OPTIONS
  ./tabmon --host 192.168.7.69      connect to this tablet address
  ./tabmon --fps 60 --bitrate 6000  smoother motion
  ./tabmon --no-backup              don't keep the backup (cable/Wi-Fi) link

USB CABLE
  Uses platform-tools/adb (Google). Tablet needs USB debugging ON; tap "Allow"
  the first time. Without the cable it works over Wi-Fi.
