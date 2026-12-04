package main

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// detailCommandKind 是交互输入解析出的动作。
type detailCommandKind int

const (
	detailClose detailCommandKind = iota
	detailAll
	detailItem
	detailCopy
	detailOnlyValid
	detailDim
	detailShowAll
	detailClearClipboard
	detailTable
	detailRefresh
	detailHelp
	detailSuggest
	detailUnknown
)

// detailCommand 是一次输入的解析结果。index/matches 均从 1 开始。
type detailCommand struct {
	kind    detailCommandKind
	index   int
	matches []int
}

// parseDetailCommand 解析提示符下的输入：
//
//	空行 / q / quit / exit              → 关闭
//	a / all / *                         → 全部详情
//	v / valid                           → 只看有效 key
//	d / dim                             → 无效行置灰显示
//	i / all-keys                        → 显示全部（含无效）
//	c / copy                            → 复制最近一次查看的 key
//	c2 / copy 2                         → 复制第 2 个 key
//	x / clear                           → 立即清除本次复制到剪贴板的 key
//	h / help / ?                        → 打印完整帮助
//	数字 / 账户名 / 唯一前缀            → 直接查看详情
//	唯一子串（如“3”命中“项目3”）        → 建议确认（多个时列出候选）
func parseDetailCommand(line string, results []accountResult) detailCommand {
	trimmed := strings.TrimSpace(line)
	lower := strings.ToLower(trimmed)
	switch lower {
	case "", "q", "quit", "exit":
		return detailCommand{kind: detailClose}
	case "a", "all", "*":
		return detailCommand{kind: detailAll}
	case "v", "valid":
		return detailCommand{kind: detailOnlyValid}
	case "d", "dim":
		return detailCommand{kind: detailDim}
	case "i", "all-keys":
		return detailCommand{kind: detailShowAll}
	case "c", "copy":
		return detailCommand{kind: detailCopy}
	case "t", "table":
		return detailCommand{kind: detailTable}
	case "r", "refresh":
		return detailCommand{kind: detailRefresh}
	case "x", "clear":
		return detailCommand{kind: detailClearClipboard}
	case "h", "help", "?":
		return detailCommand{kind: detailHelp}
	}

	if index, ok := parseCopyTarget(lower); ok {
		return detailCommand{kind: detailCopy, index: index}
	}

	if number, err := strconv.Atoi(trimmed); err == nil {
		if number >= 1 && number <= len(results) {
			return detailCommand{kind: detailItem, index: number}
		}
		return suggestOrUnknown(trimmed, results)
	}

	for i, result := range results {
		if strings.ToLower(result.Name) == lower {
			return detailCommand{kind: detailItem, index: i + 1}
		}
	}
	prefix := 0
	for i, result := range results {
		if strings.HasPrefix(strings.ToLower(result.Name), lower) {
			if prefix != 0 {
				prefix = 0
				break
			}
			prefix = i + 1
		}
	}
	if prefix != 0 {
		return detailCommand{kind: detailItem, index: prefix}
	}
	return suggestOrUnknown(trimmed, results)
}

// parseCopyTarget 解析  /  形式的复制目标。
func parseCopyTarget(lower string) (int, bool) {
	rest := ""
	switch {
	case strings.HasPrefix(lower, "copy"):
		rest = strings.TrimSpace(lower[len("copy"):])
	case strings.HasPrefix(lower, "c") && len(lower) > 1:
		rest = strings.TrimSpace(lower[1:])
	default:
		return 0, false
	}
	if rest == "" {
		return 0, true
	}
	if number, err := strconv.Atoi(rest); err == nil && number >= 1 {
		return number, true
	}
	return 0, false
}

// suggestOrUnknown 对输入做子串匹配：唯一命中给建议，多个命中列候选。
func suggestOrUnknown(trimmed string, results []accountResult) detailCommand {
	lower := strings.ToLower(trimmed)
	if lower == "" {
		return detailCommand{kind: detailUnknown}
	}
	matches := make([]int, 0, 2)
	for i, result := range results {
		if strings.Contains(strings.ToLower(result.Name), lower) {
			matches = append(matches, i+1)
		}
	}
	switch len(matches) {
	case 0:
		return detailCommand{kind: detailUnknown}
	case 1:
		return detailCommand{kind: detailSuggest, index: matches[0], matches: matches}
	default:
		return detailCommand{kind: detailSuggest, matches: matches}
	}
}

