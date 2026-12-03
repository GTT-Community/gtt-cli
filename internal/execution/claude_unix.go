//go:build !windows

package execution

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the agent in its own process group, so that stopping it reaches what it started.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// interrupt asks the turn to end: the claude command ends it and keeps the session resumable.
func interrupt(cmd *exec.Cmd) { _ = cmd.Process.Signal(syscall.SIGINT) }

func killGroup(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
