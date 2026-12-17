package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The page's acts on the order and on the documents, and GET /api/doc: what the server checks before it asks the Bootstrap
// anything. That the real Bootstrap refuses a path that leaves the project, a hidden file, a symlink, a big file or a PDF is
// checked against it in test/integration; here a fake one stands for it.

func humanOp(args ...string) ports.Operation {
	o := ports.Operation{Version: 1, Who: "human", Effect: "write", Doors: []string{DoorSonar}, HumanAuthority: true, Mutates: true}
	for _, a := range append(args, "apply", "via") {
		o.Args = append(o.Args, ports.OperationArg{Name: a})
	}
	return o
}

const docsSnap = `{"schema":"sonar.v1","generated_at":"2026-12-17T10:00:00Z","repo":{"path":%s,"name":"demo"},"readiness":{},
"documents":[
{"id":"ARQ-01","path":"input/ARQ-01.md","state":"con-epicas","title":"Arch","epics":[{"ref":"EPIC-109","via":"design"}]},
{"id":"PLAN","path":"input/plan.pdf","state":"pendiente","title":"Plan","epics":[]},
{"id":null,"path":"docs/NEW.md","state":"sin-registrar","suggested_id":"NEW","title":"New","epics":[]},
{"id":null,"path":"KER","state":"cita-sin-documento","epics":[]},
{"id":"EVIL","path":"../outside.md","state":"pendiente","epics":[]},
{"id":"DOT","path":".env","state":"pendiente","epics":[]}],
"order":{"list":[],"sha":"` + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `"}}`

const goodSha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func orderServed(t *testing.T) *served {
	t.Helper()
	s := serveFixture(t, true)
	for _, n := range []string{"order.set", "source.add", "source.adopt", "source.use", "source.hide"} {
		s.b.ops[n] = humanOp("sha", "list", "clear", "file", "id", "reference", "copy", "authority", "target", "mode", "path", "undo")
	}
	s.b.ops["sonar.document"] = ports.Operation{Version: 1, Who: "any", Effect: "read", Doors: []string{DoorSonar}, Args: []ports.OperationArg{{Name: "id"}, {Name: "from"}, {Name: "to"}, {Name: "section"}}}
	s.b.results["sonar.snapshot"] = ok(strings.Replace(docsSnap, "%s", js(s.root), 1))
	for _, n := range []string{"order.set", "source.add", "source.adopt", "source.use", "source.hide"} {
		s.b.results[n+":apply"] = ok(n + " done")
	}
	s.srv.invalidate()
	s.login()
	return s
}

func (s *served) get(path string) (*http.Response, string) {
	s.t.Helper()
	return s.do("GET", path, "", nil)
}

func TestDocIsReadByTheIDOfTheMapThroughSonarDocumentAndNothingElse(t *testing.T) {
	s := orderServed(t)
	s.b.results["sonar.document"] = ok(`{"ok":true,"id":"ARQ-01","path":"input/ARQ-01.md","kind":"md","bytes":12,"sha256":"ab","lines":3,"from":1,"to":3,"text":"a\nb\nc","truncated":false,"next_from":null}`)
	resp, body := s.get("/api/doc?id=ARQ-01&from=2&to=9&section=3.1")
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	var got map[string]any
	if json.Unmarshal([]byte(body), &got) != nil || got["text"] != "a\nb\nc" {
		t.Errorf("the answer is relayed: %s", body)
	}
	reqs := s.requestsOf("sonar.document")
	if len(reqs) != 1 || reqs[0].Apply || reqs[0].ConfirmedByHuman || reqs[0].Args["id"] != "ARQ-01" || reqs[0].Args["from"] != "2" || reqs[0].Args["to"] != "9" || reqs[0].Args["section"] != "3.1" || len(reqs[0].Args) != 4 {
		t.Errorf("one read, by ID, with the range and nothing else: %+v", reqs)
	}
}

