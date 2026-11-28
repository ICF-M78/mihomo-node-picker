#!/bin/sh
set -eu

# 固定使用脚本同目录的程序和配置，不受启动时工作目录影响。
app_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
# 菜单栏启动入口可直接供 Clash Verge 的启动脚本调用。
if [ "${1:-}" = "-menubar" ]; then
    if [ "$#" -ne 1 ]; then
        printf '%s\n' '-menubar 使用部署目录的 config.yaml，不接受其他参数' >&2
        exit 1
    fi
    exec /usr/bin/open -g "$app_dir/节点优选.app"
fi
exec "$app_dir/mihomo-node-picker" -config "$app_dir/config.yaml" "$@"
