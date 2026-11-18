package main

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func openHistory(path string) (*sql.DB, error) {
	absolutePath, err := filepath.Abs(path)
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

	dsn := url.URL{Scheme: "file", Path: absolutePath, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"}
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

// saveRound 将一轮的摘要和节点结果作为一个事务写入。
func saveRound(db *sql.DB, options config, round roundResult) (int64, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	result, err := tx.Exec(`
		INSERT INTO rounds (
			started_at, controller, group_name, test_url, timeout_ms, threshold_ms,
			cur_node, candidate, status, decision, switch_result, error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, round.StartedAt, options.controller, options.group, options.testURL, options.timeout, options.threshold,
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
	return roundID, tx.Commit()
}

// saveSwitchResult 更新已记录的切换尝试，保留原节点与候选供核对。
func saveSwitchResult(db *sql.DB, round roundResult) error {
	_, err := db.Exec("UPDATE rounds SET switch_result = ?, error = ? WHERE id = ?", round.SwitchResult, round.Error, round.ID)
	return err
}
