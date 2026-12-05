package app

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The agent's work through `gtt mcp`: its Stories, its questions, its plans of a run and its triage, each one a declared
// operation of the Bootstrap that offers it to the agent's door (the catalog's `doors`), with a schema, validated and written
// by the Bootstrap - never a markdown file edited by hand. A tool never reaches an act of the person: the catalog does not
// offer one to this door, and DoorAllows would refuse it before anything is run.

// The tools that write, in the order they are offered.
const (
	ToolQueue    = "gtt_queue"
	ToolStorySet = "gtt_story_set"
	ToolStoryAdd = "gtt_story_add"
	ToolAsk      = "gtt_ask"
	ToolDecision = "gtt_decision"
	ToolApplied  = "gtt_applied"
	ToolTriage   = "gtt_triage"
	ToolPropose  = "gtt_propose"
	ToolRunPlan  = "gtt_run_plan"

	// The specialists: the reviewers of the project. The agent reads what a role needs, records what it found and drafts an adjustment;
	// whether a verdict lets work go on is the project's rule, and applying a draft is the person's act (Sonar), never a tool.
	ToolSpecialistContext = "gtt_specialist_context"
	ToolVerdicts          = "gtt_verdicts"
	ToolVerdictRecord     = "gtt_verdict_record"
	ToolSpecialistPropose = "gtt_specialist_propose"
)

// MCPWorkTools lists the tools of the agent's work (ToolQueue only reads).
var MCPWorkTools = []string{ToolQueue, ToolStorySet, ToolStoryAdd, ToolAsk, ToolDecision, ToolApplied, ToolTriage, ToolPropose, ToolRunPlan,
	ToolSpecialistContext, ToolVerdicts, ToolVerdictRecord, ToolSpecialistPropose}

const (
	opAgentQueue = "agent.queue"
	opStorySet   = "story.set"
	opStoryAdd   = "story.add"
	opAsk        = "pending.ask"
	opDecide     = "pending.decide"
	opDone       = "pending.done"
	opTriage     = "inbox.triage"
	opPropose    = "inbox.propose"
	opRunPlan    = "run.plan"

	opSpecialistContext = "specialist.context"
	opVerdictList       = "verdict.list"
	opVerdictRecord     = "verdict.record"
	opSpecialistPropose = "specialist.propose"
)

func init() {
	for tool, op := range map[string]string{ToolQueue: opAgentQueue, ToolStorySet: opStorySet, ToolStoryAdd: opStoryAdd, ToolAsk: opAsk,
		ToolDecision: opDecide, ToolApplied: opDone, ToolTriage: opTriage, ToolPropose: opPropose, ToolRunPlan: opRunPlan,
		ToolSpecialistContext: opSpecialistContext, ToolVerdicts: opVerdictList, ToolVerdictRecord: opVerdictRecord, ToolSpecialistPropose: opSpecialistPropose} {
		mcpToolOps[tool] = []string{op}
	}
	mcpToolOps[ToolStorySet] = append(mcpToolOps[ToolStorySet], OpSonarSnapshot) // it reads the block it writes over
	MCPToolOrder = append(MCPToolOrder, MCPWorkTools...)
}

// MCPWork is what a tool of the agent's work was asked.
type MCPWork struct {
	Repo   string
	ADE    string            // the client that came by the door, as it said its name
	Strs   map[string]string // single values, by the tool's own names
	Fields map[string]any    // story_set: the fields to write
	Spec   map[string]any    // ask, decision, run_plan: the object the operation takes
}

var adeName = regexp.MustCompile(`[^A-Za-z0-9._:/@-]+`)

// cleanADE is the name of the client for the journal: what it said, reduced to what an identifier holds.
func cleanADE(name string) string {
	name = adeName.ReplaceAllString(strings.TrimSpace(name), "-")
	if len(name) > 40 {
		name = name[:40]
	}
	if name == "" {
		return "unknown"
	}
	return name
}

