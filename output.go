package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const barWidth = 10

const (
	colorGreen  = "\x1b[32m"
	colorYellow = "\x1b[33m"
	colorRed    = "\x1b[31m"
	colorDim    = "\x1b[2m"
	fgReset     = "\x1b[39m"
	dimReset    = "\x1b[22m"
	bgGray      = "\x1b[48;5;236m"
	bgText      = "\x1b[38;5;252m"
	bgReset     = "\x1b[49m" + "\x1b[39m"
	boldStart   = "\x1b[1m"
	boldReset   = "\x1b[22m"
)

// 完整表格的列定义。
var tableHeaders = []string{"ACCOUNT", "KEY", "ACT", "5H", "7D", "30D", "CYCLE-END", "ACC", "STATUS", "NOTE"}

// renderOptions 汇总表格渲染开关。
type renderOptions struct {
	Color      bool           // 是否输出 ANSI 颜色
	Zebra      bool           // 隔行底色（仅在 Color 为 true 时生效）
	Remaining  bool           // true = 显示剩余百分比（默认显示已用）
	Zone       *time.Location // 绝对时间展示时区；nil 时回退到本地时区
	ZoneName   string         // 时区展示名（如 Asia/Shanghai、本地时区）
	ShowUTC    bool           // true = 详情里额外附上 UTC 时间
	DimInvalid bool           // true = 无效 key 仍显示，但整行置灰
	NoteWidth  int            // NOTE 列最大显示宽度；0 表示不限制
	Width      int            // 终端宽度；0 表示不限制（不降级）
	NoLegend   bool           // true = 极简档不打印 `● 7D ▲ 30D` 说明行
	ASCII      bool           // true = 用 ASCII 字符代替 ● ▲ █ ░ ■ □
}

// location 返回实际使用的时间时区，零值回退到本地时区。
func (o renderOptions) location() *time.Location {
	if o.Zone != nil {
		return o.Zone
	}
	return time.Local
}

// zoneLabel 返回时区展示名，未设置时根据 Location 推导。
func (o renderOptions) zoneLabel() string {
	if o.ZoneName != "" {
		return o.ZoneName
	}
	return o.location().String()
}

// tableCell 是一个带前景色的单元格。
// parts 不为空时按片段分别着色（如 `7D● 30D●` 两个圆点颜色不同），
// 此时 text 仅用于计算列宽，需等于各片段的可见文本拼接。
type tableCell struct {
	text  string
	color string
	parts []tablePart
}

// tablePart 是单元格里的一段文本。color 为空表示不额外着色。
type tablePart struct {
	text  string
	color string
}

// partsCell 把若干片段拼成一个单元格，并同步拼出用于计宽的纯文本。
func partsCell(parts ...tablePart) tableCell {
	var text strings.Builder
	for _, part := range parts {
		text.WriteString(part.text)
	}
	return tableCell{text: text.String(), parts: parts}
}

// tableData 是一张待渲染的表格。
type tableData struct {
	headers []string
	rows    [][]tableCell
}

// jsonReport 是 -json 的输出结构（百分比始终是“已用”，与表格模式无关）。
type jsonReport struct {
	FetchedAt string          `json:"fetchedAt"`
	Accounts  []accountResult `json:"accounts"`
}

// writeJSON 输出机器可读结果。
func writeJSON(w io.Writer, results []accountResult) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(jsonReport{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Accounts:  results,
	})
}

