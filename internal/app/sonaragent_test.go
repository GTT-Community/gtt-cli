package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The agent in Sonar, on the server side (ADR-008): who can start it, what it is given, what it is not, how it is stopped and how its
// permissions reach the person.

const uuidA = "99999999-8888-7777-6666-555555555555"

type fakeAgent struct {
	mu     sync.Mutex
	ready  error
	turns  []ports.AgentTurn
	script func(ctx context.Context, turn ports.AgentTurn, emit func(ports.AgentEvent)) (string, error)
}

func (f *fakeAgent) Ready(string) error { return f.ready }
func (f *fakeAgent) Run(ctx context.Context, turn ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
	f.mu.Lock()
	f.turns = append(f.turns, turn)
	f.mu.Unlock()
	return f.script(ctx, turn, emit)
}

func agentFixture(t *testing.T) (*served, *fakeAgent) {
	t.Helper()
	s := serveFixture(t, true)
	f := &fakeAgent{script: func(_ context.Context, _ ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
		emit(ports.AgentEvent{Kind: ports.AgentStarted, Session: uuidA})
		emit(ports.AgentEvent{Kind: ports.AgentMessage, Text: "Definí STORY-021."})
		emit(ports.AgentEvent{Kind: ports.AgentTool, Tool: "gtt_story_set", Text: "STORY-021"})
		emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: uuidA})
		return uuidA, nil
	}}
	s.srv.App.Agent = f
	s.login()
	return s, f
}

// stream sends a message as the page does and returns its lines as they arrive.
func (s *served) stream(ctx context.Context, body string) (*http.Response, *bufio.Scanner) {
	s.t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "POST", s.ts.URL+"/api/agent/send", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GTT-Sonar", "1")
	req.Header.Set("Origin", s.ts.URL)
	req.Header.Set("Cookie", sonarCookie+"="+s.cookie)
	resp, err := noRedirect.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { resp.Body.Close() })
	return resp, bufio.NewScanner(resp.Body)
}

