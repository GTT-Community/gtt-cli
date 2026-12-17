package app

import (
	"encoding/json"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// What the page may do with the person's order and their documents. The page never names a file of the project: it names a
// document by its ID, or by the path the document map of the snapshot lists, and the server checks the name against that map
// before it asks the Bootstrap anything. The Bootstrap checks it again (it reads only what its own map lists, inside the project,
// never a hidden path or a symlink that leaves it).

var (
	orderEpicRE = regexp.MustCompile(`^EPIC-\d{1,6}$`)
	docExts     = map[string]bool{".md": true, ".txt": true, ".docx": true, ".pdf": true}
	digitsRE    = regexp.MustCompile(`^\d{1,9}$`)
)

const (
	maxOrderList = 2000
	// docAnswerMax is the most the server relays of one answer: the Bootstrap pages at about 200 KB.
	docAnswerMax = 1 << 20
)

// mapDoc is one entry of the snapshot's `documents` map.
type mapDoc struct{ ID, Path, State string }

// documents is what the snapshot of the repo lists; known is false when its Bootstrap brings no document map (before 1.40).
func (rs *repoState) documents() (docs []mapDoc, known bool) {
	snap, _ := rs.entry["snapshot"].(map[string]any)
	list, ok := snap["documents"].([]any)
	if !ok {
		return nil, false
	}
	for _, x := range list {
		m, _ := x.(map[string]any)
		d := mapDoc{}
		d.ID, _ = m["id"].(string)
		d.Path, _ = m["path"].(string)
		d.State, _ = m["state"].(string)
		docs = append(docs, d)
	}
	return docs, true
}

// docPathOK: the path of a document is relative to the project, clean, goes through no folder that starts with a dot or `..`, and ends
// in a kind of file that is read as a document. It says nothing about whether the file is there.
func docPathOK(p string) bool {
	if p == "" || len(p) > 300 || strings.HasPrefix(p, "-") || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\:") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if path.Clean(p) != p {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == ".." || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return docExts[strings.ToLower(path.Ext(p))]
}

// inMap finds a document of the map by its path.
func inMap(docs []mapDoc, p string) (mapDoc, bool) {
	for _, d := range docs {
		if d.Path == p && d.State != "cita-sin-documento" {
			return d, true
		}
	}
	return mapDoc{}, false
}

// flag reads an argument as a yes: true, or the text "true".
func (q actRequest) flag(name string) bool {
	raw, ok := q.Args[name]
	if !ok {
		return false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b
	}
	return q.text(name) == "true"
}

// strList reads an argument as a list of texts: a JSON array, or one text separated by commas and spaces.
func (q actRequest) strList(name string) []string {
	raw, ok := q.Args[name]
	if !ok {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var out []string
	for _, t := range strings.FieldsFunc(q.text(name), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		out = append(out, t)
	}
	return out
}

// mapOrderAndDocs fills the arguments of the acts on the order and on the documents, with their validations. It returns what is wrong,
// in plain words, or "".
func (s *SonarServer) mapOrderAndDocs(q actRequest, rs *repoState, args map[string]string) string {
	switch q.Op {
	case OpOrderSet:
		sha := strings.ToLower(strings.TrimSpace(q.text("sha")))
		if !dryShaShape.MatchString(sha) {
			return "sha is the one of the order you were shown"
		}
		clear, refs := q.flag("clear"), q.strList("list")
		if clear == (len(refs) > 0) {
			return "give the whole list, or clear it"
		}
		if len(refs) > maxOrderList {
			return "the list is too long"
		}
		seen := map[string]bool{}
		var list []string
		for _, r := range refs {
			r = strings.ToUpper(strings.TrimSpace(r))
			if !orderEpicRE.MatchString(r) {
				return "the list holds Epics (EPIC-n)"
			}
			if !seen[r] {
				seen[r] = true
				list = append(list, r)
			}
		}
		args["sha"] = sha
		if clear {
			args["clear"] = "true"
		} else {
			args["list"] = strings.Join(list, ",")
		}
		return ""
	}
	// the acts on documents: only what the document map of this very snapshot lists
	docs, known := rs.documents()
	if !known {
		return "this project's Bootstrap has no document map (it needs " + OrderNeeds + " or newer): run `gtt update` there"
	}
	switch q.Op {
	case OpSourceAdd, OpSourceAdopt:
		file := strings.TrimSpace(q.text("file"))
		if _, ok := inMap(docs, file); !ok || !docPathOK(file) {
			return "file is a document of the map"
		}
		args["file"] = file
		if id := strings.TrimSpace(q.text("id")); id != "" {
			if !docIDRE.MatchString(id) {
				return "id is letters, digits, dot, dash or underscore"
			}
			args["id"] = id
		}
		if q.flag("reference") {
			args["reference"] = "true"
		}
		if q.Op == OpSourceAdopt && q.flag("copy") {
			args["copy"] = "true"
		}
		if au := strings.TrimSpace(q.text("authority")); au != "" && q.Op == OpSourceAdd {
			switch au {
			case "primary", "secondary", "reference", "evidence":
				args["authority"] = au
			default:
				return "authority is primary, secondary, reference or evidence"
			}
		}
	case OpSourceUse:
		target, mode := strings.TrimSpace(q.text("target")), strings.TrimSpace(q.text("mode"))
		if mode != "build" && mode != "reference" {
			return "mode is build or reference"
		}
		found := false
		for _, d := range docs {
			found = found || (d.State != "cita-sin-documento" && ((d.ID != "" && d.ID == target) || (d.Path != "" && d.Path == target)))
		}
		if !found {
			return "target is a document of the map (its ID or its path)"
		}
		delete(args, "via")
		args["target"], args["mode"] = target, mode
	case OpSourceHide:
		p := strings.TrimSpace(q.text("path"))
		undo := q.flag("undo")
		if !docPathOK(p) {
			return "path is a document of the map"
		}
		if _, ok := inMap(docs, p); !ok && !undo { // a file that was hidden is no longer in the map: showing it again takes only a well-formed path
			return "path is a document of the map"
		}
		delete(args, "via")
		args["path"] = p
		if undo {
			args["undo"] = "true"
		}
	}
	if q.Op == OpSourceAdd || q.Op == OpSourceAdopt {
		args["via"] = "sonar"
	}
	return ""
}

// ----------------------------------------------------------------------------------- GET /api/doc

// docAPI reads one original document of the project for the page ("leer"), by an ID of the document map. It takes the person's
// cookie like /api/agent/state: the documents are the business's own and /api/snapshot does not ask for it. It reads nothing by itself:
// the Bootstrap does, through sonar.document, and only a document its own map lists. A name that is not in the map is "not found" and
// the answer never says what was asked.
func (s *SonarServer) docAPI(w http.ResponseWriter, r *http.Request) {
	if !s.authed(r) {
		deny(w, http.StatusForbidden, "read only: this page was not opened with gtt sonar")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		deny(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.touch()
	notFound := func() { deny(w, http.StatusNotFound, "not found") }
	query := r.URL.Query()
	id := query.Get("id")
	if !docIDRE.MatchString(id) {
		notFound()
		return
	}
	set := s.snapshots(r.Context())
	rs := s.repoFor(set, query.Get("repo"))
	if rs == nil || rs.b == nil || !rs.serve {
		notFound()
		return
	}
	docs, known := rs.documents()
	if !known {
		deny(w, http.StatusNotImplemented, "this project's Bootstrap cannot read documents (it needs "+OrderNeeds+" or newer): run `gtt update` there")
		return
	}
	var doc mapDoc
	for _, d := range docs {
		if d.ID != "" && d.ID == id && d.State != "cita-sin-documento" {
			doc = d
		}
	}
	if doc.ID == "" || !docPathOK(doc.Path) {
		notFound()
		return
	}
	ops, err := rs.b.Operations(r.Context())
	if _, offered := ops["sonar.document"]; err != nil || !offered || !DoorAllows(ops, DoorSonar, "sonar.document") {
		deny(w, http.StatusNotImplemented, "this project's Bootstrap cannot read documents (it needs "+OrderNeeds+" or newer): run `gtt update` there")
		return
	}
	args := map[string]string{"id": id}
	for _, k := range []string{"from", "to"} {
		if v := query.Get(k); v != "" {
			if !digitsRE.MatchString(v) {
				deny(w, http.StatusBadRequest, k+" is a line number")
				return
			}
			args[k] = v
		}
	}
	if v := oneLineText(query.Get("section"), 80); v != "" {
		args["section"] = v
	}
	res, err := rs.b.Execute(r.Context(), ports.OperationRequest{Operation: "sonar.document", Args: args})
	if err != nil || len(res.Stdout) > docAnswerMax {
		deny(w, http.StatusBadGateway, "the document could not be read")
		return
	}
	var answer map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &answer) != nil {
		deny(w, http.StatusBadGateway, "the document could not be read")
		return
	}
	if ok, _ := answer["ok"].(bool); !ok {
		switch answer["error"] {
		case "unknown", "refused": // not in the map, or not a file of the project: the same answer, with nothing of what was asked
			notFound()
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(answer)
}