func TestDocNeedsTheCookieOfThePersonAndOnlyGET(t *testing.T) {
	s := orderServed(t)
	s.b.results["sonar.document"] = ok(`{"ok":true,"id":"ARQ-01","text":"x"}`)
	saved := s.cookie
	s.cookie = ""
	if resp, body := s.get("/api/doc?id=ARQ-01"); resp.StatusCode != 403 || strings.Contains(body, "ARQ-01") {
		t.Errorf("without the cookie: %d %s", resp.StatusCode, body)
	}
	if resp, _ := s.do("POST", "/api/doc?id=ARQ-01", "{}", nil); resp.StatusCode != 403 {
		t.Errorf("a POST without the cookie: %d", resp.StatusCode)
	}
	s.cookie = saved
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"} {
		resp, _ := s.do(m, "/api/doc?id=ARQ-01", "{}", nil)
		if resp.StatusCode != 405 {
			t.Errorf("%s: %d, want 405", m, resp.StatusCode)
		}
	}
	if n := len(s.requestsOf("sonar.document")); n != 0 {
		t.Errorf("none of them read anything: %d", n)
	}
	if resp, _ := s.get("/api/doc?id=ARQ-01"); resp.StatusCode != 200 {
		t.Errorf("GET with the cookie: %d", resp.StatusCode)
	}
}

func TestDocNeverTakesAPathOnlyAnIDOfTheMap(t *testing.T) {
	s := orderServed(t)
	s.b.results["sonar.document"] = ok(`{"ok":true,"id":"ARQ-01","text":"x"}`)
	for _, id := range []string{
		"../etc/passwd", "/etc/passwd", "..%2f..%2fetc%2fpasswd", "input/ARQ-01.md", "docs/NEW.md", "C:\\x.md", ".env", ".", "..", "ARQ-01/../ARQ-01",
		"arq-01",      // exact ID: the map says ARQ-01
		"NOPE", "NEW", // not in the map; the suggestion of an unregistered document is not an ID
		"KER", // a citation that fits no document
		"",
		"EVIL", "DOT", // listed, but the path the map gives is outside the project or hidden: not read
		"ARQ-01%00",
		"A;B",
		"-rf",
	} {
		resp, body := s.get("/api/doc?id=" + url.QueryEscape(id))
		if id == "..%2f..%2fetc%2fpasswd" {
			resp, body = s.get("/api/doc?id=" + id)
		}
		if resp.StatusCode != 404 {
			t.Errorf("%q: %d %s", id, resp.StatusCode, body)
		}
		if strings.Contains(body, "passwd") || strings.Contains(body, "outside") || strings.Contains(body, "NEW.md") || strings.Contains(body, ".env") {
			t.Errorf("%q: the answer says what was asked: %s", id, body)
		}
	}
	if n := len(s.requestsOf("sonar.document")); n != 0 {
		t.Errorf("a name outside the map reached the Bootstrap %d times", n)
	}
	// a plain path in the query under another name does nothing: the only parameters read are id, from, to, section
	if resp, _ := s.get("/api/doc?path=input/ARQ-01.md"); resp.StatusCode != 404 {
		t.Errorf("path=: %d", resp.StatusCode)
	}
	if resp, _ := s.get("/api/doc?id=ARQ-01&from=x"); resp.StatusCode != 400 {
		t.Errorf("a range that is not a number: %d", resp.StatusCode)
	}
	if resp, _ := s.get("/api/doc?id=ARQ-01&from=1%3B2"); resp.StatusCode != 400 {
		t.Errorf("a range that is not a number: %d", resp.StatusCode)
	}
}

