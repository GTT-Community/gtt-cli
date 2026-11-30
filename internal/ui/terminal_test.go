package ui

import (
	"io"
	"os"
	"strings"
	"testing"
)

// The null device is a character device. Taking it for a keyboard made a nested gtt ask, read the end of the
// input and cancel an act the person was waiting to answer.
func TestTheNullDeviceIsNobodyToAsk(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if IsTerminal(null) || New(null, io.Discard, false).Interactive() {
		t.Error("the null device was taken for a person at a terminal")
	}
}

func TestAPipeAndAFileAreNotATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	file, err := os.CreateTemp(t.TempDir(), "in")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for name, f := range map[string]*os.File{"a pipe": r, "a file": file} {
		if IsTerminal(f) {
			t.Errorf("%s was taken for a terminal", name)
		}
	}
}

// Only a real terminal can be handed to a child process: answers from another input are no keyboard.
func TestAScriptedPrompterAnswersButHasNoTerminalToHandOver(t *testing.T) {
	p := Scripted(strings.NewReader("y\n"), io.Discard)
	if !p.Interactive() || p.OnTerminal() {
		t.Errorf("interactive %v, on a terminal %v", p.Interactive(), p.OnTerminal())
	}
}
