#!/bin/sh
set -eu

# 固定使用脚本同目录的程序和配置，不受启动时工作目录影响。
app_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
exec "$app_dir/mihomo-node-picker" -config "$app_dir/config.yaml" "$@"
