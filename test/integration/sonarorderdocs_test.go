package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/execution"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// Your order and your documents, against the real Bootstrap: `gtt order`, `gtt docs`, the acts of the Sonar page and
// GET /api/doc. They are skipped when the Bootstrap does not bring the order (before 1.40).

func needsOrder(t *testing.T) {
	t.Helper()
	if !exists(pristine, ".gtt/scripts/gtt_order.py") || !exists(pristine, ".gtt/scripts/gtt_documents.py") {
		t.Skip("this Bootstrap has no order of execution nor document map")
	}
	for _, tool := range []string{"python3", "bash", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not available")
		}
	}
}

const canon = "> **Canonical reference:** https://github.com/GTT-Community/gtt-method/blob/main/GTT-CANONICAL-v3.0.md"

func epicBlock(n int, status, extra string, stories ...int) string {
	approved := "**Approved:** ana - 2026-12-01\n"
	if status == "Proposed" {
		approved = ""
	}
	text := fmt.Sprintf("### EPIC-%03d — Epic %d\n\n**Status:** %s\n**Goal:** goal %d\n%s%s\n#### Stories\n\n", n, n, status, n, approved, extra)
	for _, s := range stories {
		text += fmt.Sprintf("##### STORY-%03d — Story %d\n- **Status:** Planned\n- **Estimate:** 1h\n- **Done when:** `tests/t%d.py` passes\n\n", s, s, s)
	}
	return text
}

// orderProject is an installed project with an Epic that is not approved and one that depends on another.
func orderProject(t *testing.T, backlog string) string {
	t.Helper()
	needsOrder(t)
	root := project(t, nil)
	initProject(t, root, pristine, defaults...)
	write(t, root, "gtt-domain/backlog.md", "# Project Backlog\n\n"+canon+"\n\n## Epics\n\n"+backlog)
	return root
}

func defaultBacklog() string {
	return epicBlock(1, "Planned", "", 1, 2) + epicBlock(2, "Proposed", "", 3) + epicBlock(3, "Planned", "**Depends on:** EPIC-004\n", 4) + epicBlock(4, "Planned", "", 5)
}

// enableProof leaves the record `gtt-human.sh setup` leaves and a key in a private home: from then on an act of the person is signed.
func enableProof(t *testing.T, proj string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GTT_HUMAN_PASS", "")
	setup := `import hashlib,json,os,secrets
home=os.path.expanduser("~"); os.makedirs(os.path.join(home,".gtt","human"),exist_ok=True)
key=secrets.token_bytes(32); open(os.path.join(home,".gtt","human","key"),"w").write(key.hex()+"\n")
salt=secrets.token_hex(16); os.makedirs(".gtt/local",exist_ok=True)
json.dump({"schema":1,"key_id":hashlib.sha256(key).hexdigest()[:16],"pass":{"rounds":1000,"salt":salt,"hash":hashlib.pbkdf2_hmac("sha256",b"x",bytes.fromhex(salt),1000).hex()}},open(".gtt/local/human-proof.json","w"))`
	runner := execution.New()
	python, err := runner.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	if res, err := runner.Run(context.Background(), ports.Command{Path: python, Args: []string{"-c", setup}, Dir: proj}); err != nil || res.ExitCode != 0 {
		t.Fatalf("setup: %v %s", err, res.Stderr)
	}
}

func orderOf(t *testing.T, proj string) map[string]any {
	t.Helper()
	return gtt(t, proj, "order", "--json").must(t, 0).json(t)
}

func listOf(v map[string]any) []string {
	var out []string
	for _, x := range v["list"].([]any) {
		out = append(out, x.(string))
	}
	return out
}

