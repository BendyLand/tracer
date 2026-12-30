//go:build linux || darwin || freebsd || openbsd || netbsd

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// termWidth returns the column count of f if it is a terminal, else 0.
func termWidth(f *os.File) int {
	var ws struct{ Row, Col, X, Y uint16 }
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return 0
	}
	return int(ws.Col)
}
