#!/bin/bash
# Builds the Ubuntu release:
#   dist/tablet-monitor_VERSION_all.deb   install with:  sudo apt install ./tablet-monitor_VERSION_all.deb
#   dist/TabletMonitor-Ubuntu.zip         unzip and run ./install.sh (no root)
set -euo pipefail
cd "$(dirname "$0")"
VERSION=${VERSION:-0.2.0}
APP=com.vairag.TabletMonitor
ICON=../icons/tablet-monitor-512.png
rm -rf dist && mkdir -p dist
R=dist/deb
L=$R/usr/lib/tablet-monitor
mkdir -p $L $R/usr/bin $R/usr/share/applications $R/DEBIAN $R/usr/share/doc/tablet-monitor
cp tabmon.py pwcapture.py tabmon_gui.py $L/
cp ../icons/tablet-monitor.png $L/$APP.png
for s in 48 64 128 256 512; do
  mkdir -p $R/usr/share/icons/hicolor/${s}x${s}/apps
  python3 -c "from PIL import Image; import sys; Image.open(sys.argv[1]).resize((int(sys.argv[3]),)*2, Image.LANCZOS).save(sys.argv[2])" \
    $ICON $R/usr/share/icons/hicolor/${s}x${s}/apps/$APP.png $s
done
cat > $R/usr/bin/tablet-monitor <<'SH'
#!/bin/sh
# Command-line version (the app is "Tablet Monitor" in the app grid):  tablet-monitor [--host IP] [--fps 60]
exec python3 /usr/lib/tablet-monitor/tabmon.py "$@"
SH
chmod 755 $R/usr/bin/tablet-monitor
cat > $R/usr/share/applications/$APP.desktop <<DESK
[Desktop Entry]
Type=Application
Name=Tablet Monitor
Comment=Use your tablet as an extra screen with touch
Exec=python3 /usr/lib/tablet-monitor/tabmon_gui.py
Icon=$APP
Terminal=false
Categories=Utility;
Keywords=tablet;screen;monitor;display;extend;
StartupNotify=true
DESK
cp README.txt $R/usr/share/doc/tablet-monitor/
cat > $R/DEBIAN/control <<CTRL
Package: tablet-monitor
Version: $VERSION
Architecture: all
Maintainer: vairag-dev <noreply@users.noreply.github.com>
Section: utils
Priority: optional
Depends: python3 (>= 3.10), python3-gi, gir1.2-gtk-4.0, gir1.2-adw-1 (>= 1.4), gir1.2-gstreamer-1.0,
 gstreamer1.0-plugins-base, gstreamer1.0-plugins-bad, libpipewire-0.3-0t64 | libpipewire-0.3-0,
 adb | android-tools-adb
Recommends: gstreamer1.0-plugins-extra, gstreamer1.0-plugins-ugly, gstreamer1.0-pipewire
Description: Use an Android tablet as an extra screen with touch
 Creates a virtual monitor in GNOME (Wayland) and streams it to the
 Tablet Monitor app on the tablet over the USB cable or Wi-Fi, with
 hardware video encoding. Touch on the tablet controls the mouse.
CTRL
find $R -type d -exec chmod 755 {} +
find $R/usr/lib $R/usr/share -type f -exec chmod 644 {} +
chmod 755 $L/tabmon_gui.py $L/tabmon.py
dpkg-deb --root-owner-group --build $R dist/tablet-monitor_${VERSION}_all.deb >/dev/null
rm -rf $R

Z=dist/TabletMonitor-Ubuntu
mkdir -p $Z
cp tabmon.py pwcapture.py tabmon_gui.py install.sh README.txt $Z/
cp ../icons/tablet-monitor.png $Z/$APP.png
(cd dist && zip -q -r TabletMonitor-Ubuntu.zip TabletMonitor-Ubuntu)
ls -la dist/*.deb dist/*.zip
