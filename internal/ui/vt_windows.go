//go:build windows

package ui

import (
	"os"
	"syscall"
)

// enableVT turns on ANSI escape handling in a Windows console, so colours and the activity
// indicator render instead of showing raw escape codes. It reports whether that worked.
func enableVT(f *os.File) bool {
	var mode uint32
	h := syscall.Handle(f.Fd())
	if syscall.GetConsoleMode(h, &mode) != nil {
		return false
	}
	const virtualTerminalProcessing = 0x0004
	if mode&virtualTerminalProcessing != 0 {
		return true
	}
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode").Call(uintptr(h), uintptr(mode|virtualTerminalProcessing))
	return r != 0
}
