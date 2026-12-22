package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// StabilityConfig 是稳定性算法参数，默认值来自伪代码，支持运行时配置。
type StabilityConfig struct {
	IncludeNames          []string      `yaml:"include_names"`
	ExcludeNames          []string      `yaml:"exclude_names"`
	PreferLowMultiplier   bool          `yaml:"prefer_low_multiplier"` // true 优先无三倍标记节点；false 按评分公平竞争。
	LowLatencyMS          int           `yaml:"low_latency_ms"`
	AcceptableMS          int           `yaml:"acceptable_ms"`
	HistoryRounds         int           `yaml:"history_rounds"`
	MinSamples            int           `yaml:"min_samples"`
	ReliableRate          float64       `yaml:"reliable_rate"`
	HistoryWeight         float64       `yaml:"history_weight"`
	RoundWeight           float64       `yaml:"-"`
	MinScoreGap           float64       `yaml:"min_score_gap"`
	ConsecutiveRounds     int           `yaml:"consecutive_rounds"`
	MinImprovementMS      int           `yaml:"min_improvement_ms"`
	MinImprovementRate    float64       `yaml:"min_improvement_rate"`
	SevereImprovement     float64       `yaml:"severe_improvement_rate"`
	SevereMinDelayMS      int           `yaml:"severe_min_delay_ms"`
	SevereUpperMultiplier float64       `yaml:"severe_upper_multiplier"`
	MaxRoundGapFactor     float64       `yaml:"max_round_gap_factor"`
	SwitchCooldown        time.Duration `yaml:"switch_cooldown"`
	ExternalSwitchPause   time.Duration `yaml:"external_switch_pause"`
}

// DefaultStabilityConfig 返回 60/40 默认参数，并按最新要求设置两种9分钟切换限制。
func DefaultStabilityConfig() StabilityConfig {
	return StabilityConfig{
		PreferLowMultiplier: true, LowLatencyMS: 100, AcceptableMS: 160, HistoryRounds: 20, MinSamples: 5,
		ReliableRate: .8, HistoryWeight: .6, RoundWeight: .4, MinScoreGap: 10,
		ConsecutiveRounds: 2, MinImprovementMS: 30, MinImprovementRate: .3,
		SevereImprovement: .5, SevereMinDelayMS: 300, SevereUpperMultiplier: 2, MaxRoundGapFactor: 1.5,
		SwitchCooldown: 9 * time.Minute, ExternalSwitchPause: 9 * time.Minute,
	}
}

// Validate 在创建算法时校验参数，拒绝 NaN 和无穷值。
func (options StabilityConfig) Validate() error {
	for _, word := range append(slices.Clone(options.IncludeNames), options.ExcludeNames...) {
		if strings.TrimSpace(word) == "" {
			return fmt.Errorf("节点名称筛选词不能为空")
		}
	}
	if options.LowLatencyMS <= 0 || options.AcceptableMS <= options.LowLatencyMS ||
		options.HistoryRounds < 1 || options.MinSamples < 1 || options.MinSamples > options.HistoryRounds ||
		options.ConsecutiveRounds < 1 || options.MinImprovementMS < 0 || options.SevereMinDelayMS < 1 {
		return fmt.Errorf("稳定性参数中的延迟、窗口、样本或连续轮数无效")
	}
	if options.SwitchCooldown < 0 || options.ExternalSwitchPause < 0 {
		return fmt.Errorf("自动切换冷却与外部切换暂停时间不能为负数")
	}
	for _, ratio := range []float64{options.ReliableRate, options.HistoryWeight, options.RoundWeight,
		options.MinImprovementRate, options.SevereImprovement} {
		if math.IsNaN(ratio) || ratio < 0 || ratio > 1 {
			return fmt.Errorf("稳定性参数中的比例必须在 [0, 1] 内")
		}
	}
	if math.Abs(options.HistoryWeight+options.RoundWeight-1) > 1e-12 ||
		math.IsNaN(options.MinScoreGap) || math.IsInf(options.MinScoreGap, 0) || options.MinScoreGap < 0 {
		return fmt.Errorf("评分权重之和必须为 1，最小分差必须为有限非负数")
	}
	if math.IsNaN(options.SevereUpperMultiplier) || math.IsInf(options.SevereUpperMultiplier, 0) || options.SevereUpperMultiplier < 1 ||
		math.IsNaN(options.MaxRoundGapFactor) || math.IsInf(options.MaxRoundGapFactor, 0) || options.MaxRoundGapFactor < 1 {
		return fmt.Errorf("严重变慢倍率和轮次间隔倍率必须为至少 1 的有限数")
	}
	return nil
}

