TABLET MONITOR FOR UBUNTU (GNOME on Wayland, Ubuntu 24.04 or newer)
Use your Lenovo tablet as an extra screen with touch control.

ONE-TIME SETUP
  sudo apt install gstreamer1.0-plugins-bad android-tools-adb python3-gi

START
  1. Open the "Tablet Monitor" app on the tablet.
  2. In this folder run:   python3 tabmon.py
  3. First time only: type the 6-digit code shown on the tablet, press Enter.
  The new screen appears in Settings > Displays; drag it where you want it.
  Ctrl+C stops it (the extra screen is removed).

  USB cable (60 fps) or same Wi-Fi (30 fps). With both, one stays as a backup
  and it switches by itself in about a second.

OPTIONS
  --host 192.168.7.69    tablet Wi-Fi address (normally found automatically)
  --fps 60 --bitrate 6000
  --no-backup            no standby link on the other path
  --embedded-cursor      cursor drawn into the video (old way)
  --stats                show latency numbers
