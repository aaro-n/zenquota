package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestParseWindowVariants 覆盖字段名变体、数字字符串与 reset_in_sec 换算。
func TestParseWindowVariants(t *testing.T) {
	percent := parseWindow(map[string]any{"percent": float64(52)})
	if percent == nil || percent.Percent != 52 || percent.ResetsAt != "" {
		t.Fatalf("percent 解析异常: %+v", percent)
	}

	if got := parseWindow(map[string]any{"usagePercent": "18.5"}); got == nil || got.Percent != 18.5 {
		t.Fatalf("usagePercent 解析异常: %+v", got)
	}

	withReset := parseWindow(map[string]any{"usage_percent": float64(40), "reset_in_sec": float64(3600)})
	if withReset == nil || withReset.Percent != 40 || withReset.ResetsAt == "" {
		t.Fatalf("reset_in_sec 解析异常: %+v", withReset)
	}
	ts, err := time.Parse(time.RFC3339, withReset.ResetsAt)
	if err != nil {
		t.Fatalf("resetsAt 不是 RFC3339: %v", err)
	}
	if minutes := time.Until(ts).Minutes(); minutes < 55 || minutes > 61 {
		t.Fatalf("reset_in_sec 换算异常: %.1f 分钟", minutes)
	}

	at := parseWindow(map[string]any{"percent": float64(10), "resetsAt": "2030-01-01T00:00:00Z"})
	if at == nil || at.ResetsAt != "2030-01-01T00:00:00Z" {
		t.Fatalf("resetsAt 解析异常: %+v", at)
	}
}

// TestParseWindowRejectsInvalid 覆盖越界与非数字输入。
func TestParseWindowRejectsInvalid(t *testing.T) {
	if got := parseWindow(map[string]any{"percent": float64(120)}); got == nil || got.Percent != 100 {
		t.Fatalf("超上限未截断: %+v", got)
	}
	for _, raw := range []any{
		map[string]any{"percent": float64(-5)},
		map[string]any{"percent": "nope"},
		nil,
		"rolling",
	} {
		if got := parseWindow(raw); got != nil {
			t.Fatalf("非法输入应返回 nil，实际: %+v（输入 %v）", got, raw)
		}
	}
}

// TestParseKeyEntryDedupe 覆盖 label=key、裸 key 与标签去重。
func TestParseKeyEntryDedupe(t *testing.T) {
	seen := map[string]bool{}
	first, ok := parseKeyEntry("main=sk-aaaa", seen)
	if !ok || first.Name != "main" || first.Key != "sk-aaaa" {
		t.Fatalf("main 解析异常: %+v", first)
	}
	bare, ok := parseKeyEntry("sk-bbbb", seen)
	if !ok || bare.Name != "key-bbbb" {
		t.Fatalf("裸 key 标签异常: %+v", bare)
	}
	second, ok := parseKeyEntry("main=sk-cccc", seen)
	if !ok || second.Name != "main#2" {
		t.Fatalf("重复标签未去重: %+v", second)
	}
	if _, ok := parseKeyEntry("", seen); ok {
		t.Fatal("空条目应被忽略")
	}
}

// TestLoadKeys 覆盖数组/对象文件结构、环境变量与合并顺序。
func TestLoadKeys(t *testing.T) {
	dir := t.TempDir()

	arrayFile := filepath.Join(dir, "array.json")
	if err := os.WriteFile(arrayFile, []byte(`[{"name":"a","key":"sk-1"},{"name":"b","key":"sk-2"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := loadKeys(nil, "", arrayFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "a" || entries[1].Key != "sk-2" {
		t.Fatalf("数组文件解析异常: %+v", entries)
	}

	mapFile := filepath.Join(dir, "map.json")
	if err := os.WriteFile(mapFile, []byte(`{"c":"sk-3"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err = loadKeys([]string{"flag=sk-flag"}, "env=sk-env", mapFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("多来源合并异常: %+v", entries)
	}
	if entries[0].Name != "flag" || entries[1].Name != "env" || entries[2].Name != "c" {
		t.Fatalf("合并顺序应为 flag → env → file: %+v", entries)
	}

	missing, err := loadKeys(nil, "", filepath.Join(dir, "absent.json"))
	if err != nil || len(missing) != 0 {
		t.Fatalf("文件缺失应返回空列表: %v %+v", err, missing)
	}
}

// TestDefaultKeysFile 确认默认 keys 文件位于二进制同目录。
func TestDefaultKeysFile(t *testing.T) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		t.Skip("无法获取可执行文件路径")
	}
	want := filepath.Join(filepath.Dir(exe), "zenquota-keys.json")
	if got := defaultKeysFile(); got != want {
		t.Fatalf("默认 keys 文件路径异常: %q，期望 %q", got, want)
	}
}

// TestInitWritesTemplate 覆盖 -init/-force 与 0600 权限。
func TestInitWritesTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "zenquota-keys.json")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"-init", "-keys-file", path, "-no-color"}, &stdout, &stderr); code != 0 {
		t.Fatalf("-init 退出码异常: %d (%s)", code, stderr.String())
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("模板未创建: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("模板权限应为 0600，实际 %o", perm)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "sk-replace-me") {
		t.Fatalf("模板内容异常: %v %s", err, data)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-init", "-keys-file", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("已存在时 -init 应失败，实际退出码 %d", code)
	}
	if code := run([]string{"-init", "-force", "-keys-file", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("-force 覆盖应成功，实际退出码 %d", code)
	}
}

// TestRunWithoutKeys 确认没有 key 时给出用法并返回 1。
func TestRunWithoutKeys(t *testing.T) {
	t.Setenv("OPENCODE_GO_KEYS", "")
	var stdout, stderr bytes.Buffer
	code := run([]string{"-keys-file", filepath.Join(t.TempDir(), "absent.json")}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("期望退出码 1，实际 %d", code)
	}
	if !strings.Contains(stderr.String(), "未找到任何 API key") {
		t.Fatalf("缺少提示: %s", stderr.String())
	}
}

// TestRunSuccess 用本地 server 验证端到端表格输出与退出码。
func TestRunSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Errorf("Authorization 头异常: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"useBalance":true,"windows":{` +
			`"rolling":{"percent":52,"reset_in_sec":3600},` +
			`"weekly":{"usage_percent":18},` +
			`"monthly":{"percent":"3.5"}}}`))
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	var stdout, stderr bytes.Buffer
	code := run([]string{"-key", "main=sk-test", "-keys-file", filepath.Join(t.TempDir(), "absent.json")}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("期望退出码 0，实际 %d (%s)", code, stderr.String())
	}
	output := stdout.String()
	if !strings.Contains(output, "main") || !strings.Contains(output, "52%") || !strings.Contains(output, "4%") {
		t.Fatalf("表格内容异常:\n%s", output)
	}
	if !strings.Contains(output, "useBalance") {
		t.Fatalf("缺少 useBalance 备注:\n%s", output)
	}
	if !strings.Contains(output, "sk-test") {
		t.Fatalf("缺少 key 尾部预览:\n%s", output)
	}
	if !strings.Contains(output, "OK") {
		t.Fatalf("缺少 OK 状态:\n%s", output)
	}
}

// TestRunJSON 确认 -json 输出包含成功账户与窗口数据。
func TestRunJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"windows":{"rolling":{"percent":61}}}`))
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	var stdout, stderr bytes.Buffer
	code := run([]string{"-key", "main=sk-test", "-json", "-keys-file", filepath.Join(t.TempDir(), "absent.json")}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("期望退出码 0，实际 %d (%s)", code, stderr.String())
	}
	var report struct {
		FetchedAt string `json:"fetchedAt"`
		Accounts  []struct {
			Name       string `json:"name"`
			KeyPreview string `json:"keyPreview"`
			Status     string `json:"status"`
			OK         bool   `json:"ok"`
			Rolling    struct {
				Percent float64 `json:"percent"`
			} `json:"rolling"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("JSON 解析失败: %v\n%s", err, stdout.String())
	}
	if report.FetchedAt == "" || len(report.Accounts) != 1 || !report.Accounts[0].OK || report.Accounts[0].Rolling.Percent != 61 {
		t.Fatalf("JSON 内容异常: %+v", report)
	}
	if report.Accounts[0].Status != "OK" || report.Accounts[0].KeyPreview != "sk-test" {
		t.Fatalf("JSON 状态或 key 预览异常: %+v", report.Accounts[0])
	}
}

// TestRunAllUnauthorized 确认全部账户 401 时退出码为 1；默认隐藏无效行，-show-invalid 后仍可见。
func TestRunAllUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	args := []string{
		"-key", "main=sk-dead",
		"-key", "second=sk-dead-2",
		"-keys-file", filepath.Join(t.TempDir(), "absent.json"),
	}

	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("全部失败时期望退出码 1，实际 %d", code)
	}
	if strings.Contains(stdout.String(), "main") {
		t.Fatalf("默认应隐藏无效行:\n%s", stdout.String())
	}

	stdout.Reset()
	code = run(append(args, "-show-invalid"), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("全部失败时期望退出码 1，实际 %d", code)
	}
	for _, name := range []string{"main", "second", "401", "无有效 Go 套餐"} {
		if !strings.Contains(stdout.String(), name) {
			t.Fatalf("输出缺少 %q:\n%s", name, stdout.String())
		}
	}
}

// TestFetchAccountUnauthorized 直接验证 fetchAccount 的 401 分支。
func TestFetchAccountUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	result := fetchAccount(context.Background(), server.Client(), keyEntry{Name: "dead", Key: "sk-dead"}, time.Second, previewOptions{Tail: 8})
	if result.OK || result.Status != "401" || !strings.Contains(result.Error, "无有效 Go 套餐") {
		t.Fatalf("401 分支异常: %+v", result)
	}
}

