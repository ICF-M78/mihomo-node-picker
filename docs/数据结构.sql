-- SQLite 当前已实现的数据结构，与 history.go 的建表语句保持一致。
-- 程序启动时自动建表，无需手动执行本文件；本文件用于查阅和创建空库。
-- 默认路径：~/local/mihomo-node-picker/history.db
-- 可通过 config.yaml 的 database.path 指定其他路径，数据库路径本身不写入表中。
-- 稳定性评分与跨轮状态使用新增关联表保存，保留既有V1原始记录。

-- busy_timeout 为默认值，程序使用 database.busy_timeout；foreign_keys 对当前连接生效。
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

-- 每轮测速摘要；同一轮的摘要和节点结果在一个事务中保存。
CREATE    TABLE IF NOT EXISTS rounds (
          id INTEGER PRIMARY KEY, -- 轮次编号，插入时由 SQLite 自动生成。
          started_at TEXT NOT NULL, -- 轮次开始时间，UTC，Go RFC3339Nano 格式。
          controller TEXT NOT NULL, -- Mihomo 控制接口地址，不含鉴权密钥。
          group_name TEXT NOT NULL, -- 本轮测速的策略组名称。
          test_url TEXT NOT NULL, -- 本轮测速地址。
          timeout_ms INTEGER NOT NULL, -- Mihomo 测速超时，单位毫秒。
          threshold_ms INTEGER NOT NULL, -- 新记录为可接受上限（默认160毫秒，含等号）；旧V1门槛保留原值。
          cur_node TEXT NOT NULL, -- 本轮开始时读取的当前节点；读取失败时可能为空字符串。
          candidate TEXT NOT NULL, -- 切换目标优先，否则为正常候选；无候选时为空字符串。
          status TEXT NOT NULL, -- ok：测速完成且有有效结果；no_valid_delay：无有效结果；api_error：整轮接口异常；interrupted：中断。
          decision TEXT NOT NULL, -- 本轮切换判断，取值说明见下方。
          switch_result TEXT NOT NULL, -- 切换执行结果，取值说明见下方；执行后回写更新。
          error TEXT NOT NULL -- 接口或切换错误说明；无错误时为空字符串，不是 NULL。
          );

-- rounds.decision 新记录取值：hold 保持、wait 等待连续轮数、suggest 建议切换。
-- 旧V1记录保留以下取值：
-- measurement_unavailable：整轮接口异常，无法做测速判断。
-- no_valid_delay：本轮没有有效节点。
-- already_selected：当前节点已是候选。
-- current_below_threshold：当前节点达标，继续使用。
-- prefer_lower_traffic：从带三倍标记节点切到达标的无三倍标记节点。
-- switch_required：当前节点未达标或失败，需切换到有效候选。

-- rounds.switch_result 当前及旧记录取值：
-- observation_only：观察模式，不提交切换。
-- preparing：准备提交已落盘，尚无完整执行结果；重启按未知状态处理。
-- precheck_failed：提交前回读失败，未提交。
-- cancelled：提交前轮次被中断，未提交。
-- skipped：本轮不需要切换。
-- pending：已保存切换意图，等待执行或结果回写；中断可能使此状态保留。
-- switched：PUT 返回预期状态，且回读 now 与候选一致。
-- current_changed：提交前发现当前节点已变化，取消本轮切换。
-- failed：提交前检查失败，未提交 PUT。
-- unconfirmed：PUT 异常或提交后回读失败、目标不一致，未能确认切换成功。

-- 每轮每个清单内节点一条结果；同名节点在一轮内去重。
CREATE    TABLE IF NOT EXISTS measurements (
          round_id INTEGER NOT NULL REFERENCES rounds (id), -- 所属轮次；没有配置级联删除。
          node TEXT NOT NULL, -- 节点完整名称，保留倍率标记。
          status TEXT NOT NULL, -- ok：有效；missing：响应缺少节点；failed：延迟无效。
          delay_ms INTEGER, -- ok 时保存毫秒延迟；missing / failed 时为 NULL。
          PRIMARY KEY (round_id, node)
          );

-- 当前采集逻辑：0 < 延迟 < 65535 才记为 ok，其他返回延迟记为 failed。
-- 整轮 api_error 不伪造逐节点失败记录；有批量响应但全部失败则保存节点明细。
-- 未配置保留期清理或额外CHECK约束。
-- threshold_ms 对新记录使用可接受上限；历史评分按原始延迟重算。

-- 每轮完整评分、决策及最终执行信息；评价JSON中的State是判断时快照。
CREATE    TABLE IF NOT EXISTS stability_rounds (
          round_id INTEGER PRIMARY KEY REFERENCES rounds (id), -- 关联原始轮次。
          mode TEXT NOT NULL, -- live 自动切换、observe 观察模式。
          parameters_json TEXT NOT NULL, -- 本轮算法参数，便于按参数重现判断。
          evaluation_json TEXT NOT NULL, -- Scores评分、Decision决策、State判断时快照。
          confirmed_node TEXT NOT NULL, -- 最终回读或已确认节点，空表示未知。
          switched_at TEXT NOT NULL -- 仅完整切换成功时保存UTC时间，否则为空。
          );

-- 每个控制器与策略组的最新跨轮状态；模式、参数、清单变化由指纹校验并重置计数。
CREATE    TABLE IF NOT EXISTS stability_states (
          controller TEXT NOT NULL, -- 控制器地址，不含密钥。
          group_name TEXT NOT NULL, -- 策略组名称。
          state_json TEXT NOT NULL, -- 指纹、已确认节点、上轮时间/清单/完成标记、连续键/次数、最近自动与外部切换时间。
          PRIMARY KEY (controller, group_name)
          );

-- 历史窗口按相同测速条件查询；仅选本轮之前的有效批量响应。
CREATE    INDEX IF NOT EXISTS rounds_context_time ON rounds (controller, group_name, test_url, timeout_ms, started_at);
