package main

import (
	"math"
	"testing"
	"time"
)

// stabilityFixture 只构造算法单元测试输入，不代表真实 Mihomo 测速或回放记录。
func stabilityFixture(delays map[string]int, historyCount int) StabilityInput {
	startedAt := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	round := StabilityRound{
		StartedAt: startedAt, BatchOK: true,
		Context: StabilityContext{Controller: "http://localhost:9097", Group: "test", TestURL: "https://example.com", TimeoutMS: 5000},
		Nodes:   []string{}, Results: map[string]StabilityMeasurement{},
	}
	for name, delay := range delays {
		round.Nodes = append(round.Nodes, name)
		round.Results[name] = StabilityMeasurement{Status: "ok", DelayMS: delay}
	}
	input := StabilityInput{Round: round, CurNode: "cur", Mode: "observe"}
	for index := 1; index <= historyCount; index++ {
		previous := round
		previous.StartedAt = startedAt.Add(-time.Duration(index) * 3 * time.Minute)
		input.History = append(input.History, previous)
	}
	return input
}

func newTestStabilityPicker(t *testing.T) *StabilityPicker {
	t.Helper()
	picker, err := NewStabilityPicker(DefaultStabilityConfig(), 3*time.Minute, StabilityState{})
	if err != nil {
		t.Fatal(err)
	}
	return picker
}

func evaluateStability(t *testing.T, picker *StabilityPicker, input StabilityInput) StabilityEvaluation {
	t.Helper()
	result, err := picker.Evaluate(input)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestStabilityConfigValidation(t *testing.T) {
	for _, change := range []func(*StabilityConfig){
		func(c *StabilityConfig) { c.LowLatencyMS = c.AcceptableMS },
		func(c *StabilityConfig) { c.MinSamples = c.HistoryRounds + 1 },
		func(c *StabilityConfig) { c.ConsecutiveRounds = 0 },
		func(c *StabilityConfig) { c.ReliableRate = math.NaN() },
		func(c *StabilityConfig) { c.RoundWeight = math.Inf(1) },
		func(c *StabilityConfig) { c.HistoryWeight = .8 },
		func(c *StabilityConfig) { c.MinImprovementRate = -1 },
		func(c *StabilityConfig) { c.MinScoreGap = math.Inf(1) },
	} {
		options := DefaultStabilityConfig()
		change(&options)
		if options.Validate() == nil {
			t.Errorf("未拒绝无效参数: %+v", options)
		}
	}
}

func TestStabilityScoreBoundaries(t *testing.T) {
	picker := newTestStabilityPicker(t)
	for delay, want := range map[int]float64{50: 90, 100: 80, 130: 40, 160: 0, 161: 0} {
		if got := picker.roundScore(delay); got != want {
			t.Errorf("%d ms 分数 %v，期望 %v", delay, got, want)
		}
	}
	input := stabilityFixture(map[string]int{"cur": 160}, 5)
	result := evaluateStability(t, picker, input)
	score := result.Scores[0]
	if !score.Acceptable || !score.Reliable || *score.CombinedScore != 60 || result.Decision.NormalCandidate != "cur" {
		t.Fatalf("160 ms 应可接受且可进入正常池: %+v", result)
	}
}

func TestStabilityHistoryWindow(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 80}, 25)
	// 最近5轮中：1轮整轮异常不占窗口，1轮清单中无节点不计样本，1轮 missing 计失败。
	input.History[0].BatchOK = false
	input.History[1].Nodes = nil
	input.History[2].Results = nil
	// 本轮、未来、异上下文均不得进入历史。
	current := input.Round
	future := input.Round
	future.StartedAt = future.StartedAt.Add(time.Minute)
	other := input.History[0]
	other.BatchOK = true
	other.Context.Group = "other"
	input.History = append(input.History, current, future, other)
	result := evaluateStability(t, newTestStabilityPicker(t), input)
	score := result.Scores[0]
	if score.Samples != 19 || score.AcceptableSamples != 18 || *score.P50MS != 80 || *score.P90MS != 80 {
		t.Fatalf("窗口应含20个批量响应，节点19个样本、18次可接受: %+v", score)
	}
	input = stabilityFixture(map[string]int{"cur": 80}, 5)
	input.History[0].Results = nil
	score = evaluateStability(t, newTestStabilityPicker(t), input).Scores[0]
	if !score.Reliable || *score.HistoryScore != 80 {
		t.Fatalf("5次中4次可接受应可靠: %+v", score)
	}
	input = stabilityFixture(map[string]int{"cur": 80}, 4)
	if evaluateStability(t, newTestStabilityPicker(t), input).Scores[0].Reliable {
		t.Fatal("4个样本不应可靠")
	}
	input = stabilityFixture(map[string]int{"cur": 80}, 0)
	score = evaluateStability(t, newTestStabilityPicker(t), input).Scores[0]
	if score.HistoryScore != nil || score.CombinedScore != nil || score.P90MS != nil {
		t.Fatalf("无历史应为空值: %+v", score)
	}
}

