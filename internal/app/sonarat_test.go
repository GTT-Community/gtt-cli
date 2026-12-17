package app

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The page without the person's cookie (what every link from the chat opens) is drawn from the snapshot as it is, not from the
// `{"snapshot": ...}` the page's payload wraps it in: wrapped, the Bootstrap's renderer found no repo and drew an empty page.
func TestStaticPageIsDrawnFromTheBareSnapshot(t *testing.T) {
	s := serveFixture(t, true)
	var seen []map[string]any
	s.srv.Render = func(_ context.Context, served bool, files []string, out string) error {
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("a render file is JSON: %v", err)
			}
			seen = append(seen, doc)
		}
		return os.WriteFile(out, []byte(`<html><head><meta http-equiv="Content-Security-Policy" content="default-src 'none'"></head><body>x</body></html>`), 0o644)
	}
	if resp, _ := s.do("GET", "/", "", nil); resp.StatusCode != 200 {
		t.Fatalf("the page without a cookie: %d", resp.StatusCode)
	}
	if len(seen) != 1 || seen[0]["schema"] != "sonar.v1" || seen[0]["snapshot"] != nil {
		t.Fatalf("the renderer must receive the snapshot itself (schema sonar.v1), got %v", seen)
	}
}

func TestEnterLandsOnTheCardAskedForAndNowhereElse(t *testing.T) {
	s := serveFixture(t, true)
	try := func(at string) (int, string) {
		code := MintSonarCode(s.srv.Secret, s.clk.now())
		resp, _ := s.do("GET", "/enter?code="+code+"&view=plan&at="+url.QueryEscape(at), "", nil)
		return resp.StatusCode, resp.Header.Get("Location")
	}
	if st, loc := try("view=inbox&card=PROP-042"); st != 302 || loc != "/#/view=inbox&card=PROP-042" {
		t.Errorf("the card: %d %s", st, loc)
	}
	if st, loc := try("view=plan&n=ASK-7&at=need-ASK-7"); st != 302 || loc != "/#/view=plan&n=ASK-7&at=need-ASK-7" {
		t.Errorf("the very question: %d %s", st, loc)
	}
	// Anything that is not a place of the page falls back to the plain view: never a path, a host, a scheme or a second fragment.
	for _, bad := range []string{"//evil.example/", "http://evil.example", "view=inbox#/x", "view=inbox&card=../../x", "/view=plan", "javascript:1", "view=inbox&card=" + strings.Repeat("A", 700), "view=Plan"} {
		st, loc := try(bad)
		if st != 302 || loc != "/#/view=plan" {
			t.Errorf("%q must not be followed: %d %s", bad, st, loc)
		}
	}
}

