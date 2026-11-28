#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

output="$PWD/mihomo-node-picker"
CGO_ENABLED=0 go build -o "$output" .
# 菜单栏使用系统 AppKit，产物与 Go 控制台程序一同部署。
app_bundle="$PWD/节点优选.app"
mkdir -p "$app_bundle/Contents/MacOS" "$app_bundle/Contents/Resources"
xcrun swiftc -O ./macos/MenuBar.swift -o "$app_bundle/Contents/MacOS/PickerMenu" -framework AppKit
install -m 644 ./macos/Info.plist "$app_bundle/Contents/Info.plist"
install -m 644 ./macos/StatusIcon.png "$app_bundle/Contents/Resources/StatusIcon.png"
codesign --force --sign - "$app_bundle"
printf '构建完成 %s\n' "$output"

if [ "${SKIP_BUILD_SOUND:-0}" != 1 ] && command -v afplay >/dev/null 2>&1; then
    afplay /System/Library/Sounds/Glass.aiff || :
fi