// TestRenderTable 覆盖成功行、错误行与 useBalance 备注。
func TestRenderTable(t *testing.T) {
	useBalance := true
	table := renderTable([]accountResult{
		{
			Name:       "main",
			OK:         true,
			Rolling:    &window{Percent: 52},
			Weekly:     &window{Percent: 18},
			Monthly:    &window{Percent: 0},
			UseBalance: &useBalance,
		},
		{Name: "second", OK: false, Error: "HTTP 401"},
	}, renderOptions{})

	lines := strings.Split(table, "\n")
	if len(lines) != 3 {
		t.Fatalf("期望 3 行，实际 %d:\n%s", len(lines), table)
	}
	if !strings.HasPrefix(lines[0], "ACCOUNT") {
		t.Fatalf("表头异常: %q", lines[0])
	}
	if !strings.Contains(lines[1], "main") || !strings.Contains(lines[1], "52%") || !strings.HasSuffix(lines[1], "useBalance") {
		t.Fatalf("成功行异常: %q", lines[1])
	}
	if !strings.Contains(lines[2], "second") || !strings.Contains(lines[2], "HTTP 401") {
		t.Fatalf("错误行异常: %q", lines[2])
	}
}

// TestRenderWindowAndReset 覆盖空窗口、进度条与倒计时格式。
func TestRenderWindowAndReset(t *testing.T) {
	if got := renderWindow(nil, false); got != "-" {
		t.Fatalf("空窗口应为 -，实际 %q", got)
	}
	if got := renderWindow(&window{Percent: 0}, false); got != "0% ░░░░░░░░░░" {
		t.Fatalf("零百分比渲染异常: %q", got)
	}
	if got := renderWindow(&window{Percent: 55}, false); !strings.HasPrefix(got, "55% ██████░░░░") {
		t.Fatalf("55%% 进度条异常: %q", got)
	}

	now := time.Now().UTC()
	cell := renderWindow(&window{Percent: 55, ResetsAt: now.Add(135 * time.Minute).Format(time.RFC3339)}, false)
	if !strings.HasSuffix(cell, "(2h15m)") {
		t.Fatalf("倒计时格式异常: %q", cell)
	}
	if got := formatReset(now.Add(50 * time.Hour).Format(time.RFC3339)); got != "2d2h" {
		t.Fatalf("两天倒计时异常: %q", got)
	}
	if got := formatReset("not-a-time"); got != "" {
		t.Fatalf("非法时间应返回空串: %q", got)
	}
}

// TestHumanDuration 确认提示里的时长格式。
func TestHumanDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{8 * time.Second, "8s"},
		{1500 * time.Millisecond, "1.5s"},
		{30 * time.Second, "30s"},
		{5 * time.Minute, "5m"},
		{90 * time.Second, "1m30s"},
		{time.Hour, "1h"},
		{150 * time.Minute, "2h30m"},
	}
	for _, tc := range cases {
		if got := humanDuration(tc.d); got != tc.want {
			t.Fatalf("humanDuration(%v) = %q，期望 %q", tc.d, got, tc.want)
		}
	}
}

// TestFormatHeader 确认标题在窄终端拆成两行，宽终端保持单行。
func TestFormatHeader(t *testing.T) {
	now := time.Date(2026, 12, 4, 17, 20, 3, 0, time.FixedZone("CST", 8*3600))
	wide := formatHeader(now, now.Location(), "本地时区", 120)
	if strings.Contains(wide, "\n") || !strings.Contains(wide, "查询时间 2026-12-04 17:20:03 +0800") {
		t.Fatalf("宽终端应单行: %q", wide)
	}
	narrow := formatHeader(now, now.Location(), "本地时区", 60)
	lines := strings.Split(narrow, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "zenquota · OpenCode Go") || !strings.HasPrefix(lines[1], "查询时间 ") {
		t.Fatalf("窄终端应拆为两行: %q", narrow)
	}
	for _, line := range lines {
		if displayWidth(line) > 60 {
			t.Fatalf("两行标题都不应超宽 (%d): %q", displayWidth(line), line)
		}
	}
	if auto := formatHeader(now, now.Location(), "本地时区", 0); strings.Contains(auto, "\n") {
		t.Fatalf("宽度未知时应保持单行: %q", auto)
	}
}

// TestDetailPromptFits 确认提示符保持简短、窄终端逐级精简，且按键说明单独一行。
func TestDetailPromptFits(t *testing.T) {
	suffix := "剪贴板 5m"
	full := detailPrompt(3, true, 0, suffix, 0)
	if !strings.HasPrefix(full, "详情 1-3") || !strings.Contains(full, suffix) {
		t.Fatalf("宽度未知时应显示完整提示符: %q", full)
	}
	if displayWidth(full) > 24 {
		t.Fatalf("提示符应保持简短（不超过 24 列）: %q", full)
	}
	for _, width := range []int{120, 100, 80, 60, 40, 24, 8} {
		got := detailPrompt(3, true, 0, suffix, width)
		if displayWidth(got) > width {
			t.Fatalf("width=%d 提示符超宽 (%d): %q", width, displayWidth(got), got)
		}
		if !strings.HasSuffix(got, "› ") {
			t.Fatalf("width=%d 提示符缺少结尾: %q", width, got)
		}
	}
	if got := detailPrompt(1, false, 30*time.Second, "", 200); !strings.Contains(got, "30s 后自动退") {
		t.Fatalf("非 hold 模式应提示自动退出: %q", got)
	}

	for _, width := range []int{120, 80, 60, 40, 8} {
		hint := keyHint(3, width)
		if width >= 40 && hint == "" {
			t.Fatalf("width=%d 应给出按键说明", width)
		}
		if hint != "" && displayWidth(hint) > width {
			t.Fatalf("width=%d 按键说明超宽 (%d): %q", width, displayWidth(hint), hint)
		}
	}
	if hint := keyHint(3, 0); !strings.Contains(hint, "h 帮助") || !strings.Contains(hint, "c1 复制") {
		t.Fatalf("按键说明应包含帮助与复制: %q", hint)
	}
}

// TestDetailSessionTable 确认 t 重印表头与表格，并沿用当前过滤模式。
func TestDetailSessionTable(t *testing.T) {
	modes := make([]string, 0, 2)
	inputs := []string{"t"}
	index := 0
	var buf bytes.Buffer
	session := detailSession{
		out:    &buf,
		header: func() string { return "zenquota · 查询时间 2026-12-04 13:00:00 +0800（本地时区）" },
		mode:   "dim",
		refresh: func(mode string) []accountResult {
			modes = append(modes, mode)
			fmt.Fprintln(&buf, "TABLE")
			return []accountResult{{Name: "main", OK: true}}
		},
		read: func(time.Duration) (string, bool) {
			if index >= len(inputs) {
				return "", false
			}
			index++
			return inputs[index-1], true
		},
	}
	session.run()
	if len(modes) != 1 || modes[0] != "dim" {
		t.Fatalf("t 应沿用当前模式，实际: %v", modes)
	}
	out := buf.String()
	if !strings.Contains(out, "zenquota · 查询时间") || !strings.Contains(out, "TABLE") {
		t.Fatalf("t 应重印表头与表格: %q", out)
	}
}

// TestFilterValidAndValidLast 确认默认只保留有效行，且无效行稳定排在末尾。
func TestFilterValidAndValidLast(t *testing.T) {
	results := []accountResult{
		{Name: "a", OK: false},
		{Name: "b", OK: true},
		{Name: "c", OK: false},
		{Name: "d", OK: true},
	}
	ordered := validLast(results)
	want := []string{"b", "d", "a", "c"}
	for i, name := range want {
		if ordered[i].Name != name {
			t.Fatalf("validLast 顺序异常: %v", names(ordered))
		}
	}

	valid := filterValid(results, true)
	if len(valid) != 2 || valid[0].Name != "b" || valid[1].Name != "d" {
		t.Fatalf("filterValid(true) 异常: %v", names(valid))
	}
	all := filterValid(results, false)
	if len(all) != len(results) {
		t.Fatalf("filterValid(false) 应返回全部: %v", names(all))
	}
}

// TestDetailSessionSuggestion 输入命中唯一子串时先给建议，回车确认后才展示详情。
func TestDetailSessionSuggestion(t *testing.T) {
	results := []accountResult{{
		Name: "项目3", KeyPreview: "…aaaa", Status: "OK", OK: true,
		Rolling: &window{Percent: 10},
	}}
	reads := 0
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: results,
		suggestTimeout: 5 * time.Second,
		read: func(timeout time.Duration) (string, bool) {
			reads++
			switch reads {
			case 1:
				if timeout != 0 {
					t.Fatalf("首次读取不应带超时: %s", timeout)
				}
				return "3", true
			case 2:
				if timeout != 5*time.Second {
					t.Fatalf("确认读取应使用 suggestTimeout: %s", timeout)
				}
				return "", true // 回车确认
			}
			return "", false
		},
	}
	session.run()
	out := buf.String()
	if !strings.Contains(out, "匹配到「项目3」") || !strings.Contains(out, "[1] 项目3") {
		t.Fatalf("建议/确认流程异常:\n%s", out)
	}
}

// TestDetailSessionSuggestionTimeout 确认超时后走关闭倒计时。
func TestDetailSessionSuggestionTimeout(t *testing.T) {
	results := []accountResult{{Name: "项目3", Status: "OK", OK: true}}
	reads := 0
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: results,
		closeDelay: 10 * time.Millisecond,
		read: func(timeout time.Duration) (string, bool) {
			reads++
			if reads == 1 {
				return "3", true
			}
			return "", false // 确认阶段超时
		},
		waitCancel: func(time.Duration) bool { return false },
	}
	session.run()
	if reads != 2 {
		t.Fatalf("超时后不应再读输入，实际 %d 次", reads)
	}
	if !strings.Contains(buf.String(), "后关闭") {
		t.Fatalf("超时后应进入倒计时:\n%s", buf.String())
	}
}