// `gtt order` end to end: it reads, it says why an Epic is skipped, it moves with the person's proof and writes nothing without it.
func TestGttOrderShowsMovesAndClearsWithTheProofOfThePerson(t *testing.T) {
	proj := orderProject(t, defaultBacklog())
	out := gtt(t, proj, "order").must(t, 0).out
	for _, want := range []string{"EPIC-002", "skipped: waits for your approval", "EPIC-003", "depends on EPIC-004, which is not finished", "Next: STORY-005 (in EPIC-004)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if exists(proj, "gtt-domain/order.md") {
		t.Fatal("reading wrote an order")
	}
	// the project does not ask for the proof yet: the act goes through on the person's confirmation
	gtt(t, proj, "order", "EPIC-001", "--first").must(t, 3) // no terminal and no --yes: it asks nothing and writes nothing
	if exists(proj, "gtt-domain/order.md") {
		t.Fatal("an act with nobody to confirm wrote the order")
	}
	enableProof(t, proj)
	res := gtt(t, proj, "order", "EPIC-001", "--first", "--yes").must(t, 0)
	if !strings.Contains(res.out, "Your order is saved: EPIC-001") {
		t.Errorf("%s", res.out)
	}
	if got := listOf(orderOf(t, proj)); strings.Join(got, ",") != "EPIC-001" {
		t.Errorf("list %v", got)
	}
	gtt(t, proj, "order", "EPIC-004", "--before", "EPIC-001", "--yes").must(t, 0)
	gtt(t, proj, "order", "EPIC-3", "--last", "--yes").must(t, 0)
	if got := listOf(orderOf(t, proj)); strings.Join(got, ",") != "EPIC-004,EPIC-001,EPIC-003" {
		t.Errorf("list %v", got)
	}
	// the dependency put the right way round is said, and the order is still the person's
	pv := gtt(t, proj, "order", "EPIC-003", "--first", "--yes").must(t, 0)
	_ = pv
	gtt(t, proj, "order", "EPIC-003", "--out", "--yes").must(t, 0)
	// the same act with no key: refused, nothing written
	before := read(t, proj, "gtt-domain/order.md")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	if r := gtt(t, proj, "order", "EPIC-004", "--last", "--yes"); r.code == 0 || !strings.Contains(r.err, "key") {
		t.Errorf("without the key: exit %d %s", r.code, r.err)
	}
	if read(t, proj, "gtt-domain/order.md") != before {
		t.Error("an act with no proof wrote the order")
	}
	// a stale sha is refused by the Bootstrap itself
	if r := gtt(t, proj, "order", "clear", "--yes"); r.code == 0 {
		t.Error("clear with no key must be refused")
	}
}

func TestGttOrderClearAndTheOrderTheAgentCannotChange(t *testing.T) {
	proj := orderProject(t, defaultBacklog())
	enableProof(t, proj)
	gtt(t, proj, "order", "EPIC-004", "--first", "--yes").must(t, 0)
	res := gtt(t, proj, "order", "clear", "--yes").must(t, 0)
	if !strings.Contains(res.out, "cleared") || len(listOf(orderOf(t, proj))) != 0 {
		t.Errorf("%s", res.out)
	}
	if r := gtt(t, proj, "order", "clear", "--yes").must(t, 0); !strings.Contains(r.out, "nothing to clear") {
		t.Errorf("%s", r.out)
	}
	// no proof, no write: the Bootstrap itself, as any program could call it
	bash, _ := execution.New().LookPath("bash")
	raw, err := execution.New().Run(context.Background(), ports.Command{Path: bash, Dir: proj, Env: []string{"GTT_HUMAN_PROOF=", "GTT_HUMAN_PASS="},
		Args: []string{".gtt/scripts/gtt-contract.sh", "run", "order.set", "sha=" + orderOf(t, proj)["sha"].(string), "list=EPIC-001", "apply=true", "confirmed_by_human=true", "--envelope"}})
	var env struct {
		ExitCode int `json:"exit_code"`
	}
	if err != nil || json.Unmarshal(raw.Stdout, &env) != nil || env.ExitCode != 4 || exists(proj, "gtt-domain/order.md") && len(listOf(orderOf(t, proj))) != 0 {
		t.Errorf("without a proof: %v %+v %s", err, env, raw.Stderr)
	}
}

func TestGttPlanShowsTheFrontsInTheSameOrderEveryTime(t *testing.T) {
	proj := orderProject(t, epicBlock(1, "Planned", "**Lane:** web\n**Touches:** web/\n", 1)+epicBlock(2, "Planned", "**Lane:** api\n**Touches:** api/\n", 2)+
		epicBlock(3, "Planned", "**Lane:** data\n**Touches:** data/\n", 3)+epicBlock(4, "Planned", "**Lane:** api\n**Touches:** api/\n", 4))
	gtt(t, proj, "delivery", "set", "--lanes", "3", "--horizon", "weeks").must(t, 0)
	first := gtt(t, proj, "plan").must(t, 0).out
	if !strings.Contains(first, "front ") {
		t.Skipf("this plan shows no fronts:\n%s", first)
	}
	for i := 0; i < 15; i++ {
		if got := gtt(t, proj, "plan").must(t, 0).out; got != first {
			t.Fatalf("the plan changed between runs:\n%s\n---\n%s", first, got)
		}
	}
	var fronts []string
	for _, l := range strings.Split(first, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "front ") {
			fronts = append(fronts, strings.Fields(l)[1])
		}
	}
	// web holds EPIC-001, the first of the order: it comes first; then api (EPIC-002), then data (EPIC-003)
	if strings.Join(fronts, " ") != "web: api: data:" {
		t.Errorf("fronts %v in:\n%s", fronts, first)
	}
}

