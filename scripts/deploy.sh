#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

install_dir="$HOME/local/mihomo-node-picker"
install_path="$install_dir/mihomo-node-picker"
secret_file="$install_dir/mihomo.secret"

sh ./scripts/build.sh
mkdir -p "$install_dir"
install -m 755 ./mihomo-node-picker "$install_path"

# 首次部署创建空密钥文件，后续部署保留已填写的密钥。
if [ ! -e "$secret_file" ]; then
    (umask 077; set -C; : > "$secret_file")
fi

printf '部署完成 %s\n' "$install_path"