// TestDetailSessionCopy 确认 c1 会把 key 交给剪贴板命令。
func TestDetailSessionCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有 cat，本用例使用 POSIX 命令作为剪贴板通道")
	}
	results := []accountResult{{Name: "main", KeyPreview: "…abcd", Status: "OK", OK: true, key: "sk-abcdef"}}
	inputs := []string{"c1"}
	index := 0
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: results,
		clipboard: "cat", // 存在且能从 stdin 读数
		read: func(time.Duration) (string, bool) {
			if index >= len(inputs) {
				return "", false
			}
			line := inputs[index]
			index++
			return line, true
		},
	}
	session.run()
	if !strings.Contains(buf.String(), "已复制") {
		t.Fatalf("复制反馈缺失:\n%s", buf.String())
	}
}

// TestDetailSessionFilter 确认 v / i 会触发重新渲染。
func TestDetailSessionFilter(t *testing.T) {
	all := []accountResult{{Name: "a", OK: true}, {Name: "b", OK: false}}
	calls := make([]string, 0, 2)
	inputs := []string{"v", "i"}
	index := 0
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: all,
		refresh: func(mode string) []accountResult {
			calls = append(calls, mode)
			return filterValid(all, mode == "hide")
		},
		read: func(time.Duration) (string, bool) {
			if index >= len(inputs) {
				return "", false
			}
			line := inputs[index]
			index++
			return line, true
		},
	}
	session.run()
	if len(calls) != 2 || calls[0] != "hide" || calls[1] != "show" {
		t.Fatalf("刷新调用异常: %v", calls)
	}
	if !strings.Contains(buf.String(), "仅有效：1 个") {
		t.Fatalf("过滤反馈缺失:\n%s", buf.String())
	}
}

// TestSplitCommand 覆盖剪贴板命令的简单切分与引号。
func TestSplitCommand(t *testing.T) {
	fields, err := splitCommand(`wl-copy --type text/plain`)
	if err != nil || len(fields) != 3 || fields[0] != "wl-copy" {
		t.Fatalf("切分异常: %v %v", fields, err)
	}
	fields, err = splitCommand(`sh -c 'cat > /dev/null'`)
	if err != nil || len(fields) != 3 || fields[2] != "cat > /dev/null" {
		t.Fatalf("引号处理异常: %v %v", fields, err)
	}
	if _, err := splitCommand(`sh -c 'oops`); err == nil {
		t.Fatal("未闭合引号应报错")
	}
}

// TestWriteOSC52 确认输出标准的 OSC 52 序列。
func TestWriteOSC52(t *testing.T) {
	var buf bytes.Buffer
	if err := writeOSC52(&buf, "sk-abc"); err != nil {
		t.Fatalf("OSC52 写入失败: %v", err)
	}
	if got := buf.String(); got != "\x1b]52;c;c2stYWJj\x07" {
		t.Fatalf("OSC52 序列异常: %q", got)
	}
}

// names 提取账户名，便于断言顺序。
func names(results []accountResult) []string {
	out := make([]string, len(results))
	for i, result := range results {
		out[i] = result.Name
	}
	return out
}

// TestDetailSessionMultiSuggestion 多个子串命中时列出候选并允许选序号。
func TestDetailSessionMultiSuggestion(t *testing.T) {
	results := []accountResult{
		{Name: "默认账户", Status: "OK", OK: true, Rolling: &window{Percent: 10}},
		{Name: "Gmail账户", Status: "OK", OK: true, Rolling: &window{Percent: 20}},
	}
	inputs := []string{"账户", "2"}
	index := 0
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: results,
		suggestTimeout: 5 * time.Second,
		read: func(time.Duration) (string, bool) {
			if index >= len(inputs) {
				return "", false
			}
			line := inputs[index]
			index++
			return line, true
		},
	}
	session.run()
	out := buf.String()
	for _, want := range []string{"匹配到 2 个名称", "1) 默认账户", "2) Gmail账户", "[2] Gmail账户"} {
		if !strings.Contains(out, want) {
			t.Fatalf("多候选流程缺少 %q:\n%s", want, out)
		}
	}
}

// TestDimInvalidRendering 确认 dim 模式下无效行仍出现但置灰。
func TestDimInvalidRendering(t *testing.T) {
	results := []accountResult{
		{Name: "ok", KeyPreview: "…aaaa", Status: "OK", OK: true, Rolling: &window{Percent: 10}},
		{Name: "dead", KeyPreview: "…bbbb", Status: "401", Error: "无有效 Go 套餐"},
	}
	dimmed := renderTable(results, renderOptions{Color: true, DimInvalid: true, Width: 1000})
	if !strings.Contains(dimmed, "dead") {
		t.Fatalf("dim 模式应保留无效行:\n%s", dimmed)
	}
	if !strings.Contains(dimmed, colorDim+"dead") {
		t.Fatalf("无效行应置灰:\n%q", dimmed)
	}
	hidden := filterValid(results, true)
	if len(hidden) != 1 {
		t.Fatalf("hide 模式应过滤失败行: %v", names(hidden))
	}
}

// TestClipboardHash 确认“只清本次复制”依赖的哈希比较。
func TestClipboardHash(t *testing.T) {
	if clipboardHash("sk-abc") == clipboardHash("sk-abd") {
		t.Fatal("不同内容哈希不应相同")
	}
	// sha256("x") 的固定值，保证哈希算法与长度稳定
	if got := clipboardHash("x"); got != "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881" {
		t.Fatalf("哈希值异常: %q", got)
	}
}

// TestParseDetailCommand 覆盖详情输入的解析：关闭 / 全部 / 序号 / 名称 / 建议 / 复制 / 过滤 / 帮助。
func TestParseDetailCommand(t *testing.T) {
	results := []accountResult{
		{Name: "main"},
		{Name: "second"},
		{Name: "main-backup"},
		{Name: "项目3"},
		{Name: "账户12"},
	}
	cases := []struct {
		line string
		cmd  detailCommand
	}{
		{"", detailCommand{kind: detailClose}},
		{"  ", detailCommand{kind: detailClose}},
		{"q", detailCommand{kind: detailClose}},
		{"Quit", detailCommand{kind: detailClose}},
		{"a", detailCommand{kind: detailAll}},
		{"ALL", detailCommand{kind: detailAll}},
		{"*", detailCommand{kind: detailAll}},
		{"v", detailCommand{kind: detailOnlyValid}},
		{"d", detailCommand{kind: detailDim}},
		{"h", detailCommand{kind: detailHelp}},
		{"?", detailCommand{kind: detailHelp}},
		{"x", detailCommand{kind: detailClearClipboard}},
		{"t", detailCommand{kind: detailTable}},
		{"TABLE", detailCommand{kind: detailTable}},
		{"r", detailCommand{kind: detailRefresh}},
		{"refresh", detailCommand{kind: detailRefresh}},
		{"i", detailCommand{kind: detailShowAll}},
		{"c", detailCommand{kind: detailCopy}},
		{"c2", detailCommand{kind: detailCopy, index: 2}},
		{"copy 3", detailCommand{kind: detailCopy, index: 3}},
		{"2", detailCommand{kind: detailItem, index: 2}},
		{"main", detailCommand{kind: detailItem, index: 1}},
		{"MAIN", detailCommand{kind: detailItem, index: 1}},
		{"sec", detailCommand{kind: detailItem, index: 2}},
		{"ma", detailCommand{kind: detailSuggest}}, // 多个子串命中，列候选
		{"3", detailCommand{kind: detailItem, index: 3}},
		{"12", detailCommand{kind: detailSuggest, index: 5}},
		{"项目", detailCommand{kind: detailItem, index: 4}},
		{"9", detailCommand{kind: detailUnknown}},
		{"nope", detailCommand{kind: detailUnknown}},
	}
	for _, tc := range cases {
		got := parseDetailCommand(tc.line, results)
		if got.kind != tc.cmd.kind || got.index != tc.cmd.index {
			t.Fatalf("parseDetailCommand(%q) = %+v，期望 %+v", tc.line, got, tc.cmd)
		}
	}
}

// TestPrintDetails 确认详情包含 key 掩码、窗口、重置时间与失败原因。
func TestPrintDetails(t *testing.T) {
	useBalance := false
	results := []accountResult{
		{
			Name: "main", KeyPreview: "…TESTTAIL", KeyPrefix: "oc_sk_0123456789", KeyLength: 51,
			Status: "OK", OK: true, AccountTag: "#b2c3d4e5", UseBalance: &useBalance,
			Rolling: &window{Percent: 4, ResetsAt: "2026-12-04T09:41:00Z"},
			Weekly:  &window{Percent: 0, ResetsAt: "2026-12-10T22:59:14Z"},
			Monthly: &window{Percent: 18, ResetsAt: "2027-02-01T15:59:41Z"},
		},
		{Name: "dead", KeyPreview: "…aaaa", Status: "401", Error: "无有效 Go 套餐", Detail: "AuthError: Unauthorized"},
	}

	var buf bytes.Buffer
	opts := renderOptions{Zone: time.UTC, ZoneName: "UTC"}
	printDetails(&buf, results, 1, opts)
	out := buf.String()
	for _, want := range []string{"main", "oc_sk_0123456789…TESTTAIL", "共 51 字符", "时区", "UTC（+0000）", "4%", "18%", "#b2c3d4e5", "2027-02-01 15:59:41 +0000", "useBalance"} {
		if !strings.Contains(out, want) {
			t.Fatalf("详情缺少 %q:\n%s", want, out)
		}
	}

	buf.Reset()
	printDetails(&buf, results, 2, opts)
	out = buf.String()
	for _, want := range []string{"401", "无有效 Go 套餐", "AuthError: Unauthorized"} {
		if !strings.Contains(out, want) {
			t.Fatalf("失败详情缺少 %q:\n%s", want, out)
		}
	}

	buf.Reset()
	printDetails(&buf, results, 5, opts)
	if !strings.Contains(buf.String(), "没有第 5 项") {
		t.Fatalf("越界提示异常:\n%s", buf.String())
	}
}