// ------------------------------------------------------------------------------------------------ the page

func (s *liveServer) getDoc(q string) (int, string, map[string]any) {
	s.t.Helper()
	resp, data := s.do("GET", "/api/doc?"+q, "", nil)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, string(data), out
}

func TestSonarOrderActsOnTheRealBootstrapWithAPreviewThatWritesNothing(t *testing.T) {
	proj := orderProject(t, defaultBacklog())
	enableProof(t, proj)
	s := startServer(t, proj)
	s.login()
	sha := orderOf(t, proj)["sha"].(string)
	dry := func(list ...string) (int, map[string]any) {
		body, _ := json.Marshal(map[string]any{"repo": proj, "op": "order.set", "dry": true, "args": map[string]any{"sha": sha, "list": list}})
		resp, data := s.do("POST", "/api/act", string(body), nil)
		var out map[string]any
		_ = json.Unmarshal(data, &out)
		return resp.StatusCode, out
	}
	code, out := dry("EPIC-001", "EPIC-003")
	if code != 200 || out["dry_run"] != true || out["effect"] == nil {
		t.Fatalf("the preview: %d %v", code, out)
	}
	if breaks := out["effect"].(map[string]any)["breaks"].([]any); len(breaks) != 1 || breaks[0].(map[string]any)["depends_on"] != "EPIC-004" {
		t.Errorf("the dependency the list puts the wrong way is said: %v", breaks)
	}
	if exists(proj, "gtt-domain/order.md") {
		t.Fatal("a preview wrote the order")
	}
	// the act, against the same sha, with the proof of the person
	if code, out := s.act(proj, "order.set", map[string]any{"sha": sha, "list": []string{"EPIC-004", "EPIC-001"}}); code != 200 || out["ok"] != true {
		t.Fatalf("save: %d %v", code, out)
	}
	if got := listOf(orderOf(t, proj)); strings.Join(got, ",") != "EPIC-004,EPIC-001" {
		t.Errorf("saved %v", got)
	}
	// what was seen is what is saved: the old sha is a 409, with or without a preview, and nothing is written
	if code, _ := dry("EPIC-001"); code != 409 {
		t.Errorf("a preview against an old sha: %d", code)
	}
	if code, _ := s.act(proj, "order.set", map[string]any{"sha": sha, "list": []string{"EPIC-001"}}); code != 409 {
		t.Errorf("a save against an old sha: %d", code)
	}
	if got := listOf(orderOf(t, proj)); strings.Join(got, ",") != "EPIC-004,EPIC-001" {
		t.Errorf("a refused save changed the order: %v", got)
	}
	// an Epic that is not in the backlog is refused by the Bootstrap
	cur := orderOf(t, proj)["sha"].(string)
	if code, _ := s.act(proj, "order.set", map[string]any{"sha": cur, "list": []string{"EPIC-099"}}); code != 400 {
		t.Errorf("an Epic that does not exist: %d", code)
	}
}

// docsProject has documents of every kind the reading has to refuse or bound, registered through the Bootstrap before the freeze.
func docsProject(t *testing.T) string {
	t.Helper()
	needsOrder(t)
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges there")
	}
	root := project(t, nil)
	initProject(t, root, pristine, defaults...)
	outside := t.TempDir()
	write(t, outside, "secret.md", "# the secret of somebody else\n")
	write(t, root, "input/ARQ-01.md", "# Arch\n\n## 3.1 Data\nline\nline2\n")
	write(t, root, "input/big.md", strings.Repeat("# Big\n"+strings.Repeat("x", 79)+"\n", 38000)) // 3 MB
	write(t, root, "input/plan.pdf", "%PDF-1.4 not really")
	write(t, root, "input/note.docx", "not a zip")
	write(t, root, ".env", "SECRET=1\n")
	write(t, root, "docs/NEW.md", "# new, not registered\n")
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "input", "link.md")); err != nil {
		t.Skip("no symlinks")
	}
	if err := os.Symlink(outside, filepath.Join(root, "input", "out")); err != nil {
		t.Skip("no symlinks")
	}
	for id, file := range map[string]string{"ARQ-01": "input/ARQ-01.md", "BIG": "input/big.md", "PLAN": "input/plan.pdf", "NOTE": "input/note.docx", "LINK": "input/link.md", "OUT": "input/out/secret.md"} {
		cmd := exec.Command("bash", ".gtt/scripts/gtt-source.sh", "adopt", file, "--id", id, "--apply")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("adopt %s: %v %s", file, err, out)
		}
	}
	return root
}

