//go:build windows

package main

import "syscall"

// detachSysProcAttr 让延迟清理进程与当前控制台解耦。
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
}
