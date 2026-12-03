package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// Ratifying from the page (section 5 of the order). Approving, promoting, running, undoing and adopting an ADR are the person's, and they are
// done here only under four conditions together:
//
//  1. the page shows the whole dry run - the text the terminal shows - which is what POST /api/ratify returns for {dry: true};
//  2. the confirmation carries the sha256 of that text, and the Bootstrap runs the dry run again and refuses, writing nothing, if it is no
//     longer the same: what is ratified is what was seen;
//  3. the person types the reference (EPIC-004): a click is not enough;
//  4. their proof: where the working copy asks for it, their passphrase, typed in the page and sent once, never kept.
//
// The cookie of the person is needed for all of it, as for every act. An agent has none of it: not the cookie, not the passphrase, and the
// operations are not offered to the MCP door. /api/act refuses every ratification: this is the only way in.

var (
	epicRef      = regexp.MustCompile(`^EPIC-\d{1,6}$`)
	ratifyRunRef = regexp.MustCompile(`^(?:RUN-)?\d{1,6}$`)
	adrFile      = regexp.MustCompile(`^gtt-domain/adr/[A-Za-z0-9][A-Za-z0-9._-]{0,120}\.md$`)
	sha256x      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type ratifyRequest struct {
	Repo       string                     `json:"repo"`
	Op         string                     `json:"op"`
	Args       map[string]json.RawMessage `json:"args"`
	Dry        bool                       `json:"dry"`
	DrySha     string                     `json:"dry_sha"`
	Typed      string                     `json:"typed"`
	Passphrase string                     `json:"passphrase"`
}

func (q ratifyRequest) text(name string) string {
	return actRequest{Args: q.Args}.text(name)
}

// ratifyArgs maps what the page sent to the operation's arguments and says which reference the person must type to confirm it.
func (q ratifyRequest) ratifyArgs() (args map[string]string, typed, bad string) {
	args = map[string]string{}
	switch q.Op {
	case "epic.approve":
		epic := strings.TrimSpace(q.text("epic"))
		if !epicRef.MatchString(epic) {
			return nil, "", "epic is the Epic to approve, for example EPIC-004"
		}
		args["epic"], typed = epic, epic
		if by := oneLineText(q.text("by"), 60); by != "" {
			args["by"] = by
		}
	case "promotion.apply":
		set := strings.TrimSpace(q.text("set"))
		if !setName.MatchString(set) {
			return nil, "", "set is the name of the promotion set"
		}
		args["set"], typed = set, set
	case "promotion.undo":
		set := strings.TrimSpace(q.text("set"))
		if !setName.MatchString(set) {
			return nil, "", "set is the name of the last promotion"
		}
		args["set"], typed = set, set
	case "run.execute":
		run := strings.TrimSpace(q.text("run"))
		if !ratifyRunRef.MatchString(run) {
			return nil, "", "run is the plan to run, for example RUN-003"
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(run, "RUN-"))
		args["run"], typed = run, fmt.Sprintf("RUN-%03d", n)
		args["via"] = "sonar"
	case "adr.adopt":
		file := strings.TrimSpace(q.text("file"))
		if !adrFile.MatchString(file) {
			return nil, "", "file is the ADR written by hand, directly in gtt-domain/adr/"
		}
		args["file"], typed = file, path.Base(file)
		if by := oneLineText(q.text("by"), 60); by != "" {
			args["by"] = by
		}
	default:
		return nil, "", "this is not an act the page ratifies: " + q.Op
	}
	return args, typed, ""
}

func sha256Hex(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }

func (s *SonarServer) ratify(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
	var q ratifyRequest
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		deny(w, http.StatusBadRequest, "the request is not valid JSON (or it is too large)")
		return
	}
	set := s.snapshots(r.Context())
	rs := s.repoFor(set, q.Repo)
	if rs == nil || rs.b == nil {
		deny(w, http.StatusBadRequest, "unknown repo")
		return
	}
	if !rs.serve {
		deny(w, http.StatusForbidden, "read only: "+strings.TrimPrefix(rs.note, rs.name+": "))
		return
	}
	ops, err := rs.b.Operations(r.Context())
	op, declared := ops[q.Op]
	if err != nil || !declared || op.Effect != "ratify" || !op.HasArg("dry_sha") || !DoorAllows(ops, DoorSonar, q.Op) {
		deny(w, http.StatusForbidden, "this act cannot be ratified from the page: "+q.Op)
		return
	}
	args, typed, bad := q.ratifyArgs()
	if bad != "" {
		deny(w, http.StatusBadRequest, bad)
		return
	}
	lang := langOf(rs.path)
	_, proofAsked := os.Stat(filepath.Join(rs.path, ".gtt", "local", "human-proof.json"))
	proof := proofAsked == nil

	if q.Dry {
		if q.Op == "run.execute" && op.HasArg("dry") {
			args["dry"] = "true"
		}
		s.actMu.Lock()
		res, err := rs.b.Execute(r.Context(), ports.OperationRequest{Operation: q.Op, Args: args, ConfirmedByHuman: true})
		s.actMu.Unlock()
		if err != nil {
			deny(w, http.StatusBadRequest, errText(err))
			return
		}
		if !res.OK() {
			deny(w, http.StatusBadRequest, refusalMessage(res))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": res.Stdout, "dry_sha": sha256Hex(res.Stdout), "typed": typed, "proof": proof})
		return
	}

	switch {
	case !sha256x.MatchString(strings.ToLower(q.DrySha)):
		deny(w, http.StatusBadRequest, tr(lang, "what you confirm must be bound to what you were shown", "lo que confirmas debe ir atado a lo que viste"))
		return
	case strings.TrimSpace(q.Typed) != typed:
		deny(w, http.StatusBadRequest, tr(lang, "type "+typed+" to confirm", "escribe "+typed+" para confirmar"))
		return
	case proof && q.Passphrase == "":
		deny(w, http.StatusForbidden, tr(lang, "this project asks for your passphrase to ratify", "este proyecto pide tu clave para ratificar"))
		return
	}
	args["dry_sha"] = strings.ToLower(q.DrySha)
	s.actMu.Lock()
	res, err := rs.b.Execute(r.Context(), ports.OperationRequest{Operation: q.Op, Args: args, Apply: true, ConfirmedByHuman: true, Passphrase: q.Passphrase})
	s.actMu.Unlock()
	q.Passphrase = ""
	if err != nil {
		code := http.StatusBadRequest
		if ce, ok := err.(*core.Error); ok && ce.Code == core.ExitCancelled {
			code = http.StatusForbidden
		}
		deny(w, code, errText(err))
		return
	}
	text := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if res.ExitCode == 3 || strings.Contains(text, "STALE") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "stale", "message": tr(lang, "what this would do is not what you were shown: look at it again", "lo que haría ya no es lo que viste: míralo de nuevo")})
		return
	}
	if !res.OK() {
		deny(w, http.StatusBadRequest, refusalMessage(res))
		return
	}
	s.invalidate()
	s.App.log(rs.path, "sonar.ratify", "success", map[string]any{"op": q.Op, "ref": typed, "via": "sonar"})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": text})
}

func errText(err error) string {
	if ce, ok := err.(*core.Error); ok {
		if ce.Why != "" {
			return ce.What + " " + ce.Why
		}
		return ce.What
	}
	return err.Error()
}
