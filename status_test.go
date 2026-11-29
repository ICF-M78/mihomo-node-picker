package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 验证菜单栏读取的真实 JSON 契约，避免完成轮次时丢失调度时间或模式。
func TestMenuStatusRoundSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	t.Setenv("MIHOMO_PICKER_STATUS_FILE", path)
	nextRound := time.Now().Add(time.Minute).Format(time.RFC3339)
	status := menuStatus{NextRound: nextRound, PreferLowMultiplier: true}
	status.finishRound(roundResult{CurNode: "old", ConfirmedNode: "new", FinishedAt: time.Now()})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot menuStatus
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Node != "new" || snapshot.NextRound != nextRound || !snapshot.PreferLowMultiplier || snapshot.Phase != "waiting" {
		t.Fatalf("incorrect menu snapshot: %+v", snapshot)
	}
	status.finishRound(roundResult{CurNode: "old", FinishedAt: time.Now(), Status: "no_valid_delay"})
	if status.Phase != "error" || status.Error == "" || status.Node != "old" {
		t.Fatalf("failed round lost node or error: %+v", status)
	}
}
