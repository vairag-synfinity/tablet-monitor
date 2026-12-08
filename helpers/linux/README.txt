TABLET MONITOR FOR UBUNTU  (GNOME on Wayland, Ubuntu 24.04 or newer)
Use your Lenovo tablet as an extra screen with touch control.

INSTALL (pick one)
  .deb:  sudo apt install ./tablet-monitor_0.2.0_all.deb
         (or double-click it and click Install)
  zip:   unzip TabletMonitor-Ubuntu.zip, then in that folder: ./install.sh
         (installs for your user only; it tells you if a package is missing)

START
  1. Open the "Tablet Monitor" app on the tablet.
  2. Open "Tablet Monitor" on Ubuntu (Super key, type Tablet) and click Start.
  3. First time only: type the 6-digit code shown on the tablet and click Pair.
  The new screen appears in Settings > Displays; drag it where you want it.
  Click Stop (or close the window) to remove the extra screen.

  USB cable (60 fps) or same Wi-Fi (30 fps). With both, one stays as a backup
  and it switches by itself in about a second.

TOUCH ON THE TABLET
  Tap = click   Drag = drag windows/files   Long-press or two-finger tap = right-click
  Two-finger drag = scroll

COMMAND LINE (optional)
  tablet-monitor [--host 192.168.7.69] [--fps 60 --bitrate 6000] [--no-backup]
  (from the zip: python3 tabmon.py ...)
