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
ditto "./节点优选.app" "$install_dir/节点优选.app"
install -m 755 ./run.sh "$install_dir/run.sh"
install -m 755 ./scripts/start-with-clash.sh "$install_dir/start-with-clash.sh"
# 安装时随附项目许可与依赖声明，便于分发构建产物。
install -m 644 ./LICENSE "$install_dir/LICENSE"
install -m 644 ./THIRD_PARTY_NOTICES.txt "$install_dir/THIRD_PARTY_NOTICES.txt"

# 每次部署都使用项目配置覆盖安装目录中的配置。
install -m 644 ./config.yaml "$config_file"

# 首次部署创建空密钥文件，后续部署保留已填写的密钥。
if [ ! -e "$secret_file" ]; then
    (umask 077; set -C; : > "$secret_file")
fi

printf '部署完成 %s\n配置文件 %s（已覆盖更新）\n' "$install_path" "$config_file"

if command -v afplay >/dev/null 2>&1; then
    afplay /System/Library/Sounds/Glass.aiff || :
fi