func TestSonarPlaceOfNamesTheSamePlacesAsTheLinkHelper(t *testing.T) {
	root := t.TempDir()
	pending := filepath.Join(root, "gtt-domain", "pending")
	if err := os.MkdirAll(pending, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pending, "REV-065.md"), []byte("# REV-065 · Revisión · PROP-042\n\ntítulo\nRespuesta:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pending, "REV-066.md"), []byte("# REV-066 · Revisión · PROP-043\n\ntítulo\nRespuesta: 1\nAtendida: 2026-12-04\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{Cwd: root}
	for ref, want := range map[string]string{
		"PROP-042":                 "view=inbox&card=PROP-042",
		"IDEA-3":                   "view=inbox&card=IDEA-3",
		"EPIC-110":                 "view=backlog&q=EPIC-110",
		"STORY-4a":                 "view=backlog&q=STORY-4a",
		"REV-65":                   "view=plan&n=REV-065&at=need-REV-065", // a review that waits opens its own card, the one with the options
		"REV-66":                   "view=inbox&card=PROP-043",            // answered: the entry's page is where it is
		"REV-9":                    "view=inbox",
		"ASK-7":                    "view=plan&n=ASK-7&at=need-ASK-7",
		"ADR-005":                  "view=design&dt=adr",
		"GAP-3":                    "view=health&hq=GAP-3",
		"GOV-MODULE":               "view=health&hq=GOV-MODULE",
		"(PROP-042)":               "view=inbox&card=PROP-042",
		"view=inbox&card=PROP-042": "view=inbox&card=PROP-042",
	} {
		got, ok := a.sonarPlaceOf(ref, []string{root})
		if !ok || got != want {
			t.Errorf("%s: got %q ok=%v, want %q", ref, got, ok, want)
		}
	}
	if _, ok := a.sonarPlaceOf("rm -rf /", []string{root}); ok {
		t.Error("a sentence is not a place")
	}
	if got, _ := a.sonarPlaceOf("PROP-042", []string{root, "/other"}); !strings.Contains(got, "&repo=") {
		t.Errorf("with several projects the one asked for is named: %q", got)
	}
}

// A place written as a route is taken as it is when the server accepts it, and otherwise without what the page remembers about
// what is open (`open`, `shut`, `qe`), in that order, until it does. Never anything else is cut.
func TestALongRouteGivesUpWhatIsOpenAndNothingElse(t *testing.T) {
	a := &App{}
	long := strings.Repeat("EPIC-110,", 80)
	for name, c := range map[string]struct {
		at   string
		want string
		ok   bool
	}{
		"fits":                   {"view=backlog&q=EPIC-110&open=EPIC-110", "view=backlog&q=EPIC-110&open=EPIC-110", true},
		"too long, open goes":    {"view=backlog&q=EPIC-110&open=" + long + "&by=document", "view=backlog&q=EPIC-110&by=document", true},
		"too long, shut goes":    {"view=backlog&q=STORY-4&shut=" + long + long, "view=backlog&q=STORY-4", true},
		"qe goes last":           {"view=backlog&q=EPIC-1&open=" + long + "&qe=" + long + "&g=doc", "view=backlog&q=EPIC-1&g=doc", true},
		"too many, none of them": {"view=backlog&a=1&b=2&c=3&d=4&e=5&f=6&g=7", "", false},
		"too many, open is one":  {"view=backlog&a=1&b=2&c=3&d=4&e=5&f=6&open=x", "view=backlog&a=1&b=2&c=3&d=4&e=5&f=6", true},
		"still too long":         {"view=backlog&q=" + strings.Repeat("A", 700), "", false},
		"not a place":            {"view=Plan", "", false},
		"a second fragment":      {"view=backlog&q=EPIC-1#/x", "", false},
	} {
		got, ok := a.sonarPlaceOf(c.at, []string{"/p"})
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %q %v, want %q %v", name, got, ok, c.want, c.ok)
		}
		if ok && !sonarRouteOK.MatchString(got) {
			t.Errorf("%s: the server would refuse %q", name, got)
		}
	}
}

// Epics and Stories always open the Backlog, whatever the project's Bootstrap; the cards of "needs you" stay in the Plan.
func TestAtEpicAndStoryAlwaysOpenTheBacklogAndTheNeedCardsStayInThePlan(t *testing.T) {
	a := &App{Cwd: "/p"}
	for ref, want := range map[string]string{"EPIC-7": "view=backlog&q=EPIC-7", "STORY-12": "view=backlog&q=STORY-12", "ASK-3": "view=plan&n=ASK-3&at=need-ASK-3", "DEC-4": "view=plan&n=DEC-4&at=need-DEC-4"} {
		if got, ok := a.sonarPlaceOf(ref, []string{"/p"}); !ok || got != want {
			t.Errorf("%s: %q %v, want %q", ref, got, ok, want)
		}
	}
	if got, _ := a.sonarPlaceOf("EPIC-7", []string{"/p", "/q"}); got != "view=backlog&q=EPIC-7&repo=%2Fp" {
		t.Errorf("with several projects: %q", got)
	}
}
