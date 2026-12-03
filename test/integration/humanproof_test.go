package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/bootstrap"
	"github.com/GTT-Community/gtt-cli/internal/execution"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The proof `gtt` makes is the proof the real Bootstrap verifies: an ordinary act goes through signed with the key,
// a ratification only with the passphrase, and without either nothing is written.
func TestTheBootstrapAcceptsTheProofOfThisCLI(t *testing.T) {
	if !exists(pristine, ".gtt/scripts/gtt_human.py") {
		t.Skip("this Bootstrap does not ask for the proof of a person")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GTT_HUMAN_PASS", "")
	proj := demoProject(t)
	const pass = "correct horse 7"
	// the record `gtt-human.sh setup` leaves; setup itself is typed on a terminal and tested in the Bootstrap
	setup := `import hashlib,json,os,secrets
home=os.path.expanduser("~"); os.makedirs(os.path.join(home,".gtt","human"),exist_ok=True)
key=secrets.token_bytes(32); open(os.path.join(home,".gtt","human","key"),"w").write(key.hex()+"\n")
salt=secrets.token_hex(16); os.makedirs(".gtt/local",exist_ok=True)
json.dump({"schema":1,"key_id":hashlib.sha256(key).hexdigest()[:16],"pass":{"rounds":1000,"salt":salt,"hash":hashlib.pbkdf2_hmac("sha256",b"correct horse 7",bytes.fromhex(salt),1000).hex()}},open(".gtt/local/human-proof.json","w"))`
	runner := execution.New()
	python, err := runner.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	res, err := runner.Run(context.Background(), ports.Command{Path: python, Args: []string{"-c", setup}, Dir: proj})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("setup: %v %s", err, res.Stderr)
	}
	b := bootstrap.Factory{Runner: runner}.At(proj)
	ideas := func() int {
		found, _ := filepath.Glob(filepath.Join(proj, "docs", "ideas", "IDEA-*.md"))
		return len(found)
	}
	before := ideas()
	out, err := b.Execute(context.Background(), ports.OperationRequest{Operation: "inbox.add",
		Args: map[string]string{"text": "signed by gtt, with 'quotes' and ñ", "via": "sonar"}, Apply: true, ConfirmedByHuman: true})
	if err != nil || !out.OK() || ideas() != before+1 {
		t.Fatalf("a signed act: %v exit %d %s %s %#v", err, out.ExitCode, out.Stdout, out.Stderr, err)
	}

	// the same act with no proof: the contract run by hand, as any program could
	bash, _ := runner.LookPath("bash")
	raw, err := runner.Run(context.Background(), ports.Command{Path: bash, Dir: proj, Env: []string{"GTT_HUMAN_PROOF=", "GTT_HUMAN_PASS="},
		Args: []string{".gtt/scripts/gtt-contract.sh", "run", "inbox.add", "text=by hand", "apply=true", "confirmed_by_human=true", "--envelope"}})
	var env struct {
		ExitCode int    `json:"exit_code"`
		Stderr   string `json:"stderr"`
	}
	if err != nil || json.Unmarshal(raw.Stdout, &env) != nil || env.ExitCode != 4 || !strings.Contains(env.Stderr, "requires a person") || ideas() != before+1 {
		t.Errorf("without a proof: %v %+v %s", err, env, raw.Stderr)
	}

	// a ratification: the key is not enough, the passphrase is
	marker := filepath.Join(proj, "gtt-domain", ".frozen")
	state, _ := os.ReadFile(marker)
	req := ports.OperationRequest{Operation: "freeze", Apply: true, ConfirmedByHuman: true}
	if _, err := b.Execute(context.Background(), req); err == nil {
		t.Error("freezing with nobody to type the passphrase must fail")
	}
	req.Passphrase = "not this one"
	if _, err := b.Execute(context.Background(), req); err == nil {
		t.Error("a wrong passphrase must fail")
	}
	if now, _ := os.ReadFile(marker); string(now) != string(state) {
		t.Error("a refused freeze wrote the marker")
	}
	req.Passphrase = pass
	if out, err := b.Execute(context.Background(), req); err != nil || strings.Contains(out.Stderr, "requires a person") {
		t.Errorf("with the passphrase the freeze is not refused for the proof: %v %s", err, out.Stderr)
	}
}
