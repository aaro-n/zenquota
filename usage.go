package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	usageURL       = "https://opencode.ai/zen/go/v1/usage"
	defaultTimeout = 10 * time.Second
)

// usageEndpoint 允许测试替换；生产环境固定为官方控制面端点。
var usageEndpoint = usageURL

// window 是单个用量窗口：已用百分比与（可选的）重置时间。
type window struct {
	Percent  float64 `json:"percent"`
	ResetsAt string  `json:"resetsAt,omitempty"` // RFC3339；API 未返回时为空
}

// accountResult 是单个 key 的查询结果。
//
// Status 取值：OK / 401 / 403 / 429 / TIMEOUT / ERR（其他 HTTP 码原样输出）。
// AccountTag 是推断出的账户标识：优先用响应里的显式字段，否则用 30 天窗口的
// 重置时间生成指纹（形如 #a1b2c3d4）。同一账户的多个 key 应得到相同 Tag。
type accountResult struct {
	Name       string  `json:"name"`
	KeyPreview string  `json:"keyPreview"`
	Status     string  `json:"status"`
	AccountTag string  `json:"accountTag,omitempty"`
	OK         bool    `json:"ok"`
	Rolling    *window `json:"rolling,omitempty"`
	Weekly     *window `json:"weekly,omitempty"`
	Monthly    *window `json:"monthly,omitempty"`
	UseBalance *bool   `json:"useBalance,omitempty"`
	Error      string  `json:"error,omitempty"`
	Detail     string  `json:"detail,omitempty"` // 上游错误体里的原文，便于判断具体原因

	// KeyPrefix / KeyLength 只用于交互式详情展示，不进入 JSON/CSV，
	// 避免比尾部预览泄露更多内容。
	KeyPrefix string `json:"-"`
	KeyLength int    `json:"-"`

	// key 是完整 API key，仅在内存中用于“复制到剪贴板”，不序列化。
	key string

	rawBody []byte

	// retryAfter 是 429 响应里 Retry-After 解析出的等待时长（0 表示未提供）。
	retryAfter time.Duration

	// Delta 是相对上一次刷新（r）的变化，只在交互会话里使用。
	Delta *usageDelta `json:"-"`
}

// usageDelta 记录两个窗口相对上一次查询的变化（已用百分比的差值）。
type usageDelta struct {
	Rolling *float64
	Weekly  *float64
	Monthly *float64
	Since   time.Time // 上一次查询时间
}

// previewOptions 控制 KEY 列的展示长度，避免默认泄露完整密钥。
type previewOptions struct {
	// Tail 是尾部保留的字符数；<=0 表示输出完整 key。
	Tail int
}

// minMaskedChars 保证预览至少隐藏掉的字符数。
const minMaskedChars = 4

// mask 返回 key 的展示形式：`…` + 尾部 Tail 个字符。
// 尾部字符是最能把不同 key 区分开的部分；短 key 直接完整显示。
func (o previewOptions) mask(key string) string {
	runes := []rune(key)
	n := len(runes)
	if n == 0 {
		return ""
	}
	if o.Tail <= 0 || n <= 8 {
		return key
	}
	tail := o.Tail
	if limit := n - minMaskedChars; tail > limit {
		tail = limit
	}
	return "…" + string(runes[n-tail:])
}

// keyPrefix 返回 key 的前 16 个字符（形如 `oc_sk_<12hex>`），只用于详情展示。
// 短 key 直接返回空串，避免把本就很短的 key 拼出来。
func keyPrefix(key string) string {
	runes := []rune(key)
	if len(runes) <= 24 {
		return ""
	}
	return string(runes[:16])
}