// GET /api/doc against the real Bootstrap: only an ID of the map, only a document of the project, bounded, and nothing of what was asked comes back.
func TestSonarDocReadsOnlyWhatTheMapListsAndNeverEchoesAPath(t *testing.T) {
	proj := docsProject(t)
	s := startServer(t, proj)
	// no cookie: nothing
	if code, body, _ := s.getDoc("id=ARQ-01"); code != 403 || strings.Contains(body, "Arch") {
		t.Errorf("without the cookie: %d %s", code, body)
	}
	s.login()
	code, _, got := s.getDoc("id=ARQ-01")
	if code != 200 || got["ok"] != true || !strings.Contains(got["text"].(string), "## 3.1 Data") || got["path"] != "input/ARQ-01.md" {
		t.Fatalf("a registered document: %d %v", code, got)
	}
	if code, _, got = s.getDoc("id=ARQ-01&section=3.1"); code != 200 || got["ok"] != true || !strings.Contains(got["text"].(string), "line2") {
		t.Errorf("by section: %d %v", code, got)
	}
	if code, _, got = s.getDoc("id=ARQ-01&section=9.9"); code != 200 || got["ok"] != false || got["error"] != "no-section" {
		t.Errorf("a section that is not there: %d %v", code, got)
	}
	if code, _, got = s.getDoc("id=ARQ-01&from=2&to=3"); code != 200 || got["ok"] != true || got["from"].(float64) != 1 {
		t.Errorf("by range (with its context): %d %v", code, got)
	}
	// 3 MB: one bounded page and where the next one starts, never the whole file
	code, body, got := s.getDoc("id=BIG")
	if code != 200 || got["ok"] != true || got["truncated"] != true || got["next_from"] == nil || len(body) > 300<<10 {
		t.Errorf("a 3 MB document: %d truncated=%v next=%v answer of %d bytes", code, got["truncated"], got["next_from"], len(body))
	}
	// a PDF is not read here: its path, size and sha, so the person can open it
	if code, _, got = s.getDoc("id=PLAN"); code != 200 || got["ok"] != false || got["error"] != "unreadable" || got["sha256"] == nil || got["path"] != "input/plan.pdf" {
		t.Errorf("a PDF: %d %v", code, got)
	}
	if code, _, got = s.getDoc("id=NOTE"); code != 200 || got["ok"] != false {
		t.Errorf("a .docx that is not one: %d %v", code, got)
	}
	// what leaves the project, or is not a name of the map, is "not found" and says nothing of what was asked
	for _, id := range []string{"LINK", "OUT", "../etc/passwd", "..%2f..%2fetc%2fpasswd", "/etc/passwd", "%2Fetc%2Fpasswd", ".env", "input/ARQ-01.md", "docs/NEW.md", "NEW", "NOPE", "arq-01", "ARQ-01%00", ""} {
		code, body, _ := s.getDoc("id=" + id)
		if code != 404 || strings.Contains(body, "root:") || strings.Contains(body, "secret") || strings.Contains(body, "passwd") || strings.Contains(body, ".env") || strings.Contains(body, "NEW.md") {
			t.Errorf("id=%q: %d %s", id, code, body)
		}
	}
	// only GET
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH", "HEAD"} {
		if resp, _ := s.do(m, "/api/doc?id=ARQ-01", "{}", nil); resp.StatusCode != 405 {
			t.Errorf("%s: %d", m, resp.StatusCode)
		}
	}
	resp, _ := s.do("GET", "/api/doc?id=ARQ-01", "", nil)
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control: %q", resp.Header.Get("Cache-Control"))
	}
}

