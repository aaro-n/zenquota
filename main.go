// Command zenquota 查询多个 OpenCode Go 账户的套餐额度，在终端打印一张表后退出。
//
// 数据来源与 VS Code 扩展一致：
//
//	GET https://opencode.ai/zen/go/v1/usage
//	Authorization: Bearer <api key>
//
// 接口返回 5 小时（rolling）/ 7 天（weekly）/ 30 天（monthly）三个窗口的
// 已用百分比与重置时间，以及 useBalance（额度耗尽后是否回退到 Zen 余额）。
// key 没有有效 Go 套餐时返回 401。
//
// 程序是一次性的：不做后台常驻，也不写缓存。适合被 Zed task 用快捷键调用。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// version 由 -ldflags "-X main.version=..." 注入；未注入时为 dev。
var version = "dev"

// commit 由 -ldflags "-X main.commit=..." 注入，用于排查问题。
var commit = ""

// versionText 返回带平台（和 commit）的版本号，如 `zenquota 1.5.0 abc1234 (linux/amd64)`。
func versionText() string {
	text := version
	if commit != "" {
		text += " " + commit
	}
	return fmt.Sprintf("zenquota %s (%s/%s)", text, runtime.GOOS, runtime.GOARCH)
}

const keysFileName = "zenquota-keys.json"

// keysTemplate 是 -init 写入的模板，只含占位 key。
const keysTemplate = `// 替换成真实 key；同一账户的多个 key 会按 30 天周期自动分组
[
  { "name": "main",   "key": "sk-replace-me" },
  { "name": "second", "key": "sk-replace-me-too" }
]
`

// keyEntry 是一个带标签的 API key。标签只用于表格展示，额度本身是账户级的。
type keyEntry struct {
	Name string
	Key  string
}

// multiFlag 收集可重复的 -key 参数。
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }

func (m *multiFlag) Set(value string) error {
	*m = append(*m, value)
	return nil
}

