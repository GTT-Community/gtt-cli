package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The person's real road, which no other test walks: the built gtt, in a terminal, running a RUN whose steps are
// `gtt` itself asking again - gtt, the Bootstrap, the run script and a nested gtt, each handing the keyboard on.
// And the same commands with no keyboard at all, which must say so and write nothing.

// pseudoTerminal runs a command in a real pseudo-terminal and answers each question when it appears, as a person
// would. It reports the exit code and, for each question, what was on the screen since the answer before it.
const pseudoTerminal = `
import json, os, pty, re, select, sys, time
answers = sys.argv[1].split(",")
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[2], sys.argv[2:])
whole, since, asked, start = b"", b"", [], time.time()
while True:
    if time.time() - start > 150:
        os.kill(pid, 9); whole += b"\n[TIMEOUT]"; break
    ready, _, _ = select.select([fd], [], [], 1.0)
    if not ready:
        continue
    try:
        chunk = os.read(fd, 4096)
    except OSError:
        break
    if not chunk:
        break
    whole += chunk; since += chunk
    if re.search(rb"\[y/N\] ?$", since):
        asked.append(since.decode("utf-8", "replace"))
        reply = answers[min(len(asked), len(answers)) - 1]
        os.write(fd, reply.encode() + b"\n"); since = b""
_, status = os.waitpid(pid, 0)
print(json.dumps({"exit": os.waitstatus_to_exitcode(status), "asked": asked, "screen": whole.decode("utf-8", "replace")}))
`

type session struct {
	Exit   int      `json:"exit"`
	Asked  []string `json:"asked"`
	Screen string   `json:"screen"`
}

type terminalProject struct {
	t    *testing.T
	root string
	bin  string
}

func newTerminalProject(t *testing.T) terminalProject {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a pseudo-terminal is opened here with Python's pty module, which Windows does not have")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not available")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "gtt")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/gtt")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the gtt under test could not be built: %v\n%s", err, out)
	}
	root := project(t, nil)
	initProject(t, root, pristine, defaults...)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")) // the run script calls `gtt`
	return terminalProject{t: t, root: root, bin: bin}
}

func (p terminalProject) staged(name string) {
	p.t.Helper()
	write(p.t, p.root, "staged-"+name+".md", "# Note "+name+"\n\n> **Canonical reference:** https://github.com/GTT-Community/gtt-method/blob/main/GTT-CANONICAL-v3.0.md\n\nText of "+name+".\n")
	stage(p.t, p.root, name, "staged-"+name+".md=docs/"+name+".md")
	if err := os.Remove(filepath.Join(p.root, "staged-"+name+".md")); err != nil {
		p.t.Fatal(err)
	}
}

func (p terminalProject) script(args ...string) string {
	p.t.Helper()
	cmd := exec.Command("bash", args...)
	cmd.Dir = p.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		p.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return string(out)
}

// run writes and seals a RUN whose steps promote the given sets, and returns its number.
func (p terminalProject) run(slug string, sets ...string) string {
	p.t.Helper()
	out := p.script(".gtt/scripts/gtt-run.sh", "new", slug, "--apply")
	found := regexp.MustCompile(`gtt-domain/run/(RUN-(\d+)-[a-z0-9-]+\.md)`).FindStringSubmatch(out)
	if found == nil {
		p.t.Fatalf("no plan was created: %s", out)
	}
	rel := "gtt-domain/run/" + found[1]
	var steps strings.Builder
	for i, set := range sets {
		steps.WriteString("step: Promote " + set + " (" + string(rune('A'+i)) + ") | gtt promote " + set + "\n")
	}
	plan := read(p.t, p.root, rel)
	for field, value := range map[string]string{"What it does": "Promote the test sets", "Why": "STORY-001 test", "Changes": "data"} {
		plan = regexp.MustCompile(`(?m)^- \*\*`+field+`:\*\*.*$`).ReplaceAllString(plan, "- **"+field+":** "+value)
	}
	plan = regexp.MustCompile("(?s)```gtt-run\n.*?```").ReplaceAllString(plan, "```gtt-run\n"+steps.String()+"```")
	write(p.t, p.root, rel, plan)
	number := strings.TrimLeft(found[2], "0")
	p.script(".gtt/scripts/gtt-run.sh", "generate", "RUN-"+found[2], "--apply")
	return number
}

// terminal runs gtt as a person at a keyboard; each answer goes to the next question.
func (p terminalProject) terminal(answers string, args ...string) session {
	p.t.Helper()
	cmd := exec.Command("python3", append([]string{"-c", pseudoTerminal, answers, p.bin, "-C", p.root}, args...)...)
	cmd.Dir = p.root
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		p.t.Fatalf("the pseudo-terminal failed: %v %s", err, errb.String())
	}
	var s session
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		p.t.Fatalf("unreadable session: %v %s", err, out.String())
	}
	return s
}

