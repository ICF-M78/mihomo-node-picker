package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type mihomoClient struct {
	baseURL string
	secret  string
	http    *http.Client
}

func (client mihomoClient) get(ctx context.Context, path string, result any) error {
	return client.request(ctx, http.MethodGet, path, nil, http.StatusOK, result)
}

func (client mihomoClient) request(ctx context.Context, method, path string, body []byte, expectedStatus int, result any) error {
	request, err := http.NewRequestWithContext(ctx, method, client.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("无法创建 Mihomo 请求")
	}
	if client.secret != "" {
		request.Header.Set("Authorization", "Bearer "+client.secret)
	}

	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.http.Do(request)
	if err != nil {
		// 请求错误可能含完整 URL，日志仅保留错误类别。
		return fmt.Errorf("Mihomo 请求失败（%s）", request.URL.EscapedPath())
	}
	defer response.Body.Close()

	if response.StatusCode != expectedStatus {
		return fmt.Errorf("Mihomo 返回 HTTP %d（%s）", response.StatusCode, request.URL.EscapedPath())
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("Mihomo 返回无效 JSON（%s）", request.URL.EscapedPath())
	}
	return nil
}

func (client mihomoClient) measure(ctx context.Context, options config, round *roundResult) error {
	var version struct {
		Version string `json:"version"`
	}
	if err := client.get(ctx, "/version", &version); err != nil {
		return err
	}
	if version.Version == "" {
		return fmt.Errorf("Mihomo 版本响应缺少 version")
	}

	groupPath := url.PathEscape(options.group)
	var group struct {
		Now string   `json:"now"`
		All []string `json:"all"`
	}
	if err := client.get(ctx, "/proxies/"+groupPath, &group); err != nil {
		return err
	}
	round.CurNode = group.Now
	if group.Now == "" || group.All == nil {
		return fmt.Errorf("策略组响应缺少 now 或 all")
	}

	query := url.Values{
		"url":     {options.testURL},
		"timeout": {strconv.Itoa(options.timeout)},
	}
	var delays map[string]int
	if err := client.get(ctx, "/group/"+groupPath+"/delay?"+query.Encode(), &delays); err != nil {
		return err
	}
	if delays == nil {
		return fmt.Errorf("批量测速响应不是延迟对象")
	}

	sort.Strings(group.All)
	for index, name := range group.All {
		if index > 0 && name == group.All[index-1] {
			continue
		}

		delay, hasDelay := delays[name]
		result := measurement{name: name, status: "ok", delay: delay}
		switch {
		case !hasDelay:
			// 批量响应可能省略测速失败的节点，单独保留缺失状态。
			result.status = "missing"
		case delay <= 0 || delay >= 65535:
			result.status = "failed"
		}
		round.measurements = append(round.measurements, result)
	}
	return nil
}

// switchNode 检查测速期间是否有人切换节点，提交候选并回读确认。
func (client mihomoClient) switchNode(ctx context.Context, group, curNode, candidate string) (string, error) {
	path := "/proxies/" + url.PathEscape(group)
	var state struct {
		Now string `json:"now"`
	}
	if err := client.get(ctx, path, &state); err != nil {
		return "failed", err
	}
	if state.Now == "" {
		return "failed", fmt.Errorf("策略组响应缺少 now")
	}
	if state.Now != curNode {
		return "current_changed", fmt.Errorf("测速期间当前节点已变为 %s", state.Now)
	}

	body, err := json.Marshal(map[string]string{"name": candidate})
	if err != nil {
		return "failed", err
	}
	if err := client.request(ctx, http.MethodPut, path, body, http.StatusNoContent, nil); err != nil {
		return "unconfirmed", err
	}

	state.Now = ""
	if err := client.get(ctx, path, &state); err != nil {
		return "unconfirmed", err
	}
	if state.Now != candidate {
		return "unconfirmed", fmt.Errorf("回读节点为 %q，预期为 %q", state.Now, candidate)
	}
	return "switched", nil
}

func validateURL(value string, isController bool) bool {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if isController && (parsed.RawQuery != "" || parsed.ForceQuery || strings.Trim(parsed.Path, "/") != "") {
		return false
	}
	return true
}
