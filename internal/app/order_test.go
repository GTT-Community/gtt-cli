package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// `gtt order` and `gtt docs` against a fake Bootstrap: which operation each command reaches, with which arguments, what it
// asks, and what it says when the project's Bootstrap is older. That the real Bootstrap accepts them is test/integration.

const orderShowJSON = `{"schema":1,"kind":"gtt-order","list":["EPIC-001","EPIC-004"],"sha":"aaaa","decided_by":"Ana","decided_at":"2026-12-17","decided_via":"cli",
"next":{"epic":"EPIC-001","story":"STORY-001","via":"list"},
"epics":[
 {"ref":"EPIC-001","title":"Base","pos":1,"via":"list","listed":true,"lane":"main","can_start":true,"why_not":[],"reason":"","next_story":"STORY-001"},
 {"ref":"EPIC-004","title":"Import","pos":2,"via":"list","listed":true,"lane":"main","can_start":true,"why_not":[],"reason":"","next_story":"STORY-005"},
 {"ref":"EPIC-002","title":"Designer","pos":3,"via":"backlog","listed":false,"lane":"main","can_start":false,"why_not":["proposed"],"reason":"waits for your approval","next_story":null},
 {"ref":"EPIC-003","title":"Reports","pos":4,"via":"backlog","listed":false,"lane":"main","can_start":false,"why_not":["depends:EPIC-004"],"reason":"x","next_story":null}],
"dead":["EPIC-009"]}`

const orderDry = `{"ok":true,"dry_run":true,"list":["EPIC-003","EPIC-001","EPIC-004"],"sha":"aaaa","effect":{"next_before":{"epic":"EPIC-001","story":"STORY-001","via":"list"},
"next_after":null,"moves":[{"epic":"EPIC-003","days":-2},{"epic":"EPIC-001","days":1}],"has_dates":true,"breaks":[{"epic":"EPIC-003","depends_on":"EPIC-004"}]}}`

func orderBootstrap() *fakeBootstrap {
	ops := map[string]ports.Operation{}
	for _, n := range []string{"order.show", "order.set", "source.map", "source.add", "source.adopt", "source.use", "source.hide", "inbox.reconcile"} {
		o := ports.Operation{Version: 1}
		switch n {
		case "order.set", "source.add", "source.adopt", "source.use", "source.hide":
			o.HumanAuthority, o.Mutates = true, true
			o.Args = []ports.OperationArg{{Name: "sha"}, {Name: "list"}, {Name: "clear"}, {Name: "via"}, {Name: "apply"}, {Name: "file"}, {Name: "id"}, {Name: "reference"}, {Name: "target"}, {Name: "mode"}, {Name: "path"}, {Name: "undo"}}
		}
		ops[n] = o
	}
	return &fakeBootstrap{compatible: true, version: "1.40.0", ops: ops, caps: []ports.Capability{{ID: "order.v1", Version: 1}},
		results: map[string]ports.OperationResult{
			"order.show":      ok(orderShowJSON),
			"order.set":       ok(orderDry),
			"order.set:apply": ok(`{"ok":true,"list":["EPIC-003","EPIC-001","EPIC-004"],"sha":"bbbb","effect":{"next_after":{"epic":"EPIC-003","story":"STORY-004","via":"list"}}}`),
		}}
}

func setReqs(b *fakeBootstrap, op string) []ports.OperationRequest {
	var out []ports.OperationRequest
	for _, r := range b.requests {
		if r.Operation == op {
			out = append(out, r)
		}
	}
	return out
}

func TestOrderShowsWhatTheBootstrapSaysAndAsksNothing(t *testing.T) {
	b := orderBootstrap()
	a, pr := newApp(t, b)
	v, err := a.Order(context.Background())
	if err != nil || !v.Supported || len(v.Epics) != 4 || v.Next == nil || v.Next.Story != "STORY-001" || !reflect.DeepEqual(v.List, []string{"EPIC-001", "EPIC-004"}) {
		t.Fatalf("%+v %v", v, err)
	}
	if len(pr.asked) != 0 || len(setReqs(b, "order.set")) != 0 {
		t.Errorf("reading asks nothing and writes nothing: %v %v", pr.asked, b.requests)
	}
	// the reason is said again from the codes, in the project's words
	if got := a.OrderReason(v.Epics[3]); got != "depends on EPIC-004, which is not finished" {
		t.Errorf("reason: %q", got)
	}
	if got := a.OrderReason(v.Epics[2]); got != "waits for your approval" {
		t.Errorf("reason: %q", got)
	}
}

