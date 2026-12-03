package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The agent in Sonar (ADR-008): the person writes to the agent of their own ADE from the page, sees what it says and does, and answers its
// permissions in the page. The page reaches it only with the cookie of the person (the same as /api/act): an agent cannot start another
// agent through Sonar. What the server keeps is an index of conversations (session id, title, date) in .gtt/local/ and nothing of their
// content: the ADE keeps that. The process it starts inherits nothing from this server (execution.AgentEnv).
//
//	GET  /api/agent/state?repo=P   what can be done, the conversations, whether it is busy, whether another session is active, what the person did
//	POST /api/agent/send           {repo, text, session, machine, notice_only}  -> one JSON event per line
//	POST /api/agent/stop           {repo}
//	POST /api/agent/permission     {repo, id, allow}
//	POST /_bridge/permission       the agent's own MCP server asks the person; authorised by the token of that run, never by the cookie

const (
	agentTextMax   = 4000
	agentIndexMax  = 30
	agentTitleMax  = 60
	agentOtherSecs = 120
	agentAskLimit  = 10 * time.Minute
)

var sessionID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// agentRun is the turn that is running for a repo. There is at most one per repo.
type agentRun struct {
	repo    string
	token   string // authorises the bridge of this run only
	cancel  context.CancelFunc
	out     chan map[string]any
	mu      sync.Mutex
	pending map[string]chan bool
	stopped bool
}

type agentHub struct {
	mu    sync.Mutex
	runs  map[string]*agentRun
	ended map[string]time.Time // when this server's own last turn of a repo ended: what the agent did before that was this server's
}

func (h *agentHub) begin(repo string) (*agentRun, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.runs == nil {
		h.runs = map[string]*agentRun{}
	}
	if _, busy := h.runs[repo]; busy {
		return nil, false
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	run := &agentRun{repo: repo, token: hex.EncodeToString(raw), out: make(chan map[string]any, 256), pending: map[string]chan bool{}}
	h.runs[repo] = run
	return run, true
}

func (h *agentHub) end(repo string, at time.Time) {
	h.mu.Lock()
	delete(h.runs, repo)
	if h.ended == nil {
		h.ended = map[string]time.Time{}
	}
	h.ended[repo] = at
	h.mu.Unlock()
}
func (h *agentHub) lastEnd(repo string) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ended[repo]
}
func (h *agentHub) get(repo string) *agentRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runs[repo]
}
func (h *agentHub) byToken(token string) *agentRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, run := range h.runs {
		if constEq(run.token, token) {
			return run
		}
	}
	return nil
}

// ------------------------------------------------------------------------------------------------------------------------------- the index

type convoIndex struct {
	Schema   int          `json:"schema"`
	Last     string       `json:"last_message_at"`
	Sessions []convoEntry `json:"sessions"`
}

type convoEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	At    string `json:"at"`
}

func convoPath(repo string) string {
	return filepath.Join(repo, ".gtt", "local", "sonar-conversations.json")
}

func readConvos(repo string) convoIndex {
	idx := convoIndex{Schema: 1}
	if data, err := os.ReadFile(convoPath(repo)); err == nil {
		_ = json.Unmarshal(data, &idx)
	}
	return idx
}

func (i convoIndex) write(repo string) {
	raw, err := json.MarshalIndent(i, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(convoPath(repo)), 0o755) != nil {
		return
	}
	tmp := convoPath(repo) + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, convoPath(repo))
	}
}

func agentStamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// remember notes a conversation in the index: its first words are its title, never kept beyond that.
func (i *convoIndex) remember(id, firstWords string, now time.Time) {
	for k := range i.Sessions {
		if i.Sessions[k].ID == id {
			i.Sessions[k].At = agentStamp(now)
			return
		}
	}
	title := strings.Join(strings.Fields(firstWords), " ")
	if r := []rune(title); len(r) > agentTitleMax {
		title = string(r[:agentTitleMax]) + "…"
	}
	i.Sessions = append([]convoEntry{{ID: id, Title: title, At: agentStamp(now)}}, i.Sessions...)
	if len(i.Sessions) > agentIndexMax {
		i.Sessions = i.Sessions[:agentIndexMax]
	}
}

func (i convoIndex) ordered() []convoEntry {
	out := append([]convoEntry(nil), i.Sessions...)
	sort.SliceStable(out, func(a, b int) bool { return out[a].At > out[b].At })
	return out
}

// --------------------------------------------------------------------------------------------------------------- what the person did

