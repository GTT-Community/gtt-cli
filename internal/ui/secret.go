package ui

import (
	"fmt"
	"os"
	"os/signal"

	"github.com/GTT-Community/gtt-cli/internal/core"
)

// Secret asks for something that must not be seen while it is typed. It is only asked on a real terminal: from a
// pipe or a file there is nobody typing, and where the echo cannot be turned off it is not asked either.
func (p *Prompter) Secret(question string) (string, error) {
	if !p.keyboard || p.file == nil {
		return "", core.ErrCancelled
	}
	restore, err := echoOff(p.file)
	if err != nil {
		return "", core.ErrCancelled
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	done := make(chan struct{})
	go func() { // Ctrl-C while nothing is echoed must not leave the terminal that way
		select {
		case <-interrupted:
			restore()
			os.Exit(int(core.ExitCancelled))
		case <-done:
		}
	}()
	defer func() {
		restore()
		signal.Stop(interrupted)
		close(done)
		fmt.Fprintln(p.out)
	}()
	fmt.Fprintf(p.out, "%s ", question)
	return p.line()
}
