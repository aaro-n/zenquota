//go:build !linux

package main

import (
	"os"
	"strconv"
)

// terminalWidth 在非 Linux 平台上退回 COLUMNS 环境变量；失败时返回 0。
func terminalWidth(_ *os.File) int {
	if columns, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && columns > 0 {
		return columns
	}
	return 0
}
