package execution

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

const goodSettings = `{"hooks":{"SessionStart":[{}],"UserPromptSubmit":[{}],"PreToolUse":[{}],"PostToolUse":[{}]}}`

const sid = "a8a3473f-a6f9-46fd-aea8-625adc35b580"

func project(t *testing.T, settings string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeClaude is a script that stands for claude: it records what it was given, then runs body.
func fakeClaude(t *testing.T, body string) (path, record string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for claude is a shell script")
	}
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	path = filepath.Join(dir, "claude")
	script := "#!/bin/sh\n{ echo \"ARGS $*\"; echo \"STDIN $(cat)\"; env; } > '" + record + "'\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, record
}

func say(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("printf '%s\\n' '" + l + "'\n")
	}
	return b.String()
}

const (
	hookLine = `{"type":"system","subtype":"hook_response","hook_event":"SessionStart"}`
	initLine = `{"type":"system","subtype":"init","session_id":"` + sid + `"}`
	endLine  = `{"type":"result","subtype":"success","session_id":"` + sid + `","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"rm  -rf\n x"}}]}`
)

func run(t *testing.T, ctx context.Context, k Claude, turn ports.AgentTurn, on func(ports.AgentEvent)) ([]ports.AgentEvent, string, error) {
	t.Helper()
	var got []ports.AgentEvent
	session, err := k.Run(ctx, turn, func(e ports.AgentEvent) {
		got = append(got, e)
		if on != nil {
			on(e)
		}
	})
	return got, session, err
}

func kinds(events []ports.AgentEvent) string {
	var out []string
	for _, e := range events {
		out = append(out, string(e.Kind))
	}
	return strings.Join(out, " ")
}

func TestClaudeTurnBecomesNeutralEvents(t *testing.T) {
	assistant := `{"type":"assistant","message":{"content":[{"type":"text","text":"hola"},{"type":"tool_use","name":"Edit","input":{"file_path":"/p/a.go"}}]}}`
	sub := `{"type":"assistant","parent_tool_use_id":"x","message":{"content":[{"type":"text","text":"from a subagent"}]}}`
	big := `{"type":"user","message":{"content":"` + strings.Repeat("x", 100_000) + `"}}`
	path, record := fakeClaude(t, say(hookLine, initLine, "not json", big, assistant, sub, endLine))
	t.Setenv("GTT_HUMAN_ACT", "approve")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "parent")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "0")
	turn := ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "--define STORY-021", Resume: sid}
	got, session, err := run(t, context.Background(), Claude{Path: path}, turn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "start message tool file permission end"; kinds(got) != want {
		t.Fatalf("events %q, want %q", kinds(got), want)
	}
	if session != sid || got[3].Path != "/p/a.go" || got[4].Text != "rm -rf x" {
		t.Errorf("session %q, file %q, denied %q", session, got[3].Path, got[4].Text)
	}
	data, _ := os.ReadFile(record)
	said := string(data)
	args := strings.SplitN(said, "\n", 2)[0]
	for _, want := range []string{"-p", "stream-json", "--resume " + sid, "--permission-mode manual", "--permission-prompts none"} {
		if !strings.Contains(args, want) {
			t.Errorf("arguments lack %q: %s", want, args)
		}
	}
	for _, never := range []string{"define", "--bare", "dangerously", "bypassPermissions"} {
		if strings.Contains(args, never) {
			t.Errorf("arguments carry %q: %s", never, args)
		}
	}
	if !strings.Contains(said, "STDIN --define STORY-021") {
		t.Error("the message must travel on stdin, whole")
	}
	for _, never := range []string{"\nGTT_HUMAN_ACT=", "\nCLAUDECODE=", "\nCLAUDE_CODE_SESSION_ID="} {
		if strings.Contains(said, never) {
			t.Errorf("the agent inherited %s", strings.TrimSpace(never))
		}
	}
	if !strings.Contains(said, "\nCLAUDE_CODE_USE_BEDROCK=0") {
		t.Error("what configures the person's account must stay")
	}
}

func TestClaudeNoticeAndMachineTextNeverPassForTheirWords(t *testing.T) {
	path, record := fakeClaude(t, say(hookLine, initLine, endLine))
	turn := ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "ask the person about STORY-004", Machine: true, Notice: "the person   answered ASK-12\nwith option 1"}
	if _, _, err := run(t, context.Background(), Claude{Path: path}, turn, nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(record)
	said := string(data)
	args := strings.SplitN(said, "\n", 2)[0]
	if !strings.Contains(args, "--system-prompt-snapshot off") || !strings.Contains(args, "--append-system-prompt SONAR NOTICE: the person answered ASK-12 with option 1") {
		t.Errorf("the notice must go in the system prompt, renewed each turn, on one line: %s", args)
	}
	if !strings.Contains(said, "STDIN <agent-message source=\"sonar\">") || strings.Contains(said, "STDIN ask the person") {
		t.Errorf("a text Sonar wrote travels marked as a message of the tools, never as the person's: %s", said[:300])
	}
	if strings.Contains(strings.SplitN(said, "STDIN", 2)[1], "ASK-12") {
		t.Error("the notice is in the message")
	}
	plain := ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "what I typed"}
	if _, _, err := run(t, context.Background(), Claude{Path: path}, plain, nil); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(record)
	if !strings.Contains(string(data), "STDIN what I typed") || strings.Contains(string(data), "append-system-prompt") || strings.Contains(string(data), "agent-message") {
		t.Errorf("what the person typed travels as it is, with no notice: %s", data)
	}
}

