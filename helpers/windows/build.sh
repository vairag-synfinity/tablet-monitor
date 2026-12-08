#!/bin/bash
# Builds the Windows release on Linux (or anywhere Go runs):
#   dist/TabletMonitor-Setup.exe     installer (Start menu + desktop shortcut, uninstall in Settings > Apps)
#   dist/TabletMonitor-Windows.zip   portable version (unzip and run TabletMonitor.exe)
# Needs: Go, go-winres (go install github.com/tc-hib/go-winres@latest), zip, and in vendor/:
#   ffmpeg-win64.zip (gyan/BtbN ffmpeg build), platform-tools-win.zip (Google)
set -euo pipefail
cd "$(dirname "$0")"
export PATH=$PATH:$HOME/go-sdk/go/bin:$HOME/go/bin
VERSION=${VERSION:-0.2.0}
V4=$VERSION.0
STAGE=dist/TabletMonitor-Windows
rm -rf "$STAGE" dist/*.zip dist/*.exe && mkdir -p "$STAGE/licenses" build

cp ../icons/tablet-monitor.ico gui/app.ico
res() { (cd "$1" && go-winres simply --arch amd64 --icon "$2" --manifest "$3" --product-name "Tablet Monitor" \
  --file-description "$4" --file-version $V4 --product-version $V4 --original-filename "$5" --out rsrc); }
res . ../icons/tablet-monitor.ico cli "Tablet Monitor engine" tabmon.exe
res gui app.ico gui "Tablet Monitor" TabletMonitor.exe
res setup ../../icons/tablet-monitor.ico gui "Tablet Monitor Setup" TabletMonitor-Setup.exe

GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$STAGE/tabmon.exe" .
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o "$STAGE/TabletMonitor.exe" ./gui

unzip -q -j -o vendor/ffmpeg-win64.zip '*/bin/ffmpeg.exe' -d "$STAGE"
unzip -q -j -o vendor/ffmpeg-win64.zip '*/LICENSE.txt' -d build && mv build/LICENSE.txt "$STAGE/licenses/ffmpeg-LICENSE.txt"
unzip -q -j -o vendor/platform-tools-win.zip platform-tools/adb.exe platform-tools/AdbWinApi.dll platform-tools/AdbWinUsbApi.dll -d "$STAGE"
unzip -q -j -o vendor/platform-tools-win.zip platform-tools/NOTICE.txt -d build && mv build/NOTICE.txt "$STAGE/licenses/android-platform-tools-NOTICE.txt"
cp vdd/LICENSE.txt "$STAGE/licenses/VirtualDisplayDriver-LICENSE.txt"
sed 's/$/\r/' README.txt > "$STAGE/README.txt"

(cd dist && zip -q -r -9 TabletMonitor-Windows.zip TabletMonitor-Windows)
rm -f setup/payload.zip && (cd "$STAGE" && zip -q -r -9 ../../setup/payload.zip .)
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o dist/TabletMonitor-Setup.exe ./setup
rm -f setup/payload.zip
ls -la dist/*.exe dist/*.zip