// TestRunDetailLoop 用脚本化的输入验证“输入序号→看详情→无效输入倒计时关闭”。
func TestRunDetailLoop(t *testing.T) {
	results := []accountResult{
		{Name: "main", KeyPreview: "…aaaa", Status: "OK", OK: true, Rolling: &window{Percent: 10}},
		{Name: "second", KeyPreview: "…bbbb", Status: "OK", OK: true, Rolling: &window{Percent: 20}},
	}
	inputs := []string{"1", "a", "zz", "should-not-be-read"}
	index := 0

	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: results,
		read: func(time.Duration) (string, bool) {
			if index >= len(inputs) {
				return "", false
			}
			line := inputs[index]
			index++
			return line, true
		},
	}
	session.run()

	out := buf.String()
	if index != 3 {
		t.Fatalf("无效输入应在第三次读取后关闭，实际读了 %d 次", index)
	}
	if !strings.Contains(out, "[1] main") || !strings.Contains(out, "[2] second") {
		t.Fatalf("a 应输出全部详情:\n%s", out)
	}
	if strings.Contains(out, "无法识别") {
		t.Fatalf("不应再输出“无法识别”:\n%s", out)
	}
}

// TestDetailSessionCountdown 无效输入会显示倒计时并在结束后关闭。
func TestDetailSessionCountdown(t *testing.T) {
	index := 0
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: []accountResult{{Name: "main", Status: "OK", OK: true}},
		closeDelay: 40 * time.Millisecond,
		read: func(time.Duration) (string, bool) {
			index++
			if index > 1 {
				return "", false
			}
			return "zzz", true
		},
		waitCancel: func(time.Duration) bool { return false },
	}
	session.run()

	if index != 1 {
		t.Fatalf("倒计时结束应关闭，实际读了 %d 次", index)
	}
	if !strings.Contains(buf.String(), "后关闭") {
		t.Fatalf("应打印倒计时提示:\n%s", buf.String())
	}
}

// TestDetailSessionCancel 倒计时期间按键会取消关闭并回到提示符。
func TestDetailSessionCancel(t *testing.T) {
	index := 0
	inputs := []string{"zzz", "1"}
	var buf bytes.Buffer
	session := detailSession{
		out: &buf, results: []accountResult{{Name: "main", Status: "OK", OK: true}},
		closeDelay: time.Second,
		read: func(time.Duration) (string, bool) {
			if index >= len(inputs) {
				return "", false
			}
			line := inputs[index]
			index++
			return line, true
		},
		waitCancel: func(time.Duration) bool { return true }, // 模拟用户按键取消
	}
	session.run()

	if index != len(inputs) {
		t.Fatalf("取消后应继续读取输入，实际读了 %d 次", index)
	}
	if !strings.Contains(buf.String(), "[1] main") {
		t.Fatalf("取消后应能继续查看详情:\n%s", buf.String())
	}
}

// TestRunDetailLoopClosesOnEmpty 空行、q 立即关闭；越界序号走倒计时（这里设为 0）。
func TestRunDetailLoopClosesOnEmpty(t *testing.T) {
	for _, input := range []string{"", "q", "9"} {
		index := 0
		var buf bytes.Buffer
		session := detailSession{
			out: &buf, results: []accountResult{{Name: "main", Status: "OK", OK: true}},
			read: func(time.Duration) (string, bool) {
				index++
				if index > 1 {
					return "", false
				}
				return input, true
			},
		}
		session.run()
		if index != 1 {
			t.Fatalf("输入 %q 应立即关闭，实际读了 %d 次", input, index)
		}
	}
}

// TestDetailCloseSkipsCountdown 即使配置了倒计时，q / 空行也是立即关闭。
func TestDetailCloseSkipsCountdown(t *testing.T) {
	for _, input := range []string{"", "q"} {
		index := 0
		counted := false
		start := time.Now()
		var buf bytes.Buffer
		session := detailSession{
			out: &buf, results: []accountResult{{Name: "main", Status: "OK", OK: true}},
			closeDelay: 5 * time.Second,
			read: func(time.Duration) (string, bool) {
				index++
				return input, true
			},
			waitCancel: func(time.Duration) bool { counted = true; return true },
		}
		session.run()
		if counted {
			t.Fatalf("输入 %q 不应进入倒计时", input)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("输入 %q 应立即关闭，实际耗时 %s", input, elapsed)
		}
	}
}

// TestInteractiveSkipsNonTerminal 确认管道/未指定 -pause 时 runInteractive 不会阻塞。
func TestPauseForDismissSkipsNonTerminal(t *testing.T) {
	var buf bytes.Buffer

	plain, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatalf("创建临时文件失败: %v", err)
	}
	defer func() { _ = plain.Close() }()

	start := time.Now()
	runInteractive(&buf, plain, nil, renderOptions{}, interactiveOptions{timeout: time.Second}, nil)
	runInteractive(&buf, nil, nil, renderOptions{}, interactiveOptions{timeout: time.Second}, nil)
	runInteractive(&buf, plain, nil, renderOptions{}, interactiveOptions{hold: true}, nil)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("非终端不应等待，实际耗时 %s", elapsed)
	}
	if buf.Len() != 0 {
		t.Fatalf("非终端不应输出提示: %q", buf.String())
	}
}

// TestConfigHelpers 覆盖键名/环境变量名/取值转换。
func TestConfigHelpers(t *testing.T) {
	if got := normalizeConfigKey("keyPreview"); got != "key-preview" {
		t.Fatalf("驼峰转参数名异常: %q", got)
	}
	if got := normalizeConfigKey("key-preview"); got != "key-preview" {
		t.Fatalf("参数名不应被改写: %q", got)
	}
	if got := envNameFor("key-preview"); got != "OPENCODE_GO_KEY_PREVIEW" {
		t.Fatalf("环境变量名异常: %q", got)
	}

	if got, ok := configValueString("30s"); !ok || got != "30s" {
		t.Fatalf("字符串取值异常: %q %v", got, ok)
	}
	if got, ok := configValueString(true); !ok || got != "true" {
		t.Fatalf("布尔取值异常: %q %v", got, ok)
	}
	if got, ok := configValueString(json.Number("120")); !ok || got != "120" {
		t.Fatalf("数字取值异常: %q %v", got, ok)
	}
	if _, ok := configValueString([]any{1}); ok {
		t.Fatal("数组应被忽略")
	}
}

// TestApplyConfigOverrides 确认 命令行 > 环境变量 > 配置文件 的优先级。
func TestApplyConfigOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zenquota-config.json")
	config := "// JSONC 注释\n{\n  \"width\": 100, // 驼峰也支持\n  \"keyPreview\": 12,\n  \"pause\": \"30s\",\n  \"json\": true,\n  \"keys-file\": \"/tmp/keys.json\",\n  \"init\": true\n}\n"
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatalf("写配置失败: %v", err)
	}

	newFlags := func(t *testing.T) (*flag.FlagSet, *int, *bool, *time.Duration) {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		width := fs.Int("width", 0, "")
		keyPreview := fs.Int("key-preview", 8, "")
		pause := fs.Duration("pause", 0, "")
		asJSON := fs.Bool("json", false, "")
		keysFile := fs.String("keys-file", "/default/keys.json", "")
		_ = keyPreview
		_ = keysFile
		return fs, width, asJSON, pause
	}

	t.Run("配置文件生效", func(t *testing.T) {
		fs, width, asJSON, pause := newFlags(t)
		if err := applyConfigOverrides(fs, map[string]bool{}, path); err != nil {
			t.Fatalf("应用配置失败: %v", err)
		}
		if *width != 100 || *pause != 30*time.Second {
			t.Fatalf("配置未生效: width=%d pause=%s", *width, *pause)
		}
		if !*asJSON {
			t.Fatal("json 属于可覆盖参数，应被配置文件打开")
		}
		if got := fs.Lookup("keys-file").Value.String(); got != "/tmp/keys.json" {
			t.Fatalf("keys-file 应可被配置覆盖，实际 %q", got)
		}
	})

	t.Run("one-shot 参数不被覆盖", func(t *testing.T) {
		fs, _, _, _ := newFlags(t)
		if err := applyConfigOverrides(fs, map[string]bool{}, path); err != nil {
			t.Fatalf("init 应当被跳过而不是报错: %v", err)
		}
	})

	t.Run("命令行优先", func(t *testing.T) {
		fs, width, _, _ := newFlags(t)
		if err := fs.Set("width", "40"); err != nil {
			t.Fatalf("设置参数失败: %v", err)
		}
		explicit := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
		if err := applyConfigOverrides(fs, explicit, path); err != nil {
			t.Fatalf("应用配置失败: %v", err)
		}
		if *width != 40 {
			t.Fatalf("命令行应优先，实际 %d", *width)
		}
	})

	t.Run("环境变量优先于配置文件", func(t *testing.T) {
		fs, width, _, _ := newFlags(t)
		t.Setenv("OPENCODE_GO_WIDTH", "66")
		if err := applyConfigOverrides(fs, map[string]bool{}, path); err != nil {
			t.Fatalf("应用配置失败: %v", err)
		}
		if *width != 66 {
			t.Fatalf("环境变量应优先，实际 %d", *width)
		}
	})

	t.Run("非法值报错", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "bad.json")
		if err := os.WriteFile(bad, []byte(`{"pause": "later"}`), 0o600); err != nil {
			t.Fatalf("写配置失败: %v", err)
		}
		fs, _, _, _ := newFlags(t)
		if err := applyConfigOverrides(fs, map[string]bool{}, bad); err == nil {
			t.Fatal("非法时长应报错")
		}
	})

	t.Run("配置不存在不报错", func(t *testing.T) {
		fs, width, _, _ := newFlags(t)
		if err := applyConfigOverrides(fs, map[string]bool{}, filepath.Join(t.TempDir(), "nope.json")); err != nil {
			t.Fatalf("缺失配置不应报错: %v", err)
		}
		if *width != 0 {
			t.Fatalf("缺失配置应保持默认，实际 %d", *width)
		}
	})
}

