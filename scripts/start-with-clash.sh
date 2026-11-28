#!/bin/sh
set -eu

# Clash Verge 会等待本脚本返回；open 拉起菜单栏应用后立即返回。
# 控制接口就绪检查由 Go 进程在后台完成，重复调用沿用已有菜单栏实例。
exec /bin/sh "$HOME/local/mihomo-node-picker/run.sh" -menubar
