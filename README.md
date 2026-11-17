# Mihomo Node Picker

Clash Verge Rev 的 macOS 节点自动优选工具。定期通过 Mihomo 本机控制接口测量节点延迟，优先选择达标且无 `3x流量` 标记的节点，减少人工切换。

仓库：[DongSongg/mihomo-node-picker](https://gitee.com/DongSongg/mihomo-node-picker)。SSH 克隆地址：`git@gitee.com:DongSongg/mihomo-node-picker.git`。

当前可运行单轮观察，保存节点延迟、候选和初步切换判断。自动切换规则待确认。

## V1 计划

- 用 Go 编译为 macOS 命令行可执行文件。支持手动执行一轮，以及由当前用户的 `launchd` LaunchAgent 在登录后和之后每 5 分钟触发。每轮完成后退出。
- 通过 Mihomo External Controller API 读取策略组、批量测速、切换节点并回读确认。观察模式正常测速并记录判断结果，跳过切换请求。
- 用 SQLite 保存测速历史、切换结果和跨轮防抖所需的状态。

## 节点优选规则

初始延迟门槛为 100 ms，严格小于门槛才算达标。超时和失败的结果不参与排序。按以下顺序选出候选节点。

1. 在达标且名称不含 `3x流量` 的节点里选延迟最低的。
2. 若达标节点均带有 `3x流量` 标记，在达标节点里选延迟最低的。
3. 若没有节点达标，在本轮有效结果里选延迟最低的。

候选选出后，再判断是否切换。候选与当前节点相同则无需切换，当前节点仍达标时优先保持。连续两轮的防抖规则是初步建议，具体触发条件仍待确认。

## 运行观察模式

编译并执行一轮。密钥文件放在仓库外，仅当前用户可读。也可用 `MIHOMO_SECRET` 环境变量提供鉴权密钥。

```sh
CGO_ENABLED=0 go build -o mihomo-node-picker .
./mihomo-node-picker -secret-file /绝对路径/mihomo.secret
```

默认使用本机 `127.0.0.1:9097` 的 `Proxies` 策略组，测速地址为 `https://www.gstatic.com/generate_204`，Mihomo 测速超时为 5000 ms。使用 `-help` 查看可配置项。

程序输出本轮 JSON 摘要，按 `round_id` 可在 `~/Library/Application Support/mihomo-node-picker/history.db` 中查询 `rounds` 表和 `measurements` 表。节点结果的 `ok` 表示成功，`missing` 表示批量响应中缺少该节点，`failed` 表示返回了无效延迟。整轮接口异常记录为 `api_error`，进程返回非零退出码。延迟相同的候选按节点名排序，保证结果可复现。

### LaunchAgent

将下列内容保存为 `~/Library/LaunchAgents/local.mihomo-node-picker.plist`，并替换程序和密钥文件的绝对路径。登录时运行一轮，此后每 300 秒触发。每次执行仍为观察模式。

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "https://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>local.mihomo-node-picker</string>
    <key>ProgramArguments</key>
    <array>
        <string>/绝对路径/mihomo-node-picker</string>
        <string>-secret-file</string>
        <string>/绝对路径/mihomo.secret</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>StartInterval</key>
    <integer>300</integer>
</dict>
</plist>
```

```sh
plutil -lint "$HOME/Library/LaunchAgents/local.mihomo-node-picker.plist"
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.mihomo-node-picker.plist"
```

## 后续版本

V2 基于 V1 保存的记录统计平均延迟、中位数、最低值、最高值、波动、成功率和达标率。V3 根据真实数据确定评分规则，再将稳定性评分用于选点。

详见[需求讨论原文](../requirement-notes/Clash节点自动优选.ai.md)（本机同级目录）。
