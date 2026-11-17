#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

output="$PWD/mihomo-node-picker"
CGO_ENABLED=0 go build -o "$output" .
printf '构建完成 %s\n' "$output"