// writeCSV 输出 CSV（百分比始终是“已用”），便于导入表格。
func writeCSV(w io.Writer, results []accountResult) error {
	writer := csv.NewWriter(w)
	header := []string{
		"name", "key", "status", "ok",
		"rolling_pct", "rolling_reset",
		"weekly_pct", "weekly_reset",
		"monthly_pct", "monthly_reset",
		"cycle_end_utc", "account_tag", "use_balance", "error",
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	for _, result := range results {
		row := []string{
			result.Name,
			result.KeyPreview,
			result.Status,
			strconv.FormatBool(result.OK),
			windowPercent(result.Rolling),
			windowReset(result.Rolling),
			windowPercent(result.Weekly),
			windowReset(result.Weekly),
			windowPercent(result.Monthly),
			windowReset(result.Monthly),
			windowReset(result.Monthly),
			result.AccountTag,
			boolPointer(result.UseBalance),
			result.Error,
		}
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// windowPercent 返回 CSV 用的百分比文本；缺失窗口为空串。
func windowPercent(w *window) string {
	if w == nil {
		return ""
	}
	return strconv.FormatFloat(w.Percent, 'f', -1, 64)
}

// windowReset 返回重置时间文本；缺失窗口为空串。
func windowReset(w *window) string {
	if w == nil {
		return ""
	}
	return w.ResetsAt
}

// boolPointer 把可选布尔值转成 CSV 文本。
func boolPointer(value *bool) string {
	if value == nil {
		return ""
	}
	return strconv.FormatBool(*value)
}

// writeRaw 输出每个 key 的原始响应，用于确认接口是否返回账户标识字段。
func writeRaw(w io.Writer, results []accountResult) {
	for _, result := range results {
		fmt.Fprintf(w, "== %s (%s) status=%s ==\n", result.Name, result.KeyPreview, result.Status)
		if len(result.rawBody) == 0 {
			fmt.Fprintln(w, "(empty body)")
			continue
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, result.rawBody, "", "  "); err != nil {
			fmt.Fprintln(w, string(result.rawBody))
			continue
		}
		fmt.Fprintln(w, buf.String())
	}
}

// renderTable 渲染表格。宽度不足时自动降级：
//  1. 完整表格（含 CYCLE-END / NOTE）
//  2. 紧凑模式：5H 完整，7D/30D 用彩色圆点，去掉 CYCLE-END / NOTE
//  3. 最小模式：去掉圆点，只保留 5H（带进度条）
//  4. 极简模式：5H 去掉进度条，只留 `3% (2h42m)`，再去掉 ACC
//
// formatHeader 生成表格标题；单行超过终端宽度时拆成“标题 / 查询时间”两行。
func formatHeader(now time.Time, loc *time.Location, zoneLabel string, width int) string {
	stamp := now.In(loc).Format("2006-01-02 15:04:05 -0700")
	oneLine := fmt.Sprintf("zenquota · OpenCode Go 额度 · 查询时间 %s（%s）", stamp, zoneLabel)
	if width <= 0 || displayWidth(oneLine) <= width {
		return oneLine
	}
	return fmt.Sprintf("zenquota · OpenCode Go 额度\n查询时间 %s（%s）", stamp, zoneLabel)
}

func renderTable(results []accountResult, opts renderOptions) string {
	full := fullTable(results, opts)
	if opts.Width <= 0 || measureTable(full) <= opts.Width {
		return renderTableData(full, opts, len(full.headers)-1)
	}

	compact := compactTable(results, opts, true)
	if measureTable(compact) <= opts.Width {
		return renderTableData(compact, opts, -1)
	}

	minimal := compactTable(results, opts, false)
	if measureTable(minimal) <= opts.Width {
		out := renderTableData(minimal, opts, -1)
		if opts.NoLegend {
			return out
		}
		return out + "\n" + terseLegend(opts)
	}

	terse := terseTable(results, opts, true)
	if measureTable(terse) > opts.Width {
		terse = terseTable(results, opts, false)
	}
	out := renderTableData(terse, opts, -1)
	if opts.NoLegend {
		return out
	}
	return out + "\n" + terseLegend(opts)
}

// terseLegend 是极简档的图形说明，避免去掉列名后无法分辨两个形状。
func terseLegend(opts renderOptions) string {
	text := opts.weeklyShape() + " 7D  " + opts.monthlyShape() + " 30D"
	if opts.Color {
		return colorDim + text + dimReset
	}
	return text
}

// fullTable 构建完整表格。
func fullTable(results []accountResult, opts renderOptions) tableData {
	counts, first := groupMeta(results)
	rows := make([][]tableCell, 0, len(results))
	for _, result := range results {
		row := []tableCell{
			{text: result.Name},
			{text: result.KeyPreview},
			activityCellOpts(result, opts),
			windowCellOpts(result.Rolling, opts.Remaining, deltaOf(result, "rolling"), opts),
			windowCellOpts(result.Weekly, opts.Remaining, deltaOf(result, "weekly"), opts),
			windowCellOpts(result.Monthly, opts.Remaining, deltaOf(result, "monthly"), opts),
			{text: formatCycleEnd(result.Monthly, opts.location()), color: colorDim},
			{text: accountTagText(result), color: colorDim},
			{text: result.Status, color: statusColor(result.Status)},
			{text: noteText(result, counts, first)},
		}
		if opts.DimInvalid && !result.OK {
			row = dimRow(row)
		}
		rows = append(rows, row)
	}
	return tableData{headers: append([]string(nil), tableHeaders...), rows: rows}
}

// compactTable 构建紧凑表格；withDots 为 false 时去掉 7D/30D 两列，
// 但仍把 ● ▲ 放进 STATUS，保证周/月状态在窄终端也不会消失。
func compactTable(results []accountResult, opts renderOptions, withDots bool) tableData {
	headers := []string{"ACCOUNT", "KEY", "ACT", "5H"}
	if withDots {
		headers = append(headers, "7D", "30D")
	}
	headers = append(headers, "ACC", "STATUS")

	rows := make([][]tableCell, 0, len(results))
	for _, result := range results {
		row := []tableCell{
			{text: result.Name},
			{text: result.KeyPreview},
			activityCellOpts(result, opts),
			windowCellOpts(result.Rolling, opts.Remaining, deltaOf(result, "rolling"), opts),
		}
		if withDots {
			row = append(row, shapeCell(result.Weekly, opts.Remaining, opts.weeklyShape()), shapeCell(result.Monthly, opts.Remaining, opts.monthlyShape()))
		}
		status := tableCell{text: result.Status, color: statusColor(result.Status)}
		if !withDots {
			status = terseStatusCellOpts(result, opts.Remaining, opts)
		}
		row = append(row,
			tableCell{text: accountTagText(result), color: colorDim},
			status,
		)
		if opts.DimInvalid && !result.OK {
			row = dimRow(row)
		}
		rows = append(rows, row)
	}
	return tableData{headers: headers, rows: rows}
}

// terseTable 构建极简表格：只保留账户、key 尾段、使用痕迹、5H 与状态。
// 5H 不再画进度条，只写 `3% (2h42m)`，括号内是距该窗口重置的剩余时间。
// 7D/30D 压缩进 STATUS 单元格，不单独占列；withACC 为 false 时再去掉账户指纹列。
func terseTable(results []accountResult, opts renderOptions, withACC bool) tableData {
	headers := []string{"ACCOUNT", "KEY", "ACT", "5H"}
	if withACC {
		headers = append(headers, "ACC")
	}
	headers = append(headers, "STATUS")

	rows := make([][]tableCell, 0, len(results))
	for _, result := range results {
		row := []tableCell{
			{text: result.Name},
			{text: result.KeyPreview},
			activityCellOpts(result, opts),
			shortWindowCellOpts(result.Rolling, opts.Remaining, deltaOf(result, "rolling"), opts),
		}
		if withACC {
			row = append(row, tableCell{text: accountTagText(result), color: colorDim})
		}
		row = append(row, terseStatusCellOpts(result, opts.Remaining, opts))
		if opts.DimInvalid && !result.OK {
			row = dimRow(row)
		}
		rows = append(rows, row)
	}
	return tableData{headers: headers, rows: rows}
}

// 极简档里 7D/30D 用不同形状区分，颜色含义与其他档位一致（绿<60 黄<85 红≥85）。
// 用圆/三角这种轮廓差异大的形状：小字号下 ● 与 ◆ 容易看混。
const (
	shapeWeekly  = "●"
	shapeMonthly = "▲"
)

// weeklyShape / monthlyShape 按 ASCII 开关返回对应的形状字符。
func (o renderOptions) weeklyShape() string {
	if o.ASCII {
		return "o"
	}
	return shapeWeekly
}

func (o renderOptions) monthlyShape() string {
	if o.ASCII {
		return "^"
	}
	return shapeMonthly
}

// terseStatusCell 在同一个 STATUS 单元格里同时表达 7D 与 30D 的状态：
// 查询成功时为 `● ▲`（圆=7D，三角=30D），颜色跟百分比阈值一致；
// 失败时退回 HTTP 状态码。
func terseStatusCell(result accountResult, remaining bool) tableCell {
	return terseStatusCellOpts(result, remaining, renderOptions{})
}

func terseStatusCellOpts(result accountResult, remaining bool, opts renderOptions) tableCell {
	if !result.OK {
		if result.Status == "" {
			return tableCell{text: "-"}
		}
		return tableCell{text: result.Status, color: statusColor(result.Status)}
	}
	return partsCell(
		shapePart(result.Weekly, remaining, opts.weeklyShape()),
		tablePart{text: " "},
		shapePart(result.Monthly, remaining, opts.monthlyShape()),
	)
}

// shapePart 返回一个按窗口颜色着色的形状片段；窗口缺失时显示灰色 `-`。
func shapePart(w *window, remaining bool, shape string) tablePart {
	if w == nil {
		return tablePart{text: "-", color: colorDim}
	}
	return tablePart{text: shape, color: windowColor(w, remaining)}
}

// activityCell 渲染 5 小时窗口的使用痕迹标记。
func activityCell(result accountResult) tableCell {
	return activityCellOpts(result, renderOptions{})
}

func activityCellOpts(result accountResult, opts renderOptions) tableCell {
	if !result.OK {
		return tableCell{text: "-"}
	}
	active, idle := "■", "□"
	if opts.ASCII {
		active, idle = "*", "."
	}
	if result.Rolling != nil && result.Rolling.Percent > 0 {
		return tableCell{text: active, color: colorGreen}
	}
	return tableCell{text: idle, color: colorDim}
}

// windowCell 渲染一个完整窗口单元格（百分比 + 进度条 + 倒计时）。
func windowCell(w *window, remaining bool) tableCell {
	return windowCellOpts(w, remaining, nil, renderOptions{})
}

func windowCellOpts(w *window, remaining bool, delta *float64, opts renderOptions) tableCell {
	if w == nil {
		return tableCell{text: "-"}
	}
	return tableCell{text: renderWindowOpts(w, remaining, delta, opts), color: windowColor(w, remaining)}
}

// shortWindowCell 渲染不带进度条的窗口单元格，如 `3% (2h42m)`。
func shortWindowCell(w *window, remaining bool) tableCell {
	return shortWindowCellOpts(w, remaining, nil, renderOptions{})
}

func shortWindowCellOpts(w *window, remaining bool, delta *float64, opts renderOptions) tableCell {
	if w == nil {
		return tableCell{text: "-"}
	}
	percent := w.Percent
	if remaining {
		percent = 100 - percent
	}
	text := fmt.Sprintf("%d%%%s", int(math.Round(percent)), deltaSuffix(delta, remaining))
	if reset := formatReset(w.ResetsAt); reset != "" {
		text += " (" + reset + ")"
	}
	return tableCell{text: text, color: windowColor(w, remaining)}
}

// shapeCell 把一个窗口压缩成一个按阈值着色的形状，用于窄终端；
// 7D 用 `●`、30D 用 `▲`，形状区分窗口，颜色含义与其他档位一致。
func shapeCell(w *window, remaining bool, shape string) tableCell {
	if w == nil {
		return tableCell{text: "-"}
	}
	return tableCell{text: shape, color: windowColor(w, remaining)}
}

// windowColor 按已用/剩余口径选择颜色。
func windowColor(w *window, remaining bool) string {
	percent := w.Percent
	if remaining {
		return colorForRemaining(100 - percent)
	}
	return colorFor(percent)
}

// accountTagText 返回 ACC 列文本。
func accountTagText(result accountResult) string {
	if result.AccountTag == "" {
		return "-"
	}
	return result.AccountTag
}

// statusColor 按状态码选择颜色。
func statusColor(status string) string {
	switch status {
	case "":
		return ""
	case "OK":
		return colorGreen
	case "429", "TIMEOUT":
		return colorYellow
	default:
		return colorRed
	}
}

// noteText 生成 NOTE 列：分组标记 + useBalance 或失败原因。
func noteText(result accountResult, counts map[string]int, first map[string]string) string {
	if !result.OK {
		return result.Error
	}
	parts := make([]string, 0, 2)
	if size := counts[result.AccountTag]; size > 1 {
		if first[result.AccountTag] == result.Name {
			parts = append(parts, fmt.Sprintf("group×%d", size))
		} else {
			parts = append(parts, "same as "+first[result.AccountTag])
		}
	}
	if result.UseBalance != nil && *result.UseBalance {
		parts = append(parts, "useBalance")
	}
	return strings.Join(parts, " ")
}

// groupMeta 统计每个 AccountTag 的数量与首个标签。
func groupMeta(results []accountResult) (map[string]int, map[string]string) {
	counts := make(map[string]int, len(results))
	first := make(map[string]string, len(results))
	for _, result := range results {
		if result.AccountTag == "" {
			continue
		}
		counts[result.AccountTag]++
		if _, ok := first[result.AccountTag]; !ok {
			first[result.AccountTag] = result.Name
		}
	}
	return counts, first
}

// measureTable 返回表格渲染后的总宽度。
func measureTable(data tableData) int {
	widths := tableWidths(data)
	total := 0
	for _, width := range widths {
		total += width
	}
	return total + 2*(len(data.headers)-1)
}

// tableWidths 计算每列的最大显示宽度。
func tableWidths(data tableData) []int {
	widths := make([]int, len(data.headers))
	for i, header := range data.headers {
		widths[i] = displayWidth(header)
	}
	for _, row := range data.rows {
		for i, cell := range row {
			if width := displayWidth(cell.text); width > widths[i] {
				widths[i] = width
			}
		}
	}
	return widths
}

// renderTableData 把表格渲染成文本；noteColumn >= 0 时按 NoteWidth 截断该列。
func renderTableData(data tableData, opts renderOptions, noteColumn int) string {
	if noteColumn >= 0 && opts.NoteWidth > 0 {
		for _, row := range data.rows {
			row[noteColumn].text = truncateText(row[noteColumn].text, opts.NoteWidth)
		}
	}
	widths := tableWidths(data)

	var out strings.Builder
	for i, header := range data.headers {
		if i > 0 {
			out.WriteString("  ")
		}
		text := padRight(header, widths[i])
		if opts.Color {
			out.WriteString(boldStart)
			out.WriteString(text)
			out.WriteString(boldReset)
		} else {
			out.WriteString(text)
		}
	}
	out.WriteString("\n")

	for rowIndex, row := range data.rows {
		striped := opts.Color && opts.Zebra && rowIndex%2 == 1
		if striped {
			out.WriteString(bgGray + bgText)
		}
		for i, cell := range row {
			if i > 0 {
				out.WriteString("  ")
			}
			if opts.Color && len(cell.parts) > 0 {
				for _, part := range cell.parts {
					if part.color == "" {
						out.WriteString(part.text)
						continue
					}
					out.WriteString(part.color)
					out.WriteString(part.text)
					out.WriteString(colorEnd(part.color))
					if striped {
						out.WriteString(bgText)
					}
				}
				if diff := widths[i] - displayWidth(cell.text); diff > 0 {
					out.WriteString(strings.Repeat(" ", diff))
				}
				continue
			}
			text := padRight(cell.text, widths[i])
			if opts.Color && cell.color != "" {
				out.WriteString(cell.color)
				out.WriteString(text)
				out.WriteString(colorEnd(cell.color))
				if striped {
					out.WriteString(bgText)
				}
			} else {
				out.WriteString(text)
			}
		}
		if striped {
			out.WriteString(bgReset)
		}
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

// colorEnd 返回与前景色匹配的结束序列；dim 需要单独关闭。
func colorEnd(start string) string {
	if start == colorDim {
		return dimReset
	}
	return fgReset
}

// groupResults 按 AccountTag 分组：组按首次出现顺序排列，组内保持配置顺序。
// 没有 AccountTag 的结果各自独立成组。
func groupResults(results []accountResult) []accountResult {
	groupOf := make(map[string]int, len(results))
	indices := make([]int, len(results))
	for i, result := range results {
		key := result.AccountTag
		if key == "" {
			key = "\x00" + strconv.Itoa(i)
		}
		if _, ok := groupOf[key]; !ok {
			groupOf[key] = len(groupOf)
		}
		indices[i] = groupOf[key]
	}

	order := make([]int, len(results))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return indices[order[a]] < indices[order[b]]
	})

	sorted := make([]accountResult, len(results))
	for i, j := range order {
		sorted[i] = results[j]
	}
	return sorted
}

// dimRow 把整行置灰（无效 key 的 dim 模式）。
func dimRow(cells []tableCell) []tableCell {
	for i := range cells {
		cells[i].color = colorDim
	}
	return cells
}

// sortResults 按指定模式排序；失败账户/缺失窗口排在末尾。
func sortResults(results []accountResult, mode string) []accountResult {
	sorted := append([]accountResult(nil), results...)
	switch mode {
	case "name":
		sort.SliceStable(sorted, func(i, j int) bool {
			return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
		})
	case "5h":
		sort.SliceStable(sorted, func(i, j int) bool {
			return windowUsed(sorted[i].Rolling) > windowUsed(sorted[j].Rolling)
		})
	case "30d":
		sort.SliceStable(sorted, func(i, j int) bool {
			return windowUsed(sorted[i].Monthly) > windowUsed(sorted[j].Monthly)
		})
	case "cycle":
		sort.SliceStable(sorted, func(i, j int) bool {
			return cycleSortKey(sorted[i]) < cycleSortKey(sorted[j])
		})
	}
	return sorted
}

// windowUsed 返回已用百分比；缺失窗口排到最后。
func windowUsed(w *window) float64 {
	if w == nil {
		return -1
	}
	return w.Percent
}

// cycleSortKey 返回周期结束时间；缺失时排到最后。
func cycleSortKey(result accountResult) string {
	if result.Monthly == nil || result.Monthly.ResetsAt == "" {
		return "\xff"
	}
	return result.Monthly.ResetsAt
}

// renderWindow 渲染一个窗口单元格，如 `52% █████░░░░░ (2h13m)`。
// remaining 为 true 时展示剩余百分比，并把进度条口径一起翻转。
func renderWindow(w *window, remaining bool) string {
	return renderWindowOpts(w, remaining, nil, renderOptions{})
}

func renderWindowOpts(w *window, remaining bool, delta *float64, opts renderOptions) string {
	if w == nil {
		return "-"
	}
	percent := w.Percent
	if remaining {
		percent = 100 - percent
	}
	base := fmt.Sprintf("%d%%%s %s", int(math.Round(percent)), deltaSuffix(delta, remaining), renderBarOpts(percent, opts.ASCII))
	if reset := formatReset(w.ResetsAt); reset != "" {
		return base + " (" + reset + ")"
	}
	return base
}

// renderBar 生成 10 格进度条。
func renderBar(percent float64) string {
	return renderBarOpts(percent, false)
}

func renderBarOpts(percent float64, ascii bool) string {
	filled := int(math.Round(math.Min(math.Max(percent, 0), 100) / 10))
	fill, empty := "\u2588", "\u2591"
	if ascii {
		fill, empty = "#", "."
	}
	return strings.Repeat(fill, filled) + strings.Repeat(empty, barWidth-filled)
}

// deltaOf 取出某个窗口的刷新差值；没有 Delta 时返回 nil。
func deltaOf(result accountResult, windowName string) *float64 {
	if result.Delta == nil {
		return nil
	}
	switch windowName {
	case "rolling":
		return result.Delta.Rolling
	case "weekly":
		return result.Delta.Weekly
	case "monthly":
		return result.Delta.Monthly
	}
	return nil
}

// deltaSuffix 把差值渲染成 `+2` / `-1.5`；无变化或没有差值时返回空串。
// remaining 为 true 时方向翻转，与单元格里展示的口径一致。
func deltaSuffix(delta *float64, remaining bool) string {
	if delta == nil {
		return ""
	}
	value := *delta
	if remaining {
		value = -value
	}
	text := signedPercent(value)
	if text == "" {
		return ""
	}
	return text
}

// signedPercent 输出带符号的百分比差值，整数不带小数点。
func signedPercent(value float64) string {
	rounded := math.Round(value*10) / 10
	if rounded == 0 {
		return ""
	}
	sign := "+"
	if rounded < 0 {
		sign = "-"
		rounded = -rounded
	}
	if rounded == math.Trunc(rounded) {
		return fmt.Sprintf("%s%d", sign, int(rounded))
	}
	return fmt.Sprintf("%s%.1f", sign, rounded)
}

// colorFor 按已用百分比选择颜色：<60 绿，<85 黄，其余红。
func colorFor(percent float64) string {
	switch {
	case percent < 60:
		return colorGreen
	case percent < 85:
		return colorYellow
	default:
		return colorRed
	}
}

// colorForRemaining 按剩余百分比选择颜色：>40 绿，>15 黄，其余红。
func colorForRemaining(percent float64) string {
	switch {
	case percent > 40:
		return colorGreen
	case percent > 15:
		return colorYellow
	default:
		return colorRed
	}
}

// formatReset 把 ISO 重置时间格式化为倒计时，如 2h13m / 3d4h。
func formatReset(iso string) string {
	if iso == "" {
		return ""
	}
	ts, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return ""
	}
	diff := time.Until(ts)
	if diff < 0 {
		diff = 0
	}
	totalMinutes := int(math.Ceil(diff.Minutes()))
	hours := totalMinutes / 60
	days := hours / 24
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours%24)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, totalMinutes%60)
	default:
		if totalMinutes < 1 {
			totalMinutes = 1
		}
		return fmt.Sprintf("%dm", totalMinutes)
	}
}

