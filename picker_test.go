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