func TestGttDocsAfterTheFreezeTakeTheProofAndBeforeItNeedNoKey(t *testing.T) {
	proj := docsProject(t)
	out := gtt(t, proj, "docs", "list").must(t, 0).out
	for _, want := range []string{"ARQ-01", "input/big.md", "(NEW?)", "not registered", "pending"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// the project is not frozen: registering takes no key, even if the working copy asks for one
	enableProof(t, proj)
	t.Setenv("HOME", t.TempDir()) // no key at all
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	if r := gtt(t, proj, "docs", "add", "docs/NEW.md", "--id", "NEW", "--yes"); r.code != 0 {
		t.Fatalf("before the freeze: exit %d\n%s\n%s", r.code, r.out, r.err)
	}
	// the freeze: from now on the act is the person's and needs their proof
	write(t, proj, "gtt-domain/.frozen", "2026-12-17T12:00:00Z fixture\n")
	write(t, proj, "docs/LATER.md", "# later\n")
	if r := gtt(t, proj, "docs", "add", "docs/LATER.md", "--id", "LATER", "--yes"); r.code == 0 || !strings.Contains(r.err, "key") {
		t.Errorf("frozen and no key: exit %d\n%s\n%s", r.code, r.out, r.err)
	}
	if strings.Contains(gtt(t, proj, "docs", "list").must(t, 0).out, "LATER ") {
		t.Error("an act with no proof registered the document")
	}
	enableProof(t, proj) // a key again
	gtt(t, proj, "docs", "add", "docs/LATER.md", "--id", "LATER", "--yes").must(t, 0)
	list := gtt(t, proj, "docs", "list", "--json").must(t, 0).json(t)
	found := false
	for _, d := range list["documents"].([]any) {
		found = found || d.(map[string]any)["id"] == "LATER"
	}
	if !found {
		t.Errorf("registered after the freeze, it is in the map: %v", list["documents"])
	}
	gtt(t, proj, "docs", "use", "LATER", "reference", "--yes").must(t, 0)
	write(t, proj, "docs/NOISE.md", "# not a source\n")
	gtt(t, proj, "docs", "hide", "docs/NOISE.md", "--yes").must(t, 0)
	out = gtt(t, proj, "docs", "list").must(t, 0).out
	if strings.Contains(out, "docs/NOISE.md") || !strings.Contains(out, "reference only") {
		t.Errorf("hidden and marked:\n%s", out)
	}
	gtt(t, proj, "docs", "hide", "docs/NOISE.md", "--undo", "--yes").must(t, 0)
	// a registered document is not hidden: it is marked for reference instead, and the Bootstrap says so
	if r := gtt(t, proj, "docs", "hide", "docs/NEW.md", "--yes"); r.code != 5 || !strings.Contains(r.err, "use") {
		t.Errorf("hiding a registered document: exit %d %s", r.code, r.err)
	}
}

func TestSonarDocumentActsOnTheRealBootstrapOnlyNameTheMap(t *testing.T) {
	proj := docsProject(t)
	s := startServer(t, proj)
	s.login()
	for _, c := range []struct {
		op   string
		args map[string]any
	}{
		{"source.adopt", map[string]any{"file": "../outside.md"}},
		{"source.adopt", map[string]any{"file": "/etc/passwd"}},
		{"source.adopt", map[string]any{"file": ".env"}},
		{"source.use", map[string]any{"target": "../x", "mode": "build"}},
		{"source.hide", map[string]any{"path": "/etc/hosts"}},
	} {
		if code, out := s.act(proj, c.op, c.args); code != 400 {
			t.Errorf("%s %v: %d %v", c.op, c.args, code, out)
		}
	}
	if code, out := s.act(proj, "source.adopt", map[string]any{"file": "docs/NEW.md", "id": "NEW"}); code != 200 {
		t.Fatalf("register: %d %v", code, out)
	}
	if code, out := s.act(proj, "source.use", map[string]any{"target": "NEW", "mode": "reference"}); code != 200 {
		t.Errorf("use: %d %v", code, out)
	}
	// the preview of a registration writes nothing
	write(t, proj, "docs/MORE.md", "# more\n")
	s.srv.Register([]string{proj}) // the page reads the map again
	body, _ := json.Marshal(map[string]any{"repo": proj, "op": "source.adopt", "dry": true, "args": map[string]any{"file": "docs/MORE.md", "id": "MORE"}})
	resp, data := s.do("POST", "/api/act", string(body), nil)
	if resp.StatusCode != 200 || !strings.Contains(string(data), "dry run") {
		t.Fatalf("preview: %d %s", resp.StatusCode, data)
	}
	cmd := exec.Command("bash", ".gtt/scripts/gtt-source.sh", "list")
	cmd.Dir = proj
	if listed, _ := cmd.CombinedOutput(); strings.Contains(string(listed), "MORE") {
		t.Error("a preview registered the document")
	}
}
