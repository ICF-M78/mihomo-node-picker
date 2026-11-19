#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

output="$PWD/mihomo-node-picker"
CGO_ENABLED=0 go build -o "$output" .
printf '构建完成 %s\n' "$output"

if [ "${SKIP_BUILD_SOUND:-0}" != 1 ] && command -v afplay >/dev/null 2>&1; then
    afplay /System/Library/Sounds/Glass.aiff || :
fi