func events(sc *bufio.Scanner) []map[string]any {
	var out []map[string]any
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func (s *served) journal(lines ...string) {
	s.t.Helper()
	dir := filepath.Join(s.root, ".gtt", "local")
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "activity.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func TestAgentIsOnlyForThePersonWithTheirPageAndAnAgent(t *testing.T) {
	s := serveFixture(t, true)
	s.login()
	if resp, _ := s.do("GET", "/api/agent/state?repo="+s.root, "", nil); resp.StatusCode != 404 {
		t.Errorf("a gtt that runs no agent says so: %d", resp.StatusCode)
	}
	s.srv.App.Agent = &fakeAgent{}
	s.cookie = ""
	for _, c := range []struct{ method, path, body string }{{"GET", "/api/agent/state?repo=" + s.root, ""}, {"POST", "/api/agent/send", `{"repo":"x","text":"hi"}`},
		{"POST", "/api/agent/stop", `{}`}, {"POST", "/api/agent/permission", `{}`}} {
		if resp, _ := s.do(c.method, c.path, c.body, nil); resp.StatusCode != 403 {
			t.Errorf("%s %s without the cookie of the person: %d", c.method, c.path, resp.StatusCode)
		}
	}
}

func TestAgentSendStreamsWhatItDoesAndGivesItWhatItNeeds(t *testing.T) {
	s, f := agentFixture(t)
	s.journal(`{"t":"2026-11-18T09:59:00Z","actor":"human","op":"pending.answer","ref":"ASK-012","via":"sonar"}`,
		`{"t":"2026-11-18T09:30:00Z","actor":"agent","op":"story.set","ref":"STORY-003","via":"mcp"}`)
	var config string
	f.script = func(_ context.Context, turn ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
		raw, _ := os.ReadFile(turn.MCPConfig)
		config = string(raw)
		emit(ports.AgentEvent{Kind: ports.AgentStarted, Session: uuidA})
		emit(ports.AgentEvent{Kind: ports.AgentMessage, Text: "Definí STORY-021."})
		emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: uuidA})
		return uuidA, nil
	}
	_, out := s.do("GET", "/api/agent/state?repo="+s.root, "", nil)
	var st map[string]any
	_ = json.Unmarshal([]byte(out), &st)
	if st["available"] != true || st["busy"] != false || len(st["acts"].([]any)) != 1 || !strings.Contains(out, "you answered ASK-012") {
		t.Errorf("state: %s", out)
	}
	if st["other"] != "" {
		t.Errorf("an action of the agent from the past is not another session now: %v", st["other"])
	}
	resp, sc := s.stream(context.Background(), `{"repo":`+js(s.root)+`,"text":"define STORY-021","session":"","machine":false}`)
	got := events(sc)
	if resp.StatusCode != 200 || len(got) != 3 || got[0]["kind"] != "start" || got[1]["text"] != "Definí STORY-021." || got[2]["kind"] != "end" {
		t.Fatalf("stream: %d %v", resp.StatusCode, got)
	}
	turn := f.turns[0]
	if turn.Dir != s.root || turn.Prompt != "define STORY-021" || turn.Resume != "" || turn.Machine || turn.PermissionTool != "mcp__gtt__gtt_permission" ||
		len(turn.Allow) != 1 || turn.Allow[0] != "mcp__gtt__*" {
		t.Errorf("the turn: %+v", turn)
	}
	if turn.Notice != "you answered ASK-012" {
		t.Errorf("what the person did reaches the agent as a notice, never in the message: %q", turn.Notice)
	}
	if !strings.Contains(config, `"args":["mcp"]`) || !strings.Contains(config, "GTT_SONAR_BRIDGE_TOKEN") || strings.Contains(config, s.cookie) || strings.Contains(config, hexOf(s.srv.Secret)) {
		t.Errorf("the connection of the agent to GTT, and nothing of the page's cookie or secret: %s", config)
	}
	if _, err := os.Stat(turn.MCPConfig); err == nil {
		t.Error("the connection file is removed when the turn ends")
	}
	idx := readConvos(s.root)
	if len(idx.Sessions) != 1 || idx.Sessions[0].ID != uuidA || idx.Sessions[0].Title != "define STORY-021" {
		t.Errorf("the index of conversations: %+v", idx)
	}
	raw, _ := os.ReadFile(convoPath(s.root))
	if strings.Contains(string(raw), "Definí") {
		t.Error("the index keeps no content of the conversation")
	}
	_, out = s.do("GET", "/api/agent/state?repo="+s.root, "", nil)
	if strings.Contains(out, "ASK-012") || !strings.Contains(out, uuidA) {
		t.Errorf("after the message the person's acts are told and the conversation is listed: %s", out)
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

func TestAgentSendRefusesWhatItShould(t *testing.T) {
	s, f := agentFixture(t)
	repo := js(s.root)
	for label, body := range map[string]string{
		"an empty message":               `{"repo":` + repo + `,"text":"  "}`,
		"a notice with a text":           `{"repo":` + repo + `,"text":"hi","notice_only":true}`,
		"a notice with no acts":          `{"repo":` + repo + `,"notice_only":true}`,
		"a conversation that is not one": `{"repo":` + repo + `,"text":"hi","session":"--dangerously-skip-permissions"}`,
		"too long a message":             `{"repo":` + repo + `,"text":"` + strings.Repeat("x", agentTextMax+1) + `"}`,
		"an unknown repo":                `{"repo":"/nowhere","text":"hi"}`,
		"not JSON":                       `hello`,
	} {
		if resp, _ := s.do("POST", "/api/agent/send", body, nil); resp.StatusCode != 400 {
			t.Errorf("%s: %d", label, resp.StatusCode)
		}
	}
	f.ready = errors.New("settings.json is not valid JSON, and the agent would run with no hooks")
	resp, out := s.do("POST", "/api/agent/send", `{"repo":`+repo+`,"text":"hi"}`, nil)
	if resp.StatusCode != 409 || !strings.Contains(out, "no hooks") || len(f.turns) != 0 {
		t.Errorf("an agent that would run without its hooks is not started, and the reason is said: %d %s", resp.StatusCode, out)
	}
	_, out = s.do("GET", "/api/agent/state?repo="+s.root, "", nil)
	if !strings.Contains(out, `"available":false`) || !strings.Contains(out, "no hooks") {
		t.Errorf("and the page is told before the person writes: %s", out)
	}
}

func TestAgentMachineTextTravelsMarked(t *testing.T) {
	s, f := agentFixture(t)
	s.journal(`{"t":"2026-11-18T09:59:00Z","actor":"human","op":"epic.approve","ref":"EPIC-004"}`)
	_, sc := s.stream(context.Background(), `{"repo":`+js(s.root)+`,"text":"","notice_only":true}`)
	_ = events(sc)
	turn := f.turns[0]
	if !turn.Machine || turn.Notice != "you approved EPIC-004" || strings.Contains(turn.Prompt, "EPIC-004") {
		t.Errorf("\"tell claude\" is a message of the tools, with the notice on its side: %+v", turn)
	}
	_, sc = s.stream(context.Background(), `{"repo":`+js(s.root)+`,"text":"a text Sonar wrote","machine":true}`)
	_ = events(sc)
	if !f.turns[1].Machine {
		t.Error("a text of Sonar left unchanged travels marked")
	}
}

func TestAgentOneAtATimeAndItStops(t *testing.T) {
	s, f := agentFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.script = func(ctx context.Context, _ ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
		emit(ports.AgentEvent{Kind: ports.AgentStarted, Session: uuidA})
		once.Do(func() { close(started) })
		select {
		case <-ctx.Done():
			emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: uuidA, Stopped: true})
		case <-release:
			emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: uuidA})
		}
		return uuidA, nil
	}
	repo := js(s.root)
	_, sc := s.stream(context.Background(), `{"repo":`+repo+`,"text":"work"}`)
	done := make(chan []map[string]any)
	go func() { done <- events(sc) }()
	<-started
	if resp, _ := s.do("POST", "/api/agent/send", `{"repo":`+repo+`,"text":"another"}`, nil); resp.StatusCode != 409 {
		t.Errorf("a second message while it works: %d", resp.StatusCode)
	}
	if _, out := s.do("GET", "/api/agent/state?repo="+s.root, "", nil); !strings.Contains(out, `"busy":true`) {
		t.Errorf("state while it works: %s", out)
	}
	if resp, _ := s.do("POST", "/api/agent/stop", `{"repo":`+repo+`}`, nil); resp.StatusCode != 200 {
		t.Errorf("stop: %d", resp.StatusCode)
	}
	select {
	case got := <-done:
		if last := got[len(got)-1]; last["kind"] != "end" || last["stopped"] != true {
			t.Errorf("stopped: %v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not end the turn")
	}
	close(release) // the next turn ends by itself
	if resp, _ := s.do("POST", "/api/agent/send", `{"repo":`+repo+`,"text":"and now?"}`, nil); resp.StatusCode == 409 {
		t.Error("after it ends the person can write again")
	}
}

