# Mihomo Node Picker

Clash Verge Rev 的 macOS 节点优选控制台程序。手动启动后，在终端前台定期通过 Mihomo 本机控制接口测量节点延迟，优先选择达标且无 `3x流量` 标记的节点。

仓库：[DongSongg/mihomo-node-picker](https://gitee.com/DongSongg/mihomo-node-picker)。SSH 克隆地址：`git@gitee.com:DongSongg/mihomo-node-picker.git`。

程序在前台运行，按本轮测速结果自动切换，并保存节点延迟、候选、切换判断和结果。

## V1 计划

- 用 Go 编译为 macOS 命令行可执行文件。由用户在终端手动启动，立即测速一轮，此后默认每 3 分钟再测一轮。按 Ctrl+C 停止。
- 通过 Mihomo External Controller API 读取策略组、批量测速、切换节点并回读确认。切换后回读策略组确认结果。
- 用 SQLite 保存测速历史和切换结果。

## 节点优选规则

初始延迟门槛为 100 ms，严格小于门槛才算达标。超时和失败的结果不参与排序。按以下顺序选出候选节点。

1. 在达标且名称不含 `3x流量` 的节点里选延迟最低的。
2. 若达标节点均带有 `3x流量` 标记，在达标节点里选延迟最低的。
3. 若没有节点达标，在本轮有效结果里选延迟最低的。

当前节点带 `3x流量` 标记时，只要本轮有达标的非 3 倍节点，就切换到其中延迟最低的，即使当前节点更快。其他情况下，当前节点达标、已是候选或本轮无有效结果时保持原节点。当前节点未达标或测速失败且有有效候选时，当轮立即切换。提交前回读当前节点，如果测速期间已发生切换，本轮跳过。提交后回读目标，确认一致才记为成功。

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

## 数据库与数据结构

数据库使用 SQLite，默认文件为 `~/Library/Application Support/mihomo-node-picker/history.db`。在当前开发机器上，完整路径是 `/Users/wujingtao/Library/Application Support/mihomo-node-picker/history.db`。默认路径在 [main.go](./main.go) 的 `-db` 参数中配置，启动时可用 `-db "/自定义目录/history.db"` 覆盖；相对路径按启动程序时的工作目录解析。路径本身不存入数据库。

程序启动时由 [history.go](./history.go) 自动创建目录、数据库和表，无需手动初始化。[数据结构.sql](./docs/数据结构.sql) 列出了与当前代码一致的建表语句、字段注释和状态取值。

- `rounds`：每轮开始时间、接口与策略组、测速配置、原节点、候选、判断和实际切换结果。开始时间以 UTC 的 RFC3339Nano 字符串保存。
- `measurements`：每轮每个节点的测速结果，以 `(round_id, node)` 为主键，通过 `round_id` 关联 `rounds.id`。测速失败或缺少结果时，`delay_ms` 为 `NULL`。

每轮摘要和节点明细在同一事务中保存，需要切换时先记为 `pending`，执行后回写结果。`rounds.status` 表示测速轮次状态，切换是否成功看 `switch_result`；`pending` 可能因中断保留，不能当作成功。整轮接口异常不补造节点失败明细。

当前数据库保存的是 V1 结果：`threshold_ms` 默认 100，严格小于才达标。稳定性算法草案的 160 ms 可接受上限、评分和连续状态尚未接入数据库。

## 后续版本

V2 基于 V1 保存的记录统计平均延迟、中位数、最低值、最高值、波动、成功率和达标率。V3 根据真实数据确定评分规则，再将稳定性评分用于选点。

详见[需求讨论原文](../requirement-notes/Clash节点自动优选.ai.md)（本机同级目录）。

## 稳定性算法封装（试验）

`stability.go` 独立封装了历史评分、正常候选、故障恢复、改善判断和跨轮连续状态，使用 Go 标准库。通过 `NewStabilityPicker` 创建实例，每轮调用一次 `Evaluate`，返回评分、决策和可持久化状态。默认参数来自[伪代码](docs/节点稳定性评分与自动切换伪代码.ai.md)，新增参数仍用于试验。

历史输入保留测速上下文、轮次时间、实际节点清单和原始结果；模块只取本轮之前同测速上下文的最近 20 个有效批量响应。评分参数改变后使用原始延迟重算历史，连续计数则重新开始。`State` 用于保存状态；保存失败或轮次中断调用 `Invalidate`。真实回读结果或离线模拟成功后调用 `ConfirmNode`，观察模式不能模拟确认切换。

当前封装供观察与回放复用，尚未接入主程序、SQLite 和真实切换，终端启动仍执行上述 V1 规则。后续接入时需原子保存评分、决策及状态，再按提交前检查、准备提交落盘、PUT、无论提交结果如何均回读的顺序执行。单元测试使用构造输入，仅验证算法边界，不代表已完成真实数据回放或 Mihomo 联调。