type journalLine struct {
	T      string `json:"t"`
	Actor  string `json:"actor"`
	Op     string `json:"op"`
	Ref    string `json:"ref"`
	Source string `json:"source"`
}

func readJournal(repo string) []journalLine {
	file, err := os.Open(filepath.Join(repo, ".gtt", "local", "activity.jsonl"))
	if err != nil {
		return nil
	}
	defer file.Close()
	var out []journalLine
	sc := bufio.NewScanner(file)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var l journalLine
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.T != "" {
			out = append(out, l)
		}
	}
	return out
}

var actWords = map[string][2]string{ // what the person did, in their language: es, en
	"pending.answer":  {"respondiste %s", "you answered %s"},
	"backlog.set":     {"completaste %s", "you filled in %s"},
	"inbox.add":       {"anotaste una idea %s", "you added an idea %s"},
	"inbox.park":      {"aparcaste %s", "you parked %s"},
	"inbox.reopen":    {"reabriste %s", "you reopened %s"},
	"inbox.reject":    {"rechazaste %s", "you rejected %s"},
	"inbox.drop":      {"descartaste %s", "you dropped %s"},
	"inbox.priority":  {"cambiaste la prioridad de %s", "you changed the priority of %s"},
	"epic.approve":    {"aprobaste %s", "you approved %s"},
	"promotion.apply": {"promoviste %s", "you promoted %s"},
	"run.execute":     {"corriste %s", "you ran %s"},
}

type personAct struct {
	Ref  string `json:"ref"`
	Text string `json:"text"`
}

// actsSince is what the person did since `since` (the last message they sent), from the activity journal: from this page and from the
// terminal alike. Never its content: the journal does not keep it, and the agent reads what it needs with its own tools.
func actsSince(repo, lang, since string) []personAct {
	out := []personAct{}
	seen := map[string]bool{}
	for _, l := range readJournal(repo) {
		if l.Actor != "human" || l.Op == "" || l.T <= since {
			continue
		}
		words, known := actWords[l.Op]
		if !known || seen[l.Op+l.Ref] {
			continue
		}
		seen[l.Op+l.Ref] = true
		text := fmt.Sprintf(tr(lang, words[1], words[0]), strings.TrimSpace(l.Ref))
		out = append(out, personAct{Ref: l.Ref, Text: strings.TrimSpace(text)})
	}
	return out
}

// otherSession says when another agent session seems to be working in the repo: an action of the agent in the last two minutes that
// this server did not start.
func otherSession(repo string, now, ours time.Time) string {
	lines := readJournal(repo)
	for k := len(lines) - 1; k >= 0 && k > len(lines)-60; k-- {
		l := lines[k]
		if l.Actor != "agent" {
			continue
		}
		at, err := time.Parse("2006-01-02T15:04:05Z", l.T)
		if err == nil && at.After(ours.Add(5*time.Second)) && now.Sub(at) < agentOtherSecs*time.Second {
			return tr(langOf(repo), "another session of the agent seems to be working here", "otra sesión del agente parece estar trabajando aquí")
		}
		return ""
	}
	return ""
}

// ---------------------------------------------------------------------------------------------------------------------- the endpoints

func (s *SonarServer) listenPort() int { s.mu.Lock(); defer s.mu.Unlock(); return s.port }

func (s *SonarServer) agentRepo(w http.ResponseWriter, r *http.Request, repo string) *repoState {
	set := s.snapshots(r.Context())
	rs := s.repoFor(set, repo)
	if rs == nil || rs.b == nil {
		deny(w, http.StatusBadRequest, "unknown repo")
		return nil
	}
	if !rs.serve {
		deny(w, http.StatusForbidden, "read only: "+strings.TrimPrefix(rs.note, rs.name+": "))
		return nil
	}
	return rs
}