// noKeyboard runs gtt with its input on the null device, as a script, a hook or an agent does.
func (p terminalProject) noKeyboard(args ...string) (int, string) {
	p.t.Helper()
	cmd := exec.Command(p.bin, append([]string{"-C", p.root}, args...)...)
	cmd.Dir = p.root
	cmd.Stdin = nil // the null device
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode(), string(out)
	}
	if err != nil {
		p.t.Fatal(err)
	}
	return 0, string(out)
}

func (p terminalProject) has(rel string) bool { return exists(p.root, rel) }

func (p terminalProject) pending(number string) bool {
	found, _ := filepath.Glob(filepath.Join(p.root, "gtt-domain", "run", "RUN-*"+number+"-*.md"))
	return len(found) > 0
}

func TestARunWithTwoConfirmingStepsCanBeAnsweredAtTheKeyboard(t *testing.T) {
	p := newTerminalProject(t)
	p.staged("one")
	p.staged("two")
	n := p.run("two-acts", "one", "two")
	s := p.terminal("y", "run", n)
	if s.Exit != 0 || len(s.Asked) != 3 {
		t.Fatalf("the run and each of its two acts are asked, and it ends well: exit %d, %d question(s)\n%s", s.Exit, len(s.Asked), s.Screen)
	}
	if !p.has("docs/one.md") || !p.has("docs/two.md") {
		t.Errorf("both sets are applied:\n%s", s.Screen)
	}
	for i, text := range []string{"+Text of one.", "+Text of two."} {
		if !strings.Contains(s.Asked[i+1], text) {
			t.Errorf("what act %d changes is on the screen before its question:\n%s", i+1, s.Asked[i+1])
		}
	}
	if strings.Contains(s.Screen, "Cancel") {
		t.Errorf("nothing was cancelled:\n%s", s.Screen)
	}
	if p.pending(n) {
		t.Error("a finished run is archived")
	}
}

func TestSayingNoStopsTheRunThereAndRunningItAgainSkipsWhatIsDone(t *testing.T) {
	p := newTerminalProject(t)
	p.staged("one")
	p.staged("two")
	n := p.run("two-acts", "one", "two")
	s := p.terminal("y,y,n", "run", n)
	if s.Exit == 0 || !p.has("docs/one.md") || p.has("docs/two.md") || !p.pending(n) {
		t.Fatalf("no to the second act: the first stays applied, the second is not, the run stays pending: exit %d\n%s", s.Exit, s.Screen)
	}
	s = p.terminal("y", "run", n)
	if s.Exit != 0 || len(s.Asked) != 2 || !p.has("docs/two.md") || p.pending(n) {
		t.Fatalf("again: the run and only the act not yet done are asked: exit %d, %d question(s)\n%s", s.Exit, len(s.Asked), s.Screen)
	}
	if !strings.Contains(s.Screen, "already") {
		t.Errorf("and it says what was already done:\n%s", s.Screen)
	}
}

func TestARunWhoseActsWereDoneByHandEndsWithoutRepeatingThem(t *testing.T) {
	p := newTerminalProject(t)
	p.staged("one")
	p.staged("two")
	n := p.run("by-hand", "one", "two")
	for _, set := range []string{"one", "two"} {
		if s := p.terminal("y", "promote", set); s.Exit != 0 || len(s.Asked) != 1 {
			t.Fatalf("promote %s by hand: exit %d\n%s", set, s.Exit, s.Screen)
		}
	}
	before := read(t, p.root, "docs/one.md")
	s := p.terminal("y", "run", n)
	if s.Exit != 0 || len(s.Asked) != 1 || p.pending(n) || read(t, p.root, "docs/one.md") != before {
		t.Fatalf("only the run itself is asked, nothing is written again and it is archived: exit %d, %d question(s)\n%s", s.Exit, len(s.Asked), s.Screen)
	}
	s = p.terminal("y", "promote", "one")
	if s.Exit != 0 || len(s.Asked) != 0 || !strings.Contains(s.Screen, "already") {
		t.Errorf("an act already done asks nothing and says so: exit %d, %d question(s)\n%s", s.Exit, len(s.Asked), s.Screen)
	}
	if code, out := p.noKeyboard("promote", "never-staged"); code == 0 {
		t.Errorf("a set that never existed is still refused: %s", out)
	}
}