// detailPrompt 生成提示符；按键说明见 keyHint，提示符本身保持简短。
// width 为终端宽度（0 表示未知）：超宽时逐级精简，避免在窄终端里折行。
func detailPrompt(count int, hold bool, timeout time.Duration, suffix string, width int) string {
	scope := "1"
	if count > 1 {
		scope = fmt.Sprintf("1-%d", count)
	}
	var variants []string
	if hold {
		if suffix != "" {
			variants = append(variants, fmt.Sprintf("详情 %s · %s › ", scope, suffix))
		}
	} else {
		tail := fmt.Sprintf("%s 后自动退", humanDuration(timeout))
		if suffix != "" {
			tail += " · " + suffix
		}
		variants = append(variants, fmt.Sprintf("详情 %s · %s › ", scope, tail))
	}
	variants = append(variants, fmt.Sprintf("详情 %s › ", scope), "› ")
	for _, candidate := range variants {
		if width <= 0 || displayWidth(candidate) <= width {
			return candidate
		}
	}
	return "› "
}

// keyHint 是进入交互时打印一次的按键说明；提示符因此可以保持很短。
func keyHint(count int, width int) string {
	scope := "1"
	if count > 1 {
		scope = fmt.Sprintf("1-%d", count)
	}
	variants := []string{
		fmt.Sprintf("按键 %s 详情 · a 全部 · c1 复制 · r 刷新 · t 表格 · v/d/i 过滤 · h 帮助 · q 关闭", scope),
		fmt.Sprintf("按键 %s 详情 · a · c1 · r · t · v/d/i · h · q", scope),
		"按键 h 帮助 · q 关闭",
	}
	for _, candidate := range variants {
		if width <= 0 || displayWidth(candidate) <= width {
			return candidate
		}
	}
	return ""
}

// interactiveOptions 汇总交互相关配置。
type interactiveOptions struct {
	hold           bool
	timeout        time.Duration
	closeDelay     time.Duration
	suggestTimeout time.Duration
	clipboard      string
	clipboardClear time.Duration
	header         func() string                     // 表头（查询时间），t / r 时重印
	mode           string                            // 初始过滤模式
	width          func() int                        // 实时终端宽度；nil 时用 opts.Width
	fetch          func(mode string) []accountResult // r 刷新：重新查询并返回当前模式下的列表
}

// detailSession 是一次交互会话：读输入、展示详情、复制 key、过滤列表。
type detailSession struct {
	out            io.Writer
	results        []accountResult // 当前可见列表
	opts           renderOptions
	closeDelay     time.Duration
	suggestTimeout time.Duration
	clipboard      string
	clipboardClear time.Duration
	clipDeadline   time.Time     // 本次复制的自动清理时刻
	clipValue      string        // 本次复制的内容，用于校验后再清除
	header         func() string // 表头，t / r 时重印
	mode           string        // 当前过滤模式：hide / dim / show
	width          func() int
	fetch          func(mode string) []accountResult
	read           func(timeout time.Duration) (string, bool)
	waitCancel     func(time.Duration) bool
	refresh        func(mode string) []accountResult
	lastIndex      int
}

// run 反复提示并执行输入，直到用户关闭或输入流结束。
func (s *detailSession) run() {
	for {
		line, ok := s.read(0)
		if !ok {
			return
		}
		command := parseDetailCommand(line, s.results)
		switch command.kind {
		case detailClose:
			return
		case detailHelp:
			printInteractiveHelp(s.out)
		case detailAll:
			printDetails(s.out, s.results, 0, s.opts)
			fmt.Fprintln(s.out)
			s.lastIndex = 0
		case detailItem:
			s.show(command.index)
		case detailCopy:
			s.copyKey(command.index)
		case detailClearClipboard:
			s.clearClipboardNow()
		case detailTable:
			s.showTable()
		case detailRefresh:
			s.refreshData()
		case detailOnlyValid:
			s.applyFilter("hide")
		case detailDim:
			s.applyFilter("dim")
		case detailShowAll:
			s.applyFilter("show")
		case detailSuggest:
			if !s.confirmSuggestion(command) {
				return
			}
		default:
			if s.countdown() {
				continue // 用户取消关闭，回到提示符
			}
			return
		}
	}
}