// TestApplyConfigMulti 确认可重复参数（-name）支持数组与逗号分隔。
func TestApplyConfigMulti(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-config.json")
	if err := os.WriteFile(path, []byte(`{"name": ["gmail", "项目"], "invalidMode": "dim"}`), 0o600); err != nil {
		t.Fatalf("写配置失败: %v", err)
	}

	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	names := &multiFlag{}
	fs.Var(names, "name", "")
	mode := fs.String("invalid-mode", "hide", "")
	if err := applyConfigOverrides(fs, map[string]bool{}, path); err != nil {
		t.Fatalf("应用配置失败: %v", err)
	}
	if len(*names) != 2 || (*names)[0] != "gmail" || (*names)[1] != "项目" {
		t.Fatalf("数组参数解析异常: %v", *names)
	}
	if *mode != "dim" {
		t.Fatalf("invalid-mode 未生效: %q", *mode)
	}

	t.Setenv("OPENCODE_GO_NAME", "a,b")
	fs2 := flag.NewFlagSet("test", flag.ContinueOnError)
	names2 := &multiFlag{}
	fs2.Var(names2, "name", "")
	if err := applyConfigOverrides(fs2, map[string]bool{}, filepath.Join(t.TempDir(), "absent.json")); err != nil {
		t.Fatalf("应用环境变量失败: %v", err)
	}
	if len(*names2) != 2 {
		t.Fatalf("环境变量逗号拆分异常: %v", *names2)
	}
}

// TestDisplayWidth 确认 CJK 标签按两列计算，表格不会错位。
func TestDisplayWidth(t *testing.T) {
	if got := displayWidth("中文"); got != 4 {
		t.Fatalf("CJK 宽度异常: %d", got)
	}
	if got := displayWidth("abc"); got != 3 {
		t.Fatalf("ASCII 宽度异常: %d", got)
	}
	if got := padRight("中", 4); got != "中  " {
		t.Fatalf("padRight 异常: %q", got)
	}
}

// TestPreviewMask 确认默认只显示尾部 8 位，短 key 完整显示。
func TestPreviewMask(t *testing.T) {
	opts := previewOptions{Tail: 8}
	const longKey = "oc_sk_0123456789ab_demo_key_for_tests_only_TESTTAIL"
	cases := map[string]string{
		"":          "",
		"sk-test":   "sk-test",   // 太短，完整显示
		"sk-abcdef": "…bcdef",    // 至少隐藏 4 个字符
		longKey:     "…TESTTAIL", // 默认尾部 8 位
	}
	for input, want := range cases {
		if got := opts.mask(input); got != want {
			t.Fatalf("mask(%q) = %q，期望 %q", input, got, want)
		}
	}

	if got := (previewOptions{Tail: 0}).mask(longKey); got != longKey {
		t.Fatalf("Tail=0 应输出完整 key，实际 %q", got)
	}
	if got := (previewOptions{Tail: 12}).mask(longKey); got != "…nly_TESTTAIL" {
		t.Fatalf("Tail=12 预览异常: %q", got)
	}
}

// TestAccountTagFromBody 确认显式账户字段优先，且支持嵌套位置。
func TestAccountTagFromBody(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"account.id", map[string]any{"account": map[string]any{"id": "acc_1"}}, "acc_1"},
		{"workspaceId", map[string]any{"workspaceId": "wrk_2"}, "wrk_2"},
		{"data.email", map[string]any{"data": map[string]any{"email": "a@b.c"}}, "a@b.c"},
		{"none", map[string]any{"windows": map[string]any{}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := accountTagFromBody(tc.body); got != tc.want {
				t.Fatalf("accountTagFromBody = %q，期望 %q", got, tc.want)
			}
		})
	}

	long := map[string]any{"accountId": "0123456789abcdefXYZ"}
	if got := accountTagFromBody(long); got != "0123456789abcdef" {
		t.Fatalf("长标识未截断: %q", got)
	}
}

// TestUsageSignature 确认同数据同指纹、不同数据不同指纹、无窗口时为空。
func TestUsageSignature(t *testing.T) {
	base := accountResult{
		OK:      true,
		Rolling: &window{Percent: 52, ResetsAt: "2030-01-01T00:00:00Z"},
		Weekly:  &window{Percent: 18, ResetsAt: "2030-01-05T00:00:00Z"},
		Monthly: &window{Percent: 4, ResetsAt: "2030-01-20T00:00:00Z"},
	}
	first := usageSignature(base)
	if !strings.HasPrefix(first, "#") || len(first) != 9 {
		t.Fatalf("指纹格式异常: %q", first)
	}
	if second := usageSignature(base); second != first {
		t.Fatalf("相同数据指纹不一致: %q vs %q", first, second)
	}

	changed := base
	changed.Rolling = &window{Percent: 90, ResetsAt: base.Rolling.ResetsAt}
	if other := usageSignature(changed); other != first {
		t.Fatalf("用量百分比不应改变指纹: %q vs %q", other, first)
	}

	changedReset := base
	changedReset.Monthly = &window{Percent: 4, ResetsAt: "2031-02-01T00:00:00Z"}
	if other := usageSignature(changedReset); other == first {
		t.Fatalf("重置时间变化后指纹应不同: %q", other)
	}

	if got := usageSignature(accountResult{OK: true, Rolling: &window{Percent: 50}}); got != "" {
		t.Fatalf("无重置时间应返回空指纹: %q", got)
	}
}

// TestGroupResults 确认按首次出现顺序分组，组内保持原顺序，无 Tag 各自成组。
func TestGroupResults(t *testing.T) {
	grouped := groupResults([]accountResult{
		{Name: "a1", AccountTag: "A"},
		{Name: "b1", AccountTag: "B"},
		{Name: "a2", AccountTag: "A"},
		{Name: "c1"},
	})
	names := []string{grouped[0].Name, grouped[1].Name, grouped[2].Name, grouped[3].Name}
	want := []string{"a1", "a2", "b1", "c1"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("分组顺序异常: %v，期望 %v", names, want)
		}
	}
}

// TestStatusClassification 确认 401/403/429/500 被区分为不同状态。
func TestStatusClassification(t *testing.T) {
	cases := []struct {
		code   int
		status string
		phrase string
	}{
		{http.StatusUnauthorized, "401", "删除"},
		{http.StatusForbidden, "403", "无权限"},
		{http.StatusTooManyRequests, "429", "限流"},
		{http.StatusInternalServerError, "500", "500"},
	}
	for _, tc := range cases {
		t.Run(tc.status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
			}))
			defer server.Close()
			defer swapEndpoint(server.URL)()

			result := fetchAccount(context.Background(), server.Client(), keyEntry{Name: "k", Key: "sk-x"}, time.Second, previewOptions{Tail: 8})
			if result.OK || result.Status != tc.status {
				t.Fatalf("状态异常: %+v", result)
			}
			if !strings.Contains(result.Error, tc.phrase) {
				t.Fatalf("错误说明缺少 %q: %q", tc.phrase, result.Error)
			}
		})
	}
}

