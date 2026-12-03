package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// What the runtime sends to prove the person. That the Bootstrap accepts it is checked against the real one in
// test/integration.
func TestTheProofOnlyGoesWithAnActThatWrites(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(passEnv, "")
	act := ports.Operation{HumanAuthority: true, Mutates: true, Effect: "write"}
	ratify := ports.Operation{HumanAuthority: true, Mutates: true, Effect: effectRatify}
	args := []string{"text=hi", "apply=true", "confirmed_by_human=true"}
	req := ports.OperationRequest{Operation: "inbox.add", Apply: true, ConfirmedByHuman: true}
	r := &Runtime{root: root}

	none := func(label string, op ports.Operation, req ports.OperationRequest) {
		if env, err := r.proof(op, req, args); err != nil || env != nil {
			t.Errorf("%s: env %v, err %v", label, env, err)
		}
	}
	none("a working copy that never asked", act, req)
	if err := os.MkdirAll(filepath.Join(root, ".gtt", "local"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(proofRecord)), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	none("a dry run", act, ports.OperationRequest{Operation: "inbox.add", ConfirmedByHuman: true})
	none("an operation of no authority", ports.Operation{Mutates: true}, req)

	if _, err := r.proof(act, req, args); err == nil {
		t.Error("with no key there is no proof to send, and that is said")
	}
	if err := os.MkdirAll(filepath.Join(home, ".gtt", "human"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gtt", "human", "key"), []byte(strings.Repeat("ab", 32)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := r.proof(act, req, args)
	if err != nil || len(env) != 1 || !strings.HasPrefix(env[0], tokenEnv+"=v1.") {
		t.Fatalf("an ordinary act is signed: %v %v", env, err)
	}

	// what ratifies is never signed with the key: only the passphrase
	asked := ""
	if _, err := r.proof(ratify, ports.OperationRequest{Operation: "freeze", Apply: true}, nil); err == nil {
		t.Error("with nobody to type it, a ratification is not proven")
	}
	r.ask = func(op string) (string, error) { asked = op; return "typed", nil }
	env, err = r.proof(ratify, ports.OperationRequest{Operation: "freeze", Apply: true}, nil)
	if err != nil || asked != "freeze" || len(env) != 1 || env[0] != passEnv+"=typed" {
		t.Errorf("a ratification asks the person: %v %q %v", env, asked, err)
	}
	asked = ""
	env, err = r.proof(ratify, ports.OperationRequest{Operation: "freeze", Apply: true, Passphrase: "from a form"}, nil)
	if err != nil || asked != "" || env[0] != passEnv+"=from a form" {
		t.Errorf("one that already comes with it is not asked again: %v %v", env, err)
	}
}
