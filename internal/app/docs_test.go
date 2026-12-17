package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GTT-Community/gtt-cli/internal/core"
)

const sourceMapJSON = `{"schema":1,"kind":"gtt-source-map","counts":{"con-epicas":1,"sin-registrar":1},"hidden":[],
"documents":[{"id":"ARQ-01","path":"input/ARQ-01.md","title":"Arch","state":"con-epicas","changed":true,"kind":"md","bytes":10,"use":"build","epics":[{"ref":"EPIC-109","via":"design","vias":["design"]}]},
{"id":null,"path":"docs/NEW.md","title":"New","state":"sin-registrar","changed":false,"kind":"md","bytes":3,"suggested_id":"NEW","epics":[]}]}`

func docsBootstrap() *fakeBootstrap {
	b := orderBootstrap()
	b.results["source.map"] = ok(sourceMapJSON)
	for _, op := range []string{"source.adopt", "source.add", "source.use", "source.hide"} {
		b.results[op] = ok("gtt-source: dry run\n(dry run - nothing written; re-run with --apply)")
		b.results[op+":apply"] = ok("gtt-source: done")
	}
	return b
}

func TestDocsListReadsTheMapAndWritesNothing(t *testing.T) {
	b := docsBootstrap()
	a, pr := newApp(t, b)
	l, err := a.DocsList(context.Background())
	if err != nil || !l.Supported || len(l.Documents) != 2 || l.Documents[0].Epics[0].Ref != "EPIC-109" || !l.Documents[0].Changed {
		t.Fatalf("%+v %v", l, err)
	}
	if got := a.DocStateLabel("con-epicas"); got != "with Epics" {
		t.Errorf("label: %s", got)
	}
	a.Lang = &core.Language{}
	a.Lang.Set(core.LangExplicit, "es")
	if got := a.DocStateLabel("sin-registrar"); got != "sin registrar" {
		t.Errorf("label: %s", got)
	}
	if len(pr.asked) != 0 || len(b.requests) != 1 || b.requests[0].Operation != "source.map" || b.requests[0].Apply {
		t.Errorf("only the map is read: %v", ops(b))
	}
}

func TestDocsActsAreTheOnesOfThePersonWithDryRunConfirmationAndApply(t *testing.T) {
	ctx := context.Background()
	check := func(name string, b *fakeBootstrap, wantOp string, want map[string]string) {
		t.Helper()
		reqs := setReqs(b, wantOp)
		if len(reqs) != 2 || reqs[0].Apply || !reqs[1].Apply || !reqs[0].ConfirmedByHuman || !reqs[1].ConfirmedByHuman {
			t.Fatalf("%s: a dry run, then the act: %+v", name, reqs)
		}
		for k, v := range want {
			if reqs[1].Args[k] != v {
				t.Errorf("%s: %s = %q, want %q (%v)", name, k, reqs[1].Args[k], v, reqs[1].Args)
			}
		}
		if len(reqs[1].Args) != len(want) {
			t.Errorf("%s: arguments %v, want exactly %v", name, reqs[1].Args, want)
		}
	}
	run := func(f func(a *App) (DocsResult, error)) *fakeBootstrap {
		b := docsBootstrap()
		a, pr := newApp(t, b)
		pr.interactive, pr.answer = true, true
		res, err := f(a)
		if err != nil || !res.Applied || res.Message != "" {
			t.Fatalf("%+v %v", res, err)
		}
		return b
	}
	b := run(func(a *App) (DocsResult, error) {
		return a.DocsAdd(ctx, DocsAddOptions{File: filepath.Join(a.Cwd, "docs", "NEW.md"), ID: "NEW", Reference: true})
	})
	check("add in place", b, "source.adopt", map[string]string{"file": "docs/NEW.md", "id": "NEW", "reference": "true", "via": "cli"})
	b = run(func(a *App) (DocsResult, error) {
		return a.DocsAdd(ctx, DocsAddOptions{File: "docs/NEW.md", Copy: true})
	})
	check("add a copy", b, "source.add", map[string]string{"file": "docs/NEW.md", "via": "cli"})
	b = run(func(a *App) (DocsResult, error) { return a.DocsUse(ctx, "ARQ-01", "reference") })
	check("use", b, "source.use", map[string]string{"target": "ARQ-01", "mode": "reference"})
	b = run(func(a *App) (DocsResult, error) { return a.DocsHide(ctx, "docs/NEW.md", false) })
	check("hide", b, "source.hide", map[string]string{"path": "docs/NEW.md"})
	b = run(func(a *App) (DocsResult, error) { return a.DocsHide(ctx, "docs/NEW.md", true) })
	check("unhide", b, "source.hide", map[string]string{"path": "docs/NEW.md", "undo": "true"})
}

func TestDocsRefuseWhatIsNotUsableBeforeAskingAnything(t *testing.T) {
	b := docsBootstrap()
	a, pr := newApp(t, b)
	pr.interactive, pr.answer = true, true
	ctx := context.Background()
	if _, err := a.DocsAdd(ctx, DocsAddOptions{File: ""}); core.CodeOf(err) != core.ExitUsage {
		t.Errorf("no file: %v", err)
	}
	for _, id := range []string{"-x", "a b", "../x", "A;B", strings.Repeat("A", 70)} {
		if _, err := a.DocsAdd(ctx, DocsAddOptions{File: "docs/a.md", ID: id}); core.CodeOf(err) != core.ExitUsage {
			t.Errorf("id %q: %v", id, err)
		}
	}
	if _, err := a.DocsUse(ctx, "ARQ-01", "maybe"); core.CodeOf(err) != core.ExitUsage {
		t.Errorf("mode: %v", err)
	}
	if len(pr.asked) != 0 || len(b.requests) != 0 {
		t.Errorf("nothing asked, nothing sent: %v %v", pr.asked, ops(b))
	}
	// a person who says no writes nothing
	pr.answer = false
	if _, err := a.DocsUse(ctx, "ARQ-01", "build"); core.CodeOf(err) != core.ExitCancelled {
		t.Errorf("no: %v", err)
	}
	for _, r := range b.requests {
		if r.Apply {
			t.Error("applied after a no")
		}
	}
}