func TestStabilityDecisionBranches(t *testing.T) {
	for _, test := range []struct {
		name                   string
		cur                    string
		delays                 map[string]int
		history                int
		action, reason, target string
	}{
		{"小幅领先", "cur", map[string]int{"cur": 48, "other": 46}, 5, "hold", "分差不足或当前历史样本不足", ""},
		{"严重变慢", "cur", map[string]int{"cur": 427, "other": 74}, 5, "suggest", "当前节点严重变慢", "other"},
		{"严重边界", "cur", map[string]int{"cur": 320, "other": 160}, 5, "suggest", "当前节点严重变慢", "other"},
		{"百分之30边界", "cur", map[string]int{"cur": 200, "other": 140}, 0, "wait", "超上限且明显改善", "other"},
		{"30毫秒但比例不足", "cur", map[string]int{"cur": 200, "other": 170}, 0, "hold", "改善不足", ""},
		{"全组慢仍有改善", "cur", map[string]int{"cur": 400, "other": 250}, 0, "wait", "超上限且明显改善", "other"},
		{"降倍仍需连续", "cur 3x流量", map[string]int{"cur 3x流量": 50, "other": 120}, 5, "wait", "优先无三倍标记节点", "other"},
		{"样本不足不降倍", "cur 3x流量", map[string]int{"cur 3x流量": 50, "other": 120}, 4, "hold", "无正常候选", ""},
		{"失败恢复无历史", "cur", map[string]int{"cur": 0, "other": 90}, 0, "suggest", "当前节点失败或已移除", "other"},
		{"当前已移除", "cur", map[string]int{"other": 90}, 0, "suggest", "当前节点失败或已移除", "other"},
		{"全组失败", "cur", map[string]int{"cur": 0, "other": -1}, 5, "hold", "全组无有效结果", ""},
		{"综合分明显领先", "cur", map[string]int{"cur": 130, "other": 80}, 5, "wait", "综合分明显领先", "other"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := stabilityFixture(test.delays, test.history)
			input.CurNode = test.cur
			decision := evaluateStability(t, newTestStabilityPicker(t), input).Decision
			if decision.Action != test.action || decision.Reason != test.reason || decision.Target != test.target {
				t.Fatalf("判断不符合预期: %+v", decision)
			}
		})
	}
}

func TestExcludedTrafficNode(t *testing.T) {
	const excluded = "香港4.5x流量 04 CN2"
	for _, tc := range []struct {
		name    string
		delays  map[string]int
		history int
		want    string
	}{
		{"正常候选", map[string]int{"cur": 130, excluded: 40, "other": 80}, 5, "other"},
		{"严重变慢", map[string]int{"cur": 400, excluded: 40, "other": 80}, 5, "other"},
		{"无历史改善", map[string]int{"cur": 400, excluded: 40, "other": 200}, 0, "other"},
		{"故障恢复", map[string]int{"cur": 0, excluded: 40, "other": 200}, 0, "other"},
		{"仅排除节点有效", map[string]int{"cur": 0, excluded: 40}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := evaluateStability(t, newTestStabilityPicker(t), stabilityFixture(tc.delays, tc.history))
			if result.Decision.Target != tc.want || result.Decision.NormalCandidate == excluded {
				t.Fatalf("排除节点后判断不符合预期: %+v", result.Decision)
			}
			if len(result.Scores) != len(tc.delays) {
				t.Fatal("排除节点仍应保留测速评分")
			}
		})
	}
	if !excludedNode("香港4.5X流量") || excludedNode("香港3x流量") {
		t.Fatal("倍率标记匹配不符合预期")
	}
	input := stabilityFixture(map[string]int{excluded: 40, "other": 200}, 0)
	input.CurNode = excluded
	decision := evaluateStability(t, newTestStabilityPicker(t), input).Decision
	if decision.Action != "suggest" || decision.Target != "other" || decision.Reason != "当前节点已排除" {
		t.Fatalf("当前节点已排除时应切离: %+v", decision)
	}
	input = stabilityFixture(map[string]int{excluded: 40}, 0)
	input.CurNode = excluded
	decision = evaluateStability(t, newTestStabilityPicker(t), input).Decision
	if decision.Action != "hold" || decision.Target != "" {
		t.Fatalf("没有替代节点时应保持: %+v", decision)
	}
}