func main() {
	// 剪贴板延迟清理的一次性 worker：通过环境变量进入，不走正常流程。
	if os.Getenv(envClipDeadline) != "" {
		os.Exit(runClipboardClearWorker())
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 是 main 的可测试版本：返回进程退出码。
// 退出码：0 = 至少一个账户查询成功；1 = 参数/配置错误或全部失败。
func run(args []string, stdout, stderr io.Writer) int {
	var keys multiFlag
	fs := flag.NewFlagSet("zenquota", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Var(&keys, "key", "添加一个账户，格式 label=key，可重复；省略 label 时用 key 后四位")
	keysFile := fs.String("keys-file", defaultKeysFile(), "keys 文件路径")
	configFile := fs.String("config", defaultConfigFile(), "配置文件路径（不存在则不生效）")
	initConfig := fs.Bool("init-config", false, "写出配置文件模板后退出")
	asJSON := fs.Bool("json", false, "输出 JSON（便于脚本消费）")
	noColor := fs.Bool("no-color", false, "禁用颜色（非终端环境自动禁用）")
	timeout := fs.Duration("timeout", defaultTimeout, "单次请求超时")
	initTemplate := fs.Bool("init", false, "写出 keys 文件模板后退出")
	force := fs.Bool("force", false, "配合 -init 覆盖已存在的模板")
	raw := fs.Bool("raw", false, "打印每个 key 的原始响应（用于确认账户标识字段）")
	keyPreview := fs.Int("key-preview", 8, "KEY 列保留的尾部字符数（默认 8；设为 0 输出完整 key）")
	concurrency := fs.Int("concurrency", 4, "并发请求数上限（默认 4，避免大量 key 时瞬间打爆上游）")
	showVersion := fs.Bool("version", false, "显示版本号后退出")
	asCSV := fs.Bool("csv", false, "输出 CSV（百分比为已用，便于导入表格）")
	sortMode := fs.String("sort", "config", "排序方式: config|group|name|5h|30d|cycle")
	remaining := fs.Bool("remaining", false, "表格显示剩余百分比（默认显示已用）")
	zoneFlag := fs.String("tz", "", "时间显示时区：IANA 名（如 Asia/Shanghai）、local 或 UTC / +08:00；默认运行环境本地时区")
	showUTC := fs.Bool("show-utc", false, "详情里额外显示 UTC 时间（默认只显示本地时间）")
	noteWidth := fs.Int("note-width", 0, "NOTE 列最大显示宽度（0 = 不限制）")
	termWidth := fs.Int("width", 0, "终端宽度（0 = 自动检测）；不足时自动切换紧凑/仅 5H 模式")
	zebra := fs.Bool("zebra", true, "表格隔行底色（仅在启用颜色时生效）")
	noLegend := fs.Bool("no-legend", false, "极简档不打印形状说明行")
	ascii := fs.Bool("ascii", false, "用 ASCII 字符代替 ● ▲ █ ░ ■ □（兼容不支持的终端）")
	retry := fs.Bool("retry", true, "429 限流时按 Retry-After 等待（最多 2s）后重试一次")
	logDest := fs.String("log", "", "日志：空 = 关闭，- = stderr，on/1 = 默认文件，其他值为文件或目录")
	logLevelFlag := fs.String("log-level", "info", "日志级别：debug / info / warn / error（配合 -log）")
	pause := fs.Duration("pause", 0, "表格输出后最多等待多久（如 30s），届时自动退出；设置后优先于默认的 -hold")
	hold := fs.Bool("hold", true, "表格输出后保持交互（默认开启）；-hold=false 打印完就退出")
	closeDelay := fs.Duration("close-delay", 3*time.Second, "交互模式下无效输入后倒计时多久关闭（0 = 立即关闭）")
	suggestTimeout := fs.Duration("suggest-timeout", 10*time.Second, "名称模糊匹配的确认等待时长（超时后进入关闭倒计时）")
	showInvalid := fs.Bool("show-invalid", false, "显示无效（查询失败）的 key；默认只显示有效 key")
	clipboard := fs.String("clipboard", "auto", "复制 key 的方式：auto / osc52 / 外部命令（如 clip.exe）")
	clipboardClear := fs.Duration("clipboard-clear", 0, "复制后多久自动清除剪贴板（仅当内容仍是本次 key）；0 = 关闭")
	invalidMode := fs.String("invalid-mode", "hide", "无效 key 的展示方式：hide（隐藏）/ dim（置灰）/ show（全部）")
	nameFilters := &multiFlag{}
	fs.Var(nameFilters, "name", "只显示名称包含该子串的 key，可重复（多个为“或”）")
	failOnWarn := fs.Bool("fail-on-warn", false, "5h/30d 达到 -warn 阈值时退出码为 2")
	warnThreshold := fs.Int("warn", 85, "配合 -fail-on-warn 的已用百分比阈值")
	fs.Usage = func() {
		fmt.Fprint(stderr, `zenquota — OpenCode Go 多账户额度查询

用法:
  zenquota [options]
  zenquota -init            # 在二进制同目录生成 zenquota-keys.json 模板
  zenquota -init-config     # 生成 zenquota-config.json 配置模板

选项:
`)
		fs.PrintDefaults()
		fmt.Fprintf(stderr, `
环境变量:
  OPENCODE_GO_KEYS       逗号/换行分隔的 label=key 列表
  OPENCODE_GO_KEYS_FILE  等同于 -keys-file
  OPENCODE_GO_CONFIG     等同于 -config
  OPENCODE_GO_<参数名>   覆盖除 one-shot 动作外的任意参数
                         如 OPENCODE_GO_PAUSE=30s、OPENCODE_GO_HOLD=1、OPENCODE_GO_JSON=1

示例:
  zenquota                                   # 读默认 keys 文件，表格后进入交互
  zenquota -hold=false                       # 只打印表格，不进入交互
  zenquota -pause 30s                        # 交互最多 30s，到时自动退出
  zenquota -name 项目 -name gmail -sort 5h   # 只看几个账户并按 5h 排序
  zenquota -json | jq '.accounts'            # 机器可读，便于脚本/状态栏
  zenquota -fail-on-warn -warn 80            # 有账户超阈值时退出码 2
  OPENCODE_GO_KEYS="a=a_sk_1,b=a_sk_2" zenquota

优先级: 命令行参数 > 环境变量 > 配置文件 > 默认值。
不可覆盖: -key / -init / -init-config / -force / -version / -config。

配置文件（默认 %s，不存在则不生效）支持 JSONC 注释：
  { "pause": "30s", "hold": false, "width": 100 }

keys 文件格式（默认 %s）:
  [{"name":"main","key":"sk-xxx"},{"name":"second","key":"sk-yyy"}]
  或 {"main":"sk-xxx","second":"sk-yyy"}

输出为各窗口的"已用百分比"（与 VS Code 扩展状态栏口径一致）；
用 -remaining 可切换为剩余百分比。

交互（默认开启；-hold=false 关闭，-pause 限时）:
  进入时打印一行按键说明，之后提示符保持「详情 1-2 ›」；h 查看完整帮助。
  r 重新查询（差值显示为 +2/-1），q 关闭；日志用 -log 开启。
  序号/账户名看详情，a 全部，c1 复制 key，r 刷新，t 回表格，v/d/i 切换过滤，q / 空行 / esc 关闭。
  无效输入会倒计时 -close-delay（默认 3s）后关闭，倒计时期间按键可取消。
  名称模糊匹配（如输入 3 命中“项目3”）会等待 -suggest-timeout（默认 10s）确认。
  非终端环境（管道、重定向）不会交互。
`, defaultConfigFile(), defaultKeysFile())
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	if *showVersion {
		fmt.Fprintln(stdout, versionText())
		return 0
	}

	if *initTemplate {
		if err := writeKeyTemplate(*keysFile, *force); err != nil {
			fmt.Fprintf(stderr, "写入模板失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "已写入 keys 模板: %s\n替换其中的 key 后即可运行。\n", *keysFile)
		return 0
	}

	if *initConfig {
		path := *configFile
		if err := writeConfigTemplate(path, *force); err != nil {
			fmt.Fprintf(stderr, "写入配置模板失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "已写入配置模板: %s\n按需修改后生效（删除则全用默认值）。\n", path)
		return 0
	}

	// 命令行没显式给的参数，依次用环境变量和配置文件补齐。
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	configPath := *configFile
	if !explicit["config"] {
		if envPath := os.Getenv("OPENCODE_GO_CONFIG"); envPath != "" {
			configPath = envPath
		}
	}
	if err := applyConfigOverrides(fs, explicit, configPath); err != nil {
		fmt.Fprintf(stderr, "读取配置失败: %v\n", err)
		return 1
	}
	level, err := parseLogLevel(*logLevelFlag)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	logTarget, err := setupLog(*logDest, level, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "打开日志失败: %v\n", err)
		return 1
	}
	defer closeLog()
	logf("INFO", "启动：%s；日志=%s（级别 %s）", versionText(), logTarget, level)

	zone, err := resolveZone(*zoneFlag)
	if err != nil {
		fmt.Fprintf(stderr, "时区无效: %v\n", err)
		return 1
	}

	entries, err := loadKeys(keys, os.Getenv("OPENCODE_GO_KEYS"), *keysFile)
	if err != nil {
		fmt.Fprintf(stderr, "读取 keys 失败: %v\n", err)
		return 1
	}
	warnLoosePermissions(*keysFile, stderr)
	entries, placeholders := dropPlaceholders(entries)
	if placeholders > 0 {
		fmt.Fprintf(stderr, "已忽略 %d 个模板占位 key（sk-replace-me…），请把它们换成真实 key。\n", placeholders)
	}
	entries, duplicates := dedupeEntries(entries)
	if duplicates > 0 {
		fmt.Fprintf(stderr, "已忽略 %d 个重复 key（同一 key 配置了多次）\n", duplicates)
		logf("WARN", "已去除 %d 个重复 key", duplicates)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stderr, "未找到任何 API key。请用 -key 传入，或设置 OPENCODE_GO_KEYS，")
		fmt.Fprintf(stderr, "或在 %s 中配置（可先运行 zenquota -init 生成模板）。\n\n", *keysFile)
		fs.Usage()
		return 1
	}

	retryCount := 0
	if *retry {
		retryCount = 1
	}

	results := fetchAll(entries, *timeout, previewOptions{Tail: *keyPreview}, *concurrency, retryCount)
	logf("INFO", "已查询 %d 个 key；keys=%s；config=%s；tz=%s；sort=%s",
		len(entries), *keysFile, configPath, zone.Label, *sortMode)

	display, ok := arrange(results, *sortMode)
	if !ok {
		fmt.Fprintf(stderr, "未知 -sort 值: %q（可选 config/group/name/5h/30d/cycle）\n", *sortMode)
		return 1
	}

	// 无效 key 的展示方式：hide（默认）/ dim（置灰）/ show（全部）；-show-invalid 是旧别名。
	mode := strings.ToLower(strings.TrimSpace(*invalidMode))
	if *showInvalid && !explicit["invalid-mode"] {
		mode = "show"
	}
	switch mode {
	case "hide", "dim", "show":
	default:
		fmt.Fprintf(stderr, "未知 -invalid-mode: %q（可选 hide/dim/show）\n", *invalidMode)
		return 1
	}
	logf("INFO", "展示：invalid=%s；ascii=%v；retry=%v；width=%d", mode, *ascii, *retry, *termWidth)
	filtered := filterByName(display, *nameFilters)
	visible := filterValid(filtered, mode == "hide")

	switch {
	case *raw:
		writeRaw(stdout, visible)
	case *asCSV:
		if err := writeCSV(stdout, visible); err != nil {
			fmt.Fprintf(stderr, "输出 CSV 失败: %v\n", err)
			return 1
		}
	case *asJSON:
		if err := writeJSON(stdout, visible); err != nil {
			fmt.Fprintf(stderr, "输出 JSON 失败: %v\n", err)
			return 1
		}
	default:
		widthOf := func() int {
			if *termWidth > 0 {
				return *termWidth
			}
			if file, ok := stdout.(*os.File); ok {
				if w := terminalWidth(file); w > 0 {
					return w
				}
			}
			if columns, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && columns > 0 {
				return columns
			}
			return 0
		}
		opts := renderOptions{
			Color:      !*noColor && isTerminal(stdout),
			Zebra:      *zebra,
			Remaining:  *remaining,
			Zone:       zone.Location,
			ZoneName:   zone.Label,
			ShowUTC:    *showUTC,
			DimInvalid: mode == "dim",
			NoteWidth:  *noteWidth,
			Width:      widthOf(),
			NoLegend:   *noLegend,
			ASCII:      *ascii,
		}
		if opts.ASCII {
			logf("INFO", "ASCII 模式已开启")
		}
		headerOf := func() string {
			return formatHeader(time.Now(), zone.Location, zone.Label, opts.Width)
		}
		fmt.Fprintln(stdout, headerOf())

		refresh := func(nextMode string) []accountResult {
			opts.Width = widthOf()
			logf("DEBUG", "重渲染：mode=%s width=%d", nextMode, opts.Width)
			current := filterValid(filtered, nextMode == "hide")
			fmt.Fprintln(stdout, renderTable(current, opts))
			return current
		}
		visible = refresh(mode)

		lastQuery := time.Now()
		previous := display
		fetch := func(nextMode string) []accountResult {
			fresh := fetchAll(entries, *timeout, previewOptions{Tail: *keyPreview}, *concurrency, retryCount)
			next, ok := arrange(fresh, *sortMode)
			if ok {
				applyDeltas(previous, next, lastQuery)
				previous = next
				filtered = filterByName(next, *nameFilters)
			}
			current := filterValid(filtered, nextMode == "hide")
			lastQuery = time.Now()
			opts.Width = widthOf()
			logf("INFO", "刷新完成：%d 个 key（可见 %d）", len(next), len(current))
			return current
		}

		options := interactiveOptions{
			// 默认保持交互；显式给了 -pause 就以它为准，-hold=false 则打印完就退出。
			hold:           *hold && *pause <= 0,
			timeout:        *pause,
			closeDelay:     *closeDelay,
			suggestTimeout: *suggestTimeout,
			clipboard:      *clipboard,
			clipboardClear: *clipboardClear,
			header:         headerOf,
			mode:           mode,
			width:          widthOf,
			fetch:          fetch,
		}
		runInteractive(stdout, os.Stdin, visible, opts, options, refresh)
	}

	code := exitCode(results)
	if code == 0 && *failOnWarn && exceededWarn(results, *warnThreshold) {
		code = 2
	}
	logf("INFO", "退出：code=%d", code)
	return code
}

// humanDuration 把整秒时长写成 `8s`，分钟及以上用 `5m` / `1h30m` 这种写法。
func humanDuration(d time.Duration) string {
	if d < time.Minute {
		if d%time.Second == 0 {
			return fmt.Sprintf("%ds", int(d/time.Second))
		}
		return d.String()
	}
	// 5m0s → 5m，1h30m0s → 1h30m；有小时时省略秒。
	rounded := d.Round(time.Second)
	hours := int(rounded / time.Hour)
	minutes := int(rounded/time.Minute) % 60
	seconds := int(rounded/time.Second) % 60
	var b strings.Builder
	if hours > 0 {
		fmt.Fprintf(&b, "%dh", hours)
	}
	if minutes > 0 {
		fmt.Fprintf(&b, "%dm", minutes)
	}
	if seconds > 0 && hours == 0 {
		fmt.Fprintf(&b, "%ds", seconds)
	}
	return b.String()
}

// arrange 返回输出顺序：默认 config 保持配置顺序（不重排），group 按账户分组，
// 其余按 -sort 排序；无论哪种，查询失败的行都稳定排在最后。
func arrange(results []accountResult, mode string) ([]accountResult, bool) {
	switch mode {
	case "", "config":
		return validLast(results), true
	case "group":
		return validLast(groupResults(results)), true
	case "name", "5h", "30d", "cycle":
		return validLast(sortResults(results, mode)), true
	default:
		return nil, false
	}
}

// filterByName 按名称子串过滤（不区分大小写，多关键词为“或”）；空列表返回原样。
func filterByName(results []accountResult, patterns []string) []accountResult {
	if len(patterns) == 0 {
		return results
	}
	kept := make([]accountResult, 0, len(results))
	for _, result := range results {
		name := strings.ToLower(result.Name)
		for _, pattern := range patterns {
			needle := strings.ToLower(strings.TrimSpace(pattern))
			if needle != "" && strings.Contains(name, needle) {
				kept = append(kept, result)
				break
			}
		}
	}
	return kept
}

// validLast 稳定地把查询失败的行排到末尾（有效在前，无效在后）。
func validLast(results []accountResult) []accountResult {
	ordered := make([]accountResult, 0, len(results))
	invalid := make([]accountResult, 0, len(results))
	for _, result := range results {
		if result.OK {
			ordered = append(ordered, result)
			continue
		}
		invalid = append(invalid, result)
	}
	return append(ordered, invalid...)
}

// filterValid 只保留查询成功的行；onlyValid 为 false 时返回完整副本。
func filterValid(results []accountResult, onlyValid bool) []accountResult {
	if !onlyValid {
		return append([]accountResult(nil), results...)
	}
	kept := make([]accountResult, 0, len(results))
	for _, result := range results {
		if result.OK {
			kept = append(kept, result)
		}
	}
	return kept
}

// exceededWarn 判断是否有账户的 5h/30d 已用百分比达到阈值。
func exceededWarn(results []accountResult, threshold int) bool {
	if threshold <= 0 {
		threshold = 85
	}
	limit := float64(threshold)
	for _, result := range results {
		if !result.OK {
			continue
		}
		if result.Rolling != nil && result.Rolling.Percent >= limit {
			return true
		}
		if result.Monthly != nil && result.Monthly.Percent >= limit {
			return true
		}
	}
	return false
}

// exitCode 返回 0 只要有一个账户查询成功，否则 1。
func exitCode(results []accountResult) int {
	for _, result := range results {
		if result.OK {
			return 0
		}
	}
	return 1
}

// defaultKeysFile 返回与二进制同目录的 zenquota-keys.json；取不到可执行文件路径时退回当前目录。
func defaultKeysFile() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return filepath.Join(filepath.Dir(exe), keysFileName)
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Join(wd, keysFileName)
	}
	return keysFileName
}

// warnLoosePermissions 在 keys 文件对组/其他用户可读时给出提醒。
func warnLoosePermissions(path string, stderr io.Writer) {
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		fmt.Fprintf(stderr, "warning: %s 权限为 %04o，建议 chmod 600（当前组/其他用户可读）\n", path, mode)
	}
}

// writeKeyTemplate 写出 keys 模板（权限 0600）；已存在时需 -force。
func writeKeyTemplate(path string, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s 已存在（如需覆盖请加 -force）", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(keysTemplate), 0o600)
}

// loadKeys 合并命令行、环境变量与文件三个来源（按此顺序），并按标签去重。
func loadKeys(flagKeys []string, envKeys, keysFile string) ([]keyEntry, error) {
	raw := make([]string, 0, len(flagKeys)+4)
	raw = append(raw, flagKeys...)
	if envKeys != "" {
		raw = append(raw, strings.FieldsFunc(envKeys, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r' || r == ';'
		})...)
	}
	fileEntries, err := readKeysFile(keysFile)
	if err != nil {
		return nil, err
	}
	raw = append(raw, fileEntries...)

	seen := make(map[string]bool, len(raw))
	entries := make([]keyEntry, 0, len(raw))
	for _, item := range raw {
		if entry, ok := parseKeyEntry(item, seen); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// stripJSONComments 去掉 JSON 中的 // 与 /* */ 注释（字符串内部的注释符保留），
// 这样 keys 文件可以像 JSONC 一样写注释。
func stripJSONComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString := false
	escaped := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}

		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++ // 跳过 '*'，外层循环再跳过 '/'
		default:
			out = append(out, c)
		}
	}
	return out
}

