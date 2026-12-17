package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// gtt_order and gtt_sources: the same data as `gtt order` and `gtt docs list`, in the shape of the other tools, and no way to an act
// of the person.

func mcpWithOrder(t *testing.T, name, lang string) (*fakeBootstrap, *App) {
	t.Helper()
	b, _ := mcpFake(t, name, lang, true)
	for _, n := range []string{"order.show", "source.map"} {
		b.ops[n] = ports.Operation{Version: 1, Who: "any", Effect: "read", Doors: []string{DoorMCP}}
	}
	for _, n := range []string{"sonar.snapshot", "findings.list", "code.map"} {
		o := b.ops[n]
		o.Who, o.Effect, o.Doors = "any", "read", []string{DoorMCP}
		b.ops[n] = o
	}
	// the writing operations are in the catalog and the tools must not reach them
	b.ops["order.set"] = ports.Operation{Version: 1, Who: "human", Effect: "write", HumanAuthority: true, Mutates: true, Doors: []string{DoorSonar}}
	b.caps = append(b.caps, ports.Capability{ID: "order.v1", Version: 1})
	b.results["order.show"] = ok(orderShowJSON)
	b.results["source.map"] = ok(sourceMapJSON)
	return b, mcpApp(t, b)
}

func TestGttOrderAnswersTheOrderOfTheBootstrapInOneLineAndAPage(t *testing.T) {
	b, a := mcpWithOrder(t, "demo", "en")
	ans, d := call(t, a, ToolOrder, MCPArgs{})
	if !strings.Contains(ans.Summary, "4 open Epics, 2 in the person's order, 2 skipped; next STORY-001 in EPIC-001") {
		t.Errorf("summary: %q", ans.Summary)
	}
	if d["sha"] != "aaaa" || d["next"].(map[string]any)["story"] != "STORY-001" || len(d["list"].([]any)) != 2 || d["repo"] != "demo" {
		t.Errorf("%v", d)
	}
	rows := d["epics"].([]any)
	if len(rows) != 4 || rows[3].(map[string]any)["can_start"] != false || rows[3].(map[string]any)["why_not"].([]any)[0] != "depends:EPIC-004" {
		t.Errorf("rows: %v", rows)
	}
	if d["page"].(map[string]any)["total"].(float64) != 4 {
		t.Errorf("page: %v", d["page"])
	}
	for _, r := range b.requests {
		if r.Apply || r.ConfirmedByHuman || r.Operation == "order.set" {
			t.Errorf("a tool that only reads sent %+v", r)
		}
	}
}

func TestGttOrderPagesAtFifty(t *testing.T) {
	b, a := mcpWithOrder(t, "big", "en")
	var rows []string
	for i := 1; i <= 120; i++ {
		rows = append(rows, fmt.Sprintf(`{"ref":"EPIC-%03d","title":"E","pos":%d,"via":"backlog","listed":false,"lane":"main","can_start":true,"why_not":[],"next_story":null}`, i, i))
	}
	b.results["order.show"] = ok(`{"list":[],"sha":"x","next":null,"epics":[` + strings.Join(rows, ",") + `]}`)
	ans, d := call(t, a, ToolOrder, MCPArgs{Limit: 500})
	if len(d["epics"].([]any)) != 50 || d["page"].(map[string]any)["more"] != true || !strings.Contains(ans.Summary, "nothing can start now") {
		t.Errorf("%v %q", d["page"], ans.Summary)
	}
	_, d = call(t, a, ToolOrder, MCPArgs{Offset: 100})
	if len(d["epics"].([]any)) != 20 {
		t.Errorf("last page: %v", d["page"])
	}
}

func TestGttSourcesAnswersTheMapAndFiltersByStateAndEpic(t *testing.T) {
	_, a := mcpWithOrder(t, "demo", "en")
	ans, d := call(t, a, ToolSources, MCPArgs{})
	if !strings.Contains(ans.Summary, "2 documents (0 pending, 1 not registered, 1 changed)") {
		t.Errorf("summary: %q", ans.Summary)
	}
	docs := d["documents"].([]any)
	if len(docs) != 2 || docs[0].(map[string]any)["id"] != "ARQ-01" || docs[0].(map[string]any)["epics"].([]any)[0].(map[string]any)["via"] != "design" {
		t.Errorf("%v", docs)
	}
	_, d = call(t, a, ToolSources, MCPArgs{State: "SIN-REGISTRAR"})
	if len(d["documents"].([]any)) != 1 {
		t.Errorf("state: %v", d["documents"])
	}
	_, d = call(t, a, ToolSources, MCPArgs{Epic: "epic-109"})
	if len(d["documents"].([]any)) != 1 || d["documents"].([]any)[0].(map[string]any)["id"] != "ARQ-01" {
		t.Errorf("epic: %v", d["documents"])
	}
	if _, err := a.MCPCall(context.Background(), ToolSources, MCPArgs{State: "mine"}); err == nil {
		t.Error("an unknown state is a misuse of the tool")
	}
}

func TestGttOrderAndSourcesOnAnOlderBootstrapSayWhichReleaseIsNeeded(t *testing.T) {
	b, _ := mcpFake(t, "old", "es", true) // 1.26: findings and code, no order, no document map
	a := mcpApp(t, b)
	for _, tool := range []string{ToolOrder, ToolSources} {
		ans, d := call(t, a, tool, MCPArgs{})
		if d["supported"] != false || d["needs_bootstrap"] != "1.40" || !strings.Contains(ans.Summary, "1.40") {
			t.Errorf("%s: %q %v", tool, ans.Summary, d)
		}
	}
	for _, r := range b.requests {
		if r.Operation == "order.show" || r.Operation == "source.map" {
			t.Errorf("an operation the Bootstrap does not declare was asked for: %s", r.Operation)
		}
	}
}

func TestNeitherToolReachesAnActOfThePerson(t *testing.T) {
	b, a := mcpWithOrder(t, "demo", "en")
	table := MCPToolTable()
	if got := table[ToolOrder]; len(got) != 1 || got[0] != "order.show" {
		t.Errorf("gtt_order reaches %v", got)
	}
	if got := table[ToolSources]; len(got) != 1 || got[0] != "source.map" {
		t.Errorf("gtt_sources reaches %v", got)
	}
	mine := map[string][]string{ToolOrder: table[ToolOrder], ToolSources: table[ToolSources]}
	if problems := MCPTableProblems(mine, b.ops, false); len(problems) > 0 {
		t.Errorf("%v", problems)
	}
	n := len(b.requests)
	for _, op := range []string{"order.set", "source.add", "source.adopt", "source.use", "source.hide", "order.ask"} {
		for _, tool := range []string{ToolOrder, ToolSources} {
			if err := a.mcpRun(context.Background(), b, tool, op, nil, nil); err == nil || len(b.requests) != n {
				t.Errorf("%s reached %s: %v", tool, op, err)
			}
		}
	}
	// the other tools do not reach them either, and gtt_order may not borrow the map nor the other way round
	if err := a.mcpRun(context.Background(), b, ToolOrder, "source.map", nil, nil); err == nil {
		t.Error("gtt_order read the document map")
	}
	if err := a.mcpRun(context.Background(), b, ToolEpic, "order.show", nil, nil); err == nil {
		t.Error("gtt_epic read the order")
	}
	// a catalog that tried to open order.set to the agent's door: still unreachable
	o := b.ops["order.set"]
	o.Doors = []string{DoorMCP, DoorSonar}
	b.ops["order.set"] = o
	if DoorAllows(b.ops, DoorMCP, "order.set") {
		t.Error("the agent's door reaches an operation of the person")
	}
}
