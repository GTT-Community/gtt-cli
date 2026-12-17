package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/core"
)

// The documents of the project (operations source.map, source.add, source.adopt, source.use, source.hide): which original
// documents there are, what state each is in and which Epics came from it, and what the person decides about them. This is
// `gtt docs`; it is not `gtt sources`, which is the tracking of the initial MD. The map and the rules are the Bootstrap's;
// the CLI shows the map, collects the person's words, shows what the act will do, asks and carries it with their proof.

const (
	OpSourceAdd   = "source.add"
	OpSourceAdopt = "source.adopt"
	OpSourceUse   = "source.use"
	OpSourceHide  = "source.hide"
)

// DocEpic is an Epic that came from a document, and by which way the link was found.
type DocEpic struct {
	Ref  string   `json:"ref"`
	Via  string   `json:"via"`
	Vias []string `json:"vias,omitempty"`
}

// Doc is one entry of the document map.
type Doc struct {
	ID          string    `json:"id"`
	Path        string    `json:"path"`
	Title       string    `json:"title"`
	State       string    `json:"state"`
	Changed     bool      `json:"changed"`
	Kind        string    `json:"kind"`
	Bytes       int       `json:"bytes"`
	Use         string    `json:"use,omitempty"`
	Version     any       `json:"version,omitempty"`
	SuggestedID string    `json:"suggested_id,omitempty"`
	Epics       []DocEpic `json:"epics"`
}

// DocsList is `gtt docs list`.
type DocsList struct {
	Schema    int            `json:"schema"`
	Supported bool           `json:"supported"`
	Message   string         `json:"message,omitempty"`
	Needs     string         `json:"needs_bootstrap,omitempty"`
	Counts    map[string]int `json:"counts,omitempty"`
	Documents []Doc          `json:"documents"`
	Hidden    []string       `json:"hidden,omitempty"`
}

// DocsResult reports a human act on a document.
type DocsResult struct {
	Schema    int    `json:"schema"`
	Supported bool   `json:"supported"`
	Message   string `json:"message,omitempty"`
	Needs     string `json:"needs_bootstrap,omitempty"`
	Action    string `json:"action,omitempty"`
	Target    string `json:"target,omitempty"`
	Applied   bool   `json:"applied"`
	Output    string `json:"output,omitempty"`
}

// DocsAddOptions are the words of `gtt docs add`.
type DocsAddOptions struct {
	File      string
	ID        string
	Reference bool // for reference only: no work is expected from it
	Copy      bool // copy it to docs/sources/<ID>/vN/ instead of registering it where it is
}

var docIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (a *App) openDocs(ctx context.Context, ops ...string) (*Project, bool, error) {
	p, err := a.open(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, op := range ops {
		if !supports(ctx, p.B, op) {
			return p, false, nil
		}
	}
	return p, true, nil
}

func (a *App) docsNeeds(p *Project) (string, string) {
	return NeedsMessage("gtt docs", p.bootstrapVersion()), OrderNeeds
}

// DocsList shows the document map: every original document, its state, and the Epics that came from it.
func (a *App) DocsList(ctx context.Context) (DocsList, error) {
	res := DocsList{Schema: core.OutputSchema, Documents: []Doc{}}
	p, ok, err := a.openDocs(ctx, OpSourceMap)
	if err != nil {
		return res, err
	}
	if !ok {
		res.Message, res.Needs = a.docsNeeds(p)
		return res, nil
	}
	if _, err := a.query(ctx, p.B, OpSourceMap, nil, &res); err != nil {
		return res, err
	}
	res.Schema, res.Supported = core.OutputSchema, true
	if res.Documents == nil {
		res.Documents = []Doc{}
	}
	return res, nil
}

// DocsAdd registers a document: where it is (adopt), or as a copy under docs/sources/ (add). After the freeze it takes the person's proof;
// before it the Bootstrap asks nothing more than the confirmation.
func (a *App) DocsAdd(ctx context.Context, o DocsAddOptions) (DocsResult, error) {
	res := DocsResult{Schema: core.OutputSchema}
	if strings.TrimSpace(o.File) == "" {
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "Name the document.", Next: "Use: gtt docs add docs/DISENO-01.md"}
	}
	if o.ID != "" && !docIDRE.MatchString(o.ID) {
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: fmt.Sprintf("%q is not an ID.", o.ID), Next: "An ID is letters, digits, dot, dash or underscore: --id DISENO-01"}
	}
	op := OpSourceAdopt
	if o.Copy {
		op = OpSourceAdd
	}
	p, ok, err := a.openDocs(ctx, op, OpSourceMap)
	if err != nil {
		return res, err
	}
	if !ok {
		res.Message, res.Needs = a.docsNeeds(p)
		return res, nil
	}
	args := map[string]string{"file": a.pathFor(p.Root, o.File), "via": "cli"}
	if o.ID != "" {
		args["id"] = o.ID
	}
	if o.Reference {
		args["reference"] = "true"
	}
	return a.docsAct(ctx, p, op, args, a.Lang.Sprintf("Register this document?"), args["file"])
}

