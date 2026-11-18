package main

import (
	"context"
	"fmt"
	"io"
	"sort"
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

// printRound 将本轮结果以本地时间和中文状态显示在终端。
func printRound(output io.Writer, round roundResult, threshold int) error {
	startedAt := round.StartedAt
	if parsed, err := time.Parse(time.RFC3339Nano, startedAt); err == nil {
		startedAt = parsed.Local().Format("2006-01-02 15:04:05")
	}

	var message strings.Builder
	fmt.Fprintf(&message, "\n[%s] 第 %d 轮 · %s\n", startedAt, round.ID, round.Group)
	if round.Status == "api_error" {
		fmt.Fprintf(&message, "  测速异常  %s\n", round.Error)
		fmt.Fprintln(&message, "  本轮判断  下一轮重试")
	} else {
		fmt.Fprintf(&message, "  当前节点  %s\n", describeNode(round.CurNode, round.measurements))
		fmt.Fprintf(&message, "  候选节点  %s\n", describeNode(round.Candidate, round.measurements))
		fmt.Fprintf(&message, "  达标门槛  低于 %d ms\n", threshold)
		printQualifiedNodes(&message, round.measurements, threshold)

		switch round.Decision {
		case "already_selected":
			fmt.Fprintln(&message, "  本轮判断  当前节点已是最优候选")
		case "current_below_threshold":
			fmt.Fprintln(&message, "  本轮判断  当前节点达标，继续保持")
		case "switch_required", "prefer_lower_traffic":
			switch round.SwitchResult {
			case "switched":
				reason := "当前节点未达标或测速失败"
				if round.Decision == "prefer_lower_traffic" {
					reason = "优先使用达标的非 3 倍流量节点"
				}
				fmt.Fprintf(&message, "  本轮判断  %s，已切换至 %s\n", reason, round.Candidate)
			case "current_changed":
				fmt.Fprintf(&message, "  本轮判断  %s，跳过切换\n", round.Error)
			default:
				fmt.Fprintf(&message, "  本轮判断  切换未确认，下轮重试（%s）\n", round.Error)
			}
		case "no_valid_delay":
			fmt.Fprintln(&message, "  本轮判断  无有效测速结果，继续保持当前节点")
		}
	}
	_, err := io.WriteString(output, message.String())
	return err
}

// printQualifiedNodes 按延迟升序列出所有达标节点，延迟相同时按节点名排序。
func printQualifiedNodes(message *strings.Builder, measurements []measurement, threshold int) {
	var qualifiedNodes []measurement
	for _, result := range measurements {
		if result.status == "ok" && result.delay < threshold {
			qualifiedNodes = append(qualifiedNodes, result)
		}
	}
	if len(qualifiedNodes) == 0 {
		fmt.Fprintln(message, "  入围节点  无")
		return
	}

	sort.Slice(qualifiedNodes, func(i, j int) bool {
		if qualifiedNodes[i].delay == qualifiedNodes[j].delay {
			return qualifiedNodes[i].name < qualifiedNodes[j].name
		}
		return qualifiedNodes[i].delay < qualifiedNodes[j].delay
	})
	fmt.Fprintf(message, "  入围节点  %d 个\n", len(qualifiedNodes))
	for _, result := range qualifiedNodes {
		fmt.Fprintf(message, "    %s（%d ms）\n", result.name, result.delay)
	}
}

// describeNode 显示节点名称和本轮延迟，区分缺失和失败。
func describeNode(name string, measurements []measurement) string {
	if name == "" {
		return "无"
	}
	for _, measurement := range measurements {
		if measurement.name != name {
			continue
		}
		switch measurement.status {
		case "ok":
			return fmt.Sprintf("%s（%d ms）", name, measurement.delay)
		case "failed":
			return name + "（测速失败）"
		}
		break
	}
	return name + "（无测速结果）"
}
