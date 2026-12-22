package main

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func writeTestConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigDefaultsAndOverrides(t *testing.T) {
	options, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// 发布配置关闭倍率偏好，并将自动冷却覆盖为3分钟。
	expectedStability := DefaultStabilityConfig()
	expectedStability.SwitchCooldown = 3 * time.Minute
	expectedStability.PreferLowMultiplier = false
	expectedStability.IncludeNames = []string{}
	expectedStability.ExcludeNames = []string{}
	if !reflect.DeepEqual(options.Stability, expectedStability) || options.Runtime.Interval != time.Minute ||
		options.Mihomo.RequestTimeout != 10*time.Second || options.Database.BusyTimeout != 5*time.Second {
		t.Fatalf("发布配置与既有默认行为不一致: %+v", options)
	}
	path := writeTestConfig(t, `
mihomo:
  controller: http://localhost:9098/
  secret_file: ""
  readback_timeout: 2s
runtime:
  interval: 1m
  observe: true
database:
  path: data/history.db
  busy_timeout: 2s
stability:
  prefer_low_multiplier: true
  include_names: ["新加坡", "日本"]
  exclude_names: ["香港"]
  history_weight: 0.8
  reliable_rate: 0
  min_score_gap: 0
`)
	options, err = LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if options.Mihomo.Controller != "http://localhost:9098" || options.Mihomo.Group != "Proxies" ||
		options.Runtime.Interval != time.Minute || !options.Runtime.Observe || options.Database.BusyTimeout != 2*time.Second ||
		options.Database.Path != filepath.Join(filepath.Dir(path), "data", "history.db") ||
		!options.Stability.PreferLowMultiplier || !reflect.DeepEqual(options.Stability.IncludeNames, []string{"新加坡", "日本"}) ||
		!reflect.DeepEqual(options.Stability.ExcludeNames, []string{"香港"}) || math.Abs(options.Stability.RoundWeight-.2) > 1e-12 || options.Stability.ReliableRate != 0 || options.Stability.MinScoreGap != 0 {
		t.Fatalf("覆盖、缺省、显式零值或路径解析错误: %+v", options)
	}
}

func TestLoadConfigRejectsInvalid(t *testing.T) {
	for _, test := range []struct{ name, content string }{
		{"空文件", ""},
		{"数组", "[1, 2]"},
		{"未知配置组", "unknown: true"},
		{"字段拼错", "runtime:\n  interva: 3m"},
		{"重复字段", "runtime:\n  observe: true\n  observe: false"},
		{"空值", "runtime:\n  interval:"},
		{"null", "runtime: null"},
		{"多文档", "runtime: {}\n---\nruntime: {}"},
		{"无效时间", "runtime:\n  interval: tomorrow"},
		{"非正间隔", "runtime:\n  interval: 0s"},
		{"带凭据地址", "mihomo:\n  controller: http://user:pass@localhost:9097"},
		{"空筛选词", "stability:\n  include_names: [' ']"},
		{"空组", "mihomo:\n  group: ' '"},
		{"HTTP超时过短", "mihomo:\n  request_timeout: 5s"},
		{"回读超时无效", "mihomo:\n  readback_timeout: 0s"},
		{"空数据库路径", "database:\n  path: ''"},
		{"锁等待小于毫秒", "database:\n  busy_timeout: 1ns"},
		{"锁等待溢出", "database:\n  busy_timeout: 100000h"},
		{"不支持用户路径", "database:\n  path: '~another/history.db'"},
		{"历史权重超范围", "stability:\n  history_weight: 1.1"},
		{"禁止单独本轮权重", "stability:\n  round_weight: 0.4"},
		{"NaN", "stability:\n  reliable_rate: .nan"},
		{"无限倍数", "stability:\n  severe_upper_multiplier: .inf"},
		{"跨轮间隔倍数过小", "stability:\n  max_round_gap_factor: 0.5"},
		{"严重变慢门槛无效", "stability:\n  severe_min_delay_ms: 0"},
		{"负冷却时间", "stability:\n  switch_cooldown: -1m"},
		{"负外部暂停时间", "stability:\n  external_switch_pause: -1m"},
		{"样本多于窗口", "stability:\n  history_rounds: 4\n  min_samples: 5"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if options, err := LoadConfig(writeTestConfig(t, test.content)); err == nil {
				t.Fatalf("配置应拒绝: %+v", options)
			}
		})
	}
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("显式指定文件缺失时不得静默使用默认配置")
	}
}

func TestConfigPathsAndSecret(t *testing.T) {
	path := writeTestConfig(t, "mihomo:\n  secret_file: credentials/mihomo.secret\ndatabase:\n  path: '~/test-history.db'\n")
	options, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if options.Database.Path != filepath.Join(home, "test-history.db") ||
		options.Mihomo.SecretFile != filepath.Join(filepath.Dir(path), "credentials", "mihomo.secret") {
		t.Fatalf("路径应基于配置目录、主目录解析: %+v", options)
	}
	// 仅验证密钥读取优先级，不使用任何真实凭据，也不连接接口。
	t.Setenv("MIHOMO_SECRET", "offline-env-token")
	if _, err := options.ReadSecret(); err == nil {
		t.Fatal("指定文件缺失时不得悄悄改用环境变量")
	}
	if err := os.MkdirAll(filepath.Dir(options.Mihomo.SecretFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(options.Mihomo.SecretFile, []byte("  offline-file-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	secret, err := options.ReadSecret()
	if err != nil || secret != "offline-file-token" {
		t.Fatal("应优先从指定文件读取", err)
	}
	if err := os.WriteFile(options.Mihomo.SecretFile, []byte(" \n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := options.ReadSecret(); err == nil {
		t.Fatal("空密钥文件应报错")
	}
	options.Mihomo.SecretFile = ""
	secret, err = options.ReadSecret()
	if err != nil || secret != "offline-env-token" {
		t.Fatal("未指定文件时应读取环境变量", err)
	}
}

func TestLoadConfigDefaultLookupAndIsolation(t *testing.T) {
	defaults, err := LoadConfig("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("runtime:\n  observe: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	options, err := LoadConfig("")
	if err != nil || !options.Runtime.Observe || options.Mihomo.SecretFile != filepath.Join(dir, "mihomo.secret") {
		t.Fatalf("应自动加载工作目录配置: %+v %v", options, err)
	}
	if err := os.WriteFile(path, []byte("runtime:\n  interval: 2m\n"), 0600); err != nil {
		t.Fatal(err)
	}
	other, err := LoadConfig(path)
	if err != nil || other.Runtime.Observe != defaults.Runtime.Observe || other.Runtime.Interval != 2*time.Minute || !options.Runtime.Observe {
		t.Fatalf("每次加载应独立，不受前次值污染: %+v %v", other, err)
	}
}
