package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The person's notebook, end to end through the page's own acts: a note is saved, sent to the Inbox as an idea (the note stays and names it),
// and from then on the way of the idea (idea, analysis, Story, done) is drawn from what GTT already writes. Nothing the person writes in a note
// reaches the agent, and no act without the person's session writes a note.

type noteFlow struct {
	Idea  string `json:"idea"`
	Step  string `json:"step"`
	State string `json:"state"`
	Turn  string `json:"turn"`
}

type noteEntry struct {
	Key   string     `json:"key"`
	Text  string     `json:"text"`
	Ideas []string   `json:"ideas"`
	Flows []noteFlow `json:"flows"`
}

type noteTopic struct {
	Slug    string      `json:"slug"`
	Title   string      `json:"title"`
	Entries []noteEntry `json:"entries"`
}

// notes is what the page draws, read after the server's shared read of 2 seconds has passed.
func (s *liveServer) notes() []noteTopic {
	s.t.Helper()
	time.Sleep(2300 * time.Millisecond)
	resp, body := s.do("GET", "/api/snapshot", "", nil)
	if resp.StatusCode != 200 {
		s.t.Fatalf("snapshot: %d %s", resp.StatusCode, body)
	}
	var page struct {
		Repos []struct {
			Snapshot struct {
				Notes *struct {
					Topics []noteTopic `json:"topics"`
				} `json:"notes"`
			} `json:"snapshot"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Repos) != 1 {
		s.t.Fatalf("the page JSON: %v %.200s", err, body)
	}
	if page.Repos[0].Snapshot.Notes == nil {
		return nil
	}
	return page.Repos[0].Snapshot.Notes.Topics
}

func TestSonarNotesAreSavedSentToTheInboxAndFollowed(t *testing.T) {
	if !strings.Contains(read(t, pristine, ".gtt/contract/operations.json"), `"notes.add"`) {
		t.Skip("this Bootstrap has no notes")
	}
	proj := demoProject(t)
	s := startServer(t, proj)
	file := filepath.Join(proj, "gtt-domain", "notes", "cobros.md")
	body := "Los cobros deberían poder reintentarse tres veces.\nDespués avisar al dueño del local."

	// without the person's session nothing is written
	if code, _ := s.act(proj, "notes.add", map[string]any{"topic": "Cobros", "text": body}); code != 403 {
		t.Fatalf("a note without the cookie: %d", code)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a refused act wrote a note")
	}
	s.login()
	for label, args := range map[string]map[string]any{
		"no topic":                {"text": body},
		"no text":                 {"topic": "Cobros"},
		"blank text":              {"topic": "Cobros", "text": "   \n"},
		"bad ref":                 {"topic": "Cobros", "text": body, "ref": "not a ref"},
		"doc outside the project": {"topic": "Cobros", "text": body, "doc": "../../etc/passwd"},
	} {
		if code, _ := s.act(proj, "notes.add", args); code == 200 {
			t.Errorf("%s was accepted", label)
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a refused note wrote a file")
	}

	// the note is saved: in a file of the project, in the index, and on the page
	if code, got := s.act(proj, "notes.add", map[string]any{"topic": "Cobros", "text": body}); code != 200 {
		t.Fatalf("the note: %d %v", code, got)
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "reintentarse tres veces") {
		t.Fatalf("the topic file: %v %s", err, b)
	}
	if b, _ := os.ReadFile(filepath.Join(proj, "gtt-domain", "notes", "INDEX.md")); !strings.Contains(string(b), "Cobros") {
		t.Errorf("the index does not list the topic: %s", b)
	}
	if code, _ := s.act(proj, "notes.add", map[string]any{"topic": "cobros", "text": "Segunda nota del mismo tema."}); code != 200 {
		t.Fatalf("a second note on the same topic: %d", code)
	}
	if b, _ := os.ReadFile(file); strings.Count(string(b), "\n## ") != 2 {
		t.Errorf("the second note is a second entry of the same topic: %s", b)
	}
	topics := s.notes()
	if len(topics) != 1 || len(topics[0].Entries) != 2 {
		t.Fatalf("the page draws one topic with two notes: %+v", topics)
	}
	var first *noteEntry
	for i := range topics[0].Entries {
		if strings.Contains(topics[0].Entries[i].Text, "reintentarse") {
			first = &topics[0].Entries[i]
		}
	}
	if first == nil || len(first.Flows) != 0 || len(first.Ideas) != 0 {
		t.Fatalf("a note that was not sent is only a note: %+v", first)
	}

	// it is sent to the Inbox: an idea is created, the note stays and names it (what the page does on the second click)
	idea := "Cobros: " + first.Text
	code, got := s.act(proj, "inbox.add", map[string]any{"text": idea})
	ref := regexp.MustCompile(`IDEA-\d+`).FindString(toJSON(got))
	if code != 200 || ref == "" {
		t.Fatalf("the idea: %d %v", code, got)
	}
	if code, got := s.act(proj, "notes.link", map[string]any{"topic": topics[0].Slug, "entry": first.Key, "idea": ref}); code != 200 {
		t.Fatalf("linking the note: %d %v", code, got)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), ref) || !strings.Contains(string(b), "reintentarse") {
		t.Errorf("the note keeps its text and names the idea: %s", b)
	}
	if code, _ := s.act(proj, "notes.link", map[string]any{"topic": topics[0].Slug, "entry": "2000-01-01 00:00", "idea": ref}); code == 200 {
		t.Error("a link to a note that is not there was accepted")
	}
	step := func() noteFlow {
		t.Helper()
		for _, e := range s.notes()[0].Entries {
			if strings.Contains(e.Text, "reintentarse") {
				if len(e.Flows) != 1 {
					t.Fatalf("one way for the idea: %+v", e)
				}
				return e.Flows[0]
			}
		}
		t.Fatal("the note is not on the page")
		return noteFlow{}
	}
	f := step()
	if f.Idea != ref || f.Step != "idea" || f.Turn != "agent" {
		t.Errorf("sent to the Inbox it waits for the agent to triage: %+v", f)
	}

	// the agent triages it and writes the Story that comes out of it: the way follows what GTT already writes
	run := func(script string, args ...string) {
		t.Helper()
		cmd := exec.Command("bash", append([]string{".gtt/scripts/" + script}, args...)...)
		cmd.Dir = proj
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", script, args, err, out)
		}
	}
	setStory := func(status string) {
		t.Helper()
		bl := filepath.Join(proj, "gtt-domain", "backlog.md")
		b, _ := os.ReadFile(bl)
		text := string(b)
		if i := strings.Index(text, "##### STORY-901"); i >= 0 {
			text = text[:i]
		}
		text += "##### STORY-901 — reintentar cobros\n- **Status:** " + status + "\n- **Origin:** " + ref + "\n"
		if err := os.WriteFile(bl, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setStory("Ready")
	run("gtt-inbox.sh", "triage", ref, "--result", "work", "--to", "STORY-901", "--apply")
	f = step()
	if f.Step != "story" || f.State != "planned" || f.Turn != "agent" {
		t.Errorf("triaged with its Story written it waits in the development queue: %+v", f)
	}
	setStory("In Progress")
	f = step()
	if f.Step != "story" || f.State != "in_progress" || f.Turn != "agent" {
		t.Errorf("while the agent builds it: %+v", f)
	}
	setStory("Done")
	f = step()
	if f.Step != "done" || f.State != "done" || f.Turn != "none" {
		t.Errorf("when its Story is done the way ends: %+v", f)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "reintentarse tres veces") {
		t.Errorf("the note is still what the person wrote: %s", b)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
