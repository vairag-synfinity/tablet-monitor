#!/bin/bash
# Builds ./tabmon on the Mac. Needs Xcode Command Line Tools:  xcode-select --install
set -euo pipefail
cd "$(dirname "$0")"
swiftc -O -import-objc-header CGVirtualDisplay.h TabMon.swift -o tabmon
codesign --force --sign - tabmon            # ad-hoc signature so macOS remembers the permissions
echo "Built ./tabmon  - run it with: ./tabmon"