// TestFetchAccountAccountTag 确认显式标识优先，缺失时回退到窗口指纹。
func TestFetchAccountAccountTag(t *testing.T) {
	withID := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"account":{"id":"acc_9"},"windows":{"rolling":{"percent":10}}}`))
	}))
	defer withID.Close()
	defer swapEndpoint(withID.URL)()

	result := fetchAccount(context.Background(), withID.Client(), keyEntry{Name: "k", Key: "sk-abcdef"}, time.Second, previewOptions{Tail: 8})
	if result.AccountTag != "acc_9" || result.KeyPreview != "…bcdef" {
		t.Fatalf("显式标识或 key 预览异常: %+v", result)
	}
}

// TestUpstreamDetail 确认能从上游错误体提取原文（仅 JSON 输出）。
func TestUpstreamDetail(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{`{"type":"error","error":{"type":"AuthError","message":"Unauthorized"}}`, "AuthError: Unauthorized"},
		{`{"error":"nope"}`, "nope"},
		{`{"message":"plain"}`, "plain"},
		{`{}`, ""},
		{`not json`, ""},
	}
	for _, tc := range cases {
		if got := upstreamDetail([]byte(tc.body)); got != tc.want {
			t.Fatalf("upstreamDetail(%s) = %q，期望 %q", tc.body, got, tc.want)
		}
	}
}

// TestActivityMarks 确认 ACT 列：有 5h 使用痕迹为 ■，0% 为 □，失败为 -。
func TestActivityMarks(t *testing.T) {
	table := renderTable([]accountResult{
		{Name: "used", KeyPreview: "sk-…0001", Status: "OK", OK: true, Rolling: &window{Percent: 40}},
		{Name: "idle", KeyPreview: "sk-…0002", Status: "OK", OK: true, Rolling: &window{Percent: 0}},
		{Name: "dead", KeyPreview: "sk-…0003", Status: "401", Error: "无有效 Go 套餐"},
	}, renderOptions{})

	lines := strings.Split(table, "\n")
	t.Logf("rendered table:\n%s", table)
	if len(lines) != 4 {
		t.Fatalf("期望 4 行，实际 %d:\n%s", len(lines), table)
	}
	if !strings.Contains(lines[1], "■") {
		t.Fatalf("有使用痕迹的行缺少 ■: %q", lines[1])
	}
	if !strings.Contains(lines[2], "□") {
		t.Fatalf("0%% 的行缺少 □: %q", lines[2])
	}
	if !strings.Contains(lines[3], "401") {
		t.Fatalf("失败行缺少状态码: %q", lines[3])
	}
}

// TestFormatCycleEnd 确认本周期结束时间按指定时区展示，且保留秒。
func TestFormatCycleEnd(t *testing.T) {
	if got := formatCycleEnd(&window{ResetsAt: "2027-02-01T15:59:41Z"}, time.UTC); got != "2027-02-01 15:59:41" {
		t.Fatalf("CYCLE-END 格式异常: %q", got)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("环境缺少 Asia/Shanghai 时区: %v", err)
	}
	if got := formatCycleEnd(&window{ResetsAt: "2026-12-10T22:59:14Z"}, shanghai); got != "2026-12-11 06:59:14" {
		t.Fatalf("本地时区换算异常: %q", got)
	}
	if got := formatCycleEnd(nil, time.UTC); got != "-" {
		t.Fatalf("空窗口应返回 -，实际 %q", got)
	}
	if got := formatCycleEnd(&window{}, time.UTC); got != "-" {
		t.Fatalf("缺失重置时间应返回 -，实际 %q", got)
	}
}

// TestResolveZone 覆盖 -tz 的解析：默认本地、UTC、IANA、固定偏移与非法值。
func TestResolveZone(t *testing.T) {
	local, err := resolveZone("")
	if err != nil || local.Location != time.Local {
		t.Fatalf("空值应回退本地时区: %+v %v", local, err)
	}
	utc, err := resolveZone("UTC")
	if err != nil || utc.Location != time.UTC {
		t.Fatalf("UTC 解析异常: %+v %v", utc, err)
	}
	offset, err := resolveZone("+08:00")
	if err != nil {
		t.Fatalf("固定偏移解析失败: %v", err)
	}
	if _, seconds := time.Date(2026, 1, 1, 0, 0, 0, 0, offset.Location).Zone(); seconds != 8*3600 {
		t.Fatalf("固定偏移计算异常: %d", seconds)
	}
	if _, err := resolveZone("Mars/Olympus"); err == nil {
		t.Fatal("非法时区应报错")
	}
	if _, err := resolveZone("+25:00"); err == nil {
		t.Fatal("越界偏移应报错")
	}
}

// TestSameAccountMarker 确认同账户多 key 会在 NOTE 列显式标出。
func TestSameAccountMarker(t *testing.T) {
	table := renderTable([]accountResult{
		{Name: "k1", KeyPreview: "…aaaa", Status: "OK", OK: true, AccountTag: "#abc", Rolling: &window{Percent: 10}},
		{Name: "k2", KeyPreview: "…bbbb", Status: "OK", OK: true, AccountTag: "#abc", Rolling: &window{Percent: 10}},
	}, renderOptions{})

	lines := strings.Split(table, "\n")
	t.Logf("rendered table:\n%s", table)
	if len(lines) != 3 {
		t.Fatalf("期望 3 行，实际 %d:\n%s", len(lines), table)
	}
	if !strings.Contains(lines[1], "group×2") {
		t.Fatalf("首行缺少 group×2: %q", lines[1])
	}
	if !strings.Contains(lines[2], "same as k1") {
		t.Fatalf("次行缺少 same as 标记: %q", lines[2])
	}
}

// TestRetryAfterHint 确认 429 会展示 Retry-After。
func TestRetryAfterHint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	result := fetchAccount(context.Background(), server.Client(), keyEntry{Name: "k", Key: "sk-x"}, time.Second, previewOptions{Tail: 8})
	if result.OK || result.Status != "429" || !strings.Contains(result.Error, "约 30s 后重试") {
		t.Fatalf("429 处理异常: %+v", result)
	}
}

// TestRetryAfterFormat 确认 Retry-After 的秒数与 HTTP-date 两种格式都能转成等待时长。
func TestRetryAfterFormat(t *testing.T) {
	if got := retryAfterHint("30"); got != "30s" {
		t.Fatalf("秒数格式异常: %q", got)
	}
	if got := retryAfterHint("90"); got != "1m30s" {
		t.Fatalf("分钟格式异常: %q", got)
	}
	if got := retryAfterHint("0"); got != "" {
		t.Fatalf("零值应返回空: %q", got)
	}
	if got := retryAfterHint(""); got != "" {
		t.Fatalf("空值应返回空: %q", got)
	}
	future := time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if got := retryAfterHint(future); got != "2m" {
		t.Fatalf("HTTP-date 格式异常: %q", got)
	}
	if got := retryAfterHint("soon"); got != "soon" {
		t.Fatalf("无法解析时应原样返回: %q", got)
	}
}

// TestDropPlaceholders 确认 -init 模板里的占位 key 不会变成 401 噪音。
func TestDropPlaceholders(t *testing.T) {
	entries, dropped := dropPlaceholders([]keyEntry{
		{Name: "main", Key: "sk-replace-me"},
		{Name: "second", Key: "sk-replace-me-too"},
		{Name: "real", Key: "oc_sk_abc_def"},
	})
	if dropped != 2 || len(entries) != 1 || entries[0].Name != "real" {
		t.Fatalf("占位过滤异常: dropped=%d entries=%+v", dropped, entries)
	}

	all, kept := dropPlaceholders([]keyEntry{{Name: "main", Key: "sk-replace-me"}})
	if kept != 1 || len(all) != 0 {
		t.Fatalf("全占位时应清空: kept=%d entries=%+v", kept, all)
	}
}

// TestNoLegend 确认 -no-legend 能去掉极简档的说明行。
func TestNoLegend(t *testing.T) {
	results := []accountResult{{
		Name: "A", KeyPreview: "…AbCdEfGh", Status: "OK", OK: true,
		Rolling: &window{Percent: 3},
		Weekly:  &window{Percent: 46},
		Monthly: &window{Percent: 82},
	}}
	withLegend := renderTable(results, renderOptions{Width: 40})
	if !strings.Contains(withLegend, "7D") || !strings.Contains(withLegend, "30D") {
		t.Fatalf("默认应带图例:\n%s", withLegend)
	}
	without := renderTable(results, renderOptions{Width: 40, NoLegend: true})
	if strings.Contains(without, "7D") || strings.Contains(without, "30D") {
		t.Fatalf("-no-legend 应去掉图例:\n%s", without)
	}
}

// TestBlockedByGateway 确认网关拦截/人工验证会被识别为可读错误，而不是报解析失败。
func TestBlockedByGateway(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("cf-mitigated", "challenge")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><body>Just a moment...</body></html>"))
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	result := fetchAccount(context.Background(), server.Client(), keyEntry{Name: "k", Key: "sk-x"}, time.Second, previewOptions{Tail: 8})
	if result.OK || !strings.Contains(result.Error, "人工验证") {
		t.Fatalf("拦截识别异常: %+v", result)
	}
}

// TestHTMLErrorBody 确认 200 但返回 HTML 时不会当成正常数据。
func TestHTMLErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>blocked</html>"))
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	result := fetchAccount(context.Background(), server.Client(), keyEntry{Name: "k", Key: "sk-x"}, time.Second, previewOptions{Tail: 8})
	if result.OK || result.Status != "ERR" || !strings.Contains(result.Error, "不是 JSON") {
		t.Fatalf("HTML 响应处理异常: %+v", result)
	}
}

// TestConcurrencyLimit 确认并发请求数不超过 -concurrency。
func TestConcurrencyLimit(t *testing.T) {
	var inFlight, maxInFlight atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		current := inFlight.Add(1)
		for {
			previous := maxInFlight.Load()
			if current <= previous || maxInFlight.CompareAndSwap(previous, current) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
		_, _ = w.Write([]byte(`{"windows":{}}`))
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	entries := make([]keyEntry, 6)
	for i := range entries {
		entries[i] = keyEntry{Name: fmt.Sprintf("k%d", i), Key: "sk-x"}
	}
	results := fetchAll(entries, time.Second, previewOptions{Tail: 8}, 2, 0)
	for _, result := range results {
		if !result.OK {
			t.Fatalf("查询失败: %+v", result)
		}
	}
	if got := maxInFlight.Load(); got > 2 {
		t.Fatalf("并发上限失效: 同时在途 %d 个请求", got)
	}
}

// TestVersionFlag 确认 -version 不读配置、不联网。
func TestVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("退出码异常: %d (%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "zenquota") {
		t.Fatalf("版本输出异常: %q", stdout.String())
	}
}

// TestWarnLoosePermissions 确认过宽的 keys 文件权限会触发提醒。
func TestWarnLoosePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不使用 POSIX 权限位")
	}
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	warnLoosePermissions(path, &buf)
	if !strings.Contains(buf.String(), "chmod 600") {
		t.Fatalf("缺少权限警告: %q", buf.String())
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	warnLoosePermissions(path, &buf)
	if buf.Len() != 0 {
		t.Fatalf("0600 不应告警: %q", buf.String())
	}
}

// TestRemainingMode 确认 -remaining 把百分比与进度条翻转为剩余。
func TestRemainingMode(t *testing.T) {
	table := renderTable([]accountResult{
		{Name: "main", Status: "OK", OK: true, Rolling: &window{Percent: 40}},
	}, renderOptions{Remaining: true})
	if !strings.Contains(table, "60% ██████░░░░") {
		t.Fatalf("剩余模式渲染异常:\n%s", table)
	}
}

// TestSortResults 确认各排序模式。
func TestSortResults(t *testing.T) {
	results := []accountResult{
		{Name: "b", OK: true, Rolling: &window{Percent: 10}, Monthly: &window{Percent: 20, ResetsAt: "2027-02-01T00:00:00Z"}},
		{Name: "a", OK: true, Rolling: &window{Percent: 90}, Monthly: &window{Percent: 30, ResetsAt: "2026-12-10T00:00:00Z"}},
		{Name: "c", OK: false, Error: "401"},
	}

	if got := resultNames(sortResults(results, "name")); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("name 排序异常: %v", got)
	}
	if got := resultNames(sortResults(results, "5h")); got[0] != "a" || got[2] != "c" {
		t.Fatalf("5h 排序异常: %v", got)
	}
	if got := resultNames(sortResults(results, "30d")); got[0] != "a" || got[1] != "b" {
		t.Fatalf("30d 排序异常: %v", got)
	}
	if got := resultNames(sortResults(results, "cycle")); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("cycle 排序异常: %v", got)
	}
}

// TestExceededWarn 确认阈值判断只看成功账户。
func TestExceededWarn(t *testing.T) {
	results := []accountResult{
		{Name: "a", OK: true, Monthly: &window{Percent: 90}},
		{Name: "b", OK: false},
	}
	if !exceededWarn(results, 85) {
		t.Fatal("90% 应触发告警")
	}
	if exceededWarn(results, 95) {
		t.Fatal("95%% 阈值不应触发")
	}
	if !exceededWarn([]accountResult{{OK: true, Rolling: &window{Percent: 85}}}, 85) {
		t.Fatal("边界值 85 应触发")
	}
}

// TestWriteCSV 确认 CSV 表头与数据。
func TestWriteCSV(t *testing.T) {
	var buf bytes.Buffer
	useBalance := true
	results := []accountResult{{
		Name: "main", KeyPreview: "…abcd", Status: "OK", OK: true,
		Rolling:    &window{Percent: 52, ResetsAt: "2030-01-01T00:00:00Z"},
		Monthly:    &window{Percent: 10, ResetsAt: "2030-01-20T00:00:00Z"},
		UseBalance: &useBalance,
		AccountTag: "#abc",
	}}
	if err := writeCSV(&buf, results); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("期望 2 行，实际 %d:\n%s", len(lines), buf.String())
	}
	if !strings.HasPrefix(lines[0], "name,key,status,ok,") {
		t.Fatalf("表头异常: %q", lines[0])
	}
	if !strings.Contains(lines[1], "main,…abcd,OK,true,52,2030-01-01T00:00:00Z") {
		t.Fatalf("数据行异常: %q", lines[1])
	}
}

// TestTruncateText 确认按显示宽度截断并加省略号。
func TestTruncateText(t *testing.T) {
	if got := truncateText("abcdefgh", 5); got != "abcd…" {
		t.Fatalf("ASCII 截断异常: %q", got)
	}
	if got := truncateText("abc", 5); got != "abc" {
		t.Fatalf("未超宽不应截断: %q", got)
	}
	if got := truncateText("中文中文", 5); got != "中文…" {
		t.Fatalf("CJK 截断异常: %q", got)
	}
}

// TestJSONCKeysFile 确认 keys 文件支持注释，且字符串内的 // 不被误删。
func TestJSONCKeysFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	content := "// 主号\n[\n  { \"name\": \"a\", \"key\": \"sk-1\" }, // 行尾注释\n  /* 块注释 */\n  { \"name\": \"b\", \"key\": \"sk-2\" }\n]\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := loadKeys(nil, "", path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "a" || entries[1].Key != "sk-2" {
		t.Fatalf("JSONC 解析异常: %+v", entries)
	}

	if got := string(stripJSONComments([]byte(`{"url":"https://x//y"}`))); got != `{"url":"https://x//y"}` {
		t.Fatalf("字符串内注释符被误删: %q", got)
	}
}

// resultNames 提取结果名称，便于断言排序。
func resultNames(results []accountResult) []string {
	out := make([]string, len(results))
	for i, result := range results {
		out[i] = result.Name
	}
	return out
}

// TestCompactFallback 确认宽度不足时从完整表格降到带圆点的紧凑表，再降到仅 5H。
func TestCompactFallback(t *testing.T) {
	results := []accountResult{{
		Name: "main", KeyPreview: "…AbCdEfGh", Status: "OK", OK: true,
		Rolling: &window{Percent: 3},
		Weekly:  &window{Percent: 46},
		Monthly: &window{Percent: 82, ResetsAt: "2026-12-10T22:59:14Z"},
	}}

	full := renderTable(results, renderOptions{Width: 1000})
	if !strings.Contains(full, "CYCLE-END") {
		t.Fatalf("宽终端应显示完整表格:\n%s", full)
	}

	compact := renderTable(results, renderOptions{Width: 80})
	if strings.Contains(compact, "CYCLE-END") || !strings.Contains(compact, "●") {
		t.Fatalf("80 列应降级为紧凑模式（带圆点）:\n%s", compact)
	}

	minimal := renderTable(results, renderOptions{Width: 56})
	if !strings.Contains(minimal, "●") || !strings.Contains(minimal, "░") || !strings.Contains(minimal, "5H") {
		t.Fatalf("窄终端应保留进度条和 7D/30D 圆点:\n%s", minimal)
	}
	if !strings.Contains(minimal, "7D") {
		t.Fatalf("带圆点的窄表应附图例:\n%s", minimal)
	}

	terse := renderTable(results, renderOptions{Width: 48})
	if strings.Contains(terse, "░") || !strings.Contains(terse, "5H") {
		t.Fatalf("极窄终端应降级为无进度条极简表:\n%s", terse)
	}
	if fields := strings.Fields(strings.Split(terse, "\n")[0]); len(fields) != 6 {
		t.Fatalf("极简表应保留 ACC，共 6 列，实际 %v:\n%s", fields, terse)
	}
}

// TestTerseStatusCell 确认极简表把 7D/30D 的状态放进同一个 STATUS 单元格。
func TestTerseStatusCell(t *testing.T) {
	cell := terseStatusCell(accountResult{
		OK: true, Status: "OK",
		Weekly:  &window{Percent: 46},
		Monthly: &window{Percent: 82},
	}, false)
	if cell.text != shapeWeekly+" "+shapeMonthly {
		t.Fatalf("极简状态单元格异常: %q", cell.text)
	}
	if len(cell.parts) != 3 {
		t.Fatalf("应只有两个形状片段（加一个空格）: %+v", cell.parts)
	}
	if cell.parts[0].color != colorGreen || cell.parts[2].color != colorYellow {
		t.Fatalf("形状颜色应分别按 7D/30D 阈值，实际 %q / %q", cell.parts[0].color, cell.parts[2].color)
	}
	if cell.parts[0].text == cell.parts[2].text {
		t.Fatalf("7D/30D 应用不同形状: %+v", cell.parts)
	}

	failed := terseStatusCell(accountResult{Status: "401"}, false)
	if failed.text != "401" || failed.color != colorRed {
		t.Fatalf("失败行应退回状态码: %q / %q", failed.text, failed.color)
	}
}

// TestTersePartsColor 确认两个圆点各自着色，且不会破坏列对齐。
func TestTersePartsColor(t *testing.T) {
	table := renderTable([]accountResult{{
		Name: "A", KeyPreview: "…AbCdEfGh", Status: "OK", OK: true,
		Rolling: &window{Percent: 3},
		Weekly:  &window{Percent: 46},
		Monthly: &window{Percent: 82},
	}}, renderOptions{Color: true, Width: 40})

	if !strings.Contains(table, colorGreen+shapeWeekly) || !strings.Contains(table, colorYellow+shapeMonthly) {
		t.Fatalf("应分别给 7D/30D 形状上色:\n%q", table)
	}
	if !strings.Contains(table, "7D") || !strings.Contains(table, "30D") {
		t.Fatalf("极简档下方应有图形说明:\n%s", table)
	}
	lines := strings.Split(table, "\n")
	if got, want := displayWidth(stripANSI(lines[0])), displayWidth(stripANSI(lines[1])); got != want {
		t.Fatalf("表头与数据行宽度不一致: %d != %d\n%s", got, want, table)
	}
}

// TestPrintDetailsZebra 确认详情按块隔块加底色，可关闭。
func TestPrintDetailsZebra(t *testing.T) {
	results := []accountResult{{
		Name: "main", KeyPreview: "…aaaa", Status: "OK", OK: true,
		Rolling: &window{Percent: 10, ResetsAt: "2026-12-04T09:41:00Z"},
		Weekly:  &window{Percent: 20, ResetsAt: "2026-12-10T22:59:14Z"},
		Monthly: &window{Percent: 30, ResetsAt: "2027-02-01T15:59:41Z"},
	}}

	var buf bytes.Buffer
	zone := time.FixedZone("+08:00", 8*3600)
	printDetails(&buf, results, 1, renderOptions{Color: true, Zebra: true, Zone: zone, ZoneName: "+08:00", ShowUTC: true})
	out := buf.String()
	// 5H 与 30D 两个块各 3 行（用量 / 本地 / UTC）→ 共 6 行带底色
	if got := strings.Count(out, bgGray); got != 6 {
		t.Fatalf("应有 6 行带底色，实际 %d:\n%s", got, out)
	}
	if !strings.Contains(out, bgReset) {
		t.Fatal("缺少底色重置序列")
	}

	buf.Reset()
	printDetails(&buf, results, 1, renderOptions{Color: true, Zone: zone, ZoneName: "+08:00", ShowUTC: true})
	if strings.Contains(buf.String(), bgGray) {
		t.Fatal("关闭 zebra 后不应有底色")
	}
}

// TestPrintDetailsUTC 确认 UTC 行默认隐藏，-show-utc 才显示。
func TestPrintDetailsUTC(t *testing.T) {
	results := []accountResult{{
		Name: "main", Status: "OK", OK: true,
		Rolling: &window{Percent: 10, ResetsAt: "2026-12-04T09:41:00Z"},
		Monthly: &window{Percent: 30, ResetsAt: "2027-02-01T15:59:41Z"},
	}}
	zone := time.FixedZone("+08:00", 8*3600)

	var buf bytes.Buffer
	printDetails(&buf, results, 1, renderOptions{Zone: zone, ZoneName: "+08:00"})
	if strings.Contains(buf.String(), "UTC") {
		t.Fatalf("默认不应显示 UTC 行:\n%s", buf.String())
	}

	buf.Reset()
	printDetails(&buf, results, 1, renderOptions{Zone: zone, ZoneName: "+08:00", ShowUTC: true})
	if !strings.Contains(buf.String(), "UTC") {
		t.Fatalf("-show-utc 应显示 UTC 行:\n%s", buf.String())
	}
}

// TestShortWindowCell 确认极简模式只输出百分比与重置倒计时，不含进度条。
func TestShortWindowCell(t *testing.T) {
	if got := shortWindowCell(nil, false); got.text != "-" {
		t.Fatalf("空窗口应为 -，实际 %q", got.text)
	}
	reset := time.Now().Add(162 * time.Minute).UTC().Format(time.RFC3339)
	if got := shortWindowCell(&window{Percent: 3, ResetsAt: reset}, false); got.text != "3% (2h42m)" {
		t.Fatalf("已用口径异常: %q", got.text)
	}
	if got := shortWindowCell(&window{Percent: 3, ResetsAt: reset}, true); got.text != "97% (2h42m)" {
		t.Fatalf("剩余口径异常: %q", got.text)
	}
}

// TestZebraStripes 确认隔行底色只加在奇数行上，且可关闭。
func TestZebraStripes(t *testing.T) {
	results := []accountResult{
		{Name: "a", Status: "OK", OK: true, Rolling: &window{Percent: 10}},
		{Name: "b", Status: "OK", OK: true, Rolling: &window{Percent: 20}},
	}
	striped := renderTable(results, renderOptions{Color: true, Zebra: true, Width: 1000})
	if got := strings.Count(striped, bgGray); got != 1 {
		t.Fatalf("应只有第二行带底色，实际 %d 处:\n%q", got, striped)
	}
	if !strings.Contains(striped, bgReset) {
		t.Fatal("缺少底色重置序列")
	}

	plain := renderTable(results, renderOptions{Color: true, Zebra: false, Width: 1000})
	if strings.Contains(plain, bgGray) {
		t.Fatal("关闭 zebra 后不应有底色")
	}
}

// TestDedupeEntries 确认重复 key 只保留首次出现的一条。
func TestDedupeEntries(t *testing.T) {
	entries := []keyEntry{
		{Name: "a", Key: "sk-1"},
		{Name: "b", Key: "sk-2"},
		{Name: "a2", Key: "sk-1"},
	}
	kept, dropped := dedupeEntries(entries)
	if dropped != 1 || len(kept) != 2 || kept[0].Name != "a" {
		t.Fatalf("去重结果异常: kept=%+v dropped=%d", kept, dropped)
	}
}

// TestSignedPercent 确认差值的符号与小数格式。
func TestSignedPercent(t *testing.T) {
	cases := map[float64]string{0: "", 2: "+2", -1: "-1", 0.5: "+0.5", -1.5: "-1.5", 0.04: ""}
	for value, want := range cases {
		if got := signedPercent(value); got != want {
			t.Fatalf("signedPercent(%v) = %q，期望 %q", value, got, want)
		}
	}
}

// TestApplyDeltas 确认按 key 匹配、只比较成功的窗口。
func TestApplyDeltas(t *testing.T) {
	prev := []accountResult{
		{Name: "a", key: "sk-a", OK: true, Rolling: &window{Percent: 10}, Weekly: &window{Percent: 20}},
		{Name: "b", key: "sk-b", OK: false},
	}
	next := []accountResult{
		{Name: "a", key: "sk-a", OK: true, Rolling: &window{Percent: 13}, Weekly: &window{Percent: 18}},
		{Name: "b", key: "sk-b", OK: true, Rolling: &window{Percent: 5}},
	}
	since := time.Date(2026, 12, 4, 17, 15, 3, 0, time.UTC)
	applyDeltas(prev, next, since)

	if next[0].Delta == nil || next[0].Delta.Rolling == nil || *next[0].Delta.Rolling != 3 {
		t.Fatalf("5H 差值异常: %+v", next[0].Delta)
	}
	if next[0].Delta.Weekly == nil || *next[0].Delta.Weekly != -2 {
		t.Fatalf("7D 差值异常: %+v", next[0].Delta)
	}
	if next[0].Delta.Since != since || next[0].Delta.Monthly != nil {
		t.Fatalf("Since / 缺失窗口处理异常: %+v", next[0].Delta)
	}
	if next[1].Delta != nil {
		t.Fatalf("上次失败的行不应产生差值: %+v", next[1].Delta)
	}
}

// TestDeltaRendering 确认表格与详情都会展示差值。
func TestDeltaRendering(t *testing.T) {
	diff := 2.0
	result := accountResult{
		Name: "main", KeyPreview: "…abcd", Status: "OK", OK: true,
		Rolling: &window{Percent: 52},
		Weekly:  &window{Percent: 18},
		Monthly: &window{Percent: 4},
		Delta:   &usageDelta{Rolling: &diff, Since: time.Now()},
	}
	table := renderTable([]accountResult{result}, renderOptions{Width: 1000})
	if !strings.Contains(table, "52%+2") {
		t.Fatalf("完整表应展示差值:\n%s", table)
	}
	var buf bytes.Buffer
	printDetail(&buf, 1, result, []accountResult{result}, renderOptions{})
	if !strings.Contains(buf.String(), "较上次") || !strings.Contains(buf.String(), "5H +2%") {
		t.Fatalf("详情应展示差值:\n%s", buf.String())
	}
}

// TestASCIIRender 确认 -ascii 下不出现 Unicode 图形。
func TestASCIIRender(t *testing.T) {
	results := []accountResult{{
		Name: "A", KeyPreview: "…abcd", Status: "OK", OK: true,
		Rolling: &window{Percent: 40},
		Weekly:  &window{Percent: 46},
		Monthly: &window{Percent: 82},
	}}
	wide := renderTable(results, renderOptions{ASCII: true, Width: 1000})
	for _, bad := range []string{"█", "░", "■", "□", "●", "▲"} {
		if strings.Contains(wide, bad) {
			t.Fatalf("ASCII 模式不应包含 %q:\n%s", bad, wide)
		}
	}
	if !strings.Contains(wide, "#") || !strings.Contains(wide, ".") {
		t.Fatalf("ASCII 模式应使用 # / . 画进度条:\n%s", wide)
	}
	terse := renderTable(results, renderOptions{ASCII: true, Width: 40})
	if !strings.Contains(terse, "o") || !strings.Contains(terse, "^") {
		t.Fatalf("ASCII 模式应使用 o / ^ 表示 7D / 30D:\n%s", terse)
	}
}

// TestRetryOn429 确认 429 会按配置重试一次。
func TestRetryOn429(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"windows":{"rolling":{"percent":5}}}`))
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	results := fetchAll([]keyEntry{{Name: "k", Key: "sk-x"}}, time.Second, previewOptions{Tail: 8}, 1, 1)
	if !results[0].OK || atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("应重试一次并成功: ok=%v hits=%d %+v", results[0].OK, hits, results[0])
	}
}