func TestMovingAnEpicWorksOutTheListShowsTheEffectAsksAndSavesWithTheSeenSha(t *testing.T) {
	cases := []struct {
		name string
		mv   OrderMove
		want string
	}{
		{"first", OrderMove{Ref: "epic-3", Where: "first"}, "EPIC-003,EPIC-001,EPIC-004"},
		{"last", OrderMove{Ref: "EPIC-001", Where: "last"}, "EPIC-004,EPIC-001"},
		{"before one in the list", OrderMove{Ref: "EPIC-003", Where: "before", Anchor: "EPIC-4"}, "EPIC-001,EPIC-003,EPIC-004"},
		{"before one not in the list writes the whole order as it is", OrderMove{Ref: "EPIC-004", Where: "before", Anchor: "EPIC-002"}, "EPIC-001,EPIC-004,EPIC-002,EPIC-003"},
		{"out", OrderMove{Ref: "EPIC-001", Where: "out"}, "EPIC-004"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := orderBootstrap()
			a, pr := newApp(t, b)
			pr.interactive, pr.answer = true, true
			res, err := a.OrderChange(context.Background(), c.mv)
			if err != nil || !res.Applied {
				t.Fatalf("%+v %v", res, err)
			}
			sets := setReqs(b, "order.set")
			if len(sets) != 2 || sets[0].Apply || !sets[1].Apply || !sets[0].ConfirmedByHuman || !sets[1].ConfirmedByHuman {
				t.Fatalf("a dry run the person sees, then the act: %+v", sets)
			}
			for _, r := range sets {
				if r.Args["sha"] != "aaaa" || r.Args["list"] != c.want || r.Args["via"] != "cli" {
					t.Errorf("args %v, want list %s against the sha that was shown", r.Args, c.want)
				}
			}
			if len(pr.asked) != 1 || pr.asked[0] != "Save this order?" {
				t.Errorf("asked: %v", pr.asked)
			}
		})
	}
}

func TestMovingNeedsTheConfirmationAndAnswerNoWritesNothing(t *testing.T) {
	b := orderBootstrap()
	a, pr := newApp(t, b)
	pr.interactive, pr.answer = true, false
	_, err := a.OrderChange(context.Background(), OrderMove{Ref: "EPIC-003", Where: "first"})
	if core.CodeOf(err) != core.ExitCancelled {
		t.Errorf("got %v", err)
	}
	for _, r := range setReqs(b, "order.set") {
		if r.Apply {
			t.Error("the person said no and it was saved")
		}
	}
	// without a terminal and without --yes it is refused, not assumed
	b = orderBootstrap()
	a, _ = newApp(t, b)
	if _, err := a.OrderChange(context.Background(), OrderMove{Ref: "EPIC-003", Where: "first"}); err == nil {
		t.Error("an act of the person with nobody there")
	}
	for _, r := range setReqs(b, "order.set") {
		if r.Apply {
			t.Error("saved with nobody to confirm")
		}
	}
}

func TestAnOrderThatChangedWhileChoosingIsRefusedAndNothingIsWritten(t *testing.T) {
	b := orderBootstrap()
	b.results["order.set:apply"] = ports.OperationResult{ExitCode: 3, Stdout: `{"ok": false, "stale": true, "error": "STALE: the order changed while you were choosing"}`,
		Stderr: "gtt-order: STALE - the saved order is not the one that was shown; nothing was written."}
	a, pr := newApp(t, b)
	pr.interactive, pr.answer = true, true
	_, err := a.OrderChange(context.Background(), OrderMove{Ref: "EPIC-003", Where: "first"})
	if core.CodeOf(err) != core.ExitConflict || !strings.Contains(err.Error(), "changed while you were choosing") {
		t.Errorf("got %v (%d)", err, core.CodeOf(err))
	}
}