// readKeysFile 读取 keys 文件；文件不存在时返回空列表。
// 支持 [{"name":...,"key":...}] 与 {"name":"key"} 两种结构。
func readKeysFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	trimmed := strings.TrimSpace(string(stripJSONComments(data)))
	if trimmed == "" {
		return nil, nil
	}

	var arrayForm []struct {
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	if err := json.Unmarshal([]byte(trimmed), &arrayForm); err == nil {
		entries := make([]string, 0, len(arrayForm))
		for _, item := range arrayForm {
			if item.Key != "" {
				entries = append(entries, item.Name+"="+item.Key)
			}
		}
		return entries, nil
	}

	var mapForm map[string]string
	if err := json.Unmarshal([]byte(trimmed), &mapForm); err != nil {
		return nil, fmt.Errorf("%s 不是合法的 keys JSON", path)
	}
	entries := make([]string, 0, len(mapForm))
	for name, key := range mapForm {
		entries = append(entries, name+"="+key)
	}
	return entries, nil
}

// placeholderPrefix 是 -init 模板里的占位 key 前缀。
const placeholderPrefix = "sk-replace-me"

// dropPlaceholders 过滤掉模板里的占位 key，返回剩余条目与被丢弃的数量。
// 这样直接跑 -init 生成的模板时不会平白多出几行 401。
// dedupeEntries 去掉重复的 key（保留首次出现的标签），返回保留结果与丢弃个数。
func dedupeEntries(entries []keyEntry) ([]keyEntry, int) {
	seen := make(map[string]bool, len(entries))
	kept := make([]keyEntry, 0, len(entries))
	dropped := 0
	for _, entry := range entries {
		key := strings.TrimSpace(entry.Key)
		if key == "" {
			kept = append(kept, entry)
			continue
		}
		if seen[key] {
			dropped++
			continue
		}
		seen[key] = true
		kept = append(kept, entry)
	}
	return kept, dropped
}