func TestStabilityConsecutiveAndRecovery(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 200, "other": 140}, 0)
	picker := newTestStabilityPicker(t)
	first := evaluateStability(t, picker, input)
	if first.Decision.Count != 1 || first.Decision.Action != "wait" {
		t.Fatal(first.Decision)
	}
	if _, err := picker.Evaluate(input); err == nil {
		t.Fatal("同轮不得重复累计")
	}
	// 持久状态恢复后，相邻一轮可以接续。
	restored, err := NewStabilityPicker(DefaultStabilityConfig(), 3*time.Minute, first.State)
	if err != nil {
		t.Fatal(err)
	}
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	second := evaluateStability(t, restored, input)
	if second.Decision.Action != "suggest" || second.Decision.Count != 2 || second.State.ConfirmedNode != "cur" {
		t.Fatalf("观察模式建议切换不推进已确认节点: %+v", second)
	}
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	if third := evaluateStability(t, restored, input); third.Decision.Count != 3 {
		t.Fatal("观察模式必须保留实际连续次数")
	}
	restored.ConfirmNode("other")
	if restored.State().Count != 0 || restored.State().ConfirmedNode != "other" {
		t.Fatal("确认节点后应清零并更新基准")
	}
}

func TestStabilityConsecutiveReset(t *testing.T) {
	for _, change := range []struct {
		name  string
		apply func(*StabilityInput, *StabilityPicker)
	}{
		{"时间中断", func(i *StabilityInput, _ *StabilityPicker) {
			i.Round.StartedAt = i.Round.StartedAt.Add(2 * time.Minute)
		}},
		{"清单变化", func(i *StabilityInput, _ *StabilityPicker) { i.Round.Nodes = append(i.Round.Nodes, "new") }},
		{"模式变化", func(i *StabilityInput, _ *StabilityPicker) { i.Mode = "replay" }},
		{"测速上下文变化", func(i *StabilityInput, _ *StabilityPicker) { i.Round.Context.TimeoutMS++ }},
		{"未完成轮次", func(_ *StabilityInput, p *StabilityPicker) { p.Invalidate("cur") }},
		{"未知节点", func(_ *StabilityInput, p *StabilityPicker) { p.ConfirmNode("") }},
	} {
		t.Run(change.name, func(t *testing.T) {
			input := stabilityFixture(map[string]int{"cur": 200, "other": 140}, 0)
			picker := newTestStabilityPicker(t)
			evaluateStability(t, picker, input)
			input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
			change.apply(&input, picker)
			if got := evaluateStability(t, picker, input).Decision; got.Count != 1 || got.Action != "wait" {
				t.Fatalf("应重新累计: %+v", got)
			}
		})
	}
	input := stabilityFixture(map[string]int{"cur": 200, "other": 140}, 0)
	picker := newTestStabilityPicker(t)
	evaluateStability(t, picker, input)
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	input.Round.BatchOK = false
	failed := evaluateStability(t, picker, input)
	if len(failed.Scores) != 0 || failed.State.Completed || failed.State.Count != 0 {
		t.Fatalf("整轮异常不得产生失败样本且应断开连续: %+v", failed)
	}
}

