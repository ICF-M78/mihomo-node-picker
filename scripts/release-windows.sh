#!/bin/bash
set -e

cd "$(dirname "$0")/.."
source .env.windows-release

# 挂载 Windows 共享，账号密码使用已保存的本机配置。
if ! mount | grep -Fq "//norma@192.168.12.77/work on $SHARE_MOUNT (smbfs,"; then
    echo "正在挂载 Windows 共享文件夹..."
    mkdir -p "$SHARE_MOUNT"
    mount_smbfs -N "$SMB_URL" "$SHARE_MOUNT"
fi

# 当前发布源码，供 Windows Codex 完成适配和构建。
echo "开始打包源码..."
package_dir=$(mktemp -d)
trap 'rm -rf "$package_dir"' EXIT
mkdir "$package_dir/mihomo-node-picker"
cp ./*.go go.mod go.sum config.windows.yaml README.md AGENTS.md LICENSE THIRD_PARTY_NOTICES.txt run.sh \
    "$package_dir/mihomo-node-picker/"
cp -R scripts docs macos "$package_dir/mihomo-node-picker/"
sed 's/observe: false/observe: true/' config.yaml > "$package_dir/mihomo-node-picker/config.yaml"
cd "$package_dir"
zip -qr mihomo-node-picker.zip mihomo-node-picker

# 复制、解压到固定目录，保留已有配置及运行数据。
echo "开始发布到 192.168.12.77..."
mkdir -p "$SHARE_MOUNT/services"
cp mihomo-node-picker.zip "$SHARE_MOUNT/services/"
cd "$SHARE_MOUNT/services"
if [ -f mihomo-node-picker/config.yaml ]; then
    unzip -oq mihomo-node-picker.zip -x mihomo-node-picker/config.yaml
else
    unzip -oq mihomo-node-picker.zip
fi
rm -f mihomo-node-picker.zip

echo "发布完成！目录：$SHARE_MOUNT/services/mihomo-node-picker"
afplay /System/Library/Sounds/Glass.aiff
