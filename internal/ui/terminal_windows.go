//go:build windows

package ui

import (
	"os"
	"syscall"
)

// IsTerminal reports whether f is a console a person types on. The NUL device is a character device and not a
// console: a command whose input is NUL has nobody to ask.
func IsTerminal(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
