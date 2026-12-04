//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// runInteractive 在表格输出后进入“详情”提示符，直到用户关闭或超时。
//
// 提示符下：序号/账户名看详情，a 全部，c1 复制 key，v 只看有效，q/空行/esc 关闭；
// 其它输入会倒计时 closeDelay 后关闭，倒计时期间按键可取消。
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

	var deadline time.Time
	if !options.hold {
		deadline = time.Now().Add(options.timeout)
	}

	restore, ok := enterRaw(in)
	if !ok {
		if !options.hold {
			time.Sleep(options.timeout)
		}
		return
	}
	defer restore()

	// 按键说明只打印一次，随后提示符保持 "详情 1-2 › "。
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
	logf("DEBUG", "进入交互：%d 个 key，宽度=%d，hold=%v", len(visible), hintWidth, options.hold)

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
			_, pressed := readByteWithin(in, wait)
			return pressed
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
		prompt := detailPrompt(len(session.results), options.hold, options.timeout, session.promptSuffix(), promptWidth)
		return readCommandLine(in, out, prompt, callDeadline)
	}
	session.run()
}

// enterRaw 关闭行缓冲/回显/信号键，返回恢复函数。
// 同时关掉 ISIG，让 ctrl-c 变成普通字节，从而能保证退出时恢复终端属性。
func enterRaw(file *os.File) (func(), bool) {
	fd := file.Fd()
	var saved syscall.Termios
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, syscall.TCGETS,
		uintptr(unsafe.Pointer(&saved)), 0, 0, 0); errno != 0 {
		return nil, false
	}

	raw := saved
	raw.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ISIG
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, syscall.TCSETS,
		uintptr(unsafe.Pointer(&raw)), 0, 0, 0); errno != 0 {
		return nil, false
	}

	return func() {
		_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, fd, syscall.TCSETS,
			uintptr(unsafe.Pointer(&saved)), 0, 0, 0)
	}, true
}

// readCommandLine 打印提示符并读取一行。返回 false 表示应关闭（q/esc/ctrl-c/超时/EOF）。
func readCommandLine(in *os.File, out io.Writer, prompt string, deadline time.Time) (string, bool) {
	fmt.Fprint(out, prompt)
	line := make([]byte, 0, 16)
	for {
		b, ok := readByte(in, deadline)
		if !ok {
			fmt.Fprintln(out)
			return "", false
		}
		switch {
		case b == '\r' || b == '\n':
			fmt.Fprintln(out)
			return string(line), true
		case b == 0x7f || b == 0x08: // 退格
			if len(line) > 0 {
				line = line[:len(line)-1]
				fmt.Fprint(out, "\b \b")
			}
		case b == 0x03: // ctrl-c
			fmt.Fprintln(out)
			return "", false
		case b == 0x15: // ctrl-u：清空本行
			for range line {
				fmt.Fprint(out, "\b \b")
			}
			line = line[:0]
		case b == 0x1b:
			// 可能是单独的 ESC，也可能是 ctrl-alt-k / 方向键等转义序列
			next, ready := readByteWithin(in, 40*time.Millisecond)
			if !ready {
				fmt.Fprintln(out)
				return "", false // 裸 ESC = 关闭
			}
			if next == 0x0b { // ctrl-alt-k
				fmt.Fprintln(out)
				return "", false
			}
			swallowEscapeSequence(in, next)
		case b >= 0x20 && b != 0x7f:
			line = append(line, b)
			_, _ = out.Write([]byte{b})
		}
	}
}

// swallowEscapeSequence 丢弃一个转义序列的剩余字节（方向键等），避免它们污染输入。
func swallowEscapeSequence(in *os.File, first byte) {
	if first >= 0x40 && first <= 0x7e { // ESC + 单字符
		return
	}
	for i := 0; i < 8; i++ {
		b, ok := readByteWithin(in, 20*time.Millisecond)
		if !ok {
			return
		}
		if b >= 0x40 && b <= 0x7e {
			return
		}
	}
}

// readByte 读取一个字节；deadline 为零值表示一直等待。
func readByte(in *os.File, deadline time.Time) (byte, bool) {
	var tv *syscall.Timeval
	if !deadline.IsZero() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, false
		}
		value := syscall.NsecToTimeval(remaining.Nanoseconds())
		tv = &value
	}
	if !waitReadable(in, tv) {
		return 0, false
	}
	buf := make([]byte, 1)
	if _, err := in.Read(buf); err != nil {
		return 0, false
	}
	return buf[0], true
}

// readByteWithin 在指定时长内尝试读一个字节，超时返回 false。
func readByteWithin(in *os.File, wait time.Duration) (byte, bool) {
	tv := syscall.NsecToTimeval(wait.Nanoseconds())
	if !waitReadable(in, &tv) {
		return 0, false
	}
	buf := make([]byte, 1)
	if _, err := in.Read(buf); err != nil {
		return 0, false
	}
	return buf[0], true
}

// waitReadable 用 select 等待 fd 可读；tv 为 nil 时无限等待。
func waitReadable(in *os.File, tv *syscall.Timeval) bool {
	fd := in.Fd()
	index := fd / 64
	var readSet syscall.FdSet
	if index >= uintptr(len(readSet.Bits)) {
		return false
	}
	readSet.Bits[index] |= 1 << (fd % 64)
	for {
		ready, err := syscall.Select(int(fd)+1, &readSet, nil, nil, tv)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return false
		}
		return ready > 0
	}
}
