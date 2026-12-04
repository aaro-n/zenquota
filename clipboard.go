package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// copyToClipboard 把文本写入剪贴板。
//
// mode：
//   - "auto"（默认）：按 WSL clip.exe → wl-copy → xclip → xsel → pbcopy 依次尝试，
//     都不可用时退回 OSC 52 转义序列（需要终端支持）
//   - "osc52"：只用 OSC 52
//   - 其它值：当成外部命令执行，命令从 stdin 读取文本（如 "clip.exe"）
func copyToClipboard(text, mode string, out io.Writer) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "auto":
		return autoCopy(text, out)
	case "osc52":
		return writeOSC52(out, text)
	default:
		return runClipboardCommand(mode, text)
	}
}

// autoCopy 依次尝试可用的剪贴板工具。
func autoCopy(text string, out io.Writer) error {
	candidates := []string{"wl-copy", "xclip", "xsel", "pbcopy"}
	if isWSL() || runtime.GOOS == "windows" {
		// WSL 与 Windows 原生都用 clip.exe
		candidates = append([]string{"clip.exe"}, candidates...)
	}
	for _, name := range candidates {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if err := runClipboardCommand(path, text); err == nil {
			return nil
		}
	}
	return writeOSC52(out, text)
}

// runClipboardCommand 把文本通过 stdin 交给剪贴板命令。
func runClipboardCommand(command, text string) error {
	fields, err := splitCommand(command)
	if err != nil {
		return err
	}
	cmd := exec.Command(fields[0], fields[1:]...)
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// splitCommand 以空白切分命令，支持简单引号。
func splitCommand(command string) ([]string, error) {
	var fields []string
	var current strings.Builder
	quote := rune(0)
	flushed := false
	for _, r := range command {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			current.WriteRune(r)
			flushed = true
		case r == '\'' || r == '"':
			quote = r
			flushed = true
		case r == ' ' || r == '\t':
			if flushed || current.Len() > 0 {
				fields = append(fields, current.String())
				current.Reset()
				flushed = false
			}
		default:
			current.WriteRune(r)
			flushed = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("剪贴板命令引号未闭合: %s", command)
	}
	if flushed || current.Len() > 0 {
		fields = append(fields, current.String())
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("剪贴板命令为空")
	}
	return fields, nil
}

// writeOSC52 输出 OSC 52 转义序列，让终端负责写入系统剪贴板。
func writeOSC52(out io.Writer, text string) error {
	if out == nil {
		return fmt.Errorf("没有可用的剪贴板通道")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	_, err := fmt.Fprintf(out, "\x1b]52;c;%s\x07", encoded)
	return err
}

// isWSL 判断是否运行在 WSL 中。
func isWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	data, err := os.ReadFile("/proc/version")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(data)), "microsoft")
}

// 剪贴板延迟清理用的一次性 worker：通过环境变量传参，不污染命令行参数。
const (
	envClipDeadline = "ZENQUOTA_CLIP_DEADLINE"
	envClipHash     = "ZENQUOTA_CLIP_HASH"
	envClipMode     = "ZENQUOTA_CLIP_MODE"
)

// clipboardHash 返回内容的 sha256，用于“只清理自己写进去的内容”。
func clipboardHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// readClipboard 读取当前剪贴板文本。
// 仅 auto（通过系统工具 / PowerShell）能读；osc52 与自定义命令不支持回读。
func readClipboard(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "auto":
		if isWSL() || runtime.GOOS == "windows" {
			for _, name := range []string{"powershell.exe", "powershell"} {
				if path, err := exec.LookPath(name); err == nil {
					out, err := exec.Command(path, "-NoProfile", "-NonInteractive", "-Command", "Get-Clipboard -Raw").Output()
					if err == nil {
						return strings.TrimRight(string(out), "\r\n"), nil
					}
				}
			}
		}
		candidates := []struct {
			name string
			args []string
		}{
			{"wl-paste", []string{"--no-newline"}},
			{"xclip", []string{"-o", "-selection", "clipboard"}},
			{"xsel", []string{"-ob"}},
			{"pbpaste", nil},
		}
		for _, candidate := range candidates {
			path, err := exec.LookPath(candidate.name)
			if err != nil {
				continue
			}
			out, err := exec.Command(path, candidate.args...).Output()
			if err == nil {
				return string(out), nil
			}
		}
		return "", fmt.Errorf("无法读取剪贴板，已跳过自动清理")
	default:
		return "", fmt.Errorf("-clipboard=%s 不支持回读，已跳过自动清理", mode)
	}
}

// spawnClipboardClearWorker 启动一个独立进程，在 deadline 后校验并清除本次复制的内容。
// 独立进程的存在是为了让“关闭程序后仍能按计划清理”，不设常驻服务。
func spawnClipboardClearWorker(deadline time.Time, text, mode string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(),
		envClipDeadline+"="+strconv.FormatInt(deadline.Unix(), 10),
		envClipHash+"="+clipboardHash(text),
		envClipMode+"="+mode,
	)
	cmd.SysProcAttr = detachSysProcAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// runClipboardClearWorker 是 worker 进程的入口：等待到点、校验、再清除。
func runClipboardClearWorker() int {
	deadlineRaw := os.Getenv(envClipDeadline)
	hash := os.Getenv(envClipHash)
	mode := os.Getenv(envClipMode)
	if deadlineRaw == "" || hash == "" {
		return 0
	}
	deadline, err := strconv.ParseInt(deadlineRaw, 10, 64)
	if err != nil {
		return 0
	}
	if wait := time.Until(time.Unix(deadline, 0)); wait > 0 {
		time.Sleep(wait)
	}
	current, err := readClipboard(mode)
	if err != nil {
		return 0 // 读不到就不动，避免误清
	}
	if clipboardHash(current) != hash {
		return 0 // 内容已变（用户复制了别的东西），保持原样
	}
	_ = copyToClipboard("", mode, io.Discard)
	return 0
}
