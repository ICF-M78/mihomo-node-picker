package main

import (
	"context"
	"fmt"
	"os"
	"time"
)

// waitForMihomo 等待已鉴权的控制接口和目标策略组可读，期间不产生测速轮次。
// 检查失败按两秒重试，日志只在错误变化时输出，收到停止信号立即取消等待。
func waitForMihomo(ctx context.Context, client mihomoClient, group string, status *menuStatus) error {
	fmt.Fprintln(os.Stdout, "等待 Mihomo 控制接口和策略组就绪…")
	previousError := ""
	for {
		err := checkMihomoReady(ctx, client, group)
		if err == nil {
			status.Phase = "starting"
			status.Error = ""
			status.publish()
			fmt.Fprintln(os.Stdout, "Mihomo 已就绪，开始测速")
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status.Phase = "waiting_mihomo"
		status.Error = err.Error()
		status.publish()
		if previousError != status.Error {
			fmt.Fprintln(os.Stdout, "等待 Mihomo:", status.Error)
			previousError = status.Error
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func checkMihomoReady(ctx context.Context, client mihomoClient, group string) error {
	var version struct {
		Version string `json:"version"`
	}
	if err := client.get(ctx, "/version", &version); err != nil {
		return err
	}
	if version.Version == "" {
		return fmt.Errorf("Mihomo 版本响应缺少 version")
	}
	_, err := client.currentNode(ctx, group)
	return err
}
