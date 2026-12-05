package cli

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/GTT-Community/gtt-cli/internal/app"
)

// The tools of the agent's work. Each one writes only through an operation the Bootstrap declares for the agent (its catalog's
// door `mcp`): never an act of the person. Anything the Bootstrap refuses comes back as an error with its reason, and nothing is written.

type repoOnlyIn struct {
	Repo string `json:"repo,omitempty" jsonschema:"repo of the portfolio (folder name or path); omit for the project this server runs in"`
}

type storySetIn struct {
	Repo   string         `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Ref    string         `json:"ref" jsonschema:"the Story, for example STORY-003. Never an Epic: its goal, scope and approval are the person's"`
	Fields map[string]any `json:"fields" jsonschema:"fields to write: Status (Planned, In Progress, Blocked, Done, Cancelled), Estimate, Implements, Done when, Blocked by, Closed, Front, Release"`
	Sha    string         `json:"sha,omitempty" jsonschema:"sha of the block you read; omit it and the block as it stands now is used"`
}

type storyAddIn struct {
	Repo       string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Epic       string `json:"epic" jsonschema:"the Epic the Story belongs to, for example EPIC-001"`
	Title      string `json:"title" jsonschema:"what the Story delivers, one line"`
	Estimate   string `json:"estimate,omitempty" jsonschema:"for example 2h"`
	Implements string `json:"implements,omitempty" jsonschema:"anchors of the design it builds, for example design/EPIC-001#R-2, #F-1"`
	DoneWhen   string `json:"done_when,omitempty" jsonschema:"an example of the design and its executable evidence"`
	BlockedBy  string `json:"blocked_by,omitempty" jsonschema:"what blocks it, for example GAP-004"`
	Status     string `json:"status,omitempty" jsonschema:"Planned (default), In Progress, Blocked, Done or Cancelled"`
	Origin     string `json:"origin,omitempty" jsonschema:"the entry it comes from, for example IDEA-004"`
}

type specialistContextIn struct {
	Repo string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Role string `json:"role" jsonschema:"the specialist: designer, challenger, arch-reviewer, tester, inspector or security"`
	Ref  string `json:"ref,omitempty" jsonschema:"what to review: STORY-n, an Epic, a proposal or an ADR; omit for what is coming next"`
}

type verdictsIn struct {
	Repo string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Ref  string `json:"ref,omitempty" jsonschema:"only the verdicts on this Story or Epic"`
}

type verdictRecordIn struct {
	Repo       string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Role       string `json:"role" jsonschema:"the specialist whose review this is"`
	Ref        string `json:"ref" jsonschema:"what was reviewed"`
	Verdict    string `json:"verdict" jsonschema:"the specialist's own word, in the project's language (the context lists the three it may use)"`
	Sha        string `json:"sha" jsonschema:"the sha the context gave: the work as it was when it was reviewed"`
	Findings   string `json:"findings,omitempty" jsonschema:"how many findings the report holds, as a number"`
	ReportFile string `json:"report_file,omitempty" jsonschema:"a file of the project that holds the full report"`
	Model      string `json:"model,omitempty" jsonschema:"the model that reviewed it"`
}

type specialistProposeIn struct {
	Repo string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Role string `json:"role" jsonschema:"the specialist to adjust for this project"`
	File string `json:"file" jsonschema:"a file with the project's text for that specialist: it can only narrow what the role may do, never widen it"`
}

type askIn struct {
	Repo        string   `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Type        string   `json:"type" jsonschema:"the kind of question (product, money, legal, security, account, architecture...): what only the person can decide"`
	Header      string   `json:"header" jsonschema:"the topic in a few words"`
	Question    string   `json:"question" jsonschema:"the question, in plain words for someone who was not in the session"`
	Context     string   `json:"context" jsonschema:"what it is about, for the person who was not there"`
	Why         string   `json:"why" jsonschema:"what it unblocks"`
	Options     []string `json:"options" jsonschema:"two or three options, each \"short answer | what I will do if you choose it\""`
	Recommended int      `json:"recommended" jsonschema:"the number of the recommended option, from 1"`
	Blocks      string   `json:"blocks,omitempty" jsonschema:"the Story or Epic it blocks (required for the kinds that must name one)"`
	Terms       []string `json:"terms,omitempty" jsonschema:"each code or name the person could not guess, as \"term = what it is\""`
	Cites       []string `json:"cites,omitempty" jsonschema:"\"path#section | the exact words\" of the governed document the question comes from"`
}

type decisionIn struct {
	Repo    string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Affects string `json:"affects" jsonschema:"what it changes: scope, time, cost, security or design"`
	Title   string `json:"title" jsonschema:"the decision in one line"`
	What    string `json:"what" jsonschema:"what was decided"`
	Why     string `json:"why" jsonschema:"why"`
	Where   string `json:"where" jsonschema:"where it landed: a path, STORY-NNN or ADR-NNN that exists"`
}