// show 打印第 index 个 key 的详情。
func (s *detailSession) show(index int) {
	printDetails(s.out, s.results, index, s.opts)
	fmt.Fprintln(s.out)
	if index >= 1 && index <= len(s.results) {
		s.lastIndex = index
	}
}

// showTable 回到初始视图：重印查询时间和整张表。
func (s *detailSession) showTable() {
	if s.refresh == nil {
		return
	}
	if s.header != nil {
		fmt.Fprintln(s.out)
		fmt.Fprintln(s.out, s.header())
	}
	s.results = s.refresh(s.mode)
}

// refreshData 重新查询一次（r），更新表头时间、数据和刷新差值后重印表格。
func (s *detailSession) refreshData() {
	if s.fetch == nil {
		fmt.Fprintln(s.out, "刷新不可用（非交互模式）")
		return
	}
	s.results = s.fetch(s.mode)
	if s.width != nil {
		s.opts.Width = s.width()
	}
	fmt.Fprintln(s.out)
	if s.header != nil {
		fmt.Fprintln(s.out, s.header())
	}
	fmt.Fprintln(s.out, renderTable(s.results, s.opts))
	s.lastIndex = 0
}

// applyFilter 重新渲染列表（hide 只看有效 / dim 置灰 / show 全部）。
func (s *detailSession) applyFilter(mode string) {
	if s.refresh == nil {
		return
	}
	s.mode = mode
	s.results = s.refresh(mode)
	s.lastIndex = 0
	valid := 0
	for _, result := range s.results {
		if result.OK {
			valid++
		}
	}
	label := map[string]string{"hide": "仅有效", "dim": "含无效（置灰）", "show": "全部"}[mode]
	if label == "" {
		label = mode
	}
	fmt.Fprintf(s.out, "%s：%d 个（有效 %d）\n", label, len(s.results), valid)
}

// copyKey 把第 index 个 key 复制到剪贴板；index 为 0 时用最近查看的那一行。
func (s *detailSession) copyKey(index int) {
	if index == 0 {
		index = s.lastIndex
	}
	if index < 1 || index > len(s.results) {
		fmt.Fprintln(s.out, "请指定要复制的序号，如 c1；先查看详情后也可以直接按 c")
		return
	}
	result := s.results[index-1]
	if result.key == "" {
		fmt.Fprintf(s.out, "第 %d 项没有可复制的 key\n", index)
		return
	}
	if err := copyToClipboard(result.key, s.clipboard, s.out); err != nil {
		fmt.Fprintf(s.out, "复制失败: %v\n", err)
		return
	}
	fmt.Fprintf(s.out, "已复制 [%d] %s 的 key（%d 字符，可用 x 立即清除）\n", index, result.Name, len([]rune(result.key)))
	logf("INFO", "已复制 [%d] %s（%d 字符）", index, result.Name, len([]rune(result.key)))

	if s.clipboardClear <= 0 {
		return
	}
	s.clipDeadline = time.Now().Add(s.clipboardClear)
	s.clipValue = result.key
	if err := spawnClipboardClearWorker(s.clipDeadline, result.key, s.clipboard); err != nil {
		fmt.Fprintf(s.out, "自动清理未能启动（退出后请手动清理）: %v\n", err)
		return
	}
	fmt.Fprintf(s.out, "剪贴板将在 %s 后自动清除（仅当内容仍是本次 key；来自 clipboardClear，0 可关闭）\n", humanDuration(s.clipboardClear))
}

