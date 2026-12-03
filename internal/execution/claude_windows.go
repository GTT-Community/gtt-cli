//go:build windows

package execution

import "os/exec"

func ownGroup(*exec.Cmd) {}

// Windows has no signal to ask the turn to end: it is killed. What it started may keep running.
func interrupt(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func killGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