type appliedIn struct {
	Repo  string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Ref   string `json:"ref" jsonschema:"the answered question or decision, for example ASK-012"`
	Where string `json:"where" jsonschema:"where you applied it: a path or STORY-NNN that exists"`
}

type triageIn struct {
	Repo   string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Ref    string `json:"ref" jsonschema:"the entry of the inbox, for example IDEA-004"`
	Result string `json:"result" jsonschema:"what you found (work, covered, spec, arch, scope, non-goal...)"`
	To     string `json:"to" jsonschema:"where it goes: the Story or Epic it became, what covers it, or the proposal"`
}

type proposeIn struct {
	Repo   string `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	File   string `json:"file" jsonschema:"your draft, a file you wrote under gtt-domain/proposals/drafts/"`
	Level  string `json:"level" jsonschema:"arch, spec, scope or non-goal"`
	Form   string `json:"form,omitempty" jsonschema:"the form of gtt-propose-change, for example 2"`
	Origin string `json:"origin,omitempty" jsonschema:"the entry it answers, for example IDEA-004"`
	Title  string `json:"title,omitempty"`
	Slug   string `json:"slug,omitempty"`
}

type runStep struct {
	Title   string `json:"title" jsonschema:"what the step does, no ' | ' inside"`
	Command string `json:"command" jsonschema:"one command"`
}

type runPlanIn struct {
	Repo    string    `json:"repo,omitempty" jsonschema:"repo of the portfolio; omit for the project this server runs in"`
	Slug    string    `json:"slug" jsonschema:"lowercase letters, digits and dashes"`
	What    string    `json:"what" jsonschema:"what running it does, one line"`
	Why     string    `json:"why" jsonschema:"the Story or reason"`
	Changes string    `json:"changes" jsonschema:"none, environment, data or code"`
	Steps   []runStep `json:"steps" jsonschema:"what to run, in order"`
	Checks  []string  `json:"checks,omitempty" jsonschema:"tools that must exist first, for example docker --version"`
	Next    string    `json:"next,omitempty" jsonschema:"what the person does after it ends"`
}

// registerWork adds the tools of the agent's work to the server.
func registerWork(s *mcp.Server, a *app.App) {
	reads := func(title string) *mcp.ToolAnnotations {
		no := false
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &no}
	}
	writes := func(title string) *mcp.ToolAnnotations {
		no := false
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: false, DestructiveHint: &no, IdempotentHint: false, OpenWorldHint: &no}
	}
	answer := func(tool string, req *mcp.CallToolRequest, w app.MCPWork) (*mcp.CallToolResult, any, error) {
		if info := req.Session.InitializeParams(); info != nil && info.ClientInfo != nil {
			w.ADE = info.ClientInfo.Name
		}
		ans, err := a.MCPAct(context.Background(), tool, w)
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		return &mcp.CallToolResult{IsError: ans.Refused, Content: []mcp.Content{&mcp.TextContent{Text: ans.Summary}, &mcp.TextContent{Text: ans.JSON()}}}, nil, nil
	}
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolQueue, Title: "What waits for you", Annotations: reads("What waits for you"),
		Description: "What waits for the agent in a repo: the findings that are yours to resolve and the answers of the person that are still to apply. Read it before choosing what to do next."},
		func(_ context.Context, req *mcp.CallToolRequest, in repoOnlyIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolQueue, req, app.MCPWork{Repo: in.Repo})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolStorySet, Title: "Write a Story", Annotations: writes("Write a Story"),
		Description: "Write fields of a Story of the plan: define it, estimate it, say what blocks it, move its Status, close it. Prefer this to editing gtt-domain/backlog.md. It refuses an Epic: its goal, scope and approval are the person's."},
		func(_ context.Context, req *mcp.CallToolRequest, in storySetIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolStorySet, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"ref": in.Ref, "sha": in.Sha}, Fields: in.Fields})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolStoryAdd, Title: "Add a Story", Annotations: writes("Add a Story"),
		Description: "Add a Story to an Epic as Planned, with the next free id. Prefer this to editing gtt-domain/backlog.md."},
		func(_ context.Context, req *mcp.CallToolRequest, in storyAddIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolStoryAdd, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"epic": in.Epic, "title": in.Title, "estimate": in.Estimate,
				"implements": in.Implements, "done_when": in.DoneWhen, "blocked_by": in.BlockedBy, "status": in.Status, "origin": in.Origin}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolAsk, Title: "Ask the person", Annotations: writes("Ask the person"),
		Description: "Open a question for the person, only for what is theirs to decide and the governed context cannot settle. It reaches them as a card. The Bootstrap refuses a question that does not meet its rules and says which."},
		func(_ context.Context, req *mcp.CallToolRequest, in askIn) (*mcp.CallToolResult, any, error) {
			spec := map[string]any{"type": in.Type, "header": in.Header, "question": in.Question, "context": in.Context, "why": in.Why, "options": in.Options,
				"recommended": in.Recommended, "blocks": in.Blocks, "terms": in.Terms, "cites": in.Cites}
			return answer(app.ToolAsk, req, app.MCPWork{Repo: in.Repo, Spec: spec})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolDecision, Title: "Tell a decision", Annotations: writes("Tell a decision"),
		Description: "Tell the person a decision you took that changes scope, time, cost, security or the design. It asks nothing of them."},
		func(_ context.Context, req *mcp.CallToolRequest, in decisionIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolDecision, req, app.MCPWork{Repo: in.Repo, Spec: map[string]any{"affects": in.Affects, "title": in.Title, "what": in.What, "why": in.Why, "where": in.Where}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolApplied, Title: "Mark an answer applied", Annotations: writes("Mark an answer applied"),
		Description: "Mark an answer of the person as applied, saying where. It never records their answer: only they answer."},
		func(_ context.Context, req *mcp.CallToolRequest, in appliedIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolApplied, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"ref": in.Ref, "where": in.Where}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolTriage, Title: "Triage an inbox entry", Annotations: writes("Triage an inbox entry"),
		Description: "Add your triage line to an idea of the inbox: what you found and where it goes. Triage decides nothing: the person accepts, rejects, parks or prioritizes."},
		func(_ context.Context, req *mcp.CallToolRequest, in triageIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolTriage, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"ref": in.Ref, "result": in.Result, "to": in.To}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolPropose, Title: "Register a proposal", Annotations: writes("Register a proposal"),
		Description: "Register a proposal you drafted as a PROP and open its review for the person. A proposal is never an approval."},
		func(_ context.Context, req *mcp.CallToolRequest, in proposeIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolPropose, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"file": in.File, "level": in.Level, "form": in.Form,
				"origin": in.Origin, "title": in.Title, "slug": in.Slug}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolRunPlan, Title: "Prepare a run", Annotations: writes("Prepare a run"),
		Description: "Write and check a run plan (RUN-n) for what the person must execute. You never run it and never write its script: hand the person its one command, as the answer says."},
		func(_ context.Context, req *mcp.CallToolRequest, in runPlanIn) (*mcp.CallToolResult, any, error) {
			steps := make([]map[string]string, 0, len(in.Steps))
			for _, st := range in.Steps {
				steps = append(steps, map[string]string{"title": st.Title, "command": st.Command})
			}
			return answer(app.ToolRunPlan, req, app.MCPWork{Repo: in.Repo, Spec: map[string]any{"slug": in.Slug, "what": in.What, "why": in.Why, "changes": in.Changes,
				"steps": steps, "checks": in.Checks, "next": in.Next}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolSpecialistContext, Title: "Context of a specialist", Annotations: reads("Context of a specialist"),
		Description: "Read what a reviewer of this project needs for a Story or an Epic: its text, the diff, the rules, what GTT already computed and the sha to record the verdict with. Read only."},
		func(_ context.Context, req *mcp.CallToolRequest, in specialistContextIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolSpecialistContext, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"role": in.Role, "ref": in.Ref}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolVerdicts, Title: "Verdicts", Annotations: reads("Verdicts"),
		Description: "Read the verdicts the specialists recorded, and whether each still holds for the work as it is now. Read only."},
		func(_ context.Context, req *mcp.CallToolRequest, in verdictsIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolVerdicts, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"ref": in.Ref}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolVerdictRecord, Title: "Record a verdict", Annotations: writes("Record a verdict"),
		Description: "Record what a specialist found, in the file where GTT can check it. A verdict approves nothing and ratifies nothing: only whether the work may go on is decided by the project's rule, and the person can always override it. It is refused when the work changed since the context was read."},
		func(_ context.Context, req *mcp.CallToolRequest, in verdictRecordIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolVerdictRecord, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"role": in.Role, "ref": in.Ref, "verdict": in.Verdict, "sha": in.Sha,
				"findings": in.Findings, "report_file": in.ReportFile, "model": in.Model}})
		})
	mcp.AddTool(s, &mcp.Tool{Name: app.ToolSpecialistPropose, Title: "Draft an adjustment of a specialist", Annotations: writes("Draft an adjustment of a specialist"),
		Description: "Stage a draft of how a specialist should work in this project. Nothing changes: the person reads what would change and applies it in Sonar. A draft can only narrow the role, never give it more permissions."},
		func(_ context.Context, req *mcp.CallToolRequest, in specialistProposeIn) (*mcp.CallToolResult, any, error) {
			return answer(app.ToolSpecialistPropose, req, app.MCPWork{Repo: in.Repo, Strs: map[string]string{"role": in.Role, "file": in.File}})
		})
}
