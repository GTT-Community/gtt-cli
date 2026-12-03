package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Criterion 7 of the order, against the real server and the real Bootstrap: a plan of a run is ratified from the page only as it was shown,
// with its reference typed, and with the passphrase where the project asks for it. What changed meanwhile, or lacks one of those, is refused
// and nothing is run.

func (s *liveServer) ratify(body map[string]any, cookie bool) (int, map[string]any) {
	s.t.Helper()
	raw, _ := json.Marshal(body)
	hdr := map[string]string{}
	saved := s.cookie
	if !cookie {
		s.cookie = ""
	}
	resp, data := s.do("POST", "/api/ratify", string(raw), hdr)
	s.cookie = saved
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

func writeRun(t *testing.T, proj string, n int, command string) {
	t.Helper()
	text := fmt.Sprintf("# RUN-%03d\n\n> **Canonical reference:** https://github.com/GTT-Community/gtt-method/blob/main/GTT-CANONICAL-v3.0.md\n\n"+
		"- **What it does:** Records that it ran\n- **Why:** STORY-002\n- **Changes:** data\n\n```gtt-run\nstep: Record | %s\nnext: Read it\n```\n", n, command)
	if err := os.WriteFile(filepath.Join(proj, "gtt-domain", "run", fmt.Sprintf("RUN-%03d-t.md", n)), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", ".gtt/scripts/gtt-run.sh", "generate", fmt.Sprintf("RUN-%03d", n), "--apply")
	cmd.Dir = proj
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate: %v %s", err, out)
	}
}

func TestSonarRatifiesOnlyWhatWasShown(t *testing.T) {
	if !strings.Contains(read(t, pristine, ".gtt/contract/operations.json"), `"dry_sha"`) {
		t.Skip("this Bootstrap does not ratify from a page")
	}
	proj := demoProject(t)
	s := startServer(t, proj)
	s.login()
	repo := proj
	ran := func(name string) bool { _, err := os.Stat(filepath.Join(proj, name)); return err == nil }

	// 1. the dry run, as the terminal shows it, with its sha
	writeRun(t, proj, 2, "echo one > ran-2.txt")
	code, dry := s.ratify(map[string]any{"repo": repo, "op": "run.execute", "args": map[string]any{"run": "2"}, "dry": true}, true)
	out, _ := dry["output"].(string)
	sum := sha256.Sum256([]byte(out))
	if code != 200 || !strings.Contains(out, "RUN-002") || !strings.Contains(out, "echo one > ran-2.txt") || dry["dry_sha"] != hex.EncodeToString(sum[:]) || dry["typed"] != "RUN-002" || dry["proof"] != false {
		t.Fatalf("the dry run: %d %v", code, dry)
	}
	if ran("ran-2.txt") {
		t.Fatal("a dry run ran the plan")
	}
	confirm := map[string]any{"repo": repo, "op": "run.execute", "args": map[string]any{"run": "2"}, "dry_sha": dry["dry_sha"], "typed": "RUN-002"}

	// 2. what the agent or a stray request has: nothing
	if code, _ := s.ratify(confirm, false); code != 403 || ran("ran-2.txt") {
		t.Errorf("without the cookie of the person: %d", code)
	}
	for label, mutate := range map[string]func(map[string]any){
		"a click without the reference": func(m map[string]any) { m["typed"] = "" },
		"another reference":             func(m map[string]any) { m["typed"] = "RUN-003" },
		"a sha that is not the text":    func(m map[string]any) { m["dry_sha"] = strings.Repeat("0", 64) },
		"no sha":                        func(m map[string]any) { delete(m, "dry_sha") },
	} {
		c := map[string]any{}
		for k, v := range confirm {
			c[k] = v
		}
		mutate(c)
		if code, _ := s.ratify(c, true); code == 200 || ran("ran-2.txt") {
			t.Errorf("%s: %d, and the plan %s", label, code, map[bool]string{true: "ran", false: "did not run"}[ran("ran-2.txt")])
		}
	}
	if code, _ := s.act(proj, "run.execute", map[string]any{"run": "2"}); code == 200 || ran("ran-2.txt") {
		t.Errorf("/api/act ratifies nothing: %d", code)
	}

	// 3. the plan changed after it was shown: refused, and nothing runs
	writeRun(t, proj, 2, "echo two > ran-2.txt")
	if code, got := s.ratify(confirm, true); code != 409 || got["error"] != "stale" || ran("ran-2.txt") {
		t.Fatalf("a plan that changed after it was shown: %d %v (ran: %v)", code, got, ran("ran-2.txt"))
	}
	// 4. shown again and confirmed: it runs
	_, dry = s.ratify(map[string]any{"repo": repo, "op": "run.execute", "args": map[string]any{"run": "2"}, "dry": true}, true)
	confirm["dry_sha"] = dry["dry_sha"]
	if code, got := s.ratify(confirm, true); code != 200 || !ran("ran-2.txt") {
		t.Fatalf("what was shown, confirmed: %d %v", code, got)
	}
	if b, _ := os.ReadFile(filepath.Join(proj, "ran-2.txt")); !strings.Contains(string(b), "two") {
		t.Errorf("it ran what it was shown: %s", b)
	}

	// 5. a project that asks for the proof of the person: the passphrase too
	cmd := exec.Command("python3", "-c", "import hashlib,json,os\nos.makedirs('.gtt/local',exist_ok=True)\njson.dump({'schema':1,'key_id':'x','pass':{'rounds':1000,'salt':'aabbccdd','hash':hashlib.pbkdf2_hmac('sha256',b'correct horse 7',bytes.fromhex('aabbccdd'),1000).hex()}},open('.gtt/local/human-proof.json','w'))")
	cmd.Dir = proj
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proof record: %v %s", err, out)
	}
	writeRun(t, proj, 3, "echo three > ran-3.txt")
	_, dry = s.ratify(map[string]any{"repo": repo, "op": "run.execute", "args": map[string]any{"run": "3"}, "dry": true}, true)
	if dry["proof"] != true {
		t.Fatalf("the page is told the proof is asked: %v", dry)
	}
	three := map[string]any{"repo": repo, "op": "run.execute", "args": map[string]any{"run": "3"}, "dry_sha": dry["dry_sha"], "typed": "RUN-003"}
	if code, _ := s.ratify(three, true); code != 403 || ran("ran-3.txt") {
		t.Errorf("without the passphrase: %d", code)
	}
	three["passphrase"] = "not the one"
	if code, _ := s.ratify(three, true); code == 200 || ran("ran-3.txt") {
		t.Errorf("with a wrong passphrase: %d (ran: %v)", code, ran("ran-3.txt"))
	}
	three["passphrase"] = "correct horse 7"
	if code, got := s.ratify(three, true); code != 200 || !ran("ran-3.txt") {
		t.Errorf("with the right passphrase: %d %v", code, got)
	}
}