func TestClaudeIsNotStartedWhenItsHooksWouldNotRun(t *testing.T) {
	for name, settings := range map[string]string{
		"broken":   `{ broken`,
		"no hooks": `{"permissions":{}}`,
		"one gone": `{"hooks":{"SessionStart":[{}],"UserPromptSubmit":[{}],"PreToolUse":[],"PostToolUse":[{}]}}`,
		"disabled": strings.Replace(goodSettings, `{"hooks"`, `{"disableAllHooks":true,"hooks"`, 1),
	} {
		path, record := fakeClaude(t, say(hookLine, initLine, endLine))
		_, _, err := run(t, context.Background(), Claude{Path: path}, ports.AgentTurn{Dir: project(t, settings), Prompt: "x"}, nil)
		if err == nil {
			t.Errorf("%s: the turn was not refused", name)
		}
		if _, statErr := os.Stat(record); statErr == nil {
			t.Errorf("%s: the agent was started", name)
		}
	}
}

func TestClaudeIsStoppedWhenTheSessionOpensWithoutHooks(t *testing.T) {
	after := filepath.Join(t.TempDir(), "after")
	path, _ := fakeClaude(t, say(initLine)+"sleep 5\ntouch '"+after+"'\n"+say(endLine))
	start := time.Now()
	got, _, err := run(t, context.Background(), Claude{Path: path}, ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "x"}, nil)
	if err == nil || kinds(got) != "error" {
		t.Fatalf("err %v, events %q", err, kinds(got))
	}
	if _, statErr := os.Stat(after); statErr == nil || time.Since(start) > 4*time.Second {
		t.Error("the agent kept running")
	}
}

func TestClaudeStopEndsTheTurnAndKeepsTheSession(t *testing.T) {
	// One stand-in ends when asked; the other ignores the request, with a child holding the pipe: both must stop.
	for name, body := range map[string]string{
		"ends when asked": say(hookLine, initLine) + "exec sleep 30",
		"ignores it":      say(hookLine, initLine) + "trap '' INT\nsleep 30 &\nwait",
	} {
		path, _ := fakeClaude(t, body)
		ctx, cancel := context.WithCancel(context.Background())
		start := time.Now()
		got, session, err := run(t, ctx, Claude{Path: path, Grace: 500 * time.Millisecond}, ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "x"},
			func(e ports.AgentEvent) {
				if e.Kind == ports.AgentStarted {
					cancel()
				}
			})
		cancel()
		if err != nil || session != sid || kinds(got) != "start end" || !got[len(got)-1].Stopped {
			t.Errorf("%s: err %v, session %q, events %q", name, err, session, kinds(got))
		}
		if time.Since(start) > 10*time.Second {
			t.Errorf("%s: it took %s to stop", name, time.Since(start))
		}
	}
}

func TestClaudeFailureSaysWhy(t *testing.T) {
	path, _ := fakeClaude(t, "echo 'not logged in' >&2\nexit 1")
	got, _, err := run(t, context.Background(), Claude{Path: path}, ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "x"}, nil)
	if err == nil || !strings.Contains(err.Error(), "not logged in") || kinds(got) != "error" {
		t.Fatalf("err %v, events %q", err, kinds(got))
	}
}

func TestClaudeReadyAndAllow(t *testing.T) {
	path, record := fakeClaude(t, say(hookLine, initLine, endLine))
	if err := (Claude{Path: path}).Ready(project(t, goodSettings)); err != nil {
		t.Errorf("a project with its hooks is ready: %v", err)
	}
	if err := (Claude{Path: path}).Ready(project(t, `{ broken`)); err == nil {
		t.Error("a project whose hooks would not run is not ready, and that is said before anyone writes")
	}
	turn := ports.AgentTurn{Dir: project(t, goodSettings), Prompt: "x", Allow: []string{"mcp__gtt__*"}}
	if _, _, err := run(t, context.Background(), Claude{Path: path}, turn, nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(record)
	if !strings.Contains(strings.SplitN(string(data), "\n", 2)[0], "--allowedTools mcp__gtt__*") {
		t.Errorf("allowed tools: %s", data)
	}
	if _, err := claudeArgs(ports.AgentTurn{Allow: []string{"Bash --dangerously-skip-permissions"}}); err == nil {
		t.Error("a tool name that could become a flag was accepted")
	}
}

func TestClaudeRefusesArgumentsThatCouldBecomeFlags(t *testing.T) {
	for _, turn := range []ports.AgentTurn{
		{Resume: "--dangerously-skip-permissions"},
		{PermissionTool: "--bare"},
		{MCPConfig: "--bare"},
	} {
		if _, err := claudeArgs(turn); err == nil {
			t.Errorf("accepted %+v", turn)
		}
	}
}

// With GTT_LIVE_CLAUDE=<a governed project> the adapter runs the real claude there (it uses the account's quota).
func TestClaudeLive(t *testing.T) {
	dir := os.Getenv("GTT_LIVE_CLAUDE")
	if dir == "" {
		t.Skip("set GTT_LIVE_CLAUDE to run against the real claude")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	got, session, err := run(t, ctx, Claude{}, ports.AgentTurn{Dir: dir, Prompt: "Answer with the single word READY. Use no tool."}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first: %s %+v", kinds(got), got)
	again, second, err := run(t, ctx, Claude{}, ports.AgentTurn{Dir: dir, Prompt: "Repeat your last word. Use no tool.", Resume: session}, nil)
	if err != nil || second != session {
		t.Fatalf("resume: %v, session %q then %q", err, session, second)
	}
	t.Logf("resumed: %s %+v", kinds(again), again)
}
