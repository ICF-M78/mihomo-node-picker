package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// waitForNextRound 等待下一轮，终端每秒刷新一次倒计时，重定向时仅记录一次等待状态。
func waitForNextRound(ctx context.Context, output io.Writer, rounds <-chan time.Time, nextRound time.Time, refreshStatus bool) (time.Time, error) {
	var refresh <-chan time.Time
	if refreshStatus {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		refresh = ticker.C
	} else {
		if _, err := fmt.Fprintf(output, "等待下一轮测速（%s）\n", nextRound.Format("15:04:05")); err != nil {
			return time.Time{}, err
		}
	}

	for {
		if refreshStatus {
			remaining := max(0, time.Until(nextRound)).Round(time.Second)
			seconds := int64(remaining / time.Second)
			if _, err := fmt.Fprintf(output, "\r\x1b[2K等待下一轮测速  %02d:%02d", seconds/60, seconds%60); err != nil {
				return time.Time{}, err
			}
		}

		var scheduledAt time.Time
		select {
		case <-ctx.Done():
		case scheduledAt = <-rounds:
		case <-refresh:
			continue
		}

		if refreshStatus {
			if _, err := io.WriteString(output, "\r\x1b[2K"); err != nil {
				return time.Time{}, err
			}
		}
		return scheduledAt, nil
	}
}

// printStartup 仅显示运行模式和采样间隔，详细参数以配置文件为准。
func printStartup(output io.Writer, options Config) error {
	mode := "自动切换"
	if options.Runtime.Observe {
		mode = "观察模式"
	}
	_, err := fmt.Fprintf(output, "节点优选 · %s · %s · 每 %s 测速 · Ctrl+C 停止\n", mode, options.Mihomo.Group, options.Runtime.Interval)
	return err
}

// printRound 只显示当前、不同的候选、结果和仍生效的限制；完整评分保存在数据库。
func printRound(output io.Writer, round roundResult, options StabilityConfig) error {
	startedAt := round.StartedAt
	if parsed, err := time.Parse(time.RFC3339Nano, startedAt); err == nil {
		startedAt = parsed.Local().Format("01-02 15:04:05")
	}
	label := fmt.Sprintf("#%d", round.ID)
	if round.ID == 0 {
		label = "本轮未入库"
	}
	var message strings.Builder
	fmt.Fprintf(&message, "\n[%s] %s\n", startedAt, label)
	if round.Status == "api_error" || round.Status == "interrupted" {
		fmt.Fprintf(&message, "  异常  %s；保持当前节点，下轮重试\n", round.Error)
	} else {
		fmt.Fprintf(&message, "  当前  %s%s\n", describeNode(round.CurNode, round.measurements), describeScore(round.CurNode, round.Evaluation.Scores, options))
		decision := round.Evaluation.Decision
		// 故障恢复目标可能不同于正常候选，优先展示真正考虑切换的目标。
		candidate := decision.Target
		if candidate == "" {
			candidate = decision.NormalCandidate
		}
		if candidate != "" && candidate != round.CurNode {
			fmt.Fprintf(&message, "  候选  %s%s\n", describeNode(candidate, round.measurements), describeScore(candidate, round.Evaluation.Scores, options))
		}
		fmt.Fprintf(&message, "  结果  %s\n", describeRoundDecision(round, options))
	}
	if round.FlowError != "" {
		fmt.Fprintf(&message, "  错误  %s\n", round.FlowError)
	}
	printSwitchTimers(&message, round.FinalState, options, round.FinishedAt)
	_, err := io.WriteString(output, message.String())
	return err
}

// describeRoundDecision 将判断与实际执行合并，避免“保持/未提交/确认节点”重复刷屏。
func describeRoundDecision(round roundResult, options StabilityConfig) string {
	decision := round.Evaluation.Decision
	reason := decision.Reason
	if reason == "自动切换冷却中" || reason == "外部切换暂停中" {
		reason = "" // 具体原因和剩余时间统一放在限制行。
	}
	result := ""
	switch round.SwitchResult {
	case "switched":
		result = "已切换至 " + round.ConfirmedNode
	case "observation_only":
		result = "观察模式，未提交"
	case "current_changed":
		return "取消切换 · " + round.Error
	case "precheck_failed", "unconfirmed", "cancelled":
		result = "切换未确认 · " + round.Error
		if round.ConfirmedNode != "" {
			result += " · 实际节点 " + round.ConfirmedNode
		} else {
			result += " · 当前节点未知"
		}
		return result
	case "pending", "preparing":
		return "流程未完成，不能视为已切换"
	default:
		switch decision.Action {
		case "wait":
			result = fmt.Sprintf("等待连续轮数（%d/%d）", decision.Count, options.ConsecutiveRounds)
		case "hold":
			result = "保持"
		default:
			return "本轮流程未完成"
		}
	}
	if reason != "" {
		result += " · " + reason
	}
	return result
}

// printSwitchTimers 只展示恢复时间较晚的限制，使用执行后的状态包含本轮新启动的冷却。
func printSwitchTimers(message *strings.Builder, state StabilityState, options StabilityConfig, at time.Time) {
	if at.IsZero() {
		return
	}
	var until time.Time
	label := ""
	for _, timer := range []struct {
		label    string
		event    time.Time
		duration time.Duration
	}{
		{"自动冷却", state.LastAutoSwitchAt, options.SwitchCooldown},
		{"外部暂停", state.LastExternalSwitchAt, options.ExternalSwitchPause},
	} {
		if !timer.event.IsZero() && timer.duration > 0 {
			deadline := timer.event.Add(timer.duration)
			if deadline.After(until) {
				until, label = deadline, timer.label
			}
		}
	}
	if at.Before(until) {
		remaining := max(time.Second, until.Sub(at).Round(time.Second))
		fmt.Fprintf(message, "  限制  %s剩余 %s · 暂停切换至 %s\n", label, remaining, until.Local().Format("15:04:05"))
	}
}

func findDisplayScore(name string, scores []StabilityScore) *StabilityScore {
	for index := range scores {
		if scores[index].Name == name {
			return &scores[index]
		}
	}
	return nil
}

func describeScore(name string, scores []StabilityScore, options StabilityConfig) string {
	score := findDisplayScore(name, scores)
	if score == nil {
		return ""
	}
	result := fmt.Sprintf(" · 综合 %s（历史 %s / 本轮 %s）", displayStabilityScore(score.CombinedScore), displayStabilityScore(score.HistoryScore), displayStabilityScore(score.RoundScore))
	if !score.EnoughSamples {
		result += fmt.Sprintf(" · 历史不足 %d/%d", score.Samples, options.MinSamples)
	}
	return result
}

// describeNode 显示节点名称与延迟，失败时保留实际状态。
func describeNode(name string, measurements []measurement) string {
	if name == "" {
		return "无"
	}
	for _, result := range measurements {
		if result.name != name {
			continue
		}
		if result.status == "ok" && result.delay > 0 {
			return fmt.Sprintf("%s（%d ms）", name, result.delay)
		}
		if result.status == "missing" {
			return name + "（响应缺失）"
		}
		return name + "（测速失败）"
	}
	return name + "（不在本轮清单）"
}

func displayStabilityScore(value *float64) string {
	if value == nil {
		return "无"
	}
	return fmt.Sprintf("%.2f", *value)
}
