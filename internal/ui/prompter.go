// Package ui is the terminal prompter.
package ui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// Prompter asks questions on a reader/writer pair.
type Prompter struct {
	in          *bufio.Reader
	out         io.Writer
	interactive bool
	// keyboard: the questions are read from a real terminal, not from an input handed to the prompter.
	keyboard bool
	// file is the terminal the questions are read from, when they are read from one.
	file *os.File
	// Lang translates the questions and labels; nil is English.
	Lang *core.Language
}

// New builds a prompter. It is interactive only when stdin is a terminal
// and prompting was not disabled.
func New(in io.Reader, out io.Writer, disabled bool) *Prompter {
	interactive := false
	var file *os.File
	if f, ok := in.(*os.File); ok && !disabled {
		if interactive = IsTerminal(f); interactive {
			file = f
		}
	}
	return &Prompter{in: bufio.NewReader(in), out: out, interactive: interactive, keyboard: interactive, file: file}
}

// Scripted builds an always-interactive prompter for tests.
func Scripted(in io.Reader, out io.Writer) *Prompter {
	return &Prompter{in: bufio.NewReader(in), out: out, interactive: true}
}

// OnTerminal reports whether the person types on a real terminal, the one a child process can be attached to.
func (p *Prompter) OnTerminal() bool { return p.keyboard }

// Interactive reports whether the human can be asked.
func (p *Prompter) Interactive() bool { return p.interactive }

func (p *Prompter) line() (string, error) {
	s, err := p.in.ReadString('\n')
	if err != nil && s == "" {
		return "", core.ErrCancelled
	}
	return strings.TrimSpace(s), nil
}

// Confirm asks a yes/no question.
func (p *Prompter) Confirm(question string, def bool) (bool, error) {
	hint := p.Lang.T("[y/N]")
	if def {
		hint = p.Lang.T("[Y/n]")
	}
	for {
		fmt.Fprintf(p.out, "%s %s ", p.Lang.T(question), hint)
		s, err := p.line()
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "":
			return def, nil
		case "y", "yes", "s", "si", "sí":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}

func (p *Prompter) list(title string, options []ports.Option) {
	fmt.Fprintf(p.out, "\n%s\n\n", p.Lang.T(title))
	for i, o := range options {
		fmt.Fprintf(p.out, "  [%d] %s\n", i+1, p.Lang.T(o.Label))
		if o.Detail != "" {
			fmt.Fprintf(p.out, "      %s\n", p.Lang.T(o.Detail))
		}
	}
	fmt.Fprintln(p.out)
}

// Select asks for exactly one option. There is no default: silence is not
// an answer.
func (p *Prompter) Select(title string, options []ports.Option) (int, error) {
	p.list(title, options)
	for {
		fmt.Fprint(p.out, p.Lang.Sprintf("Select [1-%d]: ", len(options)))
		s, err := p.line()
		if err != nil {
			return 0, err
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
	}
}

// MultiSelect asks for zero or more options as a comma-separated list.
func (p *Prompter) MultiSelect(title string, options []ports.Option) ([]int, error) {
	p.list(title, options)
	for {
		fmt.Fprint(p.out, p.Lang.T("Select one or more (comma separated, empty for none): "))
		s, err := p.line()
		if err != nil {
			return nil, err
		}
		if s == "" {
			return nil, nil
		}
		var picked []int
		seen := map[int]bool{}
		ok := true
		for _, part := range strings.Split(s, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || n < 1 || n > len(options) {
				ok = false
				break
			}
			if !seen[n-1] {
				seen[n-1] = true
				picked = append(picked, n-1)
			}
		}
		if ok {
			return picked, nil
		}
	}
}

// Ask reads one line of free text. An empty line is an empty answer.
func (p *Prompter) Ask(question string) (string, error) {
	fmt.Fprintf(p.out, "%s ", p.Lang.T(question))
	return p.line()
}