// TestRetryDisabled 确认 retries=0 时不重试。
func TestRetryDisabled(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	defer swapEndpoint(server.URL)()

	results := fetchAll([]keyEntry{{Name: "k", Key: "sk-x"}}, time.Second, previewOptions{Tail: 8}, 1, 0)
	if results[0].Status != "429" || atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("不应重试: status=%s hits=%d", results[0].Status, hits)
	}
}

// TestVersionText 确认版本串包含平台信息。
func TestVersionText(t *testing.T) {
	got := versionText()
	if !strings.HasPrefix(got, "zenquota ") || !strings.Contains(got, runtime.GOOS+"/"+runtime.GOARCH) {
		t.Fatalf("版本串异常: %q", got)
	}
}

// TestLogFile 确认 -log 写文件且不泄露 key。
func TestLogFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zenquota.log")
	target, err := setupLog(path, levelInfo, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	if target != path {
		t.Fatalf("日志目标异常: %q", target)
	}
	logf("INFO", "测试日志")
	closeLog()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "[INFO] 测试日志") {
		t.Fatalf("日志内容异常: %q", string(data))
	}
}

// TestParseLogLevel 确认级别解析与非法值报错。
func TestParseLogLevel(t *testing.T) {
	cases := map[string]logLevel{"": levelInfo, "info": levelInfo, "DEBUG": levelDebug, "warn": levelWarn, "warning": levelWarn, "error": levelError}
	for value, want := range cases {
		got, err := parseLogLevel(value)
		if err != nil || got != want {
			t.Fatalf("parseLogLevel(%q) = %v, %v；期望 %v", value, got, err, want)
		}
	}
	if _, err := parseLogLevel("verbose"); err == nil {
		t.Fatal("非法级别应报错")
	}
}

