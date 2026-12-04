package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// roundTestTransport 是离线接口契约测试的传输层，不连接真实 Mihomo。
type roundTestTransport func(*http.Request) (*http.Response, error)

func (transport roundTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

type roundTestController struct {
	cur              string
	nodes            []string
	delays           map[string]int
	puts             int
	groupReads       int
	precheckNode     string
	putError         bool
	readError        bool
	batchError       bool
	precheckError    bool
	mismatchAfterPut bool
	beforePut        func()
}

func (controller *roundTestController) client() mihomoClient {
	transport := roundTestTransport(func(request *http.Request) (*http.Response, error) {
		status := http.StatusOK
		var payload any
		switch {
		case request.URL.Path == "/version":
			payload = map[string]string{"version": "offline-test"}
		case request.URL.Path == "/group/test/delay":
			payload = controller.delays
			if controller.batchError {
				status = http.StatusInternalServerError
			}
		case request.Method == http.MethodPut:
			controller.puts++
			if controller.beforePut != nil {
				controller.beforePut()
			}
			var body struct {
				Name string `json:"name"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				return nil, err
			}
			controller.cur = body.Name
			if controller.mismatchAfterPut {
				controller.cur = "different"
			}
			status = http.StatusNoContent
			if controller.putError {
				status = http.StatusInternalServerError
			}
		case request.URL.Path == "/proxies/test":
			controller.groupReads++
			if controller.groupReads == 2 && controller.precheckNode != "" {
				controller.cur = controller.precheckNode
			}
			if (controller.readError && controller.puts > 0) || (controller.precheckError && controller.groupReads == 2) {
				status = http.StatusInternalServerError
			}
			payload = map[string]any{"now": controller.cur, "all": controller.nodes}
		default:
			return nil, fmt.Errorf("意外请求: %s %s", request.Method, request.URL.Path)
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header)}, nil
	})
	return mihomoClient{baseURL: "http://offline.test", http: &http.Client{Transport: transport}}
}

func roundTestOptions(t *testing.T) (Config, *sql.DB) {
	t.Helper()
	options, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	options.Mihomo.Controller = "http://offline.test"
	options.Mihomo.Group = "test"
	options.Mihomo.TestURL = "https://example.com"
	options.Database.Path = filepath.Join(t.TempDir(), "history.db")
	options.Runtime.Interval = 3 * time.Minute
	options.Runtime.Observe = false // 真切换分支只使用离线控制器替身。
	db, err := openHistory(options.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return options, db
}

func seedRoundHistory(t *testing.T, db *sql.DB, options Config, count int) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for index := 1; index <= count; index++ {
		// 旧V1记录以100ms为门槛；新算法必须按原始延迟重算160ms可接受率。
		legacy := options
		legacy.Stability.AcceptableMS = 100
		round := roundResult{StartedAt: time.Now().UTC().Add(-time.Duration(index) * 3 * time.Minute).Format(time.RFC3339Nano),
			Group: options.Mihomo.Group, Status: "ok", SwitchResult: "skipped", CurNode: "cur",
			measurements: []measurement{{name: "cur", delay: 200, status: "ok"}, {name: "other", delay: 140, status: "ok"}}}
		if _, err := insertRound(tx, legacy, round); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestRunRoundRestartAndConfirmedSwitch(t *testing.T) {
	options, db := roundTestOptions(t)
	seedRoundHistory(t, db, options, 5)
	picker, err := NewStabilityPicker(options.Stability, options.Runtime.Interval, StabilityState{})
	if err != nil {
		t.Fatal(err)
	}
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 200, "other": 140}}
	first, err := runRound(context.Background(), db, controller.client(), options, picker)
	if err != nil {
		t.Fatal(err)
	}
	if first.Decision != "wait" || controller.puts != 0 || first.Evaluation.Decision.Count != 1 {
		t.Fatalf("第一轮应等待: %+v", first)
	}
	state, err := loadStabilityState(db, options)
	if err != nil || !state.Completed || state.Count != 1 {
		t.Fatalf("应持久化连续状态: %+v %v", state, err)
	}
	restored, err := NewStabilityPicker(options.Stability, options.Runtime.Interval, state)
	if err != nil {
		t.Fatal(err)
	}
	controller.groupReads = 0
	controller.beforePut = func() {
		var result string
		if err := db.QueryRow("SELECT switch_result FROM rounds ORDER BY id DESC LIMIT 1").Scan(&result); err != nil {
			t.Fatal(err)
		}
		checkpoint, err := loadStabilityState(db, options)
		if err != nil || checkpoint.Completed || result != "preparing" {
			t.Fatalf("PUT前必须落盘准备提交及未完成状态: %s %+v %v", result, checkpoint, err)
		}
	}
	second, err := runRound(context.Background(), db, controller.client(), options, restored)
	if err != nil {
		t.Fatal(err)
	}
	if second.SwitchResult != "switched" || second.ConfirmedNode != "other" || second.SwitchedAt == "" || controller.puts != 1 {
		t.Fatalf("第二轮应提交且回读确认: %+v", second)
	}
	state, err = loadStabilityState(db, options)
	if err != nil || state.Count != 0 || state.ConfirmedNode != "other" || !state.Completed {
		t.Fatalf("切换后状态不正确: %+v %v", state, err)
	}
	if state.LastAutoSwitchAt.IsZero() {
		t.Fatal("确认自动切换后必须持久化冷却时间")
	}
	// 模拟重启后当前节点立刻失败，仍不能在冷却期内再次提交。
	coolingPicker, err := NewStabilityPicker(options.Stability, options.Runtime.Interval, state)
	if err != nil {
		t.Fatal(err)
	}
	controller.groupReads = 0
	controller.delays = map[string]int{"cur": 90, "other": 0}
	cooling, err := runRound(context.Background(), db, controller.client(), options, coolingPicker)
	if err != nil || cooling.Evaluation.Decision.Reason != "自动切换冷却中" || controller.puts != 1 {
		t.Fatalf("重启后的冷却必须实际阻止PUT: %+v %v", cooling, err)
	}
	var raw string
	if err := db.QueryRow("SELECT evaluation_json FROM stability_rounds WHERE round_id = ?", second.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var evaluation StabilityEvaluation
	if err := json.Unmarshal([]byte(raw), &evaluation); err != nil || len(evaluation.Scores) != 2 || evaluation.Decision.Count != 2 {
		t.Fatalf("应保存完整评分与原始判断: %s %v", raw, err)
	}
}

func TestRunRoundExecutionOutcomes(t *testing.T) {
	for _, test := range []struct {
		name                         string
		observe, putError, readError bool
		precheckNode                 string
		wantResult, confirmed        string
		puts                         int
	}{
		{name: "观察模式", observe: true, wantResult: "observation_only", confirmed: "cur"},
		{name: "外部切换", precheckNode: "external", wantResult: "current_changed", confirmed: "external"},
		{name: "提交报错但生效", putError: true, wantResult: "unconfirmed", confirmed: "other", puts: 1},
		{name: "回读失败", readError: true, wantResult: "unconfirmed", confirmed: "", puts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, db := roundTestOptions(t)
			options.Runtime.Observe = test.observe
			controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 0, "other": 90},
				putError: test.putError, readError: test.readError, precheckNode: test.precheckNode}
			picker := newTestStabilityPicker(t)
			round, err := runRound(context.Background(), db, controller.client(), options, picker)
			if err != nil {
				t.Fatal(err)
			}
			if round.SwitchResult != test.wantResult || round.ConfirmedNode != test.confirmed || controller.puts != test.puts {
				t.Fatalf("执行结果错误: %+v, puts=%d", round, controller.puts)
			}
			state, err := loadStabilityState(db, options)
			if err != nil || state.ConfirmedNode != test.confirmed || state.Count != 0 {
				t.Fatalf("落盘状态错误: %+v %v", state, err)
			}
			if test.precheckNode != "" && state.LastExternalSwitchAt.IsZero() {
				t.Fatal("提交前发现外部切换后必须持久化暂停时间")
			}
			if test.putError && state.LastAutoSwitchAt.IsZero() {
				t.Fatal("提交虽报错但已回读到目标，也应启动冷却")
			}
			if test.observe && !state.LastAutoSwitchAt.IsZero() {
				t.Fatal("观察模式不得模拟自动切换或冷却")
			}
			if test.readError && state.Completed {
				t.Fatal("未知状态不得标记正常完成")
			}
			if test.putError && (round.Error == "" || round.SwitchedAt != "") {
				t.Fatal("提交错误不得记为完整成功")
			}
		})
	}
}

func TestRunRoundBatchFailureAndHistory(t *testing.T) {
	options, db := roundTestOptions(t)
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{}, batchError: true}
	picker := newTestStabilityPicker(t)
	failed, err := runRound(context.Background(), db, controller.client(), options, picker)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM measurements WHERE round_id = ?", failed.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("整轮异常不应产生逐节点失败", err)
	}
	controller.batchError = false
	controller.groupReads = 0
	empty, err := runRound(context.Background(), db, controller.client(), options, picker)
	if err != nil || empty.Status != "no_valid_delay" {
		t.Fatalf("全组无结果应正常保存失败样本: %+v %v", empty, err)
	}
	history, err := loadStabilityHistory(db, options, time.Now().Add(time.Second))
	if err != nil || len(history) != 1 || len(history[0].Nodes) != 2 || history[0].Results["cur"].Status != "missing" {
		t.Fatalf("全组失败占窗口，整轮异常不占窗口: %+v %v", history, err)
	}
}

func TestRunRoundPersistenceFailurePreventsPUT(t *testing.T) {
	options, db := roundTestOptions(t)
	_, err := db.Exec(`CREATE TRIGGER reject_evaluation BEFORE INSERT ON stability_rounds
		BEGIN SELECT RAISE(FAIL, 'offline persistence failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 0, "other": 90}}
	_, err = runRound(context.Background(), db, controller.client(), options, newTestStabilityPicker(t))
	if err == nil || controller.puts != 0 {
		t.Fatal("落盘失败必须阻止PUT", err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM rounds").Scan(&count); err != nil || count != 0 {
		t.Fatal("评分保存失败必须同时回滚原始记录", err)
	}
	state, err := loadStabilityState(db, options)
	if err != nil || state.Completed {
		t.Fatal("重启应看到未完成标记", err)
	}
}

func TestStabilityConsole(t *testing.T) {
	options, db := roundTestOptions(t)
	options.Runtime.Observe = true
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 0, "other": 160}}
	round, err := runRound(context.Background(), db, controller.client(), options, newTestStabilityPicker(t))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := printRound(&output, round, options.Stability); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"当前  cur（测速失败）", "候选  other（160 ms）", "观察模式，未提交", "历史不足"} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("终端缺少 %q: %s", expected, output.String())
		}
	}
}

func TestRunRoundPreparationFailurePreventsPUT(t *testing.T) {
	options, db := roundTestOptions(t)
	_, err := db.Exec(`CREATE TRIGGER reject_preparation BEFORE UPDATE OF switch_result ON rounds
		WHEN NEW.switch_result = 'preparing' BEGIN SELECT RAISE(FAIL, 'offline preparation failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 0, "other": 90}}
	_, err = runRound(context.Background(), db, controller.client(), options, newTestStabilityPicker(t))
	if err == nil || controller.puts != 0 {
		t.Fatal("准备提交落盘失败必须阻止PUT", err)
	}
	state, err := loadStabilityState(db, options)
	if err != nil || state.Completed {
		t.Fatal("中断轮次不得衔接连续状态", err)
	}
}

func TestRunRoundObservationCountsAndModeChange(t *testing.T) {
	options, db := roundTestOptions(t)
	options.Runtime.Observe = true
	seedRoundHistory(t, db, options, 5)
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 200, "other": 140}}
	picker := newTestStabilityPicker(t)
	for index := 1; index <= 3; index++ {
		controller.groupReads = 0
		round, err := runRound(context.Background(), db, controller.client(), options, picker)
		if err != nil {
			t.Fatal(err)
		}
		if round.Evaluation.Decision.Count != index || round.ConfirmedNode != "cur" || controller.puts != 0 {
			t.Fatalf("观察模式保留实际次数、不模拟已切换: %+v", round)
		}
	}
	options.Runtime.Observe = false
	controller.groupReads = 0
	round, err := runRound(context.Background(), db, controller.client(), options, picker)
	if err != nil || round.Decision != "wait" || round.Evaluation.Decision.Count != 1 || controller.puts != 0 {
		t.Fatalf("切换到真实模式应重新累计: %+v %v", round, err)
	}
}

func TestRunRoundPrecheckAndMismatch(t *testing.T) {
	for _, precheckError := range []bool{true, false} {
		options, db := roundTestOptions(t)
		controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 0, "other": 90},
			precheckError: precheckError, mismatchAfterPut: !precheckError}
		round, err := runRound(context.Background(), db, controller.client(), options, newTestStabilityPicker(t))
		if err != nil {
			t.Fatal(err)
		}
		if precheckError {
			if controller.puts != 0 || round.SwitchResult != "precheck_failed" || round.ConfirmedNode != "" {
				t.Fatalf("提交前读取失败不能提交: %+v", round)
			}
		} else if controller.puts != 1 || round.SwitchResult != "unconfirmed" || round.ConfirmedNode != "different" || round.SwitchedAt != "" {
			t.Fatalf("回读目标不一致不能记为成功: %+v", round)
		}
	}
}

func TestHistoryUpgradePreservesLegacy(t *testing.T) {
	options, db := roundTestOptions(t)
	seedRoundHistory(t, db, options, 5)
	if _, err := db.Exec("DROP TABLE stability_rounds; DROP TABLE stability_states; DROP INDEX rounds_context_time"); err != nil {
		t.Fatal(err)
	}
	upgraded, err := openHistory(options.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	history, err := loadStabilityHistory(upgraded, options, time.Now())
	if err != nil || len(history) != 5 {
		t.Fatalf("升级后应保留并复用旧记录: %d %v", len(history), err)
	}
	var count int
	if err := upgraded.QueryRow("SELECT COUNT(*) FROM rounds WHERE threshold_ms = 100").Scan(&count); err != nil || count != 5 {
		t.Fatal("升级不得改写旧门槛", err)
	}
}

func TestRunRoundExternalPausePersists(t *testing.T) {
	options, db := roundTestOptions(t)
	controller := &roundTestController{cur: "cur", nodes: []string{"cur", "other"}, delays: map[string]int{"cur": 80, "other": 0}}
	picker := newTestStabilityPicker(t)
	if _, err := runRound(context.Background(), db, controller.client(), options, picker); err != nil {
		t.Fatal(err)
	}
	controller.cur = "other"
	controller.groupReads = 0
	changed, err := runRound(context.Background(), db, controller.client(), options, picker)
	if err != nil || changed.Evaluation.Decision.Reason != "外部切换暂停中" || controller.puts != 0 {
		t.Fatalf("检测到外部变化后必须阻止自动恢复: %+v %v", changed, err)
	}
	state, err := loadStabilityState(db, options)
	if err != nil || state.LastExternalSwitchAt.IsZero() {
		t.Fatal("外部切换暂停必须持久化", err)
	}
	restored, err := NewStabilityPicker(options.Stability, options.Runtime.Interval, state)
	if err != nil {
		t.Fatal(err)
	}
	controller.groupReads = 0
	same, err := runRound(context.Background(), db, controller.client(), options, restored)
	if err != nil || same.Evaluation.Decision.Reason != "外部切换暂停中" || controller.puts != 0 ||
		!same.Evaluation.State.LastExternalSwitchAt.Equal(state.LastExternalSwitchAt) {
		t.Fatalf("重启后重复读同一节点不得清除或延长暂停: %+v %v", same, err)
	}
	var output bytes.Buffer
	if err := printRound(&output, same, options.Stability); err != nil || !strings.Contains(output.String(), "暂停切换至") {
		t.Fatal("终端应显示恢复自动切换的截止时间", err)
	}
}