func TestStabilityCandidateSorting(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 0, "ordinary": 120, "fast 3x流量": 40}, 5)
	result := evaluateStability(t, newTestStabilityPicker(t), input)
	if result.Decision.NormalCandidate != "ordinary" || result.Decision.Target != "ordinary" || result.Decision.RecoveryPool != "历史可靠且可接受" {
		t.Fatalf("可靠可接受的无三倍标记节点应优先: %+v", result.Decision)
	}
	// 故障兜底第二池优先样本充足，再比历史分，不按倍率或速度抢占。
	input = stabilityFixture(map[string]int{"cur": 0, "new": 30, "old 3x流量": 130}, 5)
	for index := range input.History {
		input.History[index].Nodes = []string{"old 3x流量"}
		input.History[index].Results = map[string]StabilityMeasurement{}
		if index < 3 {
			input.History[index].Results["old 3x流量"] = StabilityMeasurement{Status: "ok", DelayMS: 130}
		}
	}
	result = evaluateStability(t, newTestStabilityPicker(t), input)
	if result.Decision.NormalCandidate != "" || result.Decision.Target != "old 3x流量" || result.Decision.RecoveryPool != "可接受但历史不足或不可靠" {
		t.Fatalf("第二恢复池应选择有足够样本的节点: %+v", result.Decision)
	}
	input = stabilityFixture(map[string]int{"cur": 0, "B": 200, "A": 200}, 0)
	result = evaluateStability(t, newTestStabilityPicker(t), input)
	if result.Decision.Target != "A" || result.Decision.RecoveryPool != "仅本轮有效" {
		t.Fatalf("全组慢时同延迟按名称排序: %+v", result.Decision)
	}
	input = stabilityFixture(map[string]int{"cur": 0, "A": 80, "B": 80}, 5)
	for index := range input.History {
		input.History[index].Results = map[string]StabilityMeasurement{
			"A": {Status: "ok", DelayMS: 150}, "B": {Status: "ok", DelayMS: 80},
		}
	}
	result = evaluateStability(t, newTestStabilityPicker(t), input)
	if result.Decision.NormalCandidate != "B" {
		t.Fatalf("综合分相同时应先比较 P90: %+v", result.Decision)
	}
}

func TestStabilityExactScoreGap(t *testing.T) {
	options := DefaultStabilityConfig()
	options.HistoryWeight, options.RoundWeight = .5, .5
	picker, err := NewStabilityPicker(options, 3*time.Minute, StabilityState{})
	if err != nil {
		t.Fatal(err)
	}
	// 130ms 本轮40分、115ms 本轮60分；历史均100分，综合分正好差10分。
	input := stabilityFixture(map[string]int{"cur": 130, "other": 115}, 5)
	result := evaluateStability(t, picker, input)
	if result.Decision.Action != "wait" || result.Decision.Reason != "综合分明显领先" {
		t.Fatalf("正好10分差应累计: %+v", result.Decision)
	}
}

func TestStabilityAlternatingAndExternalChanges(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 300, "other": 250, "A": 100, "B": 120}, 0)
	picker := newTestStabilityPicker(t)
	evaluateStability(t, picker, input)
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	input.Round.Results["A"] = StabilityMeasurement{Status: "ok", DelayMS: 140}
	result := evaluateStability(t, picker, input)
	if result.Decision.Target != "B" || result.Decision.Count != 1 {
		t.Fatalf("候选变化应重新累计: %+v", result.Decision)
	}
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	input.CurNode = "other"
	result = evaluateStability(t, picker, input)
	if result.Decision.Count != 0 || result.Decision.Reason != "外部切换暂停中" || len(result.Scores) != 4 {
		t.Fatalf("外部切换后应继续评分，但暂停自动切换: %+v", result)
	}
}

func TestStabilityFailedHistoryAndQuantiles(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 80}, 5)
	for index := range input.History {
		input.History[index].Results = nil
	}
	score := evaluateStability(t, newTestStabilityPicker(t), input).Scores[0]
	if score.Samples != 5 || score.HistoryScore == nil || *score.HistoryScore != 0 || score.P50MS != nil || score.P90MS != nil {
		t.Fatalf("全失败历史应保留分母和0分，但没有分位数: %+v", score)
	}
	if got := stabilityQuantile([]int{10, 20, 30, 40, 50}, .5); *got != 30 {
		t.Fatalf("最近秩中位数 = %d", *got)
	}
	if got := stabilityQuantile([]int{10, 20, 30, 40, 50}, .9); *got != 50 {
		t.Fatalf("最近秩P90 = %d", *got)
	}
}

