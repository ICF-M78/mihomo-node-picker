package main

import "strings"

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
		if result.status != "ok" {
			continue
		}

		rank := 2
		if result.delay < threshold {
			rank = 0
			if strings.Contains(result.name, "3x流量") {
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

func observeDecision(curNode, candidate string, measurements []measurement, threshold int) string {
	if candidate == "" {
		return "no_valid_delay"
	}
	if candidate == curNode {
		return "already_selected"
	}
	for _, result := range measurements {
		if result.name == curNode && result.status == "ok" && result.delay < threshold {
			return "current_below_threshold"
		}
	}
	return "switch_policy_pending"
}