func TestAgentStopsWhenThePageIsClosed(t *testing.T) {
	s, f := agentFixture(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	f.script = func(ctx context.Context, _ ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
		emit(ports.AgentEvent{Kind: ports.AgentStarted, Session: uuidA})
		close(started)
		<-ctx.Done()
		close(stopped)
		return uuidA, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, sc := s.stream(ctx, `{"repo":`+js(s.root)+`,"text":"work"}`)
	sc.Scan()
	<-started
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("an agent keeps working where nobody can see it")
	}
}

func TestAgentPermissionsReachThePersonAndOnlyHerAnswerCounts(t *testing.T) {
	s, f := agentFixture(t)
	var token string
	answered := make(chan string, 1)
	f.script = func(ctx context.Context, turn ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
		var cfg struct {
			MCP map[string]struct {
				Env map[string]string `json:"env"`
			} `json:"mcpServers"`
		}
		raw, _ := os.ReadFile(turn.MCPConfig)
		_ = json.Unmarshal(raw, &cfg)
		token = cfg.MCP["gtt"].Env["GTT_SONAR_BRIDGE_TOKEN"]
		emit(ports.AgentEvent{Kind: ports.AgentStarted, Session: uuidA})
		// the agent's own MCP server asks, as `gtt mcp` does
		req, _ := http.NewRequestWithContext(ctx, "POST", cfg.MCP["gtt"].Env["GTT_SONAR_BRIDGE"]+"/_bridge/permission", strings.NewReader(`{"tool_name":"Bash","input":{"command":"npm test"},"tool_use_id":"t1"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return uuidA, err
		}
		defer resp.Body.Close()
		var back map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&back)
		answered <- back["behavior"].(string)
		emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: uuidA})
		return uuidA, nil
	}
	repo := js(s.root)
	_, sc := s.stream(context.Background(), `{"repo":`+repo+`,"text":"run the tests"}`)
	var id string
	for sc.Scan() {
		var m map[string]any
		_ = json.Unmarshal(sc.Bytes(), &m)
		if m["kind"] == "permission_request" {
			id = m["id"].(string)
			if m["tool"] != "Bash" || m["text"] != "npm test" {
				t.Errorf("what the person is asked: %v", m)
			}
			break
		}
	}
	if id == "" {
		t.Fatal("the permission did not reach the page")
	}
	// who is not the person cannot answer: not the agent with its token, not a request with no cookie
	for label, call := range map[string]func() int{
		"the token of the run": func() int {
			r, _ := s.do("POST", "/api/agent/permission", `{"repo":`+repo+`,"id":"`+id+`","allow":true}`, map[string]string{"-Cookie": "", "Authorization": "Bearer " + token})
			return r.StatusCode
		},
		"no cookie": func() int {
			r, _ := s.do("POST", "/api/agent/permission", `{"repo":`+repo+`,"id":"`+id+`","allow":true}`, map[string]string{"-Cookie": ""})
			return r.StatusCode
		},
		"the bridge with a page's cookie": func() int {
			r, _ := s.do("POST", "/_bridge/permission", `{"tool_name":"Bash","input":{}}`, nil)
			return r.StatusCode
		},
		"the bridge with a wrong token": func() int {
			r, _ := s.do("POST", "/_bridge/permission", `{"tool_name":"Bash","input":{}}`, map[string]string{"-Cookie": "", "Authorization": "Bearer nope"})
			return r.StatusCode
		},
		"the bridge from a page (Origin)": func() int {
			r, _ := s.do("POST", "/_bridge/permission", `{"tool_name":"Bash","input":{}}`, map[string]string{"-Cookie": "", "Authorization": "Bearer " + token})
			return r.StatusCode
		},
	} {
		if code := call(); code != 403 {
			t.Errorf("%s: %d", label, code)
		}
	}
	if resp, _ := s.do("POST", "/api/agent/permission", `{"repo":`+repo+`,"id":"perm-nothing","allow":true}`, nil); resp.StatusCode != 404 {
		t.Errorf("an answer to nothing: %d", resp.StatusCode)
	}
	select {
	case b := <-answered:
		t.Fatalf("the agent got an answer (%s) nobody gave", b)
	case <-time.After(300 * time.Millisecond):
	}
	if resp, _ := s.do("POST", "/api/agent/permission", `{"repo":`+repo+`,"id":"`+id+`","allow":false}`, nil); resp.StatusCode != 200 {
		t.Fatalf("the person answers: %d", resp.StatusCode)
	}
	select {
	case b := <-answered:
		if b != "deny" {
			t.Errorf("the agent got %q, the person said no", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the answer never reached the agent")
	}
	_ = events(sc)
}

func TestAnotherSessionIsSaid(t *testing.T) {
	s, _ := agentFixture(t)
	now := s.clk.now()
	s.journal(`{"t":"` + now.Add(-30*time.Second).Format("2006-01-02T15:04:05Z") + `","actor":"agent","source":"hook","tool":"Edit"}`)
	if _, out := s.do("GET", "/api/agent/state?repo="+s.root, "", nil); !strings.Contains(out, "another session of the agent") {
		t.Errorf("an agent working in the terminal is said: %s", out)
	}
	// what this server's own agent did a moment ago is not another session
	s.srv.agents.end(s.root, now.Add(-10*time.Second))
	if _, out := s.do("GET", "/api/agent/state?repo="+s.root, "", nil); strings.Contains(out, "another session") {
		t.Errorf("the turn of this server is not another session: %s", out)
	}
	s.srv.agents.end(s.root, time.Time{})
	s.journal(`{"t":"` + now.Add(-30*time.Minute).Format("2006-01-02T15:04:05Z") + `","actor":"agent","source":"hook","tool":"Edit"}`)
	if _, out := s.do("GET", "/api/agent/state?repo="+s.root, "", nil); strings.Contains(out, "another session") {
		t.Errorf("a quiet agent is not another session: %s", out)
	}
}
