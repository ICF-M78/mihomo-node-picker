package main

import "testing"

func TestPickCandidate(t *testing.T) {
	const ordinary = "韩国02"
	const premium = "香港01 3x流量"
	tests := []struct {
		name    string
		results []measurement
		want    string
	}{
		{
			name:    "达标普通节点优先",
			results: []measurement{{premium, 55, "ok"}, {ordinary, 99, "ok"}},
			want:    ordinary,
		},
		{
			name:    "正好100毫秒不达标且仅高倍节点达标",
			results: []measurement{{ordinary, 100, "ok"}, {premium, 99, "ok"}, {"日本01 3x流量", 80, "ok"}},
			want:    "日本01 3x流量",
		},
		{
			name:    "无达标节点时选择最低有效延迟",
			results: []measurement{{ordinary, 130, "ok"}, {premium, 100, "ok"}, {"未返回", 0, "missing"}},
			want:    premium,
		},
		{
			name:    "排除4.5倍节点",
			results: []measurement{{"香港4.5x流量", 40, "ok"}, {ordinary, 200, "ok"}},
			want:    ordinary,
		},
		{
			name:    "仅4.5倍节点有效",
			results: []measurement{{"香港4.5x流量", 40, "ok"}},
			want:    "",
		},
		{
			name:    "全部测速失败",
			results: []measurement{{ordinary, 0, "failed"}, {premium, 0, "missing"}},
			want:    "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := pickCandidate(test.results, 100); got != test.want {
				t.Errorf("候选节点 = %q，期望 %q", got, test.want)
			}
		})
	}
}

func TestSwitchDecisionForThreeTimesTraffic(t *testing.T) {
	const curNode = "香港01 3x流量"
	for _, test := range []struct {
		name          string
		ordinaryDelay int
		want          string
	}{
		{"非三倍节点达标时优先切换", 99, "prefer_lower_traffic"},
		{"非三倍节点正好100毫秒时保持", 100, "current_below_threshold"},
	} {
		t.Run(test.name, func(t *testing.T) {
			results := []measurement{
				{curNode, 50, "ok"},
				{"香港02 3x流量", 40, "ok"},
				{"韩国02", test.ordinaryDelay, "ok"},
			}
			candidate := pickCandidate(results, 100)
			if got := switchDecision(curNode, candidate, results, 100); got != test.want {
				t.Errorf("候选 %q 的切换判断 = %q，期望 %q", candidate, got, test.want)
			}
		})
	}
}