func (s *SonarServer) agentState(w http.ResponseWriter, r *http.Request) {
	if s.App.Agent == nil {
		deny(w, http.StatusNotFound, "this gtt does not run an agent")
		return
	}
	rs := s.agentRepo(w, r, r.URL.Query().Get("repo"))
	if rs == nil {
		return
	}
	lang := langOf(rs.path)
	idx := readConvos(rs.path)
	st := map[string]any{"available": true, "why": "", "ade": "claude", "busy": s.agents.get(rs.path) != nil, "other": "",
		"sessions": idx.ordered(), "acts": actsSince(rs.path, lang, idx.Last)}
	if err := s.App.Agent.Ready(rs.path); err != nil {
		st["available"], st["why"] = false, err.Error()
	}
	if !st["busy"].(bool) {
		st["other"] = otherSession(rs.path, s.now(), s.agents.lastEnd(rs.path))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

type sendRequest struct {
	Repo       string `json:"repo"`
	Text       string `json:"text"`
	Session    string `json:"session"`
	Machine    bool   `json:"machine"`
	NoticeOnly bool   `json:"notice_only"`
}

func (s *SonarServer) agentSend(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
	var q sendRequest
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		deny(w, http.StatusBadRequest, "the request is not valid JSON (or it is too large)")
		return
	}
	if s.App.Agent == nil {
		deny(w, http.StatusNotFound, "this gtt does not run an agent")
		return
	}
	rs := s.agentRepo(w, r, q.Repo)
	if rs == nil {
		return
	}
	lang := langOf(rs.path)
	text := strings.TrimSpace(q.Text)
	switch {
	case q.NoticeOnly && text != "":
		deny(w, http.StatusBadRequest, "a notice carries no text of the person")
		return
	case !q.NoticeOnly && text == "":
		deny(w, http.StatusBadRequest, "the message is empty")
		return
	case len([]rune(text)) > agentTextMax:
		deny(w, http.StatusBadRequest, fmt.Sprintf("the message is longer than %d characters", agentTextMax))
		return
	case q.Session != "" && !sessionID.MatchString(q.Session):
		deny(w, http.StatusBadRequest, "that is not a conversation")
		return
	}
	if err := s.App.Agent.Ready(rs.path); err != nil {
		deny(w, http.StatusConflict, err.Error())
		return
	}
	run, free := s.agents.begin(rs.path)
	if !free {
		deny(w, http.StatusConflict, tr(lang, "the agent is already working here", "el agente ya está trabajando aquí"))
		return
	}
	defer func() { s.agents.end(rs.path, s.now()) }()

	exe, err := os.Executable()
	if err != nil {
		deny(w, http.StatusInternalServerError, "gtt cannot find itself to connect the agent to GTT")
		return
	}
	dir, err := os.MkdirTemp(s.Dir, "agent-")
	if err != nil {
		deny(w, http.StatusInternalServerError, "the connection of the agent could not be prepared")
		return
	}
	defer os.RemoveAll(dir)
	config := map[string]any{"mcpServers": map[string]any{"gtt": map[string]any{"command": exe, "args": []string{"mcp"},
		"env": map[string]string{"GTT_SONAR_BRIDGE": fmt.Sprintf("http://127.0.0.1:%d", s.listenPort()), "GTT_SONAR_BRIDGE_TOKEN": run.token}}}}
	raw, _ := json.Marshal(config)
	mcpFile := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(mcpFile, raw, 0o600); err != nil {
		deny(w, http.StatusInternalServerError, "the connection of the agent could not be prepared")
		return
	}

	idx := readConvos(rs.path)
	acts := actsSince(rs.path, lang, idx.Last)
	var notice []string
	for _, a := range acts {
		notice = append(notice, a.Text)
	}
	prompt, machine := text, q.Machine
	if q.NoticeOnly {
		prompt = tr(lang, "Look at what I did since my last message, with your tools, and go on.", "Mira lo que hice desde mi último mensaje, con tus herramientas, y sigue.")
		machine = true
		if len(acts) == 0 {
			deny(w, http.StatusBadRequest, tr(lang, "there is nothing to tell", "no hay nada que avisar"))
			return
		}
	}
	turn := ports.AgentTurn{Dir: rs.path, Prompt: prompt, Resume: q.Session, MCPConfig: mcpFile, Machine: machine,
		Notice: strings.Join(notice, "; "), Allow: []string{"mcp__gtt__*"}, PermissionTool: "mcp__gtt__gtt_permission"}

	ctx, cancel := context.WithCancel(context.Background())
	run.mu.Lock()
	run.cancel = cancel
	run.mu.Unlock()
	defer cancel()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	write := func(m map[string]any) {
		raw, _ := json.Marshal(m)
		_, _ = w.Write(append(raw, '\n'))
		if flusher != nil {
			flusher.Flush()
		}
	}
	s.App.log(rs.path, "sonar.agent", "start", map[string]any{"via": "sonar", "resume": q.Session != ""})
	idx.Last = agentStamp(s.now()) // what the person did from here on is what the agent has not been told
	idx.write(rs.path)

	var session string
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		id, runErr := s.App.Agent.Run(ctx, turn, func(e ports.AgentEvent) {
			m := map[string]any{"kind": string(e.Kind)}
			for k, v := range map[string]string{"session": e.Session, "text": e.Text, "tool": e.Tool, "path": e.Path} {
				if v != "" {
					m[k] = v
				}
			}
			if e.Stopped {
				m["stopped"] = true
			}
			run.out <- m
		})
		session = id
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			select {
			case run.out <- map[string]any{"kind": "error", "text": runErr.Error()}:
			default:
			}
		}
	}()
	gone := r.Context().Done()