func TestStabilityCooldownBoundariesAndRestart(t *testing.T) {
	for _, delays := range []map[string]int{
		{"cur": 0, "other": 90},   // 故障恢复也受限制。
		{"cur": 427, "other": 74}, // 严重变慢也受限制。
	} {
		input := stabilityFixture(delays, 5)
		eventAt := input.Round.StartedAt.Add(-8 * time.Minute)
		picker := newTestStabilityPicker(t)
		picker.ConfirmAutoSwitch("cur", eventAt)
		blocked := evaluateStability(t, picker, input)
		until := eventAt.Add(9 * time.Minute)
		if blocked.Decision.Action != "hold" || blocked.Decision.Reason != "自动切换冷却中" ||
			!blocked.Decision.BlockedUntil.Equal(until) || blocked.State.Count != 0 || len(blocked.Scores) != 2 {
			t.Fatalf("冷却中应保留评分、清空计数并保持: %+v", blocked)
		}
		// 重启及上轮中断都不能清除剩余冷却。
		state := blocked.State
		state.Completed = false
		restored, err := NewStabilityPicker(DefaultStabilityConfig(), 3*time.Minute, state)
		if err != nil {
			t.Fatal(err)
		}
		input.Round.StartedAt = until.Add(-time.Nanosecond)
		stillBlocked := evaluateStability(t, restored, input)
		if stillBlocked.Decision.Action != "hold" || !stillBlocked.Decision.BlockedUntil.Equal(until) {
			t.Fatal("到期前1纳秒仍应保持")
		}
		input.Round.StartedAt = until
		if result := evaluateStability(t, restored, input); result.Decision.Action != "suggest" || !result.Decision.BlockedUntil.IsZero() {
			t.Fatalf("正好到期应恢复建议切换: %+v", result.Decision)
		}
	}
}

func TestStabilityExternalPauseRepeatedReadsAndExpiry(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 200, "other": 140}, 0)
	picker := newTestStabilityPicker(t)
	first := evaluateStability(t, picker, input)
	if !first.State.LastExternalSwitchAt.IsZero() {
		t.Fatal("首次启动不能视为外部切换")
	}
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	input.CurNode = "other"
	input.Round.Results["other"] = StabilityMeasurement{Status: "failed"}
	changed := evaluateStability(t, picker, input)
	eventAt := input.Round.StartedAt
	until := eventAt.Add(9 * time.Minute)
	if changed.Decision.Reason != "外部切换暂停中" || !changed.State.LastExternalSwitchAt.Equal(eventAt) {
		t.Fatalf("外部切换应启动暂停: %+v", changed)
	}
	input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
	same := evaluateStability(t, picker, input)
	if !same.Decision.BlockedUntil.Equal(until) || !same.State.LastExternalSwitchAt.Equal(eventAt) {
		t.Fatal("重复读到同一节点不能延长暂停")
	}
	input.Round.StartedAt = until
	if result := evaluateStability(t, picker, input); result.Decision.Action != "suggest" {
		t.Fatalf("暂停到期应恢复故障判断: %+v", result.Decision)
	}
	input.Round.StartedAt = input.Round.StartedAt.Add(time.Minute)
	input.CurNode = "cur"
	changedAgain := evaluateStability(t, picker, input)
	if changedAgain.Decision.Reason != "外部切换暂停中" || !changedAgain.Decision.BlockedUntil.Equal(input.Round.StartedAt.Add(9*time.Minute)) {
		t.Fatal("再次切换应重新计时")
	}
}

func TestStabilityTimeBlocksChooseLaterAndCanDisable(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 0, "other": 90}, 0)
	options := DefaultStabilityConfig()
	options.SwitchCooldown = 12 * time.Minute
	state := StabilityState{ConfirmedNode: "cur", LastAutoSwitchAt: input.Round.StartedAt.Add(-time.Minute),
		LastExternalSwitchAt: input.Round.StartedAt.Add(-2 * time.Minute)}
	picker, err := NewStabilityPicker(options, 3*time.Minute, state)
	if err != nil {
		t.Fatal(err)
	}
	result := evaluateStability(t, picker, input)
	if result.Decision.Reason != "自动切换冷却中" || !result.Decision.BlockedUntil.Equal(state.LastAutoSwitchAt.Add(12*time.Minute)) {
		t.Fatal("必须选择较晚的截止时间")
	}
	options.SwitchCooldown, options.ExternalSwitchPause = 0, 0
	picker, err = NewStabilityPicker(options, 3*time.Minute, state)
	if err != nil {
		t.Fatal(err)
	}
	if result := evaluateStability(t, picker, input); result.Decision.Action != "suggest" {
		t.Fatalf("0应关闭限制: %+v", result.Decision)
	}
}