// DocsUse says whether a registered document is for building or only for reference.
func (a *App) DocsUse(ctx context.Context, target, mode string) (DocsResult, error) {
	res := DocsResult{Schema: core.OutputSchema}
	switch mode {
	case "build", "reference":
	default:
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "Say how it is used: build or reference.", Next: "Use: gtt docs use DISENO-01 reference"}
	}
	if strings.TrimSpace(target) == "" {
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "Name the document (its ID or its path)."}
	}
	p, ok, err := a.openDocs(ctx, OpSourceUse)
	if err != nil {
		return res, err
	}
	if !ok {
		res.Message, res.Needs = a.docsNeeds(p)
		return res, nil
	}
	question := a.Lang.Sprintf("Mark it for building?")
	if mode == "reference" {
		question = a.Lang.Sprintf("Mark it for reference only?")
	}
	return a.docsAct(ctx, p, OpSourceUse, map[string]string{"target": target, "mode": mode}, question, target)
}

// DocsHide hides a file that is not a source of the project from the map, or shows it again (undo).
func (a *App) DocsHide(ctx context.Context, path string, undo bool) (DocsResult, error) {
	res := DocsResult{Schema: core.OutputSchema}
	if strings.TrimSpace(path) == "" {
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "Name the file."}
	}
	p, ok, err := a.openDocs(ctx, OpSourceHide)
	if err != nil {
		return res, err
	}
	if !ok {
		res.Message, res.Needs = a.docsNeeds(p)
		return res, nil
	}
	args := map[string]string{"path": a.pathFor(p.Root, path)}
	question := a.Lang.Sprintf("Hide it from the map?")
	if undo {
		args["undo"] = "true"
		question = a.Lang.Sprintf("Show it in the map again?")
	}
	return a.docsAct(ctx, p, OpSourceHide, args, question, args["path"])
}

// docsAct is one act of the person on a document: the Bootstrap shows what it would do (a dry run), the person confirms
// (--yes pre-authorizes), and it is done with their proof.
func (a *App) docsAct(ctx context.Context, p *Project, op string, args map[string]string, question, target string) (DocsResult, error) {
	step, err := a.human(ctx, p.B, op, args, question)
	res := DocsResult{Schema: core.OutputSchema, Supported: true, Action: op, Target: target, Applied: step.Applied, Output: step.Output}
	if err != nil {
		return res, err
	}
	a.log(p.Root, op, "success", map[string]any{"target": target})
	return res, nil
}

// DocStateLabel is the state of a document in plain words (the map's names are Spanish codes). Words this short are said here, in the
// two languages, and not in the catalog: a bare word there would translate every argument that happens to be the same word.
func (a *App) DocStateLabel(state string) string {
	label := map[string][2]string{
		"sin-registrar":      {"not registered", "sin registrar"},
		"pendiente":          {"pending", "pendiente"},
		"en-revision":        {"in review", "en revisión"},
		"con-epicas":         {"with Epics", "con Épicas"},
		"terminado":          {"done", "terminado"},
		"solo-consulta":      {"reference only", "solo consulta"},
		"cita-sin-documento": {"citation without document", "cita sin documento"},
	}
	if l, ok := label[state]; ok {
		if a.Lang.Code() == "es" {
			return l[1]
		}
		return l[0]
	}
	return state
}
