package main

import (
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
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("无法创建 Mihomo 请求")
	}
	if client.secret != "" {
		request.Header.Set("Authorization", "Bearer "+client.secret)
	}

	response, err := client.http.Do(request)
	if err != nil {
		// 请求错误可能含完整 URL，日志仅保留错误类别。
		return fmt.Errorf("Mihomo 请求失败（%s）", request.URL.EscapedPath())
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Mihomo 返回 HTTP %d（%s）", response.StatusCode, request.URL.EscapedPath())
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("Mihomo 返回无效 JSON（%s）", request.URL.EscapedPath())
	}
	return nil
}

func (client mihomoClient) measure(ctx context.Context, options config, round *observation) error {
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
