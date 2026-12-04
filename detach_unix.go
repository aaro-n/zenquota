//go:build !windows

package main

import "syscall"

// detachSysProcAttr 让延迟清理进程脱离当前进程组（终端关闭时不被 SIGHUP 带走）。
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