// StabilityContext 是历史可复用的测速条件，不含鉴权密钥。
type StabilityContext struct {
	Controller string
	Group      string
	TestURL    string
	TimeoutMS  int
}

// StabilityMeasurement 是单节点原始记录：ok 且正延迟有效，missing/failed 计失败。
type StabilityMeasurement struct {
	Status  string
	DelayMS int
}

func (result StabilityMeasurement) valid() bool {
	return result.Status == "ok" && result.DelayMS > 0
}

// StabilityRound 保留实际测试清单；清单外节点不补失败，清单内缺结果按 missing 处理。
// BatchOK 仅表示取得有效批量响应，全组节点失败也应设为 true。
type StabilityRound struct {
	StartedAt time.Time
	Context   StabilityContext
	Nodes     []string
	Results   map[string]StabilityMeasurement
	BatchOK   bool
}

// StabilityInput 的 History 可无序，必须来自原始轮次；Evaluate 会排除本轮和异上下文记录。
// Mode 参与状态指纹，使用 live、observe 或 replay，算法本身不会发送请求。
type StabilityInput struct {
	Round             StabilityRound
	CurNode           string
	History           []StabilityRound
	Mode              string
	CurNodeObservedAt time.Time // 实际读取now的时间；离线输入省略时按轮次开始时间。
}

// StabilityScore 的空指针表示没有可计算的值，不能作为零分或零延迟解释。
type StabilityScore struct {
	Name              string
	HasThreeTimesMark bool
	RoundValid        bool
	DelayMS           *int
	Acceptable        bool
	RoundScore        *float64
	Samples           int
	AcceptableSamples int
	HistoryScore      *float64
	P50MS             *int
	P90MS             *int
	EnoughSamples     bool
	Reliable          bool
	CombinedScore     *float64
}

// StabilityKey 将连续轮数绑定到当前节点、目标及原因，避免交替候选累计。
type StabilityKey struct {
	CurNode string
	Target  string
	Reason  string
}

// StabilityState 可由调用方序列化持久化；恢复时必须同时恢复完整字段。
// Completed 表示上轮流程完成。调用方在落盘失败、轮次中断或执行结果未知时调用 Invalidate。
type StabilityState struct {
	Fingerprint          string
	ConfirmedNode        string
	LastStartedAt        time.Time
	LastNodes            []string
	Completed            bool
	Key                  StabilityKey
	Count                int
	LastAutoSwitchAt     time.Time // 已回读到自动切换目标的时间，用于重启后恢复冷却。
	LastExternalSwitchAt time.Time // 检测到外部切换的时间，同一节点不会重复延长暂停。
}

// StabilityDecision 分别保留正常候选与最终目标；保持时 Target 为空。
// Action: hold 保持、wait 等待连续轮数、suggest 建议切换；均不意味着已执行切换。
type StabilityDecision struct {
	Action          string
	Reason          string
	NormalCandidate string
	Target          string
	RecoveryPool    string
	Count           int
	BlockedUntil    time.Time // 非零表示自动切换受到时间限制，评分仍照常计算。
}

type StabilityEvaluation struct {
	Scores   []StabilityScore
	Decision StabilityDecision
	State    StabilityState
}

// StabilityPicker 封装纯评分和判断，不依赖 Mihomo、SQLite 或全局变量。
// 每轮只调用一次 Evaluate；不支持并发调用，同一轮重复提交会返回错误。
type StabilityPicker struct {
	options         StabilityConfig
	interval        time.Duration
	state           StabilityState
	hasObservedNode bool // 本次运行已读到节点；首次读取只建立基准，不推断停机期间的外部切换。
}

// NewStabilityPicker 使用参数及上次持久状态创建算法。interval 用于检测跨轮中断。
func NewStabilityPicker(options StabilityConfig, interval time.Duration, state StabilityState) (*StabilityPicker, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if interval <= 0 {
		return nil, fmt.Errorf("测速间隔必须大于零")
	}
	state.LastNodes = slices.Clone(state.LastNodes)
	return &StabilityPicker{options: options, interval: interval, state: state}, nil
}

// State 返回独立副本供持久化，不允许调用方通过切片修改内部状态。
func (picker *StabilityPicker) State() StabilityState {
	state := picker.state
	state.LastNodes = slices.Clone(state.LastNodes)
	return state
}