func TestDocAnswersWhatTheBootstrapRefusesWithoutEchoingThePath(t *testing.T) {
	s := orderServed(t)
	// the Bootstrap does not know it, or it is not a file of the project (a symlink that leaves, a hidden folder, .env): the same 404
	for _, e := range []string{"unknown", "refused"} {
		s.b.results["sonar.document"] = ports.OperationResult{ExitCode: 1, Stdout: `{"ok":false,"error":"` + e + `","id":"ARQ-01","path":"../../etc/passwd","message":"x"}`}
		resp, body := s.get("/api/doc?id=ARQ-01")
		if resp.StatusCode != 404 || strings.Contains(body, "passwd") || strings.Contains(body, "ARQ-01") {
			t.Errorf("%s: %d %s", e, resp.StatusCode, body)
		}
	}
	// what it cannot read here (a PDF, 5 MB or more) is a normal answer with the path of a document of the map, its size and its sha
	for _, e := range []string{"unreadable", "too-large", "no-section"} {
		s.b.results["sonar.document"] = ports.OperationResult{ExitCode: 1, Stdout: `{"ok":false,"error":"` + e + `","id":"PLAN","path":"input/plan.pdf","bytes":9,"sha256":"cd","message":"cannot be read here"}`}
		resp, body := s.get("/api/doc?id=PLAN")
		var got map[string]any
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &got) != nil || got["ok"] != false || got["error"] != e || got["sha256"] != "cd" || got["path"] != "input/plan.pdf" {
			t.Errorf("%s: %d %s", e, resp.StatusCode, body)
		}
	}
	// no answer, or one that is not JSON, is not relayed
	s.b.results["sonar.document"] = ok("Traceback...")
	if resp, body := s.get("/api/doc?id=ARQ-01"); resp.StatusCode != 502 || strings.Contains(body, "Traceback") {
		t.Errorf("garbage: %d %s", resp.StatusCode, body)
	}
	s.b.results["sonar.document"] = ok(`{"ok":true,"text":"` + strings.Repeat("x", docAnswerMax+10) + `"}`)
	if resp, _ := s.get("/api/doc?id=ARQ-01"); resp.StatusCode != 502 {
		t.Errorf("an answer past the cap: %d", resp.StatusCode)
	}
}

func TestDocOnABootstrapWithoutTheDocumentMapSaysWhatItNeeds(t *testing.T) {
	s := orderServed(t)
	s.b.results["sonar.snapshot"] = ok(`{"schema":"sonar.v1","repo":{"path":` + js(s.root) + `,"name":"demo"},"readiness":{}}`)
	s.srv.invalidate()
	resp, body := s.get("/api/doc?id=ARQ-01")
	if resp.StatusCode != 501 || !strings.Contains(body, "1.40") || !strings.Contains(body, "gtt update") {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
	delete(s.b.ops, "sonar.document")
	s.b.results["sonar.snapshot"] = ok(strings.Replace(docsSnap, "%s", js(s.root), 1))
	s.srv.invalidate()
	if resp, body := s.get("/api/doc?id=ARQ-01"); resp.StatusCode != 501 {
		t.Errorf("a map but no sonar.document: %d %s", resp.StatusCode, body)
	}
}

// ------------------------------------------------------------------------------------------------ acts

func TestOrderSetSendsTheWholeListAgainstTheShaThePageSaw(t *testing.T) {
	s := orderServed(t)
	s.b.results["order.set:apply"] = ok("{\n  \"ok\": true,\n  \"list\": [\n    \"EPIC-003\",\n    \"EPIC-001\"\n  ],\n  \"sha\": \"bbbb\",\n  \"effect\": {\"moves\": []}\n}\n")
	resp, out := s.act("order.set", map[string]any{"sha": strings.ToUpper(goodSha), "list": []string{"epic-3", "EPIC-001", "EPIC-3"}})
	if resp.StatusCode != 200 || out["ok"] != true || out["sha"] != "bbbb" || len(out["list"].([]any)) != 2 {
		t.Fatalf("%d %v", resp.StatusCode, out)
	}
	reqs := s.requestsOf("order.set")
	if len(reqs) != 1 || !reqs[0].Apply || !reqs[0].ConfirmedByHuman || reqs[0].Args["sha"] != goodSha || reqs[0].Args["list"] != "EPIC-3,EPIC-001" || reqs[0].Args["via"] != "sonar" {
		t.Errorf("%+v", reqs)
	}
	// a list as one text works too, and an empty one with clear
	s.act("order.set", map[string]any{"sha": goodSha, "list": "EPIC-001, EPIC-002"})
	s.act("order.set", map[string]any{"sha": goodSha, "clear": true})
	reqs = s.requestsOf("order.set")
	if len(reqs) != 3 || reqs[1].Args["list"] != "EPIC-001,EPIC-002" || reqs[2].Args["clear"] != "true" || reqs[2].Args["list"] != "" {
		t.Errorf("%+v", reqs)
	}
}

func TestOrderSetRefusesWhatIsNotAnOrderBeforeTheBootstrapSeesIt(t *testing.T) {
	s := orderServed(t)
	for name, args := range map[string]map[string]any{
		"no sha":            {"list": []string{"EPIC-001"}},
		"a short sha":       {"sha": "abc", "list": []string{"EPIC-001"}},
		"a sha with a flag": {"sha": "--apply", "list": []string{"EPIC-001"}},
		"nothing":           {"sha": goodSha},
		"clear and a list":  {"sha": goodSha, "clear": true, "list": []string{"EPIC-001"}},
		"not Epics":         {"sha": goodSha, "list": []string{"EPIC-001", "STORY-002"}},
		"a flag":            {"sha": goodSha, "list": []string{"--clear"}},
		"a shell":           {"sha": goodSha, "list": []string{"EPIC-001;rm"}},
		"empty items":       {"sha": goodSha, "list": []string{"", " "}},
		"too many":          {"sha": goodSha, "list": manyEpics(maxOrderList + 1)},
	} {
		if resp, out := s.act("order.set", args); resp.StatusCode != 400 {
			t.Errorf("%s: %d %v", name, resp.StatusCode, out)
		}
	}
	if n := len(s.requestsOf("order.set")); n != 0 {
		t.Errorf("%d of them reached the Bootstrap", n)
	}
}

func manyEpics(n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, "EPIC-"+strings.Repeat("1", 1+i%5))
	}
	// distinct enough: the cap counts what was sent, not what is left after removing repeats
	return out
}

