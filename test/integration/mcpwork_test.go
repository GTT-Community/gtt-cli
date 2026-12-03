package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The agent's work through `gtt mcp`, against the real Bootstrap on a demo project: a Story defined, added and moved, a question
// opened, a plan of a run prepared - and what it must never reach. Each act is in the journal with the door and the client's name.

func (s *mcpSession) try(tool string, args map[string]any) (bool, string, map[string]any) {
	s.t.Helper()
	res, err := s.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return false, err.Error(), nil
	}
	var m map[string]any
	if len(res.Content) == 2 {
		_ = json.Unmarshal([]byte(res.Content[1].(*mcp.TextContent).Text), &m)
	}
	return !res.IsError, res.Content[0].(*mcp.TextContent).Text, m
}

func TestMCPWorkAgainstTheDemoProject(t *testing.T) {
	if !strings.Contains(read(t, pristine, ".gtt/contract/operations.json"), `"story.set"`) {
		t.Skip("this Bootstrap does not offer the agent's work")
	}
	p := demoProject(t)
	s := startMCP(t, p, p)
	backlog := func() string { return read(t, p, "gtt-domain/backlog.md") }

	ok, line, data := s.try("gtt_story_set", map[string]any{"ref": "STORY-003", "fields": map[string]any{"Estimate": "3h", "Done when": "`pytest tests/test_rules.py` passes and R-1 holds"}})
	if !ok || data["ok"] != true || !strings.Contains(backlog(), "- **Estimate:** 3h") {
		t.Fatalf("story_set: %v %s %v", ok, line, data)
	}
	if ok, line, _ := s.try("gtt_story_set", map[string]any{"ref": "EPIC-002", "fields": map[string]any{"Goal": "mine"}}); ok || !strings.Contains(line, "Epic") && !strings.Contains(line, "not a Story") {
		t.Errorf("an Epic must be refused, with its reason: %v %s", ok, line)
	}
	before := backlog()
	if ok, _, _ := s.try("gtt_story_set", map[string]any{"ref": "STORY-003", "sha": "stale", "fields": map[string]any{"Estimate": "9h"}}); ok || backlog() != before {
		t.Error("a block that changed since it was read must be refused and nothing written")
	}
	ok, line, data = s.try("gtt_story_add", map[string]any{"epic": "EPIC-001", "title": "Retry the sync", "estimate": "2h", "implements": "design/EPIC-001#F-3", "done_when": "`pytest tests/test_retry.py` passes"})
	if !ok || data["ref"] != "STORY-010" || !strings.Contains(backlog(), "##### STORY-010 — Retry the sync") {
		t.Fatalf("story_add: %v %s %v", ok, line, data)
	}
	ok, line, _ = s.try("gtt_ask", map[string]any{"type": "money", "header": "Billing in v1", "question": "Manual billing with an invoice in v1?",
		"context": "A decision for the person who was not in the session: what is being decided and what it unblocks.", "why": "Decides if online billing enters v1.",
		"options": []string{"Yes, manual with invoice | I build the invoice flow.", "No, online billing from v1 | I add the payment provider first."}, "recommended": 1, "blocks": "STORY-009"})
	if !ok {
		t.Fatalf("ask: %s", line)
	}
	if ok, line, _ := s.try("gtt_ask", map[string]any{"type": "money", "header": "x", "question": "Badly made?", "context": "c", "why": "w", "options": []string{"only one"}, "recommended": 1}); ok {
		t.Errorf("a question the rules refuse must come back as an error: %s", line)
	}
	ok, line, data = s.try("gtt_run_plan", map[string]any{"slug": "record-the-env", "what": "Records which versions are installed", "why": "STORY-003", "changes": "none",
		"steps": []map[string]string{{"title": "List versions", "command": "python3 --version"}}, "next": "Read the output"})
	if !ok || data["ok"] != true || !strings.Contains(line, "RUN-") {
		t.Fatalf("run_plan: %v %s %v", ok, line, data)
	}
	_, _, queue := s.try("gtt_queue", nil)
	if queue == nil || queue["queue"] == nil {
		t.Errorf("queue: %v", queue)
	}

	journal := read(t, p, ".gtt/local/activity.jsonl")
	for _, op := range []string{"story.set", "story.add", "pending.ask", "run.plan"} {
		found := false
		for _, l := range strings.Split(journal, "\n") {
			var e map[string]any
			if json.Unmarshal([]byte(l), &e) == nil && e["op"] == op && e["via"] == "mcp" && e["ade"] == "it" && e["actor"] == "agent" {
				found = true
			}
		}
		if !found {
			t.Errorf("the journal has no line of %s with the door mcp and the ADE", op)
		}
	}
	if strings.Contains(journal, "Retry the sync") || strings.Contains(journal, "invoice") {
		t.Error("the journal keeps what was written")
	}

	// never an act of the person: no tool of the list names one, and with the proof of the person asked for, the work needs none
	tools, _ := s.cs.ListTools(context.Background(), nil)
	for _, tl := range tools.Tools {
		if strings.ContainsAny(tl.Name, " ") || strings.Contains(tl.Name, "approve") || strings.Contains(tl.Name, "promote") || strings.Contains(tl.Name, "freeze") {
			t.Errorf("%s", tl.Name)
		}
	}
	if err := os.MkdirAll(filepath.Join(p, ".gtt", "local"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, ".gtt", "local", "human-proof.json"), []byte(`{"schema":1,"key_id":"x","pass":{"rounds":1000,"salt":"aa","hash":"00"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, line, _ := s.try("gtt_story_set", map[string]any{"ref": "STORY-006", "fields": map[string]any{"Estimate": "2h"}}); !ok {
		t.Errorf("with the proof of the person asked for, the agent's work still goes: %s", line)
	}
}
