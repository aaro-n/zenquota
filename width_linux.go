//go:build linux

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// winsize 对应 Linux 的 struct winsize。
type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

// terminalWidth 通过 TIOCGWINSZ 读取终端列数；非终端或失败时返回 0。
func terminalWidth(file *os.File) int {
	if file == nil {
		return 0
	}
	size := &winsize{}
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		file.Fd(),
		uintptr(syscall.TIOCGWINSZ),
		uintptr(unsafe.Pointer(size)),
	)
	if errno != 0 || size.Col == 0 {
		return 0
	}
	return int(size.Col)
}
