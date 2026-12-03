//go:build windows

package ui

import (
	"os"
	"syscall"
)

var setConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

// echoOff stops the console from showing what is typed, and returns the way back.
func echoOff(f *os.File) (func(), error) {
	handle := syscall.Handle(f.Fd())
	var before uint32
	if err := syscall.GetConsoleMode(handle, &before); err != nil {
		return nil, err
	}
	const echoInput = 0x0004
	if ok, _, err := setConsoleMode.Call(uintptr(handle), uintptr(before&^echoInput)); ok == 0 {
		return nil, err
	}
	return func() { _, _, _ = setConsoleMode.Call(uintptr(handle), uintptr(before)) }, nil
}
