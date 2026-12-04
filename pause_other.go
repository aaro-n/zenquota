//go:build !linux

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// runInteractive 在非 Linux 平台上使用“按行输入”的交互模式：
// 终端无法安全切换原始模式，所以每条命令都需要回车确认（q + 回车也一样）。
// 功能与 Linux 版一致：详情、a、c1、r、t、v/d/i、x、h。
func runInteractive(out io.Writer, in *os.File, visible []accountResult, opts renderOptions, options interactiveOptions, refresh func(mode string) []accountResult) {
	if in == nil || !isTerminal(in) {
		return
	}
	// 输出被重定向（> file、管道）时也不交互，避免静默挂住。
	if file, ok := out.(*os.File); !ok || !isTerminal(file) {
		return
	}
	if !options.hold && options.timeout <= 0 {
		return
	}

	// 单读协程：行模式下多次读取共用同一个 bufio.Reader，避免并发读取互相抢字节。
	lines := make(chan string)
	go func() {
		reader := bufio.NewReader(in)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				close(lines)
				return
			}
			lines <- strings.TrimRight(line, "\r\n")
		}
	}()

	var deadline time.Time
	if !options.hold {
		deadline = time.Now().Add(options.timeout)
	}

	hintWidth := opts.Width
	if options.width != nil {
		hintWidth = options.width()
	}
	if hint := keyHint(len(visible), hintWidth); hint != "" {
		if opts.Color {
			fmt.Fprintln(out, colorDim+hint+dimReset)
		} else {
			fmt.Fprintln(out, hint)
		}
	}
	if opts.Color {
		fmt.Fprintln(out, colorDim+"提示：本平台为行模式，命令后按回车（q 回车退出）"+dimReset)
	} else {
		fmt.Fprintln(out, "提示：本平台为行模式，命令后按回车（q 回车退出）")
	}

	session := &detailSession{
		out:            out,
		results:        visible,
		opts:           opts,
		closeDelay:     options.closeDelay,
		suggestTimeout: options.suggestTimeout,
		clipboard:      options.clipboard,
		clipboardClear: options.clipboardClear,
		header:         options.header,
		mode:           options.mode,
		width:          options.width,
		fetch:          options.fetch,
		refresh:        refresh,
		waitCancel: func(wait time.Duration) bool {
			if wait <= 0 {
				return false
			}
			select {
			case _, ok := <-lines:
				return ok
			case <-time.After(wait):
				return false
			}
		},
	}
	session.read = func(timeout time.Duration) (string, bool) {
		callDeadline := deadline
		if timeout > 0 {
			next := time.Now().Add(timeout)
			if callDeadline.IsZero() || next.Before(callDeadline) {
				callDeadline = next
			}
		}
		promptWidth := opts.Width
		if options.width != nil {
			promptWidth = options.width()
		}
		fmt.Fprint(out, detailPrompt(len(session.results), options.hold, options.timeout, session.promptSuffix(), promptWidth))

		if callDeadline.IsZero() {
			line, ok := <-lines
			fmt.Fprintln(out)
			return line, ok
		}
		wait := time.Until(callDeadline)
		if wait <= 0 {
			fmt.Fprintln(out)
			return "", false
		}
		select {
		case line, ok := <-lines:
			fmt.Fprintln(out)
			return line, ok
		case <-time.After(wait):
			fmt.Fprintln(out)
			return "", false
		}
	}
	session.run()
}
