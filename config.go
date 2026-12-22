package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Config 是各模块共用的类型化配置。启动时加载一次，再按值传给各模块。
// 文件路径已转为绝对路径，时间字段已解析，配置中不保存真实密钥。
type Config struct {
	IncludeNames []string        `yaml:"include_names"`
	ExcludeNames []string        `yaml:"exclude_names"`
	Mihomo       MihomoConfig    `yaml:"mihomo"`
	Runtime      RuntimeConfig   `yaml:"runtime"`
	Database     DatabaseConfig  `yaml:"database"`
	Stability    StabilityConfig `yaml:"stability"`
}

type MihomoConfig struct {
	Controller      string        `yaml:"controller"`
	Group           string        `yaml:"group"`
	SecretFile      string        `yaml:"secret_file"`
	TestURL         string        `yaml:"test_url"`
	TimeoutMS       int           `yaml:"timeout_ms"`
	RequestTimeout  time.Duration `yaml:"request_timeout"`
	ReadbackTimeout time.Duration `yaml:"readback_timeout"`
}

type RuntimeConfig struct {
	Interval time.Duration `yaml:"interval"`
	Observe  bool          `yaml:"observe"`
}

type DatabaseConfig struct {
	Path        string        `yaml:"path"`
	BusyTimeout time.Duration `yaml:"busy_timeout"`
}

// defaultConfigYAML 与发布配置使用同一份来源，局部配置缺省字段从此补齐。
//
//go:embed config.yaml
var defaultConfigYAML []byte

// LoadConfig 加载应用配置，供主程序及其他模块共用。空 path 依次查找工作目录、
// 可执行文件目录的 config.yaml；显式指定的文件不存在则报错，不静默退回默认值。
// 支持局部覆盖默认配置，拒绝未知字段、重复键、多文档及 null 值；修改文件后重启生效。
func LoadConfig(path string) (Config, error) {
	if path == "" {
		var err error
		path, err = defaultConfigPath()
		if err != nil {
			return Config{}, err
		}
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("解析配置文件路径: %w", err)
	}
	data, err := os.ReadFile(absolutePath)
	if err != nil {
		return Config{}, fmt.Errorf("读取配置文件: %w", err)
	}
	var options Config
	if err := decodeConfig(defaultConfigYAML, &options); err != nil {
		return Config{}, fmt.Errorf("内置默认配置无效: %w", err)
	}
	if err := decodeConfig(data, &options); err != nil {
		return Config{}, fmt.Errorf("解析配置文件: %w", err)
	}
	options.Stability.IncludeNames = options.IncludeNames
	options.Stability.ExcludeNames = options.ExcludeNames
	options.Mihomo.Controller = strings.TrimRight(options.Mihomo.Controller, "/")
	options.Stability.RoundWeight = 1 - options.Stability.HistoryWeight
	if err := options.Validate(); err != nil {
		return Config{}, err
	}
	baseDir := filepath.Dir(absolutePath)
	options.Database.Path, err = resolveConfigPath(baseDir, options.Database.Path)
	if err != nil {
		return Config{}, err
	}
	if options.Mihomo.SecretFile != "" {
		options.Mihomo.SecretFile, err = resolveConfigPath(baseDir, options.Mihomo.SecretFile)
		if err != nil {
			return Config{}, err
		}
	}
	return options, nil
}

func defaultConfigPath() (string, error) {
	if _, err := os.Stat("config.yaml"); err == nil {
		return "config.yaml", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("检查工作目录配置文件: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(executable), "config.yaml"), nil
}

func decodeConfig(data []byte, options *Config) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return err
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("配置必须是非空的 YAML 映射")
	}
	if err := rejectNullConfig(&document); err != nil {
		return err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(options); err != nil {
		return err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("配置文件只能包含一个 YAML 文档")
	}
	return nil
}

func rejectNullConfig(node *yaml.Node) error {
	if node.Tag == "!!null" {
		return fmt.Errorf("配置第 %d 行不能使用 null 或空值", node.Line)
	}
	for _, child := range node.Content {
		if err := rejectNullConfig(child); err != nil {
			return err
		}
	}
	return nil
}

func resolveConfigPath(baseDir, path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	} else if strings.HasPrefix(path, "~") {
		return "", fmt.Errorf("文件路径仅支持 ~/ 形式的主目录展开")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(baseDir, path)
	}
	return filepath.Clean(path), nil
}

// Validate 校验网络地址、时间及算法参数；配置错误必须在连接接口或创建数据库前发现。
func (options Config) Validate() error {
	if (!validateURL(options.Mihomo.Controller, true) && !validNamedPipeController(options.Mihomo.Controller)) || !validateURL(options.Mihomo.TestURL, false) ||
		strings.TrimSpace(options.Mihomo.Group) == "" {
		return fmt.Errorf("mihomo 的 controller、group 或 test_url 无效")
	}
	if options.Mihomo.TimeoutMS < 1 || options.Mihomo.TimeoutMS > 65535 ||
		options.Mihomo.RequestTimeout <= time.Duration(options.Mihomo.TimeoutMS)*time.Millisecond || options.Mihomo.ReadbackTimeout <= 0 {
		return fmt.Errorf("mihomo 超时无效，request_timeout 必须大于 timeout_ms")
	}
	if options.Runtime.Interval <= 0 || strings.TrimSpace(options.Database.Path) == "" ||
		options.Database.BusyTimeout < time.Millisecond || options.Database.BusyTimeout/time.Millisecond > 2147483647 {
		return fmt.Errorf("runtime.interval、database.path 或 database.busy_timeout 无效")
	}
	return options.Stability.Validate()
}

// ReadSecret 在启动时读取独立密钥，避免配置快照、数据库或日志携带真实凭据。
// 配置了 secret_file 时以文件为准；留空时读取 MIHOMO_SECRET。
func (options Config) ReadSecret() (string, error) {
	if options.Mihomo.SecretFile == "" {
		return strings.TrimSpace(os.Getenv("MIHOMO_SECRET")), nil
	}
	content, err := os.ReadFile(options.Mihomo.SecretFile)
	if err != nil {
		return "", fmt.Errorf("无法读取 Mihomo 密钥文件: %w", err)
	}
	secret := strings.TrimSpace(string(content))
	if secret == "" {
		return "", fmt.Errorf("Mihomo 密钥文件为空")
	}
	return secret, nil
}

func (options Config) measurementContext() StabilityContext {
	return StabilityContext{Controller: options.Mihomo.Controller, Group: options.Mihomo.Group, TestURL: options.Mihomo.TestURL, TimeoutMS: options.Mihomo.TimeoutMS}
}

func (options Config) mode() string {
	if options.Runtime.Observe {
		return "observe"
	}
	return "live"
}