// fetchAll 并发查询全部 key，保持输入顺序；单个失败不影响其他账户。
// concurrency 限制同时在途的请求数（<=0 时按 1 处理），避免大量 key 时瞬间打爆上游。
func fetchAll(entries []keyEntry, timeout time.Duration, preview previewOptions, concurrency, retries int) []accountResult {
	if concurrency < 1 {
		concurrency = 1
	}
	client := &http.Client{Timeout: timeout}
	ctx, cancel := context.WithTimeout(context.Background(), timeout+2*time.Second)
	defer cancel()

	sem := make(chan struct{}, concurrency)
	results := make([]accountResult, len(entries))
	var wg sync.WaitGroup
	for i, entry := range entries {
		wg.Add(1)
		go func(i int, entry keyEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			result := fetchAccount(ctx, client, entry, timeout, preview)
			if retries > 0 && result.Status == "429" {
				wait := result.retryAfter
				if wait <= 0 {
					wait = 500 * time.Millisecond
				}
				if wait > maxRetryWait {
					wait = maxRetryWait
				}
				logf("WARN", "%s 被限流（429），%s 后重试一次", entry.Name, wait)
				select {
				case <-time.After(wait):
					result = fetchAccount(ctx, client, entry, timeout, preview)
				case <-ctx.Done():
				}
			}
			logf("INFO", "查询 %s：status=%s ok=%v 耗时=%s", entry.Name, result.Status, result.OK, time.Since(start).Round(time.Millisecond))
			results[i] = result
		}(i, entry)
	}
	wg.Wait()
	return results
}

// maxRetryWait 是 429 重试的最长等待，避免在交互中卡太久。
const maxRetryWait = 2 * time.Second

// fetchAccount 查询单个 key，并归类状态、计算 key 预览与账户标识。
func fetchAccount(ctx context.Context, client *http.Client, entry keyEntry, timeout time.Duration, preview previewOptions) accountResult {
	result := accountResult{
		Name:       entry.Name,
		KeyPreview: preview.mask(entry.Key),
		KeyPrefix:  keyPrefix(entry.Key),
		KeyLength:  len([]rune(entry.Key)),
		key:        entry.Key,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageEndpoint, nil)
	if err != nil {
		result.Status = "ERR"
		result.Error = err.Error()
		return result
	}
	req.Header.Set("Authorization", "Bearer "+entry.Key)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		result.Status = "ERR"
		if isTimeout(err) {
			result.Status = "TIMEOUT"
			result.Error = fmt.Sprintf("请求超时（%s）", timeout)
		} else {
			result.Error = err.Error()
		}
		return result
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	result.rawBody = body

	if resp.StatusCode != http.StatusOK {
		result.Status = strconv.Itoa(resp.StatusCode)
		result.Error = describeHTTPStatus(resp.StatusCode, resp.Header.Get("Retry-After"))
		if resp.StatusCode == http.StatusTooManyRequests {
			result.retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		}
		if looksLikeBlock(resp, body) {
			result.Error = fmt.Sprintf("被网关拦截或需要人工验证（HTTP %d），请降低频率后重试", resp.StatusCode)
		}
		result.Detail = upstreamDetail(body)
		return result
	}

	if looksLikeBlock(resp, body) || !json.Valid(body) {
		result.Status = "ERR"
		result.Error = "响应不是 JSON（可能被网关/人工验证拦截，请降低频率后重试）"
		result.Detail = upstreamDetail(body)
		return result
	}

	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		result.Status = "ERR"
		result.Error = "响应解析失败: " + err.Error()
		return result
	}
	if readErr != nil {
		result.Status = "ERR"
		result.Error = "读取响应失败: " + readErr.Error()
		return result
	}

	// 宽容解包：{usage:{...}} / {windows:{...}} / 扁平字段。
	source := parsed
	if nested, ok := parsed["usage"].(map[string]any); ok {
		source = nested
	} else if nested, ok := parsed["windows"].(map[string]any); ok {
		source = nested
	}

	result.OK = true
	result.Status = "OK"
	result.Rolling = parseWindow(source["rolling"])
	result.Weekly = parseWindow(source["weekly"])
	result.Monthly = parseWindow(source["monthly"])
	if value, ok := parsed["useBalance"].(bool); ok {
		result.UseBalance = &value
	}
	result.AccountTag = accountTagFromBody(parsed)
	if result.AccountTag == "" {
		result.AccountTag = usageSignature(result)
	}
	return result
}

