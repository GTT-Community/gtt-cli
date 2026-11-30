package app

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The person's own notebook from the served page: written through its declared operations, as nobody's authority.

func notesFixture(t *testing.T) *served {
	t.Helper()
	s := serveFixture(t, true)
	for name, op := range opsNamed(OpNotesAdd, OpNotesLink) {
		s.b.ops[name] = op
	}
	s.b.results["notes.add:apply"] = ok("gtt-notes: noted in gtt-domain/notes/plant.md")
	s.b.results["notes.link:apply"] = ok("gtt-notes: gtt-domain/notes/plant.md now names IDEA-004")
	return s
}

func TestANoteReachesItsOperationAsAFileWithNoAuthority(t *testing.T) {
	s := notesFixture(t)
	var seen string
	spy := &noteSpy{fakeBootstrap: s.b, text: &seen}
	s.srv.App.Factory = spyFactory{b: spy}
	s.login()
	resp, out := s.act(OpNotesAdd, map[string]any{"topic": "  Plant process ", "text": "Ready.\n\"quoted\" $(x)", "doc": "docs/plant.md", "ref": ""})
	if resp.StatusCode != 200 || out["ok"] != true {
		t.Fatalf("saved: %d %v", resp.StatusCode, out)
	}
	reqs := s.requestsOf(OpNotesAdd)
	if len(reqs) != 1 {
		t.Fatalf("one operation: %d", len(reqs))
	}
	r := reqs[0]
	if r.Args["topic"] != "Plant process" || r.Args["doc"] != "docs/plant.md" || r.Args["via"] != "sonar" || !r.Apply || r.ConfirmedByHuman {
		t.Errorf("the declared arguments, applied, with no human authority: %+v", r)
	}
	if _, there := r.Args["ref"]; there {
		t.Error("an empty reference is not sent")
	}
	if seen != "Ready.\n\"quoted\" $(x)" {
		t.Errorf("the words travel in a file, as written: %q", seen)
	}
	if _, err := os.Stat(r.Args["file"]); !os.IsNotExist(err) {
		t.Error("the staged file is removed")
	}
}

type noteSpy struct {
	*fakeBootstrap
	text *string
}

func (f *noteSpy) Execute(ctx context.Context, req ports.OperationRequest) (ports.OperationResult, error) {
	if req.Operation == OpNotesAdd && req.Args["file"] != "" {
		data, _ := os.ReadFile(req.Args["file"])
		*f.text = string(data)
	}
	return f.fakeBootstrap.Execute(ctx, req)
}

func TestANoteNeedsItsWordsAndTheCookie(t *testing.T) {
	s := notesFixture(t)
	if resp, _ := s.act(OpNotesAdd, map[string]any{"topic": "x", "text": "y"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("no cookie, no note: %d", resp.StatusCode)
	}
	s.login()
	for _, args := range []map[string]any{{"topic": "x"}, {"text": "y"}, {"topic": " ", "text": "y"}} {
		if resp, _ := s.act(OpNotesAdd, args); resp.StatusCode != 400 {
			t.Errorf("incomplete %v: %d", args, resp.StatusCode)
		}
	}
	if resp, _ := s.act(OpNotesLink, map[string]any{"topic": "x", "entry": "abc"}); resp.StatusCode != 400 {
		t.Errorf("a link needs the idea: %d", resp.StatusCode)
	}
	if n := len(s.requestsOf(OpNotesAdd)) + len(s.requestsOf(OpNotesLink)); n != 0 {
		t.Errorf("nothing reached the project: %d", n)
	}
}

func TestAStaleNoteIs409AndALinkCarriesItsEntry(t *testing.T) {
	s := notesFixture(t)
	s.login()
	if resp, _ := s.act(OpNotesLink, map[string]any{"topic": "plant", "entry": "0a1b2c3d4e5f", "idea": "IDEA-004"}); resp.StatusCode != 200 {
		t.Fatalf("link: %d", resp.StatusCode)
	}
	if r := s.requestsOf(OpNotesLink)[0]; r.Args["entry"] != "0a1b2c3d4e5f" || r.Args["idea"] != "IDEA-004" || r.ConfirmedByHuman {
		t.Errorf("the entry and the idea: %+v", r)
	}
	s.b.results["notes.link:apply"] = ports.OperationResult{ExitCode: 3, Stderr: "gtt-notes: STALE - that note changed"}
	if resp, _ := s.act(OpNotesLink, map[string]any{"topic": "plant", "entry": "x", "idea": "IDEA-004"}); resp.StatusCode != 409 {
		t.Errorf("a note that changed is 409: %d", resp.StatusCode)
	}
}

func TestABootstrapWithoutNotesIsStillEditable(t *testing.T) {
	s := serveFixture(t, true) // declares neither notes.add nor notes.link
	s.login()
	s.b.results["backlog.set:apply"] = ok(`{"ok":true,"left":[]}`)
	if resp, _ := s.act("backlog.set", map[string]any{"ref": "STORY-003", "sha": "x", "fields": map[string]any{"Estimate": "1h"}}); resp.StatusCode != 200 {
		t.Errorf("the page of an older project keeps writing: %d", resp.StatusCode)
	}
}