func TestOrderSetDryRunShowsTheEffectAndWritesNothing(t *testing.T) {
	s := orderServed(t)
	dry := `{"ok":true,"dry_run":true,"list":["EPIC-001"],"sha":"` + goodSha + `","effect":{"next_before":null,"next_after":{"epic":"EPIC-001","story":"STORY-001","via":"list"},"moves":[{"epic":"EPIC-001","days":-1}],"has_dates":true,"breaks":[]}}`
	s.b.results["order.set"] = ok(dry)
	body, _ := json.Marshal(map[string]any{"repo": s.root, "op": "order.set", "dry": true, "args": map[string]any{"sha": goodSha, "list": []string{"EPIC-001"}}})
	resp, text := s.do("POST", "/api/act", string(body), nil)
	var out map[string]any
	_ = json.Unmarshal([]byte(text), &out)
	if resp.StatusCode != 200 || out["dry_run"] != true || out["effect"] == nil {
		t.Fatalf("%d %s", resp.StatusCode, text)
	}
	reqs := s.requestsOf("order.set")
	if len(reqs) != 1 || reqs[0].Apply || reqs[0].Args["sha"] != goodSha || reqs[0].Args["list"] != "EPIC-001" {
		t.Errorf("a dry run never applies: %+v", reqs)
	}
	for _, r := range s.b.requests {
		if r.Apply {
			t.Errorf("%s was applied by a dry run", r.Operation)
		}
	}
	// the page is not told to read again: nothing changed
	s.srv.mu.Lock()
	gen := s.srv.gen
	s.srv.mu.Unlock()
	s.do("POST", "/api/act", string(body), nil)
	s.srv.mu.Lock()
	same := s.srv.gen == gen
	s.srv.mu.Unlock()
	if !same {
		t.Error("a dry run invalidated the snapshot as if something was written")
	}
	// an old sha is a 409 in a dry run as in the act itself
	s.b.results["order.set"] = ports.OperationResult{ExitCode: 3, Stdout: `{"ok": false, "stale": true, "error": "STALE: the order changed while you were choosing"}`}
	if resp, _ := s.do("POST", "/api/act", string(body), nil); resp.StatusCode != 409 {
		t.Errorf("a stale dry run: %d", resp.StatusCode)
	}
	s.b.results["order.set:apply"] = ports.OperationResult{ExitCode: 3, Stdout: `{"ok": false, "stale": true}`}
	if resp, _ := s.act("order.set", map[string]any{"sha": goodSha, "list": []string{"EPIC-001"}}); resp.StatusCode != 409 {
		t.Errorf("a stale save: %d", resp.StatusCode)
	}
}