loop:
	for {
		select {
		case m := <-run.out:
			write(m)
		case <-finished:
			for {
				select {
				case m := <-run.out:
					write(m)
				default:
					break loop
				}
			}
		case <-gone: // the page was closed or reloaded: the agent does not keep working where nobody can see it
			run.mu.Lock()
			run.stopped = true
			run.mu.Unlock()
			cancel()
			<-finished
			break loop
		}
	}
	if session != "" {
		idx = readConvos(rs.path)
		idx.remember(session, text, s.now())
		idx.write(rs.path)
	}
	s.App.log(rs.path, "sonar.agent", "end", map[string]any{"via": "sonar"})
}

func (s *SonarServer) agentStop(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Repo string `json:"repo"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
	if json.NewDecoder(r.Body).Decode(&q) != nil {
		deny(w, http.StatusBadRequest, "the request is not valid JSON")
		return
	}
	rs := s.agentRepo(w, r, q.Repo)
	if rs == nil {
		return
	}
	if run := s.agents.get(rs.path); run != nil {
		run.mu.Lock()
		stop := run.cancel
		run.mu.Unlock()
		if stop != nil {
			stop()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *SonarServer) agentPermission(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Repo  string `json:"repo"`
		ID    string `json:"id"`
		Allow bool   `json:"allow"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
	if json.NewDecoder(r.Body).Decode(&q) != nil {
		deny(w, http.StatusBadRequest, "the request is not valid JSON")
		return
	}
	rs := s.agentRepo(w, r, q.Repo)
	if rs == nil {
		return
	}
	run := s.agents.get(rs.path)
	if run == nil {
		deny(w, http.StatusNotFound, "nothing is waiting for that")
		return
	}
	run.mu.Lock()
	ch := run.pending[q.ID]
	delete(run.pending, q.ID)
	run.mu.Unlock()
	if ch == nil {
		deny(w, http.StatusNotFound, "nothing is waiting for that")
		return
	}
	ch <- q.Allow
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// bridge is how the agent's own MCP server asks the person for a permission: it reaches this server by the token of the run, waits for the
// answer the person gives in the page and returns it in the form the agent's command asks for. Everything it can do is ask: it cannot answer.
func (s *SonarServer) bridge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/_bridge/permission" || r.Header.Get("Origin") != "" {
		deny(w, http.StatusForbidden, "forbidden")
		return
	}
	run := s.agents.byToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if run == nil {
		deny(w, http.StatusForbidden, "forbidden")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
	var q struct {
		Tool  string         `json:"tool_name"`
		Input map[string]any `json:"input"`
		Use   string         `json:"tool_use_id"`
	}
	if json.NewDecoder(r.Body).Decode(&q) != nil || q.Tool == "" {
		deny(w, http.StatusBadRequest, "the request is not valid")
		return
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	id := "perm-" + hex.EncodeToString(raw)
	answer := make(chan bool, 1)
	run.mu.Lock()
	run.pending[id] = answer
	run.mu.Unlock()
	view := ""
	for _, k := range []string{"command", "file_path", "path", "url", "pattern", "description"} {
		if v, _ := q.Input[k].(string); v != "" {
			view = strings.Join(strings.Fields(v), " ")
			break
		}
	}
	if r := []rune(view); len(r) > 200 {
		view = string(r[:200]) + "…"
	}
	run.out <- map[string]any{"kind": "permission_request", "id": id, "tool": q.Tool, "text": view}
	allow := false
	select {
	case allow = <-answer:
	case <-time.After(agentAskLimit):
	case <-r.Context().Done():
	}
	run.mu.Lock()
	delete(run.pending, id)
	run.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if allow {
		_ = json.NewEncoder(w).Encode(map[string]any{"behavior": "allow", "updatedInput": q.Input})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"behavior": "deny", "message": "the person did not allow it"})
}
