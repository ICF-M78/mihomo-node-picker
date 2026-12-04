package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	_ "modernc.org/sqlite"
)

func openHistory(options DatabaseConfig) (*sql.DB, error) {
	absolutePath, err := filepath.Abs(options.Path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absolutePath), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(absolutePath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}

	databasePath := filepath.ToSlash(absolutePath)
	volume := filepath.VolumeName(absolutePath)
	if len(volume) == 2 && volume[1] == ':' {
		databasePath = "/" + databasePath
	}
	dsn := url.URL{Scheme: "file", Path: databasePath, RawQuery: fmt.Sprintf("_pragma=busy_timeout(%d)&_pragma=foreign_keys(1)", options.BusyTimeout/time.Millisecond)}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS rounds (
			id INTEGER PRIMARY KEY,
			started_at TEXT NOT NULL,
			controller TEXT NOT NULL,
			group_name TEXT NOT NULL,
			test_url TEXT NOT NULL,
			timeout_ms INTEGER NOT NULL,
			threshold_ms INTEGER NOT NULL,
			cur_node TEXT NOT NULL,
			candidate TEXT NOT NULL,
			status TEXT NOT NULL,
			decision TEXT NOT NULL,
			switch_result TEXT NOT NULL,
			error TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS stability_states (
			controller TEXT NOT NULL,
			group_name TEXT NOT NULL,
			state_json TEXT NOT NULL,
			PRIMARY KEY (controller, group_name)
		);
		CREATE TABLE IF NOT EXISTS stability_rounds (
			round_id INTEGER PRIMARY KEY REFERENCES rounds(id),
			mode TEXT NOT NULL,
			parameters_json TEXT NOT NULL,
			evaluation_json TEXT NOT NULL,
			confirmed_node TEXT NOT NULL,
			switched_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS rounds_context_time ON rounds (controller, group_name, test_url, timeout_ms, started_at);
		CREATE TABLE IF NOT EXISTS measurements (
			round_id INTEGER NOT NULL REFERENCES rounds(id),
			node TEXT NOT NULL,
			status TEXT NOT NULL,
			delay_ms INTEGER,
			PRIMARY KEY (round_id, node)
		);
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// insertRound 在调用方的事务中写入原始摘要和节点记录。
func insertRound(tx *sql.Tx, options Config, round roundResult) (int64, error) {
	result, err := tx.Exec(`
		INSERT INTO rounds (
			started_at, controller, group_name, test_url, timeout_ms, threshold_ms,
			cur_node, candidate, status, decision, switch_result, error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, round.StartedAt, options.Mihomo.Controller, options.Mihomo.Group, options.Mihomo.TestURL, options.Mihomo.TimeoutMS, options.Stability.AcceptableMS,
		round.CurNode, round.Candidate, round.Status, round.Decision, round.SwitchResult, round.Error)
	if err != nil {
		return 0, err
	}

	roundID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, measurement := range round.measurements {
		var delay any
		if measurement.status == "ok" {
			delay = measurement.delay
		}

		if _, err := tx.Exec(`
			INSERT INTO measurements (round_id, node, status, delay_ms) VALUES (?, ?, ?, ?)
		`, roundID, measurement.name, measurement.status, delay); err != nil {
			return 0, fmt.Errorf("写入节点测速记录: %w", err)
		}
	}
	return roundID, nil
}

// loadStabilityState 只读取本控制器与策略组的状态，模式和参数差异由算法指纹检测。
func loadStabilityState(db *sql.DB, options Config) (StabilityState, error) {
	var data string
	err := db.QueryRow("SELECT state_json FROM stability_states WHERE controller = ? AND group_name = ?", options.Mihomo.Controller, options.Mihomo.Group).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return StabilityState{}, nil
	}
	if err != nil {
		return StabilityState{}, err
	}
	var state StabilityState
	if err := json.Unmarshal([]byte(data), &state); err != nil {
		return StabilityState{}, fmt.Errorf("稳定性状态损坏: %w", err)
	}
	return state, nil
}

func writeStabilityState(tx *sql.Tx, options Config, state StabilityState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO stability_states (controller, group_name, state_json) VALUES (?, ?, ?)
		ON CONFLICT(controller, group_name) DO UPDATE SET state_json = excluded.state_json`, options.Mihomo.Controller, options.Mihomo.Group, string(data))
	return err
}

// saveStabilityCheckpoint 在网络操作前落盘未完成标记，崩溃或中断后不得衔接连续次数。
func saveStabilityCheckpoint(db *sql.DB, options Config, state StabilityState) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeStabilityState(tx, options, state); err != nil {
		return err
	}
	return tx.Commit()
}

// saveStabilityRound 原子保存原始测速、完整评分、决策、参数与连续状态。
// round.ID 为零时插入，之后更新执行结果；失败会回滚整次操作。
func saveStabilityRound(db *sql.DB, options Config, round *roundResult, state StabilityState) error {
	parameters, err := json.Marshal(options.Stability)
	if err != nil {
		return err
	}
	evaluation, err := json.Marshal(round.Evaluation)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := round.ID
	if id == 0 {
		id, err = insertRound(tx, options, *round)
	} else {
		_, err = tx.Exec("UPDATE rounds SET switch_result = ?, error = ? WHERE id = ?", round.SwitchResult, round.Error, id)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO stability_rounds (round_id, mode, parameters_json, evaluation_json, confirmed_node, switched_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(round_id) DO UPDATE SET
		evaluation_json = excluded.evaluation_json, confirmed_node = excluded.confirmed_node, switched_at = excluded.switched_at`,
		id, options.mode(), string(parameters), string(evaluation), round.ConfirmedNode, round.SwitchedAt)
	if err != nil {
		return err
	}
	if err := writeStabilityState(tx, options, state); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	round.ID = id
	return nil
}

// loadStabilityHistory 复用 V1 原始延迟，排除整轮异常和本轮，不依赖旧 threshold_ms。
// 先按真实时间选择窗口再读节点明细，避免 RFC3339 可变小数位的字符串排序误差。
func loadStabilityHistory(db *sql.DB, options Config, before time.Time) ([]StabilityRound, error) {
	rows, err := db.Query(`SELECT id, started_at FROM rounds
		WHERE controller = ? AND group_name = ? AND test_url = ? AND timeout_ms = ?
		AND status IN ('ok', 'no_valid_delay') AND julianday(started_at) <= julianday(?)`,
		options.Mihomo.Controller, options.Mihomo.Group, options.Mihomo.TestURL, options.Mihomo.TimeoutMS, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	type historyEntry struct {
		id        int64
		startedAt time.Time
	}
	var entries []historyEntry
	for rows.Next() {
		var id int64
		var rawTime string
		if err := rows.Scan(&id, &rawTime); err != nil {
			rows.Close()
			return nil, err
		}
		startedAt, err := time.Parse(time.RFC3339Nano, rawTime)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("历史轮次 %d 时间无效: %w", id, err)
		}
		if startedAt.Before(before) {
			entries = append(entries, historyEntry{id: id, startedAt: startedAt})
		}
	}
	readErr := rows.Err()
	rows.Close()
	if readErr != nil {
		return nil, readErr
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].startedAt.Equal(entries[j].startedAt) {
			return entries[i].id > entries[j].id
		}
		return entries[i].startedAt.After(entries[j].startedAt)
	})
	if len(entries) > options.Stability.HistoryRounds {
		entries = entries[:options.Stability.HistoryRounds]
	}
	history := make([]StabilityRound, 0, len(entries))
	for _, entry := range entries {
		round := StabilityRound{StartedAt: entry.startedAt, Context: options.measurementContext(), BatchOK: true,
			Nodes: []string{}, Results: map[string]StabilityMeasurement{}}
		results, err := db.Query("SELECT node, status, delay_ms FROM measurements WHERE round_id = ? ORDER BY node", entry.id)
		if err != nil {
			return nil, err
		}
		for results.Next() {
			var name, status string
			var delay sql.NullInt64
			if err := results.Scan(&name, &status, &delay); err != nil {
				results.Close()
				return nil, err
			}
			round.Nodes = append(round.Nodes, name)
			round.Results[name] = StabilityMeasurement{Status: status, DelayMS: int(delay.Int64)}
		}
		readErr := results.Err()
		results.Close()
		if readErr != nil {
			return nil, readErr
		}
		history = append(history, round)
	}
	return history, nil
}