// Invalidate 在接口异常、执行失败、落盘失败或未完成轮次后打断连续状态。
// confirmedNode 为空表示当前节点未知，下轮必须重新读取 now。
func (picker *StabilityPicker) Invalidate(confirmedNode string) {
	picker.clearConsecutive()
	picker.state.ConfirmedNode = confirmedNode
	picker.state.Completed = false
}

// ConfirmNode 重建已确认节点基准并清零计数，空名称表示当前状态未知。
// 自动切换到目标应使用 ConfirmAutoSwitch，检测到外部切换应使用 ObserveExternalSwitch。
func (picker *StabilityPicker) ConfirmNode(name string) {
	picker.clearConsecutive()
	picker.state.ConfirmedNode = name
	if name == "" {
		picker.state.Completed = false
	}
}

// ConfirmAutoSwitch 记录回读已到达自动切换目标的事实并启动冷却。
// 即使 PUT 返回错误，也保留错误结果，同时按已确认到达的目标限制后续自动切换。
func (picker *StabilityPicker) ConfirmAutoSwitch(name string, at time.Time) {
	picker.ConfirmNode(name)
	if name != "" {
		picker.state.LastAutoSwitchAt = at
	}
}

// ObserveExternalSwitch 记录检测到的节点变化，暂停后续自动切换并清空连续次数。
func (picker *StabilityPicker) ObserveExternalSwitch(name string, at time.Time) {
	picker.ConfirmNode(name)
	if name != "" {
		picker.state.LastExternalSwitchAt = at
	}
}

// switchBlock 选择两个截止时间中较晚的一项；正好到期即可重新判断，0表示关闭对应限制。
func (picker *StabilityPicker) switchBlock(at time.Time) (string, time.Time) {
	var until time.Time
	reason := ""
	if !picker.state.LastAutoSwitchAt.IsZero() && picker.options.SwitchCooldown > 0 {
		until = picker.state.LastAutoSwitchAt.Add(picker.options.SwitchCooldown)
		reason = "自动切换冷却中"
	}
	if !picker.state.LastExternalSwitchAt.IsZero() && picker.options.ExternalSwitchPause > 0 {
		externalUntil := picker.state.LastExternalSwitchAt.Add(picker.options.ExternalSwitchPause)
		if externalUntil.After(until) {
			until = externalUntil
			reason = "外部切换暂停中"
		}
	}
	if at.Before(until) {
		return reason, until
	}
	return "", time.Time{}
}

// Evaluate 使用本轮之前的同测速上下文历史计算候选和判断，并推进连续状态。
// 整轮异常不生成逐节点评分；本轮历史只能由调用方在下一轮传入。
// 返回值供调用方原子保存，保存失败须 Invalidate，建议切换不直接触发任何请求。
func (picker *StabilityPicker) Evaluate(input StabilityInput) (StabilityEvaluation, error) {
	round := input.Round
	if round.StartedAt.IsZero() || input.Mode == "" {
		return StabilityEvaluation{}, fmt.Errorf("轮次开始时间和运行模式不能为空")
	}
	if !picker.state.LastStartedAt.IsZero() && !round.StartedAt.After(picker.state.LastStartedAt) {
		return StabilityEvaluation{}, fmt.Errorf("轮次必须严格递增，禁止重复判断或倒序执行")
	}
	if round.BatchOK && (input.CurNode == "" || round.Nodes == nil) {
		return StabilityEvaluation{}, fmt.Errorf("有效批量响应必须提供当前节点和测试清单")
	}
	if picker.hasObservedNode && picker.state.ConfirmedNode != "" && input.CurNode != "" && picker.state.ConfirmedNode != input.CurNode {
		observedAt := input.CurNodeObservedAt
		if observedAt.IsZero() {
			observedAt = round.StartedAt
		}
		picker.ObserveExternalSwitch(input.CurNode, observedAt)
	}
	if input.CurNode != "" {
		picker.hasObservedNode = true
	}
	nodes := normalizedStabilityNodes(round.Nodes)
	fingerprint := picker.fingerprint(input)
	gap := round.StartedAt.Sub(picker.state.LastStartedAt)
	if picker.state.Fingerprint != fingerprint || !slices.Equal(nodes, picker.state.LastNodes) ||
		!picker.state.Completed || float64(gap)/float64(picker.interval) > picker.options.MaxRoundGapFactor ||
		picker.state.ConfirmedNode == "" || picker.state.ConfirmedNode != input.CurNode {
		picker.clearConsecutive()
	}
	picker.state.ConfirmedNode = input.CurNode
	picker.state.Fingerprint = fingerprint
	picker.state.LastStartedAt = round.StartedAt
	picker.state.LastNodes = nodes
	picker.state.Completed = round.BatchOK

	if !round.BatchOK {
		decision := picker.hold("整轮接口异常")
		return StabilityEvaluation{Decision: decision, State: picker.State()}, nil
	}

	history := picker.historyBefore(round, input.History)
	scores := make([]StabilityScore, 0, len(nodes))
	for _, name := range nodes {
		scores = append(scores, picker.score(name, round.Results[name], history))
	}
	candidates := make([]StabilityScore, 0, len(scores))
	for _, score := range scores {
		if picker.eligibleNode(score.Name) {
			candidates = append(candidates, score)
		}
	}
	normal := normalStabilityCandidate(candidates, picker.options.PreferLowMultiplier)
	var decision StabilityDecision
	if reason, until := picker.switchBlock(round.StartedAt); reason != "" {
		// 时间限制覆盖故障恢复与严重变慢，期间不积累连续次数。
		decision = picker.hold(reason)
		decision.BlockedUntil = until
	} else {
		decision = picker.decide(input.CurNode, scores, candidates, normal)
	}
	if normal != nil {
		decision.NormalCandidate = normal.Name
	}
	return StabilityEvaluation{Scores: scores, Decision: decision, State: picker.State()}, nil
}

