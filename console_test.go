package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// displayTestRound 构造离线日志输入，不连接真实 Mihomo。
func displayTestRound(t *testing.T, input StabilityInput) roundResult {
	t.Helper()
	result := evaluateStability(t, newTestStabilityPicker(t), input)
	round := roundResult{ID: 42, StartedAt: input.Round.StartedAt.Format(time.RFC3339Nano), Group: "test", Mode: "observe",
		Status: "ok", SwitchResult: "skipped", CurNode: input.CurNode, ConfirmedNode: input.CurNode,
		Nodes: input.Round.Nodes, Evaluation: result, FinalState: result.State,
		FinishedAt: input.Round.StartedAt.Add(2 * time.Second), Elapsed: 2 * time.Second}
	for _, name := range input.Round.Nodes {
		result, exists := input.Round.Results[name]
		if !exists {
			result.Status = "missing"
		}
		if result.Status == "ok" && result.DelayMS <= 0 {
			result.Status = "failed"
		}
		round.measurements = append(round.measurements, measurement{name: name, status: result.Status, delay: result.DelayMS})
	}
	return round
}

func renderTestRound(t *testing.T, round roundResult) string {
	t.Helper()
	var output bytes.Buffer
	if err := printRound(&output, round, DefaultStabilityConfig()); err != nil {
		t.Fatal(err)
	}
	return output.String()
}

func TestConsoleKeepsOnlyCurrentCandidateAndResult(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur 3x流量": 50, "normal": 120, "unrelated": 140}, 5)
	input.CurNode = "cur 3x流量"
	round := displayTestRound(t, input)
	output := renderTestRound(t, round)
	for _, expected := range []string{"#42", "当前  cur 3x流量（50 ms）", "候选  normal（120 ms）", "综合 81.33（历史 100.00 / 本轮 53.33）", "等待连续轮数（1/2）"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("缺少 %q:\n%s", expected, output)
		}
	}
	for _, omitted := range []string{"unrelated", "P50", "P90", "评分口径", "节点评分", "未提交切换", "确认节点"} {
		if strings.Contains(output, omitted) {
			t.Fatalf("精简日志不应包含 %q:\n%s", omitted, output)
		}
	}
	if len(strings.Split(strings.TrimSpace(output), "\n")) > 4 {
		t.Fatal("普通轮次最多保留4行")
	}
}

func TestConsoleOmitsSameCandidateAndKeepsUnavailableScores(t *testing.T) {
	input := stabilityFixture(map[string]int{"cur": 80}, 5)
	output := renderTestRound(t, displayTestRound(t, input))
	if strings.Contains(output, "候选  ") || !strings.Contains(output, "保持 · 当前已是候选") {
		t.Fatalf("当前即候选时不应重复展示: %s", output)
	}
	input = stabilityFixture(map[string]int{"cur": 0, "other": 80}, 0)
	output = renderTestRound(t, displayTestRound(t, input))
	if strings.Contains(output, "NaN") || strings.Contains(output, "Inf") || !strings.Contains(output, "综合 无") || !strings.Contains(output, "历史不足 0/5") {
		t.Fatalf("无历史与失败时不能伪造分数: %s", output)
	}
}

func TestConsoleUsesLatestFinalTimerEvenOnAPIError(t *testing.T) {
	round := displayTestRound(t, stabilityFixture(map[string]int{"cur": 0, "other": 80}, 0))
	round.Status = "api_error"
	round.Error = "离线测试接口异常"
	round.FinalState.LastAutoSwitchAt = round.FinishedAt
	round.FinalState.LastExternalSwitchAt = round.FinishedAt.Add(-time.Minute)
	output := renderTestRound(t, round)
	if !strings.Contains(output, "异常") || !strings.Contains(output, "自动冷却剩余 9m0s") || strings.Contains(output, "外部暂停") {
		t.Fatalf("异常时也保留限制，但只显示较晚的一项: %s", output)
	}
}

func TestConsoleKeepsErrorsAndCompactStartup(t *testing.T) {
	round := displayTestRound(t, stabilityFixture(map[string]int{"cur": 0, "other": 80}, 0))
	round.ID = 0
	round.FlowError = "保存准备提交状态失败"
	round.SwitchResult = "preparing"
	output := renderTestRound(t, round)
	for _, expected := range []string{"本轮未入库", "错误  保存准备提交状态失败", "流程未完成，不能视为已切换"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("不可隐藏错误 %q: %s", expected, output)
		}
	}
	options, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	options.Runtime.Observe = true
	options.Mihomo.TestURL = "https://example.com/?private_value=not-for-log"
	var startup bytes.Buffer
	if err := printStartup(&startup, options); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(startup.String(), "not-for-log") || strings.Count(startup.String(), "\n") != 1 || !strings.Contains(startup.String(), "每 1m0s 测速") {
		t.Fatalf("启动日志保持一行且不含查询值: %s", startup.String())
	}
}
