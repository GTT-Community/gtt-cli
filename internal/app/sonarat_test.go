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
		"EPIC-110":                 "view=plan&q=EPIC-110",
		"STORY-4a":                 "view=plan&q=STORY-4a",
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
