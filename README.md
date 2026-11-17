# Mihomo Node Picker

Clash Verge Rev 的 macOS 节点优选控制台程序。手动启动后，在终端前台定期通过 Mihomo 本机控制接口测量节点延迟，优先选择达标且无 `3x流量` 标记的节点。

仓库：[DongSongg/mihomo-node-picker](https://gitee.com/DongSongg/mihomo-node-picker)。SSH 克隆地址：`git@gitee.com:DongSongg/mihomo-node-picker.git`。

当前以前台观察模式运行，保存节点延迟、候选和初步切换判断。自动切换规则待确认。

## V1 计划

- 用 Go 编译为 macOS 命令行可执行文件。由用户在终端手动启动，立即测速一轮，此后默认每 5 分钟再测一轮。按 Ctrl+C 停止。
- 通过 Mihomo External Controller API 读取策略组、批量测速、切换节点并回读确认。观察模式正常测速并记录判断结果，跳过切换请求。
- 用 SQLite 保存测速历史、切换结果和跨轮防抖所需的状态。

## 节点优选规则

初始延迟门槛为 100 ms，严格小于门槛才算达标。超时和失败的结果不参与排序。按以下顺序选出候选节点。

1. 在达标且名称不含 `3x流量` 的节点里选延迟最低的。
2. 若达标节点均带有 `3x流量` 标记，在达标节点里选延迟最低的。
3. 若没有节点达标，在本轮有效结果里选延迟最低的。

候选选出后，再判断是否切换。候选与当前节点相同则无需切换，当前节点仍达标时优先保持。连续两轮的防抖规则是初步建议，具体触发条件仍待确认。

## 部署与手动启动

在项目根目录执行以下命令，构建并安装到 `$HOME/local/mihomo-node-picker/`。更新时再次执行。

```sh
./scripts/deploy.sh
```

首次部署会在同一目录创建空的 `mihomo.secret`。填入 Clash Verge Rev 的 Mihomo 控制接口密钥，确认 Clash Verge Rev 已启动后，从任意目录手动启动。

```sh
"$HOME/local/mihomo-node-picker/mihomo-node-picker" -secret-file "$HOME/local/mihomo-node-picker/mihomo.secret"
```

默认使用本机 `127.0.0.1:9097` 的 `Proxies` 策略组，测速地址为 `https://www.gstatic.com/generate_204`，Mihomo 测速超时为 5000 ms。用 `-interval` 调整测速间隔，例如 `-interval 1m`。使用 `-help` 查看全部配置项。

终端会提示正在测速，并在两轮之间实时显示下一轮倒计时。每轮结果显示本地时间、轮次、节点延迟和本轮判断。按轮次编号可在 `~/Library/Application Support/mihomo-node-picker/history.db` 中查询 `rounds` 表和 `measurements` 表。节点结果的 `ok` 表示成功，`missing` 表示批量响应中缺少该节点，`failed` 表示返回了无效延迟。整轮接口异常记录为 `api_error`，到下一轮继续尝试。延迟相同的候选按节点名排序，保证结果可复现。

## 后续版本

V2 基于 V1 保存的记录统计平均延迟、中位数、最低值、最高值、波动、成功率和达标率。V3 根据真实数据确定评分规则，再将稳定性评分用于选点。

详见[需求讨论原文](../requirement-notes/Clash节点自动优选.ai.md)（本机同级目录）。