func TestOnlyTheActsWithADryRunOfTheirOwnOfferIt(t *testing.T) {
	s := orderServed(t)
	for _, op := range []string{"backlog.set", "inbox.add", "pending.answer", "sonar.prefs", "freeze", "promotion.apply"} {
		body, _ := json.Marshal(map[string]any{"repo": s.root, "op": op, "dry": true, "args": map[string]any{"ref": "STORY-001"}})
		resp, text := s.do("POST", "/api/act", string(body), nil)
		if resp.StatusCode != 400 && resp.StatusCode != 403 {
			t.Errorf("%s: %d %s", op, resp.StatusCode, text)
		}
	}
	if len(s.requestsOf("backlog.set"))+len(s.requestsOf("inbox.add"))+len(s.requestsOf("freeze")) != 0 {
		t.Error("a dry run reached an operation that has none")
	}
}

func TestDocumentActsOnlyNameWhatTheMapLists(t *testing.T) {
	s := orderServed(t)
	ok1 := []struct {
		op   string
		args map[string]any
		want map[string]string
	}{
		{"source.adopt", map[string]any{"file": "docs/NEW.md", "id": "NEW", "reference": true}, map[string]string{"file": "docs/NEW.md", "id": "NEW", "reference": "true", "via": "sonar"}},
		{"source.adopt", map[string]any{"file": "docs/NEW.md", "copy": true}, map[string]string{"file": "docs/NEW.md", "copy": "true", "via": "sonar"}},
		{"source.add", map[string]any{"file": "input/ARQ-01.md", "authority": "secondary"}, map[string]string{"file": "input/ARQ-01.md", "authority": "secondary", "via": "sonar"}},
		{"source.use", map[string]any{"target": "ARQ-01", "mode": "reference"}, map[string]string{"target": "ARQ-01", "mode": "reference"}},
		{"source.use", map[string]any{"target": "docs/NEW.md", "mode": "build"}, map[string]string{"target": "docs/NEW.md", "mode": "build"}},
		{"source.hide", map[string]any{"path": "docs/NEW.md"}, map[string]string{"path": "docs/NEW.md"}},
		{"source.hide", map[string]any{"path": "docs/gone.md", "undo": true}, map[string]string{"path": "docs/gone.md", "undo": "true"}}, // hidden: no longer in the map
	}
	for _, c := range ok1 {
		before := len(s.requestsOf(c.op))
		resp, out := s.act(c.op, c.args)
		if resp.StatusCode != 200 {
			t.Errorf("%s %v: %d %v", c.op, c.args, resp.StatusCode, out)
			continue
		}
		reqs := s.requestsOf(c.op)
		got := reqs[len(reqs)-1]
		if len(reqs) != before+1 || !got.Apply || !got.ConfirmedByHuman {
			t.Errorf("%s: %+v", c.op, got)
		}
		for k, v := range c.want {
			if got.Args[k] != v {
				t.Errorf("%s %s = %q, want %q", c.op, k, got.Args[k], v)
			}
		}
		if len(got.Args) != len(c.want) {
			t.Errorf("%s sent %v, want %v", c.op, got.Args, c.want)
		}
	}
	acts := func() int { return len(s.b.requests) - len(s.requestsOf("sonar.snapshot")) } // the page reads the snapshot again after an act: that is not an act
	n := acts()
	for name, c := range map[string]struct {
		op   string
		args map[string]any
	}{
		"add a path outside":         {"source.add", map[string]any{"file": "../outside.md"}},
		"add an absolute path":       {"source.add", map[string]any{"file": "/etc/passwd"}},
		"add a path not in the map":  {"source.adopt", map[string]any{"file": "docs/other.md"}},
		"add a hidden file":          {"source.adopt", map[string]any{"file": ".env"}},
		"add a citation":             {"source.adopt", map[string]any{"file": "KER"}},
		"add a flag":                 {"source.adopt", map[string]any{"file": "--apply"}},
		"add in the map but ../":     {"source.adopt", map[string]any{"file": "docs/../input/ARQ-01.md"}},
		"add with a bad ID":          {"source.adopt", map[string]any{"file": "docs/NEW.md", "id": "A B"}},
		"add with a flag as ID":      {"source.adopt", map[string]any{"file": "docs/NEW.md", "id": "--x"}},
		"add with a bad authority":   {"source.add", map[string]any{"file": "docs/NEW.md", "authority": "boss"}},
		"use something unknown":      {"source.use", map[string]any{"target": "NOPE", "mode": "build"}},
		"use the citation":           {"source.use", map[string]any{"target": "KER", "mode": "build"}},
		"use with a bad mode":        {"source.use", map[string]any{"target": "ARQ-01", "mode": "both"}},
		"use with no mode":           {"source.use", map[string]any{"target": "ARQ-01"}},
		"hide a path not in the map": {"source.hide", map[string]any{"path": "docs/other.md"}},
		"hide a path outside":        {"source.hide", map[string]any{"path": "../x.md"}},
		"hide a folder up":           {"source.hide", map[string]any{"path": "a/../../x.md", "undo": true}},
		"hide a hidden one":          {"source.hide", map[string]any{"path": ".git/config.md", "undo": true}},
		"hide a wrong extension":     {"source.hide", map[string]any{"path": "docs/x.sh", "undo": true}},
	} {
		if resp, out := s.act(c.op, c.args); resp.StatusCode != 400 {
			t.Errorf("%s: %d %v", name, resp.StatusCode, out)
		}
	}
	if acts() != n {
		t.Errorf("a refused act reached the Bootstrap: %v", ops(s.b))
	}
}

