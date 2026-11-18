package main

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// runRound 串行执行测速、评分、记录及切换。任何持久化错误都停止流程，禁止继续提交。
func runRound(ctx context.Context, db *sql.DB, client mihomoClient, options Config, picker *StabilityPicker) (round roundResult, err error) {
	startedAt := time.Now().UTC()
	round = roundResult{Mode: options.mode(), StartedAt: startedAt.Format(time.RFC3339Nano), Group: options.Mihomo.Group, Status: "ok", SwitchResult: "skipped"}
	defer func() {
		round.FinishedAt = time.Now().UTC()
		round.Elapsed = round.FinishedAt.Sub(startedAt)
		round.FinalState = picker.State()
		round.ConfirmedNode = round.FinalState.ConfirmedNode
		if err != nil {
			round.FlowError = err.Error()
		}
	}()
	checkpoint := picker.State()
	checkpoint.Completed = false
	if err := saveStabilityCheckpoint(db, options, checkpoint); err != nil {
		picker.Invalidate("")
		return round, fmt.Errorf("保存轮次开始状态: %w", err)
	}

	measureErr := client.measure(ctx, options, &round)
	batchOK := measureErr == nil && ctx.Err() == nil
	if !batchOK {
		round.Status = "api_error"
		if ctx.Err() != nil {
			round.Status = "interrupted"
			round.Error = "轮次被中断"
		} else {
			round.Error = measureErr.Error()
		}
		// 接口异常不补造逐节点失败记录。
		round.measurements = nil
	}

	var history []StabilityRound
	if batchOK {
		var err error
		history, err = loadStabilityHistory(db, options, startedAt)
		if err != nil {
			picker.Invalidate(round.CurNode)
			return round, fmt.Errorf("读取历史测速: %w", err)
		}
	}
	results := make(map[string]StabilityMeasurement, len(round.measurements))
	hasValid := false
	for _, result := range round.measurements {
		measurement := StabilityMeasurement{Status: result.status, DelayMS: result.delay}
		results[result.name] = measurement
		hasValid = hasValid || measurement.valid()
	}
	if batchOK && !hasValid {
		round.Status = "no_valid_delay"
	}
	evaluation, err := picker.Evaluate(StabilityInput{
		Round:   StabilityRound{StartedAt: startedAt, Context: options.measurementContext(), Nodes: round.Nodes, Results: results, BatchOK: batchOK},
		CurNode: round.CurNode, History: history, Mode: options.mode(), CurNodeObservedAt: round.CurNodeObservedAt,
	})
	if err != nil {
		picker.Invalidate(round.CurNode)
		return round, err
	}
	round.Evaluation = evaluation
	round.Decision = evaluation.Decision.Action
	round.Candidate = evaluation.Decision.Target
	if round.Candidate == "" {
		round.Candidate = evaluation.Decision.NormalCandidate
	}
	if evaluation.Decision.Action == "suggest" {
		round.SwitchResult = "pending"
		if options.Runtime.Observe {
			round.SwitchResult = "observation_only"
		}
	}
	// 先保存决策及连续状态，完成标记仍为 false；只有整个流程结束才能衔接下一轮。
	checkpoint = picker.State()
	checkpoint.Completed = false
	if err := saveStabilityRound(db, options, &round, checkpoint); err != nil {
		picker.Invalidate(round.CurNode)
		return round, fmt.Errorf("保存本轮评分及决策: %w", err)
	}
	if round.SwitchResult == "pending" {
		if err := executeStabilitySwitch(ctx, db, client, options, picker, &round); err != nil {
			return round, err
		}
	}
	if ctx.Err() != nil {
		picker.Invalidate(picker.State().ConfirmedNode)
	}
	round.ConfirmedNode = picker.State().ConfirmedNode
	if err := saveStabilityRound(db, options, &round, picker.State()); err != nil {
		picker.Invalidate(round.ConfirmedNode)
		return round, fmt.Errorf("保存轮次完成状态: %w", err)
	}
	return round, nil
}

// executeStabilitySwitch 在准备提交落盘后才发送 PUT；即使 PUT 失败也回读当前节点。
// 提交前回读不能消除回读与 PUT 之间的竞态，因此仍须提交后确认。
func executeStabilitySwitch(ctx context.Context, db *sql.DB, client mihomoClient, options Config, picker *StabilityPicker, round *roundResult) error {
	curNode, err := client.currentNode(ctx, options.Mihomo.Group)
	if err != nil {
		picker.Invalidate("")
		round.SwitchResult = "precheck_failed"
		round.Error = err.Error()
		return nil
	}
	if curNode != round.CurNode {
		picker.ObserveExternalSwitch(curNode, time.Now().UTC())
		round.SwitchResult = "current_changed"
		round.Error = "测速期间当前节点已变为 " + curNode
		return nil
	}
	if ctx.Err() != nil {
		picker.Invalidate(curNode)
		round.SwitchResult = "cancelled"
		round.Error = "提交前轮次被中断"
		return nil
	}
	round.SwitchResult = "preparing"
	checkpoint := picker.State()
	checkpoint.Completed = false
	if err := saveStabilityRound(db, options, round, checkpoint); err != nil {
		picker.Invalidate(curNode)
		return fmt.Errorf("保存准备提交状态: %w", err)
	}

	putErr := client.selectNode(ctx, options.Mihomo.Group, round.Evaluation.Decision.Target)
	// 原轮次可能已取消，使用有界独立上下文回读，避免 PUT 生效后一直处于未知状态。
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), options.Mihomo.ReadbackTimeout)
	defer cancel()
	confirmed, readErr := client.currentNode(readCtx, options.Mihomo.Group)
	picker.ConfirmNode(confirmed)
	round.SwitchResult = "unconfirmed"
	if putErr != nil {
		round.Error = "提交失败: " + putErr.Error()
	}
	if readErr != nil {
		picker.Invalidate("")
		if round.Error != "" {
			round.Error += "；"
		}
		round.Error += "提交后回读失败: " + readErr.Error()
		return nil
	}
	if confirmed != round.Evaluation.Decision.Target {
		if confirmed != round.CurNode {
			picker.ObserveExternalSwitch(confirmed, time.Now().UTC())
		}
		if round.Error != "" {
			round.Error += "；"
		}
		round.Error += fmt.Sprintf("回读节点为 %q，预期为 %q", confirmed, round.Evaluation.Decision.Target)
		return nil
	}
	confirmedAt := time.Now().UTC()
	picker.ConfirmAutoSwitch(confirmed, confirmedAt)
	if putErr == nil {
		round.SwitchResult = "switched"
		round.SwitchedAt = confirmedAt.Format(time.RFC3339Nano)
	}
	return nil
}