func TestStabilityStartupRebuildsNodeBaseline(t *testing.T) {
	for _, firstReadUnknown := range []bool{false, true} {
		input := stabilityFixture(map[string]int{"cur": 80, "other": 90}, 5)
		state := evaluateStability(t, newTestStabilityPicker(t), input).State
		picker, err := NewStabilityPicker(DefaultStabilityConfig(), 3*time.Minute, state)
		if err != nil {
			t.Fatal(err)
		}
		if firstReadUnknown {
			unknown := input
			unknown.Round.StartedAt = unknown.Round.StartedAt.Add(time.Minute)
			unknown.Round.BatchOK = false
			unknown.CurNode = ""
			evaluateStability(t, picker, unknown)
		}
		input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
		input.CurNode = "other"
		first := evaluateStability(t, picker, input)
		if !first.State.LastExternalSwitchAt.IsZero() || first.State.ConfirmedNode != "other" || !first.Decision.BlockedUntil.IsZero() {
			t.Fatalf("启动首次读到节点只应重建基准: %+v", first)
		}
		input.Round.StartedAt = input.Round.StartedAt.Add(3 * time.Minute)
		input.CurNode = "cur"
		changed := evaluateStability(t, picker, input)
		if changed.Decision.Reason != "外部切换暂停中" {
			t.Fatalf("运行期间变化仍应暂停: %+v", changed)
		}
	}
}

func TestStabilityMultiplierPreference(t *testing.T) {
	const triple = "fast 3x流量"
	for _, prefer := range []bool{true, false} {
		for _, failed := range []bool{true, false} {
			options := DefaultStabilityConfig()
			options.PreferLowMultiplier = prefer
			picker, err := NewStabilityPicker(options, 3*time.Minute, StabilityState{})
			if err != nil {
				t.Fatal(err)
			}
			delay := 150
			if failed {
				delay = 0
			}
			input := stabilityFixture(map[string]int{"cur": delay, "ordinary": 130, triple: 50}, 5)
			result := evaluateStability(t, picker, input)
			want := triple
			if prefer {
				want = "ordinary"
			}
			if result.Decision.NormalCandidate != want || result.Decision.Target != want {
				t.Fatalf("倍率偏好 %v、故障 %v: %+v", prefer, failed, result.Decision)
			}
		}
	}
	// 关闭倍率偏好后，普通节点分数仅略好时也必须满足正常分差门槛。
	options := DefaultStabilityConfig()
	options.PreferLowMultiplier = false
	picker, err := NewStabilityPicker(options, 3*time.Minute, StabilityState{})
	if err != nil {
		t.Fatal(err)
	}
	input := stabilityFixture(map[string]int{triple: 90, "ordinary": 80}, 5)
	input.CurNode = triple
	result := evaluateStability(t, picker, input)
	if result.Decision.Action != "hold" || result.Decision.Count != 0 {
		t.Fatalf("忽略倍率时不能绕过分差门槛: %+v", result.Decision)
	}
}

func TestNodeNameFilters(t *testing.T) {
	for _, tc := range []struct {
		name             string
		include, exclude []string
		cur              string
		delays           map[string]int
		history          int
		want             string
	}{
		{"排除正常候选", nil, []string{"香港"}, "cur", map[string]int{"cur": 130, "香港": 40, "新加坡": 80}, 5, "新加坡"},
		{"只选包含词", []string{"新加坡", "日本"}, nil, "cur", map[string]int{"cur": 0, "香港": 40, "新加坡": 90}, 0, "新加坡"},
		{"排除优先", []string{"新加坡"}, []string{"流量"}, "cur", map[string]int{"cur": 0, "新加坡流量": 40, "新加坡": 90}, 0, "新加坡"},
		{"无匹配候选", []string{"日本"}, nil, "cur", map[string]int{"cur": 0, "香港": 40}, 0, ""},
		{"当前节点被排除", nil, []string{"香港"}, "香港", map[string]int{"香港": 30, "新加坡": 200}, 0, "新加坡"},
		{"改善候选", []string{"新加坡"}, nil, "新加坡旧", map[string]int{"新加坡旧": 400, "香港": 40, "新加坡新": 200}, 0, "新加坡新"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := DefaultStabilityConfig()
			options.IncludeNames, options.ExcludeNames = tc.include, tc.exclude
			picker, err := NewStabilityPicker(options, 3*time.Minute, StabilityState{})
			if err != nil {
				t.Fatal(err)
			}
			input := stabilityFixture(tc.delays, tc.history)
			input.CurNode = tc.cur
			result := evaluateStability(t, picker, input)
			if result.Decision.Target != tc.want || len(result.Scores) != len(tc.delays) {
				t.Fatalf("筛选结果不符合预期: %+v", result)
			}
		})
	}
}