// describeHTTPStatus 把状态码转成简短、可行动的说明。
func describeHTTPStatus(code int, retryAfter string) string {
	switch code {
	case http.StatusUnauthorized:
		return "无有效 Go 套餐（key 被删除/失效或套餐到期，接口无法区分）"
	case http.StatusForbidden:
		return "key 有效但无权限（套餐被禁用或未授权）"
	case http.StatusTooManyRequests:
		if hint := retryAfterHint(retryAfter); hint != "" {
			return "被限流，约 " + hint + " 后重试"
		}
		return "被限流，稍后重试"
	default:
		return fmt.Sprintf("HTTP %d %s", code, http.StatusText(code))
	}
}

// retryAfterHint 把 Retry-After 头转成人类可读的等待时长，
// 兼容秒数与 HTTP-date 两种格式；无法解析时原样返回。
func retryAfterHint(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return ""
		}
		if seconds >= 60 {
			return fmt.Sprintf("%dm%ds", seconds/60, seconds%60)
		}
		return fmt.Sprintf("%ds", seconds)
	}
	if ts, err := http.ParseTime(value); err == nil {
		if diff := time.Until(ts); diff > 0 {
			minutes := int(math.Ceil(diff.Minutes()))
			if minutes >= 1 {
				return fmt.Sprintf("%dm", minutes)
			}
			return fmt.Sprintf("%ds", int(math.Ceil(diff.Seconds())))
		}
	}
	return value
}

// parseRetryAfter 把 Retry-After 解析成等待时长；无法解析时返回 0。
func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if ts, err := http.ParseTime(value); err == nil {
		if diff := time.Until(ts); diff > 0 {
			return diff
		}
	}
	return 0
}

// applyDeltas 把 next 相对 prev 的已用百分比变化写进 next[i].Delta。
// 匹配依据优先用完整 key，拿不到时退回名称；查询失败的窗口不参与比较。
func applyDeltas(prev, next []accountResult, since time.Time) {
	if len(prev) == 0 {
		return
	}
	index := make(map[string]accountResult, len(prev))
	for _, result := range prev {
		index[deltaKey(result)] = result
	}
	for i := range next {
		old, ok := index[deltaKey(next[i])]
		if !ok || !old.OK || !next[i].OK {
			continue
		}
		delta := &usageDelta{Since: since}
		delta.Rolling = percentDelta(old.Rolling, next[i].Rolling)
		delta.Weekly = percentDelta(old.Weekly, next[i].Weekly)
		delta.Monthly = percentDelta(old.Monthly, next[i].Monthly)
		if delta.Rolling != nil || delta.Weekly != nil || delta.Monthly != nil {
			next[i].Delta = delta
		}
	}
}

// deltaKey 返回用于跨刷新匹配同一行的键。
func deltaKey(result accountResult) string {
	if result.key != "" {
		return result.key
	}
	return "name:" + result.Name
}

// percentDelta 返回两个窗口已用百分比的差值（new - old）。
func percentDelta(old, current *window) *float64 {
	if old == nil || current == nil {
		return nil
	}
	diff := current.Percent - old.Percent
	return &diff
}

