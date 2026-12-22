package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// menuStatus 是菜单栏读取的运行快照。路径由菜单栏进程提供，每次启动独立使用。
// 原子替换文件，避免菜单读取到半份 JSON；写入失败仅报告日志，不影响测速。
type menuStatus struct {
	IncludeNames        []string `json:"include_names"`
	ExcludeNames        []string `json:"exclude_names"`
	NextRound           string   `json:"next_round"`
	PreferLowMultiplier bool     `json:"prefer_low_multiplier"`
	Phase               string   `json:"phase"`
	Node                string   `json:"node"`
	LastRound           string   `json:"last_round"`
	Error               string   `json:"error"`
	Observe             bool     `json:"observe"`
	onPublish           func(menuStatus)
}

func (status menuStatus) publish() {
	if status.onPublish != nil {
		status.onPublish(status)
	}
	path := os.Getenv("MIHOMO_PICKER_STATUS_FILE")
	if path == "" {
		return
	}
	data, err := json.Marshal(status)
	if err == nil {
		err = os.WriteFile(path+".tmp", data, 0600)
	}
	if err == nil {
		err = replaceStatusFile(path+".tmp", path)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "更新菜单栏状态失败:", err)
	}
}

// finishRound 保留本轮实际完成时间，接口异常和切换异常直接呈现给菜单栏。
func (status *menuStatus) finishRound(round roundResult) {
	status.Phase = "waiting"
	status.Node = round.ConfirmedNode
	if status.Node == "" {
		status.Node = round.CurNode
	}
	status.LastRound = round.FinishedAt.Local().Format(time.DateTime)
	status.Error = round.Error
	if round.FlowError != "" {
		status.Error = round.FlowError
	}
	if round.Status == "no_valid_delay" {
		status.Error = "本轮所有节点测速失败"
	}
	if status.Error != "" {
		status.Phase = "error"
	}
	status.publish()
}