func TestWithNoKeyboardAHumanActSaysSoAndWritesNothing(t *testing.T) {
	p := newTerminalProject(t)
	p.staged("one")
	n := p.run("no-keyboard", "one")
	for _, args := range [][]string{{"run", n}, {"promote", "one"}} {
		code, out := p.noKeyboard(args...)
		if code != 3 || strings.Contains(out, "Cancel") || !strings.Contains(strings.ToLower(out), "terminal") {
			t.Errorf("gtt %v with no keyboard: want exit 3 saying it needs a terminal, got %d:\n%s", args, code, out)
		}
		if p.has("docs/one.md") || !p.has("gtt-domain/proposals/staged/one/promote.json") || !p.pending(n) {
			t.Fatalf("gtt %v with no keyboard wrote something", args)
		}
	}
}

// `gtt init --yes` from a script or an agent took the null device for a person, asked, and cancelled.
func TestInitWithYesAndNoKeyboardDoesNotStopToAsk(t *testing.T) {
	p := newTerminalProject(t)
	root := project(t, nil)
	cmd := exec.Command(p.bin, "-C", root, "init", "--bootstrap", pristine, "--yes", "--ade", "claude", "--language", "en", "--method", "medium", "--no-sources", "--no-questionnaire")
	cmd.Dir = root
	cmd.Stdin = nil
	if out, err := cmd.CombinedOutput(); err != nil || !exists(root, "gtt-domain/backlog.md") {
		t.Fatalf("gtt init --yes with no keyboard: %v\n%s", err, out)
	}
}

// frozenWithAnEpicToApprove is the Bootstrap's own fixture of a frozen project whose EPIC-001 is complete and
// waiting for approval.
func frozenWithAnEpicToApprove(t *testing.T) terminalProject {
	t.Helper()
	p := newTerminalProject(t)
	fixture := filepath.Join(pristine, ".gtt", "tests", "human-acts.py")
	if _, err := os.Stat(fixture); err != nil {
		t.Skip("this Bootstrap has no design fixture")
	}
	code := `
import importlib.util, sys
spec = importlib.util.spec_from_file_location("h", sys.argv[1]); h = importlib.util.module_from_spec(spec); spec.loader.exec_module(h)
path, rc, out = h.design_project(sys.argv[2], sys.argv[3], "frozen")
print(path); sys.exit(0 if rc == 0 else 1)
`
	cmd := exec.Command("python3", "-c", code, fixture, pristine, t.TempDir())
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the frozen project could not be built: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	p.root = lines[len(lines)-1]
	return p
}

func (p terminalProject) approved(epic string) bool {
	backlog := read(p.t, p.root, "gtt-domain/backlog.md")
	at := strings.Index(backlog, "### "+epic)
	if at < 0 {
		p.t.Fatalf("%s is not in the backlog", epic)
	}
	block := backlog[at+4:]
	if end := strings.Index(block, "\n### "); end >= 0 {
		block = block[:end]
	}
	return regexp.MustCompile(`(?m)^\*\*Approved:\*\*\s*\S+.*\d{4}-\d{2}-\d{2}`).MatchString(block)
}

// The route the method itself mandates for a new Epic of a frozen project: one run that promotes and approves.
func TestAFrozenProjectPromotesAndApprovesInOneRunAtTheKeyboard(t *testing.T) {
	p := frozenWithAnEpicToApprove(t)
	p.staged("one")
	n := p.run("promote-and-approve", "one")
	plan, _ := filepath.Glob(filepath.Join(p.root, "gtt-domain", "run", "RUN-*"+n+"-promote-and-approve.md"))
	if len(plan) != 1 {
		t.Fatalf("one plan: %v", plan)
	}
	rel := "gtt-domain/run/" + filepath.Base(plan[0])
	write(t, p.root, rel, strings.Replace(read(t, p.root, rel), "gtt promote one\n", "gtt promote one\nstep: Approve the Epic | gtt approve EPIC-001\n", 1))
	p.script(".gtt/scripts/gtt-run.sh", "generate", "RUN-"+strings.TrimSuffix(filepath.Base(plan[0])[4:], "-promote-and-approve.md"), "--apply")

	if code, out := p.noKeyboard("approve", "EPIC-001"); code != 3 || p.approved("EPIC-001") || strings.Contains(out, "Cancel") {
		t.Fatalf("gtt approve with no keyboard: want exit 3 and nothing written, got %d:\n%s", code, out)
	}
	s := p.terminal("y", "run", n)
	if s.Exit != 0 || len(s.Asked) != 3 || !p.has("docs/one.md") || !p.approved("EPIC-001") || p.pending(n) {
		t.Fatalf("the run, the promotion and the approval are asked and all are done: exit %d, %d question(s), approved %v\n%s", s.Exit, len(s.Asked), p.approved("EPIC-001"), s.Screen)
	}
	s = p.terminal("y", "approve", "EPIC-001")
	if s.Exit != 0 || len(s.Asked) != 0 || !strings.Contains(s.Screen, "already approved") {
		t.Errorf("approving twice asks nothing and says so: exit %d, %d question(s)\n%s", s.Exit, len(s.Asked), s.Screen)
	}
}
