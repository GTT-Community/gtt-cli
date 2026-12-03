package integration

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/execution"
)

// The agent in Sonar through the real server, the real adapter and the real Bootstrap, with a script standing for the agent's command:
// what it is given, what it is not given, and what it leaves behind.

func TestSonarRunsTheAgentWithTheRealAdapter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for the agent's command is a shell script")
	}
	proj := demoProject(t)
	if err := copyTree(filepath.Join(pristine, ".claude"), filepath.Join(proj, ".claude")); err != nil { // the hooks of an installed project
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record")
	cmd := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
{ echo "ARGS $*"; echo "STDIN $(cat)"; env; } > '` + record + `'
printf '%s\n' '{"type":"system","subtype":"hook_response","hook_event":"SessionStart"}'
printf '%s\n' '{"type":"system","subtype":"init","session_id":"2e24f043-8802-4c13-9a15-3d2a5164a8e2"}'
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Listo."}]}}'
printf '%s\n' '{"type":"result","subtype":"success","session_id":"2e24f043-8802-4c13-9a15-3d2a5164a8e2"}'
`
	if err := os.WriteFile(cmd, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GTT_HUMAN_ACT", "freeze") // a variable of GTT in the server's own environment: the agent must not get it
	t.Setenv("GTT_HUMAN_PASS", "a secret of the person")
	s := startServer(t, proj)
	s.srv.App.Agent = execution.Claude{Path: cmd}
	s.login()

	resp, body := s.do("GET", "/api/agent/state?repo="+proj, "", nil)
	var st map[string]any
	_ = json.Unmarshal(body, &st)
	if resp.StatusCode != 200 || st["available"] != true {
		t.Fatalf("state: %d %s", resp.StatusCode, body)
	}
	resp, body = s.do("POST", "/api/agent/send", `{"repo":`+jsonString(proj)+`,"text":"define STORY-003","machine":false}`, nil)
	var kinds []string
	sc := bufio.NewScanner(strings.NewReader(string(body)))
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			kinds = append(kinds, m["kind"].(string))
		}
	}
	if resp.StatusCode != 200 || strings.Join(kinds, " ") != "start message end" {
		t.Fatalf("send: %d %v %s", resp.StatusCode, kinds, body)
	}
	data, _ := os.ReadFile(record)
	said := string(data)
	for _, never := range []string{"\nGTT_HUMAN_ACT=", "\nGTT_HUMAN_PASS=", "\nGTT_HOME=", s.cookie, "a secret of the person"} {
		if strings.Contains(said, never) {
			t.Errorf("the agent was given %q", strings.TrimSpace(never))
		}
	}
	args := strings.SplitN(said, "\n", 2)[0]
	for _, want := range []string{"-p", "--permission-prompt-tool mcp__gtt__gtt_permission", "--allowedTools mcp__gtt__*", "--mcp-config "} {
		if !strings.Contains(args, want) {
			t.Errorf("the agent's command lacks %q: %s", want, args)
		}
	}
	if !strings.Contains(said, "STDIN define STORY-003") {
		t.Error("the message of the person, as typed")
	}
	index, _ := os.ReadFile(filepath.Join(proj, ".gtt", "local", "sonar-conversations.json"))
	if !strings.Contains(string(index), "2e24f043-8802-4c13-9a15-3d2a5164a8e2") || strings.Contains(string(index), "Listo") {
		t.Errorf("the index of conversations: %s", index)
	}

	// a project whose hooks would not run: the agent is not started
	if err := os.WriteFile(filepath.Join(proj, ".claude", "settings.json"), []byte("{ broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(record)
	resp, body = s.do("POST", "/api/agent/send", `{"repo":`+jsonString(proj)+`,"text":"again"}`, nil)
	if resp.StatusCode != 409 || !strings.Contains(string(body), "no hooks") {
		t.Errorf("hooks that would not run: %d %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(record); err == nil {
		t.Error("the agent was started although its hooks would not run")
	}
	if _, body := s.do("GET", "/api/agent/state?repo="+proj, "", nil); !strings.Contains(string(body), `"available":false`) {
		t.Errorf("and the page is told: %s", body)
	}
}

func jsonString(s string) string { raw, _ := json.Marshal(s); return string(raw) }