// clearClipboardNow 立即清除本次复制内容（先校验剪贴板仍是本次的 key）。
func (s *detailSession) clearClipboardNow() {
	if s.clipDeadline.IsZero() {
		fmt.Fprintln(s.out, "没有待清理的 key（只在本次会话复制过 key 时才可用）")
		return
	}
	s.clipDeadline = time.Time{}
	defer func() { s.clipValue = "" }()

	if s.clipValue == "" {
		fmt.Fprintln(s.out, "没有记录本次复制的内容，跳过")
		return
	}
	current, err := readClipboard(s.clipboard)
	if err != nil {
		fmt.Fprintf(s.out, "无法校验剪贴板，已跳过: %v\n", err)
		return
	}
	if clipboardHash(current) != clipboardHash(s.clipValue) {
		fmt.Fprintln(s.out, "剪贴板内容已改变，未清除（只清理本次复制的那份）")
		return
	}
	if err := copyToClipboard("", s.clipboard, s.out); err != nil {
		fmt.Fprintf(s.out, "清除失败: %v\n", err)
		return
	}
	fmt.Fprintln(s.out, "已清除本次复制的 key")
	logf("INFO", "已清除本次复制的 key")
}

// promptSuffix 显示剪贴板自动清理倒计时；提示符放不下时会整段省略。
func (s *detailSession) promptSuffix() string {
	if s.clipDeadline.IsZero() {
		return ""
	}
	remaining := time.Until(s.clipDeadline)
	if remaining <= 0 {
		return "剪贴板已清理"
	}
	return fmt.Sprintf("剪贴板 %s", humanDuration(remaining.Round(time.Second)))
}

// confirmSuggestion 处理模糊匹配：唯一命中按回车确认；多个命中列出候选选序号。
func (s *detailSession) confirmSuggestion(command detailCommand) bool {
	matches := command.matches
	if len(matches) == 0 {
		if command.index >= 1 && command.index <= len(s.results) {
			matches = []int{command.index}
		}
	}
	if len(matches) == 0 {
		if s.countdown() {
			return true
		}
		return false
	}

	if len(matches) == 1 {
		name := s.results[matches[0]-1].Name
		fmt.Fprintf(s.out, "匹配到「%s」：回车确认（%s 内），否则关闭\n", name, humanDuration(s.suggestTimeout))
		line, ok := s.read(s.suggestTimeout)
		if !ok {
			if s.countdown() {
				return true
			}
			return false
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "", "y", "yes", "是", "确认":
			s.show(matches[0])
			return true
		}
		fmt.Fprintln(s.out, "已取消")
		return true
	}

	fmt.Fprintf(s.out, "匹配到 %d 个名称，请输入序号（%s 内），否则关闭：\n", len(matches), humanDuration(s.suggestTimeout))
	for _, index := range matches {
		fmt.Fprintf(s.out, "  %d) %s\n", index, s.results[index-1].Name)
	}
	line, ok := s.read(s.suggestTimeout)
	if !ok {
		if s.countdown() {
			return true
		}
		return false
	}
	if number, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
		for _, index := range matches {
			if index == number {
				s.show(index)
				return true
			}
		}
	}
	fmt.Fprintln(s.out, "已取消")
	return true
}

// countdown 在无效输入后显示倒计时，返回 true 表示用户按键取消了关闭。
func (s *detailSession) countdown() bool {
	if s.closeDelay <= 0 {
		return false
	}
	fmt.Fprintf(s.out, "无效输入，%s 后关闭（按任意键取消）\n", humanDuration(s.closeDelay))

	remaining := s.closeDelay
	for remaining > 0 {
		step := time.Second
		if remaining < step {
			step = remaining
		}
		if s.waitCancel != nil && s.waitCancel(step) {
			fmt.Fprint(s.out, "\n（已取消）\n")
			return true
		}
		remaining -= step
		if remaining > 0 {
			fmt.Fprintf(s.out, "\n剩余 %s…   ", humanDuration(remaining))
		}
	}
	fmt.Fprintln(s.out)
	return false
}

// printDetails 打印详情；index 为 0 表示全部，其余为 1 起的序号。
func printDetails(out io.Writer, results []accountResult, index int, opts renderOptions) {
	if index == 0 {
		for i, result := range results {
			if i > 0 {
				fmt.Fprintln(out)
			}
			printDetail(out, i+1, result, results, opts)
		}
		return
	}
	if index < 1 || index > len(results) {
		fmt.Fprintf(out, "没有第 %d 项（共 %d 项）\n", index, len(results))
		return
	}
	printDetail(out, index, results[index-1], results, opts)
}

