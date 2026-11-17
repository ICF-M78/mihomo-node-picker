# Mihomo Node Picker

Clash Verge Rev 的 macOS 节点自动优选工具。定期通过 Mihomo 本机控制接口测量节点延迟，优先选择达标且无 `3x流量` 标记的节点，减少人工切换。

仓库：[DongSongg/mihomo-node-picker](https://gitee.com/DongSongg/mihomo-node-picker)。SSH 克隆地址：`git@gitee.com:DongSongg/mihomo-node-picker.git`。

目前处于需求已梳理、待实现阶段。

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

## 后续版本

V2 基于 V1 保存的记录统计平均延迟、中位数、最低值、最高值、波动、成功率和达标率。V3 根据真实数据确定评分规则，再将稳定性评分用于选点。

详见[需求讨论原文](../requirement-notes/Clash节点自动优选.ai.md)（本机同级目录）。