// looksLikeBlock 判断响应是否像网关拦截 / 人工验证页（Cloudflare 等）。
func looksLikeBlock(resp *http.Response, body []byte) bool {
	if resp.Header.Get("cf-mitigated") != "" {
		return true
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '<'
}

// upstreamDetail 提取上游错误体里的类型/消息原文（如 `AuthError: Unauthorized`）。
// 仅用于 JSON 输出，不影响表格宽度。
func upstreamDetail(body []byte) string {
	var parsed struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	if len(parsed.Error) > 0 {
		var obj struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(parsed.Error, &obj); err == nil {
			parts := make([]string, 0, 2)
			if obj.Type != "" {
				parts = append(parts, obj.Type)
			}
			if obj.Message != "" {
				parts = append(parts, obj.Message)
			}
			if len(parts) > 0 {
				return strings.Join(parts, ": ")
			}
		}
		var text string
		if err := json.Unmarshal(parsed.Error, &text); err == nil && text != "" {
			return text
		}
	}
	return strings.TrimSpace(parsed.Message)
}

// isTimeout 判断是否为超时类错误。
func isTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// accountTagFromBody 尝试从响应中提取显式账户标识。
// 依次检查 account/workspace/user 等子对象，再退回顶层常见字段。
func accountTagFromBody(body map[string]any) string {
	for _, container := range []string{"account", "workspace", "user", "organization", "subscription", "data"} {
		obj, ok := body[container].(map[string]any)
		if !ok {
			continue
		}
		if value, ok := stringField(obj,
			"id", "accountId", "account_id", "workspaceId", "workspace_id",
			"userId", "user_id", "email", "slug", "name"); ok {
			return shortenTag(value)
		}
	}
	if value, ok := stringField(body,
		"accountId", "account_id", "workspaceId", "workspace_id",
		"userId", "user_id", "orgId", "organizationId", "customerId", "email"); ok {
		return shortenTag(value)
	}
	return ""
}

// shortenTag 截断过长的标识，避免表格被撑爆。
func shortenTag(tag string) string {
	runes := []rune(strings.TrimSpace(tag))
	if len(runes) > 16 {
		return string(runes[:16])
	}
	return string(runes)
}

// usageSignature 用 30 天窗口的重置时间生成账户指纹。
//
// 月度窗口的重置时间锚定在订阅周期上：同一账户的多个 key 完全相同，不同账户
// 几乎必然不同，且在一个月内保持稳定（用量百分比、5h 窗口都会变，故不参与）。
// 周窗口的重置时间是全局日历边界（所有账户相同），不能用于区分，因此缺失月度
// 重置时间时宁可不分组，也不做可能误合并的退化。
func usageSignature(result accountResult) string {
	if result.Monthly == nil || result.Monthly.ResetsAt == "" {
		return ""
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(result.Monthly.ResetsAt))
	return "#" + hex.EncodeToString(h.Sum(nil))[:8]
}

// parseWindow 宽容解析单个窗口，兼容 percent/usagePercent/usage_percent
// 与 resetsAt/resetAt/reset_in_sec/resets_in_seconds。
func parseWindow(raw any) *window {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	percent, ok := numberField(obj, "percent", "usagePercent", "usage_percent")
	if !ok || math.IsNaN(percent) || percent < 0 {
		return nil
	}
	if percent > 100 {
		percent = 100
	}

	result := &window{Percent: percent}
	if value, ok := stringField(obj, "resetsAt", "resetAt"); ok {
		if ts, err := time.Parse(time.RFC3339, value); err == nil {
			result.ResetsAt = ts.UTC().Format(time.RFC3339)
		}
	}
	if result.ResetsAt == "" {
		if seconds, ok := numberField(obj, "reset_in_sec", "resets_in_seconds"); ok && seconds > 0 {
			resetAt := time.Now().Add(time.Duration(seconds * float64(time.Second)))
			result.ResetsAt = resetAt.UTC().Format(time.RFC3339)
		}
	}
	return result
}

// numberField 依次尝试多个字段名，接受数字或数字字符串。
func numberField(obj map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		value, ok := obj[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case float64:
			return typed, true
		case json.Number:
			if f, err := typed.Float64(); err == nil {
				return f, true
			}
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

// stringField 依次尝试多个字段名，返回第一个非空字符串。
func stringField(obj map[string]any, keys ...string) (string, bool) {
	for _, key := range keys {
		if value, ok := obj[key].(string); ok && value != "" {
			return value, true
		}
	}
	return "", false
}