func jsonArg(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func refused(r *mcpRepo, line string, data map[string]any) MCPAnswer {
	if data == nil {
		data = map[string]any{}
	}
	data["ok"], data["repo"] = false, r.name
	return MCPAnswer{Summary: line, Data: data, Refused: true}
}

// MCPAct runs one tool of the agent's work. It answers, and says why when the Bootstrap refused; an error is a misuse.
func (a *App) MCPAct(ctx context.Context, tool string, w MCPWork) (MCPAnswer, error) {
	ops := mcpToolOps[tool]
	if len(ops) == 0 || tool == ToolProjects {
		return MCPAnswer{}, fmt.Errorf("unknown tool %q", tool)
	}
	op := ops[0]
	r, bad := a.one(ctx, tool, MCPArgs{Repo: w.Repo}, false)
	if bad != nil {
		return *bad, nil
	}
	declared, err := r.b.Operations(ctx)
	if err != nil {
		return refused(r, fmt.Sprintf("%s: its operations could not be read.", r.name), nil), nil
	}
	if _, ok := declared[op]; !ok || !DoorAllows(declared, DoorMCP, op) {
		if tool == ToolSpecialistContext || tool == ToolVerdicts || tool == ToolVerdictRecord || tool == ToolSpecialistPropose {
			return problemAnswer(r.need(MCPNeedsSpecialists, "specialists")), nil
		}
		return problemAnswer(r.need(MCPNeedsWork, "the agent's work")), nil
	}
	args := map[string]string{}
	fail := func(msg string) (MCPAnswer, error) { return MCPAnswer{}, fmt.Errorf("%s", msg) }
	need := func(names ...string) string {
		for _, n := range names {
			if strings.TrimSpace(w.Strs[n]) == "" {
				return n
			}
		}
		return ""
	}
	switch tool {
	case ToolSpecialistContext, ToolVerdicts:
		if tool == ToolSpecialistContext {
			if n := need("role"); n != "" {
				return fail("role is needed: designer, challenger, arch-reviewer, tester, inspector or security")
			}
			args["role"] = strings.TrimSpace(w.Strs["role"])
		}
		if v := strings.TrimSpace(w.Strs["ref"]); v != "" {
			args["ref"] = v
		}
		var doc map[string]any
		if err := a.mcpRun(ctx, r.b, tool, op, args, &doc); err != nil {
			return refused(r, fmt.Sprintf("%s: %s", r.name, err.Error()), nil), nil
		}
		doc["ok"], doc["repo"] = true, r.name
		return MCPAnswer{Summary: mcpWorkSummary(r.lang, r.name, tool, w, doc), Data: doc}, nil
	case ToolVerdictRecord:
		if n := need("role", "ref", "verdict", "sha"); n != "" {
			return fail(n + " is needed: read the context first (gtt_specialist_context) and record the verdict with the sha it gave")
		}
		for _, k := range []string{"role", "ref", "verdict", "sha", "findings", "report_file", "model"} {
			if v := strings.TrimSpace(w.Strs[k]); v != "" {
				args[k] = v
			}
		}
	case ToolSpecialistPropose:
		if n := need("role", "file"); n != "" {
			return fail(n + " is needed")
		}
		args["role"], args["file"] = strings.TrimSpace(w.Strs["role"]), strings.TrimSpace(w.Strs["file"])
	case ToolQueue:
		var q map[string]any
		if err := a.mcpRun(ctx, r.b, tool, op, nil, &q); err != nil {
			return refused(r, fmt.Sprintf("%s: the queue could not be read.", r.name), nil), nil
		}
		n := len(ms(q["findings"]))
		m := len(ms(q["to_apply"]))
		return MCPAnswer{Summary: tr(r.lang, fmt.Sprintf("%s: %d things for you to resolve, %d answers to apply.", r.name, n, m),
			fmt.Sprintf("%s: %d cosas por resolver, %d respuestas por aplicar.", r.name, n, m)), Data: map[string]any{"repo": r.name, "queue": q}}, nil
	case ToolStorySet:
		if n := need("ref"); n != "" || len(w.Fields) == 0 {
			return fail("ref and fields are needed: the Story and the fields to write (Status, Estimate, Implements, Done when, Blocked by, Closed)")
		}
		sha := strings.TrimSpace(w.Strs["sha"])
		if sha == "" { // the block as it stands now: what the agent read a moment ago in the snapshot
			var snap mcpSnap
			if err := a.mcpRun(ctx, r.b, tool, OpSonarSnapshot, nil, &snap); err != nil {
				return refused(r, fmt.Sprintf("%s: its snapshot could not be read.", r.name), nil), nil
			}
			for _, s := range ms(snap["stories"]) {
				if str(s["ref"]) == w.Strs["ref"] {
					sha = str(s["sha"])
				}
			}
			if sha == "" {
				return refused(r, tr(r.lang, fmt.Sprintf("%s: %s is not a Story of this backlog. An Epic's goal, scope and approval are the person's: propose the change through the inbox.", r.name, w.Strs["ref"]),
					fmt.Sprintf("%s: %s no es una historia de este backlog. La meta, el alcance y la aprobación de una Épica son de la persona: propón el cambio por la Bandeja.", r.name, w.Strs["ref"])), nil), nil
			}
		}
		args["ref"], args["sha"], args["fields"] = strings.TrimSpace(w.Strs["ref"]), sha, jsonArg(w.Fields)
	case ToolStoryAdd:
		if n := need("epic", "title"); n != "" {
			return fail(n + " is needed")
		}
		for tool, name := range map[string]string{"epic": "epic", "title": "title", "estimate": "estimate", "implements": "implements", "done_when": "done_when",
			"blocked_by": "blocked_by", "status": "status", "origin": "origin"} {
			if v := strings.TrimSpace(w.Strs[tool]); v != "" {
				args[name] = v
			}
		}
	case ToolAsk, ToolDecision, ToolRunPlan:
		if len(w.Spec) == 0 {
			return fail("the question, decision or plan is needed")
		}
		args["spec"] = jsonArg(w.Spec)
	case ToolApplied:
		if n := need("ref", "where"); n != "" {
			return fail(n + " is needed")
		}
		args["ref"], args["where"] = strings.TrimSpace(w.Strs["ref"]), strings.TrimSpace(w.Strs["where"])
	case ToolTriage:
		if n := need("ref", "result", "to"); n != "" {
			return fail(n + " is needed")
		}
		args["ref"], args["result"], args["to"] = strings.TrimSpace(w.Strs["ref"]), strings.TrimSpace(w.Strs["result"]), strings.TrimSpace(w.Strs["to"])
	case ToolPropose:
		if n := need("file", "level"); n != "" {
			return fail(n + " is needed")
		}
		for _, k := range []string{"file", "level", "form", "origin", "title", "slug"} {
			if v := strings.TrimSpace(w.Strs[k]); v != "" {
				args[k] = v
			}
		}
	}
	if o := declared[op]; o.HasArg("via") {
		args["via"] = "mcp"
		if o.HasArg("ade") {
			args["ade"] = cleanADE(w.ADE)
		}
	}
	res, err := r.b.Execute(ctx, ports.OperationRequest{Operation: op, Args: args, Apply: true})
	if err != nil {
		return refused(r, fmt.Sprintf("%s: %s", r.name, err.Error()), nil), nil
	}
	out := map[string]any{}
	if line := lastLine(res.Stdout); strings.HasPrefix(line, "{") {
		_ = json.Unmarshal([]byte(line), &out)
	} else if res.Stdout != "" {
		_ = json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &out)
	}
	if !res.OK() {
		msg := refusalMessage(res)
		return refused(r, fmt.Sprintf("%s: %s", r.name, msg), map[string]any{"error": msg, "stale": res.ExitCode == 3}), nil
	}
	out["ok"], out["repo"] = true, r.name
	if text := strings.TrimSpace(res.Stdout); len(out) == 2 && text != "" {
		out["output"] = text
	}
	return MCPAnswer{Summary: mcpWorkSummary(r.lang, r.name, tool, w, out), Data: out}, nil
}

