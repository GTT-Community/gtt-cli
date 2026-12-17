package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

var (
	entryRef       = regexp.MustCompile(`^[A-Z]{2,6}-\d{1,6}$`)
	observationRef = regexp.MustCompile(`^OBS-\d{1,6}$`)
	setName        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}$`)
	specialistRole = regexp.MustCompile(`^[a-z][a-z-]{1,24}$`)
	dryShaShape    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	storyRef       = regexp.MustCompile(`^STORY-\d{1,6}$`)
)

// oneLineText is a field of a form as one line of at most max characters. A value that starts with a dash would read as a flag: it never does.
func oneLineText(s string, max int) string {
	s = strings.TrimLeft(strings.Join(strings.Fields(s), " "), "-")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return strings.TrimSpace(s)
}

// actRequest is what the page sends to /api/act.
type actRequest struct {
	Repo string                     `json:"repo"`
	Op   string                     `json:"op"`
	Args map[string]json.RawMessage `json:"args"`
	// Dry asks what the act would do and writes nothing (the page shows the effect of an order before it is saved). Only the acts that
	// have a dry run of their own offer it (dryActs); the answer is what the Bootstrap says its dry run would do.
	Dry bool `json:"dry"`
}

// newInOrderRelease are the acts a Bootstrap before the order and the document map does not declare: said as an update, not as a refusal.
var newInOrderRelease = map[string]bool{OpOrderSet: true, OpSourceAdd: true, OpSourceAdopt: true, OpSourceUse: true, OpSourceHide: true}

// dryActs are the acts a page may rehearse: each one's Bootstrap operation declares `apply`, and without it writes nothing.
var dryActs = map[string]bool{OpOrderSet: true, OpSourceAdd: true, OpSourceAdopt: true, OpSourceUse: true, OpSourceHide: true}

// text reads an argument as text; a number is its digits. Anything else is not text.
func (q actRequest) text(name string) string {
	raw, ok := q.Args[name]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// repoFor finds the repo an act is for: the path the page reports, or the registered one.
func (s *SonarServer) repoFor(set *snapSet, repo string) *repoState {
	if repo == "" && len(set.repos) == 1 {
		return set.repos[0]
	}
	for _, rs := range set.repos {
		if rs.path == repo || (rs.snapRoot != "" && rs.snapRoot == repo) {
			return rs
		}
	}
	if repo != "" {
		real, err := filepath.EvalSymlinks(repo)
		for _, rs := range set.repos {
			if r2, e2 := filepath.EvalSymlinks(rs.path); err == nil && e2 == nil && r2 == real {
				return rs
			}
		}
	}
	return nil
}

// act is the only way a page writes. The operation must be on the door's closed list; its arguments are
// mapped to the declared operation's; it runs in ITS repo, with ITS Bootstrap, as an act of the human.
func (s *SonarServer) act(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
	var q actRequest
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		deny(w, http.StatusBadRequest, "the request is not valid JSON (or it is too large)")
		return
	}
	if RatificationVerb(q.Op) {
		deny(w, http.StatusForbidden, "this operation is not available from the page: "+q.Op)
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
	if o := ops[q.Op]; err != nil || o.Effect == "ratify" || !DoorAllows(ops, DoorSonar, q.Op) { // a ratification has its own way in: /api/ratify
		if newInOrderRelease[q.Op] && err == nil && !containsDoor(o.Doors, DoorSonar) {
			deny(w, http.StatusNotImplemented, "this project's Bootstrap does not bring "+q.Op+" (it needs "+OrderNeeds+" or newer): run `gtt update` there")
			return
		}
		deny(w, http.StatusForbidden, "this operation is not available from the page: "+q.Op)
		return
	}
	if q.Dry && !dryActs[q.Op] {
		deny(w, http.StatusBadRequest, "there is no dry run for this operation: "+q.Op)
		return
	}
	req, cleanup, bad := s.mapAct(q, rs)
	defer cleanup()
	if bad != "" {
		deny(w, http.StatusBadRequest, bad)
		return
	}
	if q.Dry { // the same act, without writing: what it would do, calculated by the Bootstrap
		req.Apply = false
		delete(req.Args, "apply")
	}
	s.actMu.Lock()
	res, err := rs.b.Execute(r.Context(), req)
	s.actMu.Unlock()
	if err != nil {
		code := http.StatusBadRequest
		msg := err.Error()
		var ce *core.Error
		if errors.As(err, &ce) {
			msg = ce.What
			if ce.Code == core.ExitCancelled {
				code = http.StatusForbidden
			}
		}
		deny(w, code, msg)
		return
	}
	text := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if res.ExitCode == 3 || strings.Contains(text, "STALE") {
		// Lo que guardas es lo que viste: the backlog changed while it was being written.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "stale", "message": text})
		return
	}
	if !res.OK() {
		deny(w, http.StatusBadRequest, refusalMessage(res))
		return
	}
	if !q.Dry {
		s.invalidate() // the next snapshot is read again, after the act
		s.App.log(rs.path, "sonar.act", "success", map[string]any{"op": q.Op, "ref": q.text("ref"), "via": "sonar"})
	}
	out := map[string]any{"ok": true}
	if q.Dry {
		out["dry_run"] = true
	}
	if doc, whole := wholeObject(res.Stdout); whole { // an answer printed over several lines (order.set)
		for k, v := range doc {
			out[k] = v
		}
		out["ok"] = true
	} else if line := lastLine(res.Stdout); strings.HasPrefix(line, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(line), &doc) == nil {
			for k, v := range doc {
				out[k] = v
			}
			out["ok"] = true
		}
	} else if text != "" {
		out["output"] = text
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func firstMessage(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return "the Bootstrap refused it"
}

// refusalMessage is what the Bootstrap said when it refused: the "error" of its JSON line when it prints one,
// else the first line of what it wrote.
func refusalMessage(res ports.OperationResult) string {
	for _, l := range strings.Split(res.Stdout, "\n") {
		var doc struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(l)), &doc) == nil && doc.Error != "" {
			return doc.Error
		}
	}
	if m := firstMessage(res.Stderr); strings.TrimSpace(res.Stderr) != "" {
		return m
	}
	return firstMessage(res.Stdout)
}

// wholeObject reads what an operation printed as ONE JSON object, indented or not.
func wholeObject(s string) (map[string]any, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") {
		return nil, false
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		return nil, false
	}
	return doc, true
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// mapAct turns what the page sent into the request of the declared operation. Every act carries via=sonar, so
// the journal says who and by which door. The returned func removes any staged file.
func (s *SonarServer) mapAct(q actRequest, rs *repoState) (req ports.OperationRequest, cleanup func(), bad string) {
	cleanup = func() {}
	args := map[string]string{"via": "sonar"}
	req = ports.OperationRequest{Operation: q.Op, Args: args, Apply: true, ConfirmedByHuman: true}
	switch q.Op {
	case OpBacklogSet:
		ref, sha := q.text("ref"), q.text("sha")
		if ref == "" || sha == "" || len(q.Args["fields"]) == 0 {
			return req, cleanup, "ref, sha and fields are needed"
		}
		var fields map[string]any
		if err := json.Unmarshal(q.Args["fields"], &fields); err != nil || len(fields) == 0 {
			return req, cleanup, "fields must be an object with at least one field"
		}
		enc, _ := json.Marshal(fields)
		args["ref"], args["sha"], args["fields"] = ref, sha, string(enc)
	case OpInboxAdd:
		text := q.text("text")
		if strings.TrimSpace(text) == "" {
			return req, cleanup, "the text is empty"
		}
		name, err := tempText(text) // the text travels in a file: no quote or newline can change what is stored
		if err != nil {
			return req, cleanup, "the text could not be staged"
		}
		cleanup = func() { _ = os.Remove(name) }
		args["file"] = name
		if about := q.text("about"); about != "" {
			args["about"] = about
		}
	case OpNotesAdd:
		topic, text := strings.TrimSpace(q.text("topic")), q.text("text")
		if topic == "" || strings.TrimSpace(text) == "" {
			return req, cleanup, "the topic and the note are needed"
		}
		name, err := tempText(text)
		if err != nil {
			return req, cleanup, "the note could not be staged"
		}
		cleanup = func() { _ = os.Remove(name) }
		args["topic"], args["file"] = topic, name
		for _, k := range []string{"doc", "ref"} {
			if v := strings.TrimSpace(q.text(k)); v != "" {
				args[k] = v
			}
		}
		req.ConfirmedByHuman = false // the notebook is the person's own: no authority to confirm
	case OpNotesLink:
		topic, entry, idea := q.text("topic"), q.text("entry"), q.text("idea")
		if topic == "" || entry == "" || idea == "" {
			return req, cleanup, "topic, entry and idea are needed"
		}
		args["topic"], args["entry"], args["idea"] = topic, entry, idea
		req.ConfirmedByHuman = false
	case OpPendingAnswer:
		ref, answer := q.text("ref"), q.text("answer")
		if ref == "" || answer == "" {
			return req, cleanup, "ref and answer are needed"
		}
		args["ref"], args["reply"] = ref, answer
	case OpConsultSet:
		url := q.text("url")
		if strings.TrimSpace(url) == "" {
			return req, cleanup, "the URL of the thread is needed"
		}
		args["url"] = strings.TrimSpace(url)
		delete(args, "via") // the thread is the person's own state, not an act on the project: consult.set does not take via
		req.ConfirmedByHuman = false
	case OpSonarPrefs:
		if len(q.Args["set"]) == 0 {
			return req, cleanup, "set is needed"
		}
		var set map[string]any
		if err := json.Unmarshal(q.Args["set"], &set); err != nil {
			return req, cleanup, "set must be an object"
		}
		enc, _ := json.Marshal(set)
		args["set"] = string(enc)
		delete(args, "via") // the preferences are not an act on the project: sonar.prefs does not take via
		req.ConfirmedByHuman = false
	case "inbox.park", "inbox.reject", "inbox.drop", "inbox.reopen", "inbox.priority":
		ref := strings.TrimSpace(q.text("ref"))
		if !entryRef.MatchString(ref) {
			return req, cleanup, "ref is the entry of the inbox, for example IDEA-004"
		}
		delete(args, "via") // these acts of the inbox do not take via: the trail of the entry says who did it
		args["ref"] = ref
		switch q.Op {
		case "inbox.priority":
			if pr := strings.TrimSpace(q.text("priority")); pr == "urgent" || pr == "normal" || pr == "low" {
				args["priority"] = pr
			} else {
				return req, cleanup, "priority is urgent, normal or low"
			}
		case "inbox.reopen":
		default:
			if reason := oneLineText(q.text("reason"), 200); reason != "" {
				args["reason"] = reason
			}
		}
	case "adr.new":
		title := oneLineText(q.text("title"), 120)
		if title == "" {
			return req, cleanup, "the title of the decision is needed"
		}
		delete(args, "via")
		args["title"] = title
	case "governance.accept", "governance.reject", "governance.defer":
		id := strings.TrimSpace(q.text("id"))
		if !observationRef.MatchString(id) {
			return req, cleanup, "id is the observation, for example OBS-0004"
		}
		delete(args, "via")
		args["id"] = id
		args["by"] = oneLineText(q.text("by"), 60)
		if args["by"] == "" {
			args["by"] = "the person"
		}
		if note := oneLineText(q.text("note"), 300); note != "" {
			args["note"] = note
		}
	case "proposal.withdraw":
		set := strings.TrimSpace(q.text("proposal"))
		if !setName.MatchString(set) {
			return req, cleanup, "proposal is the name of the set or the proposal to withdraw"
		}
		delete(args, "via")
		args["proposal"] = set
	case "specialist.apply":
		// Changing how a reviewer works for this project is the person's act, bound to the dry run they were shown: the
		// draft is the one in the project and its sha is the one the page drew.
		role, sha := strings.TrimSpace(q.text("role")), strings.ToLower(strings.TrimSpace(q.text("dry_sha")))
		if !specialistRole.MatchString(role) || !dryShaShape.MatchString(sha) {
			return req, cleanup, "role and dry_sha are needed"
		}
		delete(args, "via")
		args["role"], args["dry_sha"], args["apply"] = role, sha, "true"
	case "verdict.override":
		story, reason := strings.TrimSpace(q.text("story")), oneLineText(q.text("reason"), 300)
		if !storyRef.MatchString(story) || len([]rune(reason)) < 8 {
			return req, cleanup, "story and a reason (at least 8 characters) are needed"
		}
		args["story"], args["reason"], args["apply"] = story, reason, "true"
		if by := oneLineText(q.text("by"), 60); by != "" {
			args["by"] = by
		}
	case "consult.clear", "consult.seen":
		delete(args, "via") // the thread is the person's own state, not an act on the project
		req.ConfirmedByHuman = false
	case "consult.answers":
		text := q.text("text")
		if strings.TrimSpace(text) == "" || len([]rune(text)) > 4000 {
			return req, cleanup, "the block the thread ended with is needed (up to 4000 characters)"
		}
		delete(args, "via")
		args["text"] = text
		req.ConfirmedByHuman = false
	case OpOrderSet, OpSourceAdd, OpSourceAdopt, OpSourceUse, OpSourceHide:
		if bad := s.mapOrderAndDocs(q, rs, args); bad != "" {
			return req, cleanup, bad
		}
	default:
		return req, cleanup, "this gtt does not know how to send " + q.Op + ": update it (`gtt upgrade`)"
	}
	return req, cleanup, ""
}

// --------------------------------------------------------------------------------------------------- admin

// admin is how `gtt sonar` talks to a server that already runs: it holds the secret, so it can say "also show
// this repo" or "close". The browser has neither the bearer nor a way to send it cross-site.
func (s *SonarServer) admin(w http.ResponseWriter, r *http.Request) {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.Header.Get("Origin") != "" || got == "" || !constEq(got, s.adminToken()) {
		deny(w, http.StatusForbidden, "forbidden")
		return
	}
	s.touch()
	switch r.URL.Path {
	case "/_admin/open":
		r.Body = http.MaxBytesReader(w, r.Body, sonarMaxBody)
		var body struct {
			Repos []string `json:"repos"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			deny(w, http.StatusBadRequest, "not valid JSON")
			return
		}
		s.Register(body.Repos)
		paths := s.paths()
		s.App.keepWatchers(paths)
		notes := s.notes(r.Context())
		// `gtt sonar` waits for this answer a limited time and reading a large project can take longer: answer now and
		// read ahead; the page that opens next joins that read.
		go s.snapshots(context.Background())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "notes": notes, "repos": len(paths)})
	case "/_admin/stop":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
		if s.Stop != nil {
			go s.Stop()
		}
	default:
		deny(w, http.StatusNotFound, "not found")
	}
}