func TestDocumentActsOnABootstrapWithoutTheDocumentMapSayWhatIsNeeded(t *testing.T) {
	s := orderServed(t)
	s.b.results["sonar.snapshot"] = ok(`{"schema":"sonar.v1","repo":{"path":` + js(s.root) + `,"name":"demo"},"readiness":{}}`)
	s.srv.invalidate()
	resp, out := s.act("source.use", map[string]any{"target": "ARQ-01", "mode": "build"})
	if resp.StatusCode != 400 || !strings.Contains(out["error"].(string), "1.40") {
		t.Errorf("%d %v", resp.StatusCode, out)
	}
	// a catalog that does not declare the operation (1.39): an update, not a refusal
	delete(s.b.ops, "order.set")
	resp, out = s.act("order.set", map[string]any{"sha": goodSha, "list": []string{"EPIC-001"}})
	if resp.StatusCode != 501 || !strings.Contains(out["error"].(string), "gtt update") {
		t.Errorf("%d %v", resp.StatusCode, out)
	}
	// 1.39 declared source.add with no doors: the page does not reach it
	s.b.ops["source.add"] = ports.Operation{Version: 1, Who: "human", Effect: "write", HumanAuthority: true, Mutates: true}
	if resp, out := s.act("source.add", map[string]any{"file": "docs/NEW.md"}); resp.StatusCode != 501 || !strings.Contains(out["error"].(string), "1.40") {
		t.Errorf("%d %v", resp.StatusCode, out)
	}
}

func TestTheDoorOfThePageNeverReachesTheOrderOrTheDocumentsThroughTheAgent(t *testing.T) {
	s := orderServed(t)
	ops := s.b.ops
	for _, op := range []string{"order.set", "source.add", "source.adopt", "source.use", "source.hide"} {
		if DoorAllows(ops, DoorMCP, op) {
			t.Errorf("the agent's door reaches %s", op)
		}
		if !DoorAllows(ops, DoorSonar, op) {
			t.Errorf("the page's door does not reach %s", op)
		}
	}
}