// formatCycleEnd 把月度窗口的重置时间格式化为时区内的绝对时间，供人工比对
// “哪些 key 属于同一账户”。保留秒，保证不同周期不会被显示成同一个字符串。
func formatCycleEnd(w *window, loc *time.Location) string {
	if w == nil || w.ResetsAt == "" {
		return "-"
	}
	ts, err := time.Parse(time.RFC3339, w.ResetsAt)
	if err != nil {
		return "-"
	}
	if loc == nil {
		loc = time.Local
	}
	return ts.In(loc).Format("2006-01-02 15:04:05")
}

// truncateText 按显示宽度截断文本，并在末尾加省略号。
func truncateText(text string, width int) string {
	if width <= 0 || displayWidth(text) <= width {
		return text
	}
	var out strings.Builder
	used := 0
	for _, r := range text {
		rw := runeWidth(r)
		if used+rw > width-1 {
			break
		}
		out.WriteRune(r)
		used += rw
	}
	out.WriteString("…")
	return out.String()
}

// stripANSI 去掉 ANSI 控制序列，用于按可见宽度计算对齐。
func stripANSI(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '[' {
			i += 2
			for i < len(text) && !(text[i] >= 0x40 && text[i] <= 0x7e) {
				i++
			}
			continue
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// displayWidth 计算显示宽度（CJK 等宽字符按 2 列计）。
func displayWidth(text string) int {
	width := 0
	for _, r := range text {
		width += runeWidth(r)
	}
	return width
}

// runeWidth 返回单个字符的显示宽度。
func runeWidth(r rune) int {
	if isWideRune(r) {
		return 2
	}
	return 1
}

// isWideRune 判断是否属于常见的宽字符区间。
func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f,
		r >= 0x2e80 && r <= 0xa4cf,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6:
		return true
	}
	return false
}

// padRight 按显示宽度右侧补空格。
func padRight(text string, width int) string {
	if diff := width - displayWidth(text); diff > 0 {
		return text + strings.Repeat(" ", diff)
	}
	return text
}

// isTerminal 判断输出是否连着终端（决定是否启用颜色）。
func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