// printDetail 打印单个 key 的详细信息。
// 布局：头部 + 基本信息 + 每个窗口一个分块（用量 / 本地 / 可选 UTC），块间空行；
// 开启颜色时按“块”隔块加底色，方便顺着标签找值。
func printDetail(out io.Writer, index int, result accountResult, all []accountResult, opts renderOptions) {
	mode := "已用"
	if opts.Remaining {
		mode = "剩余"
	}

	painter := &detailPainter{}
	headline := fmt.Sprintf("[%d] %s  %s  %s", index, result.Name, result.KeyPreview, result.Status)
	if opts.Color {
		headline = boldStart + fmt.Sprintf("[%d] %s", index, result.Name) + boldReset +
			"  " + result.KeyPreview + "  " + statusColor(result.Status) + result.Status + fgReset
	}
	painter.add(headline)

	if result.KeyPrefix != "" {
		painter.add(detailLine("KEY", result.KeyPrefix+"…"+strings.TrimPrefix(result.KeyPreview, "…")+
			fmt.Sprintf("（共 %d 字符）", result.KeyLength), opts))
	} else {
		painter.add(detailLine("KEY", result.KeyPreview, opts))
	}
	painter.add(detailLine("时区", zoneWithOffset(zoneInfo{Location: opts.location(), Label: opts.zoneLabel()}, time.Now()), opts))

	if !result.OK {
		painter.add(detailLine("状态", result.Status, opts))
		if result.Error != "" {
			painter.add(detailLine("错误", result.Error, opts))
		}
		if result.Detail != "" {
			painter.add(detailLine("上游原文", result.Detail, opts))
		}
		painter.flush(out, opts)
		return
	}

	painter.add(detailLine("账户指纹", accountTagText(result), opts))

	for _, item := range []struct {
		label  string
		window *window
	}{
		{"5H（" + mode + "）", result.Rolling},
		{"7D（" + mode + "）", result.Weekly},
		{"30D（" + mode + "）", result.Monthly},
	} {
		painter.blank()
		addDetailWindow(painter, item.label, item.window, opts)
	}

	if summary := deltaSummary(result.Delta, opts); summary != "" {
		painter.blank()
		painter.add(detailLine("较上次", summary, opts))
	}

	painter.blank()
	painter.add(detailLine("本周期结束", localResetText(result.Monthly, opts), opts))
	if result.Monthly != nil {
		if utc := utcTime(result.Monthly); utc != "" && opts.ShowUTC && opts.location() != time.UTC {
			painter.add(detailSubLine("UTC", utc, opts))
		}
	}
	switch {
	case result.UseBalance == nil:
		painter.add(detailLine("useBalance", "未返回", opts))
	case *result.UseBalance:
		painter.add(detailLine("useBalance", "是", opts))
	default:
		painter.add(detailLine("useBalance", "否", opts))
	}

	counts, first := groupMeta(all)
	if note := noteText(result, counts, first); note != "" {
		painter.add(detailLine("备注", note, opts))
	}
	painter.flush(out, opts)
}

// addDetailWindow 添加一个窗口分块：用量行 + 本地行 + 可选 UTC 行。
func addDetailWindow(painter *detailPainter, label string, w *window, opts renderOptions) {
	if w == nil {
		painter.add(detailLine(label, "-", opts))
		return
	}
	percent := w.Percent
	if opts.Remaining {
		percent = 100 - percent
	}
	pct := fmt.Sprintf("%d%%", int(math.Round(percent)))
	if opts.Color {
		pct = windowColor(w, opts.Remaining) + pct + fgReset
	}
	value := pct
	if countdown := formatReset(w.ResetsAt); countdown != "" {
		value += "（" + countdown + " 后重置）"
	}
	painter.add(detailLine(label, value, opts))

	ts, err := parseResetTime(w)
	if err != nil {
		return
	}
	zoneLabel := "本地"
	if opts.location() == time.UTC {
		zoneLabel = "UTC"
	}
	painter.add(detailSubLine(zoneLabel, formatDetailTime(ts, opts.location()), opts))
	if opts.ShowUTC && opts.location() != time.UTC {
		painter.add(detailSubLine("UTC", ts.UTC().Format("2006-01-02 15:04:05Z"), opts))
	}
}