// eligibleNode 同时应用包含和排除规则，保留既有高倍率排除规则。
func (picker *StabilityPicker) eligibleNode(name string) bool {
	if excludedNode(name) {
		return false
	}
	for _, word := range picker.options.ExcludeNames {
		if strings.Contains(name, word) {
			return false
		}
	}
	if len(picker.options.IncludeNames) == 0 {
		return true
	}
	for _, word := range picker.options.IncludeNames {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}

func normalizedStabilityNodes(nodes []string) []string {
	result := slices.Clone(nodes)
	slices.Sort(result)
	return slices.Compact(result)
}

// fingerprint 区分测速条件、算法参数、运行模式和计划间隔；不把密钥放入状态。
func (picker *StabilityPicker) fingerprint(input StabilityInput) string {
	value := struct {
		Version  int
		Context  StabilityContext
		Options  StabilityConfig
		Mode     string
		Interval time.Duration
	}{2, input.Round.Context, picker.options, input.Mode, picker.interval}
	data, _ := json.Marshal(value) // 配置已校验为有限数，结构中没有不可序列化的类型。
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (picker *StabilityPicker) historyBefore(round StabilityRound, history []StabilityRound) []StabilityRound {
	var selected []StabilityRound
	for _, previous := range history {
		if previous.BatchOK && previous.Context == round.Context && !previous.StartedAt.IsZero() && previous.StartedAt.Before(round.StartedAt) {
			selected = append(selected, previous)
		}
	}
	sort.SliceStable(selected, func(i, j int) bool { return selected[i].StartedAt.After(selected[j].StartedAt) })
	if len(selected) > picker.options.HistoryRounds {
		selected = selected[:picker.options.HistoryRounds]
	}
	return selected
}

func (picker *StabilityPicker) score(name string, result StabilityMeasurement, history []StabilityRound) StabilityScore {
	options := picker.options
	score := StabilityScore{Name: name, HasThreeTimesMark: strings.Contains(name, "3x流量")}
	var successfulDelays []int
	for _, round := range history {
		if !slices.Contains(round.Nodes, name) {
			continue
		}
		score.Samples++
		previous := round.Results[name]
		if previous.valid() {
			successfulDelays = append(successfulDelays, previous.DelayMS)
			if previous.DelayMS <= options.AcceptableMS {
				score.AcceptableSamples++
			}
		}
	}
	slices.Sort(successfulDelays)
	score.P50MS = stabilityQuantile(successfulDelays, .5)
	score.P90MS = stabilityQuantile(successfulDelays, .9)
	score.EnoughSamples = score.Samples >= options.MinSamples
	if score.Samples > 0 {
		rate := float64(score.AcceptableSamples) / float64(score.Samples)
		historyScore := 100 * rate
		score.HistoryScore = &historyScore
		score.Reliable = score.EnoughSamples && rate >= options.ReliableRate
	}

	score.RoundValid = result.valid()
	if score.RoundValid {
		delay := result.DelayMS
		score.DelayMS = &delay
		score.Acceptable = delay <= options.AcceptableMS
		roundScore := picker.roundScore(delay)
		score.RoundScore = &roundScore
		if score.HistoryScore != nil {
			historyScore := *score.HistoryScore
			combined := options.HistoryWeight*historyScore + options.RoundWeight*roundScore
			score.CombinedScore = &combined
		}
	}
	return score
}

func stabilityQuantile(sortedDelays []int, ratio float64) *int {
	if len(sortedDelays) == 0 {
		return nil
	}
	index := int(math.Ceil(ratio*float64(len(sortedDelays)))) - 1
	value := sortedDelays[index]
	return &value
}

func (picker *StabilityPicker) roundScore(delay int) float64 {
	options := picker.options
	if delay <= options.LowLatencyMS {
		return 100 - 20*float64(delay)/float64(options.LowLatencyMS)
	}
	if delay <= options.AcceptableMS {
		return 80 * float64(options.AcceptableMS-delay) / float64(options.AcceptableMS-options.LowLatencyMS)
	}
	return 0
}

// normalStabilityCandidate 只接纳本轮可接受且历史可靠的节点，按配置决定是否优先无三倍标记节点。
func normalStabilityCandidate(scores []StabilityScore, preferLowMultiplier bool) *StabilityScore {
	return bestStabilityScore(scores, func(score StabilityScore) bool { return score.Acceptable && score.Reliable }, func(a, b StabilityScore) bool {
		return normalStabilityLess(a, b, preferLowMultiplier)
	})
}

// normalStabilityLess 比较两个正常候选，供选点与日志排名共用，避免展示顺序与实际选择不一致。
func normalStabilityLess(a, b StabilityScore, preferLowMultiplier bool) bool {
	if preferLowMultiplier && a.HasThreeTimesMark != b.HasThreeTimesMark {
		return !a.HasThreeTimesMark
	}
	if *a.CombinedScore != *b.CombinedScore {
		return *a.CombinedScore > *b.CombinedScore
	}
	if a.P90MS != nil && b.P90MS == nil {
		return true
	}
	if a.P90MS == nil && b.P90MS != nil {
		return false
	}
	if a.P90MS != nil && *a.P90MS != *b.P90MS {
		return *a.P90MS < *b.P90MS
	}
	return stabilityDelayLess(a, b)
}

func bestStabilityScore(scores []StabilityScore, eligible func(StabilityScore) bool, less func(StabilityScore, StabilityScore) bool) *StabilityScore {
	var best *StabilityScore
	for index := range scores {
		score := &scores[index]
		if !excludedNode(score.Name) && eligible(*score) && (best == nil || less(*score, *best)) {
			best = score
		}
	}
	return best
}

// stabilityHistoryCompare 将空历史分放在全部有值分数之后，返回正数表示 a 更优。
func stabilityHistoryCompare(a, b *float64) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	if *a > *b {
		return 1
	}
	if *a < *b {
		return -1
	}
	return 0
}

func stabilityDelayLess(a, b StabilityScore) bool {
	if *a.DelayMS != *b.DelayMS {
		return *a.DelayMS < *b.DelayMS
	}
	return a.Name < b.Name
}

func stabilityImprovementCandidate(scores []StabilityScore, curNode string) *StabilityScore {
	return bestStabilityScore(scores, func(score StabilityScore) bool { return score.RoundValid && score.Name != curNode },
		func(a, b StabilityScore) bool {
			if *a.DelayMS != *b.DelayMS {
				return *a.DelayMS < *b.DelayMS
			}
			if order := stabilityHistoryCompare(a.HistoryScore, b.HistoryScore); order != 0 {
				return order > 0
			}
			return a.Name < b.Name
		})
}

func stabilityRecoveryCandidate(scores []StabilityScore, curNode string, preferLowMultiplier bool) (*StabilityScore, string) {
	others := make([]StabilityScore, 0, len(scores))
	for _, score := range scores {
		if score.Name != curNode && score.RoundValid {
			others = append(others, score)
		}
	}
	if normal := normalStabilityCandidate(others, preferLowMultiplier); normal != nil {
		return normal, "历史可靠且可接受"
	}
	acceptable := bestStabilityScore(others, func(score StabilityScore) bool { return score.Acceptable },
		func(a, b StabilityScore) bool {
			if a.EnoughSamples != b.EnoughSamples {
				return a.EnoughSamples
			}
			if order := stabilityHistoryCompare(a.HistoryScore, b.HistoryScore); order != 0 {
				return order > 0
			}
			return stabilityDelayLess(a, b)
		})
	if acceptable != nil {
		return acceptable, "可接受但历史不足或不可靠"
	}
	return stabilityImprovementCandidate(others, curNode), "仅本轮有效"
}

func (picker *StabilityPicker) clearConsecutive() {
	picker.state.Key = StabilityKey{}
	picker.state.Count = 0
}

func (picker *StabilityPicker) hold(reason string) StabilityDecision {
	picker.clearConsecutive()
	return StabilityDecision{Action: "hold", Reason: reason}
}

func (picker *StabilityPicker) immediate(target *StabilityScore, reason, pool string) StabilityDecision {
	picker.clearConsecutive()
	return StabilityDecision{Action: "suggest", Reason: reason, Target: target.Name, RecoveryPool: pool}
}

func (picker *StabilityPicker) consecutive(curNode string, target *StabilityScore, reason string) StabilityDecision {
	key := StabilityKey{CurNode: curNode, Target: target.Name, Reason: reason}
	if picker.state.Key == key {
		// 观察模式保留实际连续次数，不模拟已经切换。
		picker.state.Count++
	} else {
		picker.state.Key = key
		picker.state.Count = 1
	}
	action := "wait"
	if picker.state.Count >= picker.options.ConsecutiveRounds {
		action = "suggest"
	}
	return StabilityDecision{Action: action, Reason: reason, Target: target.Name, Count: picker.state.Count}
}

// decide 严格按无结果、故障恢复、严重变慢、超上限、可接受的顺序判断。
func (picker *StabilityPicker) decide(curNode string, scores, candidates []StabilityScore, normal *StabilityScore) StabilityDecision {
	var cur *StabilityScore
	hasValid := false
	for index := range scores {
		if scores[index].Name == curNode {
			cur = &scores[index]
		}
		hasValid = hasValid || scores[index].RoundValid
	}
	if !hasValid {
		return picker.hold("全组无有效结果")
	}
	if !picker.eligibleNode(curNode) {
		target, pool := stabilityRecoveryCandidate(candidates, curNode, picker.options.PreferLowMultiplier)
		if target == nil {
			return picker.hold("当前节点已排除，无可用替代节点")
		}
		return picker.immediate(target, "当前节点已排除", pool)
	}
	if cur == nil || !cur.RoundValid {
		target, pool := stabilityRecoveryCandidate(candidates, curNode, picker.options.PreferLowMultiplier)
		if target == nil {
			return picker.hold("无恢复候选")
		}
		return picker.immediate(target, "当前节点失败或已移除", pool)
	}
	options := picker.options
	delay := float64(*cur.DelayMS)
	severeLimit := math.Max(float64(options.SevereMinDelayMS), options.SevereUpperMultiplier*float64(options.AcceptableMS))
	if delay >= severeLimit && normal != nil && float64(*normal.DelayMS) <= delay*(1-options.SevereImprovement) {
		return picker.immediate(normal, "当前节点严重变慢", "")
	}
	if *cur.DelayMS > options.AcceptableMS {
		target := normal
		if target == nil {
			target = stabilityImprovementCandidate(candidates, curNode)
		}
		if target == nil || target.Name == curNode {
			return picker.hold("无改善候选")
		}
		improvement := delay - float64(*target.DelayMS)
		if improvement >= float64(options.MinImprovementMS) && improvement/delay >= options.MinImprovementRate {
			return picker.consecutive(curNode, target, "超上限且明显改善")
		}
		return picker.hold("改善不足")
	}
	if normal == nil {
		return picker.hold("无正常候选")
	}
	if normal.Name == curNode {
		return picker.hold("当前已是候选")
	}
	if options.PreferLowMultiplier && cur.HasThreeTimesMark && !normal.HasThreeTimesMark {
		return picker.consecutive(curNode, normal, "优先无三倍标记节点")
	}
	if cur.EnoughSamples && normal.EnoughSamples && *normal.CombinedScore-*cur.CombinedScore >= options.MinScoreGap {
		return picker.consecutive(curNode, normal, "综合分明显领先")
	}
	return picker.hold("分差不足或当前历史样本不足")
}