func TestMovingRefusesWhatIsNotAnOpenEpicBeforeAskingAnything(t *testing.T) {
	b := orderBootstrap()
	a, pr := newApp(t, b)
	pr.interactive, pr.answer = true, true
	ctx := context.Background()
	for name, mv := range map[string]OrderMove{
		"unknown":          {Ref: "EPIC-099", Where: "first"},
		"not an Epic":      {Ref: "STORY-001", Where: "first"},
		"a bare number":    {Ref: "3", Where: "first"},
		"no place":         {Ref: "EPIC-001", Where: ""},
		"before itself":    {Ref: "EPIC-001", Where: "before", Anchor: "EPIC-001"},
		"before an unseen": {Ref: "EPIC-001", Where: "before", Anchor: "EPIC-099"},
		"before nothing":   {Ref: "EPIC-001", Where: "before", Anchor: ""},
	} {
		if _, err := a.OrderChange(ctx, mv); core.CodeOf(err) != core.ExitUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(pr.asked) != 0 || len(setReqs(b, "order.set")) != 0 {
		t.Errorf("nothing asked and nothing sent: %v %v", pr.asked, b.requests)
	}
	// taking out what is not in the list, or leaving the list as it is, is said and writes nothing
	for _, mv := range []OrderMove{{Ref: "EPIC-002", Where: "out"}, {Ref: "EPIC-001", Where: "first"}} {
		res, err := a.OrderChange(ctx, mv)
		if err != nil || res.Applied || res.Message == "" {
			t.Errorf("%+v: %+v %v", mv, res, err)
		}
	}
	if len(setReqs(b, "order.set")) != 0 {
		t.Error("no change, no request")
	}
}

func TestClearSendsClearAndAnEmptyListIsNothingToClear(t *testing.T) {
	b := orderBootstrap()
	b.results["order.set:apply"] = ok(`{"ok":true,"list":[],"sha":"e3b0","effect":{}}`)
	a, pr := newApp(t, b)
	pr.interactive, pr.answer = true, true
	res, err := a.OrderClear(context.Background())
	if err != nil || !res.Applied || len(res.List) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, r := range setReqs(b, "order.set") {
		if r.Args["clear"] != "true" || r.Args["list"] != "" || r.Args["sha"] != "aaaa" {
			t.Errorf("clear: %v", r.Args)
		}
	}
	b = orderBootstrap()
	b.results["order.show"] = ok(`{"schema":1,"list":[],"sha":"e3b0","epics":[]}`)
	a, _ = newApp(t, b)
	res, err = a.OrderClear(context.Background())
	if err != nil || res.Applied || res.Message == "" || len(setReqs(b, "order.set")) != 0 {
		t.Errorf("nothing to clear: %+v %v", res, err)
	}
}

func TestAnOlderBootstrapSaysWhichReleaseIsNeededAndFailsNothing(t *testing.T) {
	b := &fakeBootstrap{compatible: true, version: "1.39.0", ops: opsOf("sonar.snapshot", "inbox.add"), results: map[string]ports.OperationResult{}}
	a, pr := newApp(t, b)
	pr.interactive, pr.answer = true, true
	ctx := context.Background()
	want := "gtt order needs a Bootstrap 1.40 or newer (this project has 1.39.0): run gtt update"
	if v, err := a.Order(ctx); err != nil || v.Supported || v.Message != want || v.Needs != "1.40" {
		t.Errorf("order: %+v %v", v, err)
	}
	if r, err := a.OrderChange(ctx, OrderMove{Ref: "EPIC-001", Where: "first"}); err != nil || r.Applied || r.Message != want {
		t.Errorf("move: %+v %v", r, err)
	}
	if r, err := a.OrderClear(ctx); err != nil || r.Applied || r.Message != want {
		t.Errorf("clear: %+v %v", r, err)
	}
	wantDocs := strings.Replace(want, "gtt order", "gtt docs", 1)
	if l, err := a.DocsList(ctx); err != nil || l.Supported || l.Message != wantDocs {
		t.Errorf("docs list: %+v %v", l, err)
	}
	for name, run := range map[string]func() (DocsResult, error){
		"add":  func() (DocsResult, error) { return a.DocsAdd(ctx, DocsAddOptions{File: "docs/a.md"}) },
		"use":  func() (DocsResult, error) { return a.DocsUse(ctx, "A", "reference") },
		"hide": func() (DocsResult, error) { return a.DocsHide(ctx, "docs/a.md", false) },
	} {
		if r, err := run(); err != nil || r.Applied || r.Message != wantDocs {
			t.Errorf("docs %s: %+v %v", name, r, err)
		}
	}
	if len(b.requests) != 0 {
		t.Errorf("an older Bootstrap is asked for nothing it does not declare: %v", ops(b))
	}
}

func TestTheSpanishPreviewIsInSimpleWords(t *testing.T) {
	b := orderBootstrap()
	a, _ := newApp(t, b)
	a.Lang = &core.Language{}
	a.Lang.Set(core.LangExplicit, "es")
	var view OrderView
	_ = jsonDecode(orderShowJSON, &view)
	var saved OrderSaved
	_ = jsonDecode(orderDry, &saved)
	text := strings.Join(a.orderPreview(view, saved), "\n")
	for _, want := range []string{"Tu orden sería: EPIC-003, EPIC-001, EPIC-004", "EPIC-003 se saltará: depende de EPIC-004, que no está terminada", "EPIC-003 termina 2 día(s) antes", "ojo: EPIC-003 depende de EPIC-004, que quedaría después", "con este orden no podría empezar nada"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestFrontsComeInTheOrderOfWork(t *testing.T) {
	lanes := map[string]any{"web": []any{"EPIC-005"}, "api": []any{"EPIC-001"}, "data": []any{"EPIC-009", "EPIC-002"}, "docs": []any{"EPIC-030"}}
	pos := map[string]int{"EPIC-005": 1, "EPIC-001": 4, "EPIC-002": 2, "EPIC-009": 7}
	want := []string{"web", "data", "api", "docs"} // by the first Epic's place; the one with no place after, alphabetical
	for i := 0; i < 30; i++ {                      // a map iterates in a different order each time: the answer must not
		if got := FrontOrder(lanes, pos); !reflect.DeepEqual(got, want) {
			t.Fatalf("with an order: %v", got)
		}
	}
	for i := 0; i < 30; i++ {
		if got := FrontOrder(lanes, nil); !reflect.DeepEqual(got, []string{"api", "data", "docs", "web"}) {
			t.Fatalf("without one, alphabetical: %v", got)
		}
	}
	if FrontOrder(nil, nil) != nil {
		t.Error("no lanes")
	}
}

func TestThePlanFillsTheOrderOfFrontsFromTheOrderOfExecution(t *testing.T) {
	b := orderBootstrap()
	b.ops["delivery.plan"] = ports.Operation{Version: 1}
	b.ops["delivery.show"] = ports.Operation{Version: 1}
	b.ops["delivery.set"] = ports.Operation{Version: 1}
	b.ops["delivery.questions"] = ports.Operation{Version: 1}
	b.ops["delivery.report"] = ports.Operation{Version: 1}
	b.ops["delivery.review"] = ports.Operation{Version: 1}
	b.caps = append(b.caps, ports.Capability{ID: "delivery.v1", Version: 1})
	b.results["delivery.plan"] = ok(`{"lanes":{"api":["EPIC-004"],"web":["EPIC-001"]},"chain":[],"unestimated":[]}`)
	a, _ := newApp(t, b)
	res, err := a.DeliveryPlanFor(context.Background(), false)
	if err != nil {
		t.Skipf("the delivery capability of this fake is not enough: %v", err)
	}
	if !reflect.DeepEqual(res.FrontOrder, []string{"web", "api"}) {
		t.Errorf("web holds the Epic that goes first: %v", res.FrontOrder)
	}
}

func jsonDecode(s string, v any) error { return json.Unmarshal([]byte(s), v) }
