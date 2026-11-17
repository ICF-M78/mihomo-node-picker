package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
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

type observation struct {
	ID           int64  `json:"round_id"`
	StartedAt    string `json:"started_at"`
	Group        string `json:"group"`
	CurNode      string `json:"cur_node"`
	Candidate    string `json:"candidate"`
	Status       string `json:"status"`
	Decision     string `json:"decision"`
	Error        string `json:"error,omitempty"`
	measurements []measurement
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 执行并记录一轮观察。Mihomo 接口异常也会写入历史，再以非零状态退出。
func run() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var options config
	flag.StringVar(&options.controller, "controller", "http://127.0.0.1:9097", "Mihomo 控制接口地址")
	flag.StringVar(&options.group, "group", "Proxies", "目标策略组")
	flag.StringVar(&options.testURL, "test-url", "https://www.gstatic.com/generate_204", "测速地址")
	flag.IntVar(&options.timeout, "timeout-ms", 5000, "Mihomo 测速超时毫秒数")
	flag.IntVar(&options.threshold, "threshold-ms", 100, "达标延迟上限，严格小于该值")
	flag.StringVar(&options.dbPath, "db", filepath.Join(home, "Library", "Application Support", "mihomo-node-picker", "history.db"), "SQLite 历史文件")
	flag.StringVar(&options.secretFile, "secret-file", "", "保存 Mihomo 鉴权密钥的文件")
	flag.Parse()

	if flag.NArg() != 0 || options.timeout < 1 || options.timeout > 65535 || options.threshold < 1 ||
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

	round := observation{
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Group:     options.group,
		Status:    "ok",
	}
	measureErr := client.measure(options, &round)
	if measureErr != nil {
		round.Status = "api_error"
		round.Decision = "measurement_unavailable"
		round.Error = measureErr.Error()
	} else {
		round.Candidate = pickCandidate(round.measurements, options.threshold)
		if round.Candidate == "" {
			round.Status = "no_valid_delay"
		}
		round.Decision = observeDecision(round.CurNode, round.Candidate, round.measurements, options.threshold)
	}

	round.ID, err = saveObservation(db, options, round)
	if err != nil {
		return fmt.Errorf("保存本轮测速历史: %w", err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(round); err != nil {
		return err
	}
	return measureErr
}
