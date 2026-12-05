package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The person adjusts a reviewer from the page: the agent drafts, the page shows what would change, and only that text, confirmed by the
// person's session, is applied. The act is the person's: no cookie, no draft, a draft that changed or a sha that is not the one shown change nothing.

func specialistProject(t *testing.T) string {
	t.Helper()
	if !strings.Contains(read(t, pristine, ".gtt/contract/operations.json"), `"specialist.apply"`) {
		t.Skip("this Bootstrap has no specialists")
	}
	proj := demoProject(t)
	ade := `{"schema":1,"primary":"claude","participating":["claude"],"excluded":[],"installed":{}}`
	if err := os.WriteFile(filepath.Join(proj, ".gtt", "ade.json"), []byte(ade), 0o644); err != nil {
		t.Fatal(err)
	}
	sh := func(args ...string) {
		t.Helper()
		cmd := exec.Command("bash", append([]string{".gtt/scripts/gtt-specialists.sh"}, args...)...)
		cmd.Dir = proj
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gtt-specialists %v: %v %s", args, err, out)
		}
	}
	sh("build", "--apply")
	return proj
}

func stageDraft(t *testing.T, proj, role, text string) {
	t.Helper()
	file := filepath.Join(proj, "draft.md")
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", ".gtt/scripts/gtt-specialists.sh", "propose", role, "--file", "draft.md", "--apply")
	cmd.Dir = proj
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("propose: %v %s", err, out)
	}
}

// draftSha is the sha of the dry run the page draws for a role, as the snapshot carries it.
func (s *liveServer) draftSha(role string) string {
	s.t.Helper()
	resp, body := s.do("GET", "/api/snapshot", "", nil)
	if resp.StatusCode != 200 {
		s.t.Fatalf("snapshot: %d %s", resp.StatusCode, body)
	}
	var page struct {
		Repos []struct {
			Snapshot struct {
				Specialists struct {
					Roles []struct {
						ID    string `json:"id"`
						Draft *struct {
							Sha     string `json:"sha"`
							Preview string `json:"preview"`
						} `json:"draft"`
					} `json:"roles"`
				} `json:"specialists"`
			} `json:"snapshot"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Repos) != 1 {
		s.t.Fatalf("the page JSON: %v %.200s", err, body)
	}
	for _, r := range page.Repos[0].Snapshot.Specialists.Roles {
		if r.ID == role && r.Draft != nil {
			if !strings.Contains(r.Draft.Preview, "--- the layer, before and after ---") {
				s.t.Fatalf("the preview does not show what changes: %.200s", r.Draft.Preview)
			}
			return r.Draft.Sha
		}
	}
	s.t.Fatalf("no draft for %s in the snapshot", role)
	return ""
}

func TestSonarAppliesASpecialistDraftOnlyAsShown(t *testing.T) {
	proj := specialistProject(t)
	s := startServer(t, proj)
	layer := filepath.Join(proj, "gtt-domain", "specialists", "inspector.md")
	applied := func() bool { _, err := os.Stat(layer); return err == nil }

	stageDraft(t, proj, "inspector", "Cita siempre el archivo y la sección.\n")
	sha := s.draftSha("inspector")

	// the page of someone without the session reads, it does not change a reviewer
	if code, _ := s.act(proj, "specialist.apply", map[string]any{"role": "inspector", "dry_sha": sha}); code != 403 || applied() {
		t.Fatalf("without the cookie: %d (applied: %v)", code, applied())
	}
	s.login()
	for label, args := range map[string]map[string]any{
		"no sha":                     {"role": "inspector"},
		"a sha that is not a sha":    {"role": "inspector", "dry_sha": "whatever"},
		"a sha that is not shown":    {"role": "inspector", "dry_sha": strings.Repeat("0", 64)},
		"a role that does not exist": {"role": "nobody", "dry_sha": sha},
	} {
		if code, _ := s.act(proj, "specialist.apply", args); code == 200 || applied() {
			t.Errorf("%s: %d (applied: %v)", label, code, applied())
		}
	}
	// the draft changed after the page drew it: stale, nothing applied
	stageDraft(t, proj, "inspector", "Cita siempre el archivo y la sección.\nY nunca apruebes sin prueba.\n")
	if code, got := s.act(proj, "specialist.apply", map[string]any{"role": "inspector", "dry_sha": sha}); code != 409 || got["error"] != "stale" || applied() {
		t.Fatalf("a draft that changed after it was shown: %d %v (applied: %v)", code, got, applied())
	}
	// shown again and confirmed: it is applied, in the project, where Git versions it
	time.Sleep(2500 * time.Millisecond) // the page reads again (the server shares a read for 2 seconds)
	sha = s.draftSha("inspector")
	if code, got := s.act(proj, "specialist.apply", map[string]any{"role": "inspector", "dry_sha": sha}); code != 200 || !applied() {
		t.Fatalf("what was shown, confirmed: %d %v", code, got)
	}
	if b, _ := os.ReadFile(layer); !strings.Contains(string(b), "nunca apruebes sin prueba") {
		t.Errorf("the layer is what was shown: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(proj, ".claude", "agents", "gtt-inspector.md")); !strings.Contains(string(b), "nunca apruebes sin prueba") {
		t.Errorf("the agent file was rebuilt with it: %s", b)
	}
	// a decision on a stopped Story needs its reason
	if code, _ := s.act(proj, "verdict.override", map[string]any{"story": "STORY-002", "reason": "ok"}); code == 200 {
		t.Errorf("an override with no real reason: %d", code)
	}
	if code, _ := s.act(proj, "verdict.override", map[string]any{"story": "no", "reason": "the owner decided it on a call"}); code == 200 {
		t.Errorf("an override of what is not a Story: %d", code)
	}
}
