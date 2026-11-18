package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

type config struct {
	controller string
	group      string
	testURL    string
	timeout    int
	threshold  int
	dbPath     string
	secretFile string
}

type roundResult struct {
	ID           int64
	StartedAt    string
	Group        string
	CurNode      string
	Candidate    string
	Status       string
	Decision     string
	SwitchResult string
	Error        string
	measurements []measurement
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 在前台定期测速和切换，收到中断信号后结束。
func run() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var options config
	interval := flag.Duration("interval", 3*time.Minute, "测速间隔，例如 3m")
	flag.StringVar(&options.controller, "controller", "http://127.0.0.1:9097", "Mihomo 控制接口地址")
	flag.StringVar(&options.group, "group", "Proxies", "目标策略组")
	flag.StringVar(&options.testURL, "test-url", "https://www.gstatic.com/generate_204", "测速地址")
	flag.IntVar(&options.timeout, "timeout-ms", 5000, "Mihomo 测速超时毫秒数")
	flag.IntVar(&options.threshold, "threshold-ms", 100, "达标延迟上限，严格小于该值")
	flag.StringVar(&options.dbPath, "db", filepath.Join(home, "Library", "Application Support", "mihomo-node-picker", "history.db"), "SQLite 历史文件")
	flag.StringVar(&options.secretFile, "secret-file", "", "保存 Mihomo 鉴权密钥的文件")
	flag.Parse()

	if flag.NArg() != 0 || *interval <= 0 || options.timeout < 1 || options.timeout > 65535 || options.threshold < 1 ||
		strings.TrimSpace(options.group) == "" || options.dbPath == "" ||
		!validateURL(options.controller, true) || !validateURL(options.testURL, false) {
		return fmt.Errorf("参数无效，请用 -help 查看配置项")
	}
	options.controller = strings.TrimRight(options.controller, "/")

	secret := os.Getenv("MIHOMO_SECRET")
	if options.secretFile != "" {
		content, err := os.ReadFile(options.secretFile)
		if err != nil {
			return fmt.Errorf("无法读取 Mihomo 密钥文件: %w", err)
		}
		secret = strings.TrimSpace(string(content))
		if secret == "" {
			return fmt.Errorf("Mihomo 密钥文件为空")
		}
	}

	db, err := openHistory(options.dbPath)
	if err != nil {
		return fmt.Errorf("打开 SQLite 历史文件: %w", err)
	}
	defer db.Close()

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()

	client := mihomoClient{
		baseURL: options.controller,
		secret:  secret,
		http: &http.Client{
			Transport: transport,
			Timeout:   time.Duration(options.timeout)*time.Millisecond + 5*time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if _, err := fmt.Fprintf(os.Stdout, "自动优选已启动 · 策略组 %s · 每 %s 测速 · Ctrl+C 停止\n", options.group, *interval); err != nil {
		return err
	}

	outputInfo, err := os.Stdout.Stat()
	if err != nil {
		return err
	}
	refreshStatus := outputInfo.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"

	nextRound := time.Now().Add(*interval)
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	// 顺序执行各轮测速，避免上一轮尚未结束时启动下一轮。
	for ctx.Err() == nil {
		if _, err := fmt.Fprintln(os.Stdout, "正在测速…"); err != nil {
			return err
		}
		round, err := runRound(ctx, db, client, options)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		if err := printRound(os.Stdout, round, options.threshold); err != nil {
			return err
		}

		scheduledAt, err := waitForNextRound(ctx, os.Stdout, ticker.C, nextRound, refreshStatus)
		if err != nil {
			return err
		}
		nextRound = scheduledAt.Add(*interval)
	}
	_, err = fmt.Fprintln(os.Stdout, "测速已停止")
	return err
}

// runRound 测速一轮并保存结果。Mihomo 接口异常记入历史，下一轮继续尝试。
func runRound(ctx context.Context, db *sql.DB, client mihomoClient, options config) (roundResult, error) {
	round := roundResult{
		StartedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		Group:        options.group,
		Status:       "ok",
		SwitchResult: "skipped",
	}
	measureErr := client.measure(ctx, options, &round)
	if ctx.Err() != nil {
		return round, nil
	}
	if measureErr != nil {
		round.Status = "api_error"
		round.Decision = "measurement_unavailable"
		round.Error = measureErr.Error()
	} else {
		round.Candidate = pickCandidate(round.measurements, options.threshold)
		if round.Candidate == "" {
			round.Status = "no_valid_delay"
		}
		round.Decision = switchDecision(round.CurNode, round.Candidate, round.measurements, options.threshold)
	}

	if round.Decision == "switch_required" || round.Decision == "prefer_lower_traffic" {
		round.SwitchResult = "pending"
	}
	roundID, err := saveRound(db, options, round)
	if err != nil {
		return round, fmt.Errorf("保存本轮测速历史: %w", err)
	}
	round.ID = roundID
	if round.SwitchResult == "pending" {
		round.SwitchResult, err = client.switchNode(ctx, options.group, round.CurNode, round.Candidate)
		if err != nil {
			round.Error = err.Error()
		}
		if err := saveSwitchResult(db, round); err != nil {
			return round, fmt.Errorf("保存切换结果: %w", err)
		}
	}
	return round, nil
}
