#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

install_dir="$HOME/local/mihomo-node-picker"
install_path="$install_dir/mihomo-node-picker"
secret_file="$install_dir/mihomo.secret"
config_file="$install_dir/config.yaml"

# 提示音由部署脚本统一播放。
SKIP_BUILD_SOUND=1 sh ./scripts/build.sh
mkdir -p "$install_dir"
install -m 755 ./mihomo-node-picker "$install_path"
install -m 755 ./run.sh "$install_dir/run.sh"

# 首次部署安装配置，更新时保留用户已经修改的配置。
if [ ! -e "$config_file" ]; then
    install -m 644 ./config.yaml "$config_file"
fi

# 首次部署创建空密钥文件，后续部署保留已填写的密钥。
if [ ! -e "$secret_file" ]; then
    (umask 077; set -C; : > "$secret_file")
fi

printf '部署完成 %s\n配置文件 %s（已有文件保留）\n' "$install_path" "$config_file"

if command -v afplay >/dev/null 2>&1; then
    afplay /System/Library/Sounds/Glass.aiff || :
fi