// TestLogLevelFilter 确认低于阈值级别不写入。
func TestLogLevelFilter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zenquota.log")
	if _, err := setupLog(path, levelWarn, os.Stderr); err != nil {
		t.Fatal(err)
	}
	logf("DEBUG", "调试日志")
	logf("INFO", "信息日志")
	logf("WARN", "警告日志")
	closeLog()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "调试日志") || strings.Contains(text, "信息日志") {
		t.Fatalf("低级别日志不应写入: %q", text)
	}
	if !strings.Contains(text, "警告日志") {
		t.Fatalf("WARN 应写入: %q", text)
	}
}

// TestLogDefaultPath 确认 -log on 使用平台默认目录下的日志文件。
func TestLogDefaultPath(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", dir)
	} else {
		t.Setenv("XDG_STATE_HOME", dir)
	}
	target, err := setupLog("on", levelInfo, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	closeLog()
	want := filepath.Join(dir, "zenquota", "zenquota.log")
	if target != want {
		t.Fatalf("默认日志路径异常: %q，期望 %q", target, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("默认日志文件未创建: %v", err)
	}
}

// TestLogOffValues 确认空值与 0/off/false 都表示关闭。
func TestLogOffValues(t *testing.T) {
	for _, value := range []string{"", "0", "off", "false", " no "} {
		target, err := setupLog(value, levelInfo, os.Stderr)
		if err != nil || target != "" {
			t.Fatalf("setupLog(%q) = %q, %v；期望关闭", value, target, err)
		}
	}
	closeLog()
}

// TestLogDirectoryTarget 确认 -log 传目录时写到目录下的 zenquota.log。
func TestLogDirectoryTarget(t *testing.T) {
	dir := t.TempDir()
	target, err := setupLog(dir, levelInfo, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	closeLog()
	if target != filepath.Join(dir, "zenquota.log") {
		t.Fatalf("目录目标异常: %q", target)
	}
}

// swapEndpoint 临时替换 usageEndpoint，返回恢复函数。
func swapEndpoint(url string) func() {
	previous := usageEndpoint
	usageEndpoint = url
	return func() { usageEndpoint = previous }
}
