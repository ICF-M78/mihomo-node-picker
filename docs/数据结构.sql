-- SQLite 当前已实现的数据结构，与 history.go 的建表语句保持一致。
-- 程序启动时自动建表，无需手动执行本文件；本文件用于查阅和创建空库。
-- 默认路径：~/Library/Application Support/mihomo-node-picker/history.db
-- 可通过启动参数 -db 指定其他路径，数据库路径本身不写入表中。
-- 稳定性算法的评分、参数版本和跨轮连续状态尚未接入 SQLite，不在此虚构建表。

-- 与程序连接设置一致；foreign_keys 对当前连接生效。
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

-- 每轮测速摘要；同一轮的摘要和节点结果在一个事务中保存。
CREATE TABLE IF NOT EXISTS rounds (
    id INTEGER PRIMARY KEY,       -- 轮次编号，插入时由 SQLite 自动生成。
    started_at TEXT NOT NULL,     -- 轮次开始时间，UTC，Go RFC3339Nano 格式。
    controller TEXT NOT NULL,     -- Mihomo 控制接口地址，不含鉴权密钥。
    group_name TEXT NOT NULL,     -- 本轮测速的策略组名称。
    test_url TEXT NOT NULL,       -- 本轮测速地址。
    timeout_ms INTEGER NOT NULL,  -- Mihomo 测速超时，单位毫秒。
    threshold_ms INTEGER NOT NULL,-- V1 达标门槛，延迟严格小于此值才达标，默认100毫秒。
    cur_node TEXT NOT NULL,       -- 本轮开始时读取的当前节点；读取失败时可能为空字符串。
    candidate TEXT NOT NULL,      -- V1 按本轮结果选出的候选；无候选时为空字符串。
    status TEXT NOT NULL,         -- ok：测速完成且有有效结果；no_valid_delay：无有效结果；api_error：整轮接口异常。
    decision TEXT NOT NULL,       -- 本轮切换判断，取值说明见下方。
    switch_result TEXT NOT NULL,  -- 切换执行结果，取值说明见下方；执行后回写更新。
    error TEXT NOT NULL           -- 接口或切换错误说明；无错误时为空字符串，不是 NULL。
);

-- rounds.decision 当前取值：
-- measurement_unavailable：整轮接口异常，无法做测速判断。
-- no_valid_delay：本轮没有有效节点。
-- already_selected：当前节点已是候选。
-- current_below_threshold：当前节点达标，继续使用。
-- prefer_lower_traffic：从带三倍标记节点切到达标的无三倍标记节点。
-- switch_required：当前节点未达标或失败，需切换到有效候选。

-- rounds.switch_result 当前取值：
-- skipped：本轮不需要切换。
-- pending：已保存切换意图，等待执行或结果回写；中断可能使此状态保留。
-- switched：PUT 返回预期状态，且回读 now 与候选一致。
-- current_changed：提交前发现当前节点已变化，取消本轮切换。
-- failed：提交前检查失败，未提交 PUT。
-- unconfirmed：PUT 异常或提交后回读失败、目标不一致，未能确认切换成功。

-- 每轮每个清单内节点一条结果；同名节点在一轮内去重。
CREATE TABLE IF NOT EXISTS measurements (
    round_id INTEGER NOT NULL REFERENCES rounds(id), -- 所属轮次；没有配置级联删除。
    node TEXT NOT NULL,                              -- 节点完整名称，保留倍率标记。
    status TEXT NOT NULL,                            -- ok：有效；missing：响应缺少节点；failed：延迟无效。
    delay_ms INTEGER,                               -- ok 时保存毫秒延迟；missing / failed 时为 NULL。
    PRIMARY KEY (round_id, node)
);

-- 当前采集逻辑：0 < 延迟 < 65535 才记为 ok，其他返回延迟记为 failed。
-- 整轮 api_error 不伪造逐节点失败记录；有批量响应但全部失败则保存节点明细。
-- 当前仅有上述主键，无额外业务索引、CHECK 约束、保留期清理或评分状态表。
-- threshold_ms 属于运行中的 V1 门槛，不是算法草案已确认的160毫秒可接受上限。