func dropPlaceholders(entries []keyEntry) ([]keyEntry, int) {
	kept := make([]keyEntry, 0, len(entries))
	dropped := 0
	for _, entry := range entries {
		if strings.HasPrefix(strings.TrimSpace(entry.Key), placeholderPrefix) {
			dropped++
			continue
		}
		kept = append(kept, entry)
	}
	return kept, dropped
}

// parseKeyEntry 解析 label=key 或裸 key（用后四位当标签），并保证标签唯一。
func parseKeyEntry(raw string, seen map[string]bool) (keyEntry, bool) {
	item := strings.TrimSpace(raw)
	if item == "" {
		return keyEntry{}, false
	}
	name, key := "", item
	if idx := strings.Index(item, "="); idx > 0 {
		name = strings.TrimSpace(item[:idx])
		key = strings.TrimSpace(item[idx+1:])
	}
	if key == "" {
		return keyEntry{}, false
	}
	if name == "" {
		name = "key-" + lastRunes(key, 4)
	}
	unique := name
	for i := 2; seen[unique]; i++ {
		unique = fmt.Sprintf("%s#%d", name, i)
	}
	seen[unique] = true
	return keyEntry{Name: unique, Key: key}, true
}

// lastRunes 取字符串末尾 n 个字符（按 rune，避免截断多字节）。
func lastRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}
