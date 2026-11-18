package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"time"
)

type roundResult struct {
	ID                int64
	StartedAt         string
	Group             string
	CurNode           string
	CurNodeObservedAt time.Time
	Candidate         string
	Status            string
	Decision          string
	SwitchResult      string
	Error             string
	measurements      []measurement
	Nodes             []string
	Evaluation        StabilityEvaluation
	ConfirmedNode     string
	SwitchedAt        string
	Mode              string
	FinishedAt        time.Time
	Elapsed           time.Duration
	FinalState        StabilityState
	FlowError         string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 在前台定期测速和切换，收到中断信号后结束。
func run() error {
	configPath := flag.String("config", "", "配置文件路径，默认查找工作目录及可执行文件目录的 config.yaml")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("不支持位置参数，请使用 -config 指定配置文件")
	}
	options, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	secret, err := options.ReadSecret()
	if err != nil {
		return err
	}

	db, err := openHistory(options.Database)
	if err != nil {
		return fmt.Errorf("打开 SQLite 历史文件: %w", err)
	}
	defer db.Close()

	state, err := loadStabilityState(db, options)
	if err != nil {
		return fmt.Errorf("读取稳定性状态: %w", err)
	}
	picker, err := NewStabilityPicker(options.Stability, options.Runtime.Interval, state)
	if err != nil {
		return err
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()

	client := mihomoClient{
		baseURL: options.Mihomo.Controller,
		secret:  secret,
		http: &http.Client{
			Transport: transport,
			Timeout:   options.Mihomo.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := printStartup(os.Stdout, options); err != nil {
		return err
	}

	outputInfo, err := os.Stdout.Stat()
	if err != nil {
		return err
	}
	refreshStatus := outputInfo.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"

	nextRound := time.Now().Add(options.Runtime.Interval)
	ticker := time.NewTicker(options.Runtime.Interval)
	defer ticker.Stop()

	// 顺序执行各轮测速，避免上一轮尚未结束时启动下一轮。
	for ctx.Err() == nil {
		if _, err := fmt.Fprintln(os.Stdout, "正在测速…"); err != nil {
			return err
		}
		round, roundErr := runRound(ctx, db, client, options, picker)
		if err := printRound(os.Stdout, round, options.Stability); err != nil {
			return err
		}
		if roundErr != nil {
			return roundErr
		}
		if ctx.Err() != nil {
			break
		}

		scheduledAt, err := waitForNextRound(ctx, os.Stdout, ticker.C, nextRound, refreshStatus)
		if err != nil {
			return err
		}
		nextRound = scheduledAt.Add(options.Runtime.Interval)
	}
	_, err = fmt.Fprintln(os.Stdout, "测速已停止")
	return err
}
