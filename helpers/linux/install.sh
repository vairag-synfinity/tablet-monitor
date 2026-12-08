#!/bin/bash
# Installs Tablet Monitor for this user: app files, icon, and the entry in the app grid / dock.
#   ./install.sh            install (or update)
#   ./install.sh --remove   uninstall
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
APP=com.vairag.TabletMonitor
DEST="$HOME/.local/share/tablet-monitor"
ICON_DIR="$HOME/.local/share/icons/hicolor"
DESKTOP="$HOME/.local/share/applications/$APP.desktop"

if [ "${1:-}" = "--remove" ]; then
  rm -rf "$DEST" "$DESKTOP" "$ICON_DIR"/*/apps/$APP.png "$HOME/.local/bin/tablet-monitor"
  update-desktop-database -q "$HOME/.local/share/applications" 2>/dev/null || true
  echo "Tablet Monitor removed."
  exit 0
fi

missing=""
python3 -c "import gi; gi.require_version('Gtk','4.0'); gi.require_version('Adw','1')" 2>/dev/null || missing="$missing gir1.2-adw-1 gir1.2-gtk-4.0"
gst-inspect-1.0 h264parse >/dev/null 2>&1 || missing="$missing gstreamer1.0-plugins-bad"
command -v adb >/dev/null || missing="$missing android-tools-adb"
if [ -n "$missing" ]; then
  echo "First install these (one time):"
  echo "  sudo apt install$missing"
  exit 1
fi

ICON="$HERE/$APP.png"; [ -f "$ICON" ] || ICON="$HERE/../icons/tablet-monitor.png"
mkdir -p "$DEST"
cp "$HERE/tabmon.py" "$HERE/pwcapture.py" "$HERE/tabmon_gui.py" "$DEST/"
cp "$ICON" "$DEST/$APP.png"
for s in 48 64 128 256; do
  mkdir -p "$ICON_DIR/${s}x${s}/apps"
  python3 - "$ICON" "$ICON_DIR/${s}x${s}/apps/$APP.png" "$s" <<'PY' 2>/dev/null || cp "$ICON" "$ICON_DIR/${s}x${s}/apps/$APP.png"
import sys
from gi.repository import GdkPixbuf
GdkPixbuf.Pixbuf.new_from_file_at_size(sys.argv[1], int(sys.argv[3]), int(sys.argv[3])).savev(sys.argv[2], "png", [], [])
PY
done
mkdir -p "$(dirname "$DESKTOP")" "$HOME/.local/bin"
cat > "$DESKTOP" <<DESK
[Desktop Entry]
Type=Application
Name=Tablet Monitor
Comment=Use your tablet as an extra screen with touch
Exec=python3 $DEST/tabmon_gui.py
Icon=$APP
Terminal=false
Categories=Utility;
Keywords=tablet;screen;monitor;display;extend;
StartupNotify=true
DESK
# command-line version too:  tablet-monitor [--host IP] [--fps 60]
printf '#!/bin/bash\nexec python3 "%s/tabmon.py" "$@"\n' "$DEST" > "$HOME/.local/bin/tablet-monitor"
chmod +x "$HOME/.local/bin/tablet-monitor"
gtk-update-icon-cache -q -t "$ICON_DIR" 2>/dev/null || true
update-desktop-database -q "$HOME/.local/share/applications" 2>/dev/null || true
echo "Installed. Open \"Tablet Monitor\" from your apps (press the Super key and type Tablet)."
