//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package ui

import (
	"errors"
	"os"
)

func echoOff(*os.File) (func(), error) { return nil, errors.New("the echo cannot be turned off here") }
