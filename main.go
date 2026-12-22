package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

var errInstanceRunning = errors.New("优选程序已在运行，请先停止原实例")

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
		reportRunError(err)
		os.Exit(1)
	}
}

// run 在前台定期测速和切换，收到中断信号后结束。
func run() error {
	configPath := flag.String("config", "", "配置文件路径，默认查找工作目录及可执行文件目录的 config.yaml")
	background := flag.Bool("background", false, "静默后台启动，输出写入数据库同目录的 picker.log")
	waitReady := flag.Bool("wait-ready", false, "等待 Mihomo 控制接口和策略组就绪后开始测速")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("不支持位置参数，请使用 -config 指定配置文件")
	}
	options, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	// 菜单栏选择独立保存为应用偏好，只覆盖本次子进程，不改写用户配置。
	if preference := os.Getenv("MIHOMO_PICKER_PREFER_LOW_MULTIPLIER"); preference != "" {
		preferLowMultiplier, err := strconv.ParseBool(preference)
		if err != nil {
			return fmt.Errorf("菜单栏模式无效: %w", err)
		}
		options.Stability.PreferLowMultiplier = preferLowMultiplier
	}
	if raw, ok := os.LookupEnv("MIHOMO_PICKER_NAME_FILTER"); ok {
		if err := applyNameFilter(&options, raw); err != nil {
			return err
		}
	}
	if *background {
		return startBackground(*configPath, options, *waitReady)
	}
	return runWithLock(options, *waitReady)
}

// applyNameFilter 应用菜单栏保存的筛选偏好，空列表表示不限制。
func applyNameFilter(options *Config, raw string) error {
	var filter struct {
		Include []string `json:"include"`
		Exclude []string `json:"exclude"`
	}
	if err := json.Unmarshal([]byte(raw), &filter); err != nil || filter.Include == nil || filter.Exclude == nil {
		return fmt.Errorf("菜单栏节点筛选设置无效")
	}
	options.Stability.IncludeNames = filter.Include
	options.Stability.ExcludeNames = filter.Exclude
	return options.Stability.Validate()
}

func runWithLock(options Config, waitReady bool) error {
	lock, err := lockInstance()
	if err != nil {
		if runtime.GOOS == "windows" && errors.Is(err, errInstanceRunning) {
			return nil
		}
		return err
	}
	defer lock.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runInteractive(ctx, options, waitReady)
}

func runPicker(ctx context.Context, options Config, waitReady bool, output io.Writer, refreshStatus bool, publish func(menuStatus), ready func() error) error {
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
		baseURL: configureController(transport, options.Mihomo.Controller),
		secret:  secret,
		http: &http.Client{
			Transport: transport,
			Timeout:   options.Mihomo.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}

	if err := printStartup(output, options); err != nil {
		return err
	}
	if ready != nil {
		if err := ready(); err != nil {
			return err
		}
	}
	status := menuStatus{Phase: "starting", Observe: options.Runtime.Observe, PreferLowMultiplier: options.Stability.PreferLowMultiplier, IncludeNames: options.Stability.IncludeNames, ExcludeNames: options.Stability.ExcludeNames, onPublish: publish}
	status.publish()
	if waitReady {
		if err := waitForMihomo(ctx, client, options.Mihomo.Group, &status, output); err != nil {
			if ctx.Err() != nil {
				_, err := fmt.Fprintln(output, "测速已停止")
				return err
			}
			return err
		}
	}
	nextRound := time.Now().Add(options.Runtime.Interval)
	ticker := time.NewTicker(options.Runtime.Interval)
	defer ticker.Stop()

	// 顺序执行各轮测速，避免上一轮尚未结束时启动下一轮。
	for ctx.Err() == nil {
		status.Phase = "measuring"
		status.NextRound = ""
		status.publish()
		if _, err := fmt.Fprintln(output, "正在测速…"); err != nil {
			return err
		}
		round, roundErr := runRound(ctx, db, client, options, picker)
		status.NextRound = nextRound.Format(time.RFC3339)
		status.finishRound(round)
		if err := printRound(output, round, options.Stability); err != nil {
			return err
		}
		if roundErr != nil {
			return roundErr
		}
		if ctx.Err() != nil {
			break
		}

		scheduledAt, err := waitForNextRound(ctx, output, ticker.C, nextRound, refreshStatus)
		if err != nil {
			return err
		}
		nextRound = scheduledAt.Add(options.Runtime.Interval)
	}
	_, err = fmt.Fprintln(output, "测速已停止")
	return err
}
