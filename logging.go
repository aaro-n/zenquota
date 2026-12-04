package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// logLevel 是日志级别，数值越小越详细。
type logLevel int

const (
	levelDebug logLevel = iota
	levelInfo
	levelWarn
	levelError
)

// parseLogLevel 解析 -log-level；空值视为 info。
func parseLogLevel(value string) (logLevel, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "info":
		return levelInfo, nil
	case "debug":
		return levelDebug, nil
	case "warn", "warning":
		return levelWarn, nil
	case "error":
		return levelError, nil
	}
	return levelInfo, fmt.Errorf("未知日志级别 %q（可选 debug / info / warn / error）", value)
}

func (l logLevel) String() string {
	switch l {
	case levelDebug:
		return "debug"
	case levelWarn:
		return "warn"
	case levelError:
		return "error"
	default:
		return "info"
	}
}

// logSink 是可选日志输出；-log 未开启时 logf 直接返回。
type logSink struct {
	mu     sync.Mutex
	w      io.Writer
	closer io.Closer
	min    logLevel
}

var appLog logSink

// defaultLogFile 是 -log 传 on/1/true 时的默认路径：
// XDG_STATE_HOME（或 ~/.local/state）/zenquota/zenquota.log；Windows 用 LOCALAPPDATA。
func defaultLogFile() string {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, "zenquota", "zenquota.log")
		}
	}
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "zenquota", "zenquota.log")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "state", "zenquota", "zenquota.log")
	}
	return "zenquota.log"
}

// expandHome 把开头的 ~/ 或 ~\ 展开成用户主目录。
func expandHome(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	if len(path) > 1 && path[1] != '/' && path[1] != '\\' {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	return filepath.Join(home, strings.TrimLeft(path[1:], `/\`))
}

// setupLog 按 -log 的取值开启日志，返回实际目标的描述（关闭时为空）：
//   - ""/0/off/false  关闭
//   - "-"/stderr  写到 stderr
//   - on/1/true   写到默认日志文件（见 defaultLogFile）
//   - 目录        写到该目录下的 zenquota.log
//   - 其他路径    追加写入文件（不存在则创建，权限 0600）
func setupLog(dest string, level logLevel, stderr io.Writer) (string, error) {
	dest = strings.TrimSpace(dest)
	appLog.mu.Lock()
	defer appLog.mu.Unlock()
	appLog.w = nil
	appLog.closer = nil
	appLog.min = level

	switch strings.ToLower(dest) {
	case "", "0", "off", "false", "no":
		return "", nil
	case "-", "stderr":
		appLog.w = stderr
		return "stderr", nil
	case "1", "on", "true", "yes":
		dest = defaultLogFile()
	}

	dest = expandHome(dest)
	if info, err := os.Stat(dest); err == nil && info.IsDir() {
		dest = filepath.Join(dest, "zenquota.log")
	}
	if dir := filepath.Dir(dest); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", err
	}
	appLog.w = file
	appLog.closer = file
	return dest, nil
}

// closeLog 关闭日志文件（stderr 不关）。
func closeLog() {
	appLog.mu.Lock()
	defer appLog.mu.Unlock()
	if appLog.closer != nil {
		_ = appLog.closer.Close()
	}
	appLog.w = nil
	appLog.closer = nil
}

// logEnabled 报告日志是否开启。
func logEnabled() bool {
	appLog.mu.Lock()
	defer appLog.mu.Unlock()
	return appLog.w != nil
}

// logf 写一行日志，格式：时间 [级别] 内容。低于当前级别的不写；日志不包含完整 key。
func logf(level, format string, args ...any) {
	appLog.mu.Lock()
	defer appLog.mu.Unlock()
	if appLog.w == nil {
		return
	}
	parsed, err := parseLogLevel(level)
	if err != nil {
		parsed = levelInfo
	}
	if parsed < appLog.min {
		return
	}
	stamp := time.Now().Format("2006-01-02T15:04:05.000-07:00")
	fmt.Fprintf(appLog.w, "%s [%s] %s\n", stamp, strings.ToUpper(level), fmt.Sprintf(format, args...))
}