func mcpWorkSummary(lang, repo, tool string, w MCPWork, out map[string]any) string {
	ref := str(out["ref"])
	if ref == "" {
		ref = w.Strs["ref"]
	}
	switch tool {
	case ToolStorySet:
		return tr(lang, fmt.Sprintf("%s: %s updated.", repo, ref), fmt.Sprintf("%s: %s actualizada.", repo, ref))
	case ToolStoryAdd:
		return tr(lang, fmt.Sprintf("%s: %s added to %s.", repo, ref, w.Strs["epic"]), fmt.Sprintf("%s: %s agregada a %s.", repo, ref, w.Strs["epic"]))
	case ToolAsk:
		return tr(lang, repo+": the question is open for the person.", repo+": la pregunta quedó abierta para la persona.")
	case ToolDecision:
		return tr(lang, repo+": the decision is told to the person.", repo+": la decisión quedó dicha a la persona.")
	case ToolApplied:
		return tr(lang, fmt.Sprintf("%s: %s marked as applied.", repo, w.Strs["ref"]), fmt.Sprintf("%s: %s marcada como aplicada.", repo, w.Strs["ref"]))
	case ToolTriage:
		return tr(lang, fmt.Sprintf("%s: %s triaged.", repo, w.Strs["ref"]), fmt.Sprintf("%s: %s en triage.", repo, w.Strs["ref"]))
	case ToolPropose:
		return tr(lang, repo+": the proposal is registered; the person decides.", repo+": la propuesta quedó registrada; la decide la persona.")
	case ToolSpecialistContext:
		return tr(lang, fmt.Sprintf("%s: the context of %s is ready.", repo, w.Strs["role"]), fmt.Sprintf("%s: el contexto de %s está listo.", repo, w.Strs["role"]))
	case ToolVerdicts:
		return tr(lang, repo+": the verdicts.", repo+": los veredictos.")
	case ToolVerdictRecord:
		return tr(lang, fmt.Sprintf("%s: the verdict of %s on %s is recorded. It approves nothing: what ratifies is the person's.", repo, w.Strs["role"], w.Strs["ref"]),
			fmt.Sprintf("%s: el veredicto de %s sobre %s quedó registrado. No aprueba nada: lo que ratifica es de la persona.", repo, w.Strs["role"], w.Strs["ref"]))
	case ToolSpecialistPropose:
		return tr(lang, fmt.Sprintf("%s: the draft for %s is staged. The person reads it and applies it in Sonar; you cannot.", repo, w.Strs["role"]),
			fmt.Sprintf("%s: el borrador de %s quedó listo. La persona lo lee y lo aplica en Sonar; tú no puedes.", repo, w.Strs["role"]))
	case ToolRunPlan:
		return tr(lang, fmt.Sprintf("%s: the run %s is ready; hand the person its command, nothing more.", repo, str(out["id"])),
			fmt.Sprintf("%s: el plan %s está listo; entrégale a la persona su comando, nada más.", repo, str(out["id"])))
	}
	return repo + ": done."
}
