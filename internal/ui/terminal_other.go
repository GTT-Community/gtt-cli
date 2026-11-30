//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package ui

import "os"

// IsTerminal says no where it cannot tell: without a way to know that a person types, nobody is asked.
func IsTerminal(*os.File) bool { return false }
