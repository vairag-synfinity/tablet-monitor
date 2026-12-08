#!/bin/bash
# Builds "Tablet Monitor.app" (and with "dmg": TabletMonitor-Mac.dmg) on a Mac.
# Needs Xcode Command Line Tools:  xcode-select --install
#   ./build.sh          -> build/Tablet Monitor.app
#   ./build.sh dmg      -> also build/TabletMonitor-Mac.dmg
set -euo pipefail
cd "$(dirname "$0")"
VERSION=${VERSION:-0.2.0}
B=build
APP="$B/Tablet Monitor.app"
rm -rf "$APP" && mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" "$B/obj"

# Universal binaries (Apple silicon + Intel), macOS 13+
for arch in arm64 x86_64; do
  swiftc -O -target $arch-apple-macos13 -import-objc-header CGVirtualDisplay.h TabMon.swift -o "$B/obj/tabmon-$arch"
  swiftc -O -target $arch-apple-macos13 TabletMonitorApp.swift -o "$B/obj/app-$arch"
done
lipo -create "$B/obj/tabmon-arm64" "$B/obj/tabmon-x86_64" -output "$APP/Contents/MacOS/tabmon"
lipo -create "$B/obj/app-arm64" "$B/obj/app-x86_64" -output "$APP/Contents/MacOS/TabletMonitor"

# adb for the USB cable (Google platform-tools)
if [ ! -x platform-tools/adb ]; then
  curl -fsSL -o "$B/pt.zip" https://dl.google.com/android/repository/platform-tools-latest-darwin.zip
  unzip -q -o "$B/pt.zip" -d .
fi
mkdir -p "$APP/Contents/MacOS/platform-tools"
cp platform-tools/adb "$APP/Contents/MacOS/platform-tools/"
[ -f platform-tools/NOTICE.txt ] && cp platform-tools/NOTICE.txt "$APP/Contents/Resources/adb-NOTICE.txt"

cp AppIcon.icns "$APP/Contents/Resources/"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Tablet Monitor</string>
  <key>CFBundleDisplayName</key><string>Tablet Monitor</string>
  <key>CFBundleIdentifier</key><string>com.vairag.TabletMonitor</string>
  <key>CFBundleExecutable</key><string>TabletMonitor</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.utilities</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSHumanReadableCopyright</key><string>Tablet Monitor</string>
</dict></plist>
PLIST
# ad-hoc signature so macOS remembers the Screen Recording / Accessibility permissions
codesign --force --sign - "$APP/Contents/MacOS/platform-tools/adb" "$APP/Contents/MacOS/tabmon"
codesign --force --sign - "$APP"
echo "Built $APP"

if [ "${1:-}" = "dmg" ]; then
  rm -rf "$B/dmg" "$B/TabletMonitor-Mac.dmg" && mkdir -p "$B/dmg"
  cp -R "$APP" "$B/dmg/"
  ln -s /Applications "$B/dmg/Applications"
  cp README.txt "$B/dmg/Read me.txt"
  hdiutil create -volname "Tablet Monitor" -srcfolder "$B/dmg" -ov -format UDZO "$B/TabletMonitor-Mac.dmg"
  echo "Built $B/TabletMonitor-Mac.dmg"
fi