// deltaSummary 把刷新差值拼成一行，如 `5H +2% · 7D 0% · 30D -1%（较 17:15:03）`。
func deltaSummary(delta *usageDelta, opts renderOptions) string {
	if delta == nil {
		return ""
	}
	parts := make([]string, 0, 3)
	add := func(label string, value *float64) {
		if value == nil {
			return
		}
		v := *value
		if opts.Remaining {
			v = -v
		}
		text := signedPercent(v)
		if text == "" {
			text = "0"
		}
		parts = append(parts, label+" "+text+"%")
	}
	add("5H", delta.Rolling)
	add("7D", delta.Weekly)
	add("30D", delta.Monthly)
	if len(parts) == 0 {
		return ""
	}
	summary := strings.Join(parts, " · ")
	if !delta.Since.IsZero() {
		summary += "（较 " + delta.Since.In(opts.location()).Format("15:04:05") + "）"
	}
	return summary
}

// parseResetTime 解析窗口的重置时间；没有或非法时返回错误。
func parseResetTime(w *window) (time.Time, error) {
	if w == nil || w.ResetsAt == "" {
		return time.Time{}, fmt.Errorf("没有重置时间")
	}
	return time.Parse(time.RFC3339, w.ResetsAt)
}

// formatDetailTime 把时间格式化为“时区 + 日期时间 + 数字偏移”，如 `2026-12-04 12:59:07 +0800`。
func formatDetailTime(ts time.Time, loc *time.Location) string {
	return ts.In(loc).Format("2006-01-02 15:04:05 -0700")
}

// localResetText 返回带时区偏移的本地重置时间；缺失时为 `-`。
func localResetText(w *window, opts renderOptions) string {
	ts, err := parseResetTime(w)
	if err != nil {
		return "-"
	}
	return formatDetailTime(ts, opts.location())
}

// utcTime 返回窗口重置时间的 UTC 形式。
func utcTime(w *window) string {
	ts, err := parseResetTime(w)
	if err != nil {
		return ""
	}
	return ts.UTC().Format("2006-01-02 15:04:05Z")
}

// detailLine 生成一行 “标签 + 值”（标签宽 14），带颜色时标签置灰。
func detailLine(label, value string, opts renderOptions) string {
	return detailAlignedLine("  ", label, 14, value, opts)
}

// detailSubLine 生成窗口分块里的缩进行（缩进 4，标签宽 12，值列对齐）。
func detailSubLine(label, value string, opts renderOptions) string {
	return detailAlignedLine("    ", label, 12, value, opts)
}

func detailAlignedLine(indent, label string, width int, value string, opts renderOptions) string {
	padded := padRight(label, width)
	if opts.Color {
		return indent + colorDim + padded + dimReset + value
	}
	return indent + padded + value
}

// detailPainter 收集详情行，按“块”隔块加底色（黑白条纹）。
type detailPainter struct {
	lines   []detailPaintLine
	section int
}

type detailPaintLine struct {
	text    string
	section int
	blank   bool
}

func (p *detailPainter) add(text string) {
	p.lines = append(p.lines, detailPaintLine{text: text, section: p.section})
}

func (p *detailPainter) blank() {
	p.lines = append(p.lines, detailPaintLine{blank: true})
	p.section++
}

// flush 计算统一宽度并按奇偶块加底色；宽度用去色后的文本量。
func (p *detailPainter) flush(out io.Writer, opts renderOptions) {
	width := 0
	for _, line := range p.lines {
		if line.blank {
			continue
		}
		if w := displayWidth(stripANSI(line.text)); w > width {
			width = w
		}
	}

	for _, line := range p.lines {
		if line.blank {
			fmt.Fprintln(out)
			continue
		}
		pad := strings.Repeat(" ", width-displayWidth(stripANSI(line.text)))
		striped := opts.Color && opts.Zebra && line.section%2 == 1
		if striped {
			fmt.Fprintln(out, bgGray+line.text+pad+bgReset)
			continue
		}
		fmt.Fprintln(out, line.text+pad)
	}
}
