package app

import (
	"context"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The specialists of a project, from the terminal. Changing how a reviewer works, and letting a stopped Story go on, are the person's acts:
// each one is shown first and only what was shown is applied.

func (a *App) openSpecialists(ctx context.Context) (*Project, error) {
	p, err := a.open(ctx)
	if err != nil {
		return nil, err
	}
	if !supports(ctx, p.B, "specialist.apply") {
		return nil, &core.Error{Code: core.ExitIncompatible, Unmodified: true,
			What: "The installed GTT Bootstrap " + p.Release.Bootstrap.Version + " does not offer the specialists.", Next: "Run: gtt update"}
	}
	return p, nil
}

// SpecialistList says which reviewers the project has and how each one works.
func (a *App) SpecialistList(ctx context.Context) (StepResult, error) {
	p, err := a.openSpecialists(ctx)
	if err != nil {
		return StepResult{}, err
	}
	out, err := p.B.Execute(ctx, ports.OperationRequest{Operation: "specialist.list"})
	if err != nil {
		return StepResult{}, err
	}
	res := StepResult{Schema: core.OutputSchema, Action: "specialist.list", Output: strings.TrimSpace(out.Stdout)}
	if !out.OK() {
		return res, &core.Error{Code: core.ExitFailure, What: "The Bootstrap could not list the specialists.", Why: strings.TrimSpace(out.Stdout + "\n" + out.Stderr)}
	}
	return res, nil
}

// SpecialistApply applies the draft an agent staged for a role: the person reads what would change, and the yes is bound to that text.
func (a *App) SpecialistApply(ctx context.Context, role string) (StepResult, error) {
	res := StepResult{Schema: core.OutputSchema, Action: "specialist.apply", Target: role}
	p, err := a.openSpecialists(ctx)
	if err != nil {
		return res, err
	}
	args := map[string]string{"role": role}
	dry, err := p.B.Execute(ctx, ports.OperationRequest{Operation: "specialist.apply", Args: args, ConfirmedByHuman: true})
	if err != nil {
		return res, err
	}
	if !dry.OK() {
		return res, &core.Error{Code: core.ExitConflict, Unmodified: true, What: "The Bootstrap refused specialist.apply.", Why: strings.TrimSpace(dry.Stdout + "\n" + dry.Stderr)}
	}
	a.Report.Info("%s", strings.TrimRight(dry.Stdout, "\n"))
	ok, err := a.confirm("Apply this to the project? It is versioned with it (gtt-domain/specialists/).", false)
	if err != nil {
		return res, err
	}
	if !ok {
		return res, core.ErrCancelled
	}
	args["dry_sha"] = sha256Hex(dry.Stdout) // the yes is for the text that was shown
	done, err := p.B.Execute(ctx, ports.OperationRequest{Operation: "specialist.apply", Args: args, Apply: true, ConfirmedByHuman: true})
	if err != nil {
		return res, err
	}
	res.Output = strings.TrimSpace(done.Stdout + "\n" + done.Stderr)
	if !done.OK() {
		return res, &core.Error{Code: core.ExitFailure, What: "The Bootstrap could not apply specialist.apply.", Why: res.Output}
	}
	res.Applied = true
	a.log(p.Root, "specialist.apply", "success", map[string]any{"role": role})
	return res, nil
}

// VerdictOverride lets a Story that a specialist stopped go on, with a reason that stays written: the person's decision, never an agent's.
func (a *App) VerdictOverride(ctx context.Context, story, reason, by string) (StepResult, error) {
	p, err := a.openSpecialists(ctx)
	if err != nil {
		return StepResult{}, err
	}
	args := map[string]string{"story": story, "reason": reason}
	if by != "" {
		args["by"] = by
	}
	res, err := a.human(ctx, p.B, "verdict.override", args, "Let "+story+" go on although a specialist stopped it? Your reason stays written.")
	res.Target = story
	if err == nil {
		a.log(p.Root, "verdict.override", "success", map[string]any{"story": story})
	}
	return res, err
}
