package main

import "strings"

// threeTimesTrafficMarker 是节点名称中的三倍流量标记。
const threeTimesTrafficMarker = "3x流量"

func excludedNode(name string) bool {
	return strings.Contains(strings.ToLower(name), "4.5x流量")
}

type measurement struct {
	name   string
	delay  int
	status string
}

// pickCandidate 按达标普通节点、达标高倍节点、其他有效节点的顺序优选。
func pickCandidate(measurements []measurement, threshold int) string {
	var candidate measurement
	bestRank := 3

	for _, result := range measurements {
		if result.status != "ok" || excludedNode(result.name) {
			continue
		}

		rank := 2
		if result.delay < threshold {
			rank = 0
			if strings.Contains(result.name, threeTimesTrafficMarker) {
				rank = 1
			}
		}

		if rank < bestRank || (rank == bestRank && result.delay < candidate.delay) {
			candidate = result
			bestRank = rank
		}
	}

	return candidate.name
}

// switchDecision 根据本轮测速和 pickCandidate 选出的候选判断是否切换。
func switchDecision(curNode, candidate string, measurements []measurement, threshold int) string {
	if candidate == "" {
		return "no_valid_delay"
	}
	if candidate == curNode {
		return "already_selected"
	}
	for _, result := range measurements {
		if result.name == curNode && result.status == "ok" && result.delay < threshold {
			// 当前高倍节点已达标时，优选出的非高倍候选也必然达标。
			if strings.Contains(curNode, threeTimesTrafficMarker) && !strings.Contains(candidate, threeTimesTrafficMarker) {
				return "prefer_lower_traffic"
			}
			return "current_below_threshold"
		}
	}
	return "switch_required"
}
