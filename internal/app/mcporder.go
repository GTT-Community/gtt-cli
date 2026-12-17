package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// gtt_order and gtt_sources: what the agent reads about the person's order of execution and about the original documents. Both
// read through one declared operation of the agent's door (order.show, source.map) and answer in the shape of the others: one
// summary line in the project's language, compact JSON, 50 items a page. Neither reaches an act of the person: the order is
// theirs (order.set), and so are registering, marking and hiding a document.

const sourceStates = "sin-registrar, pendiente, en-revision, con-epicas, terminado, solo-consulta, cita-sin-documento"

func (a *App) mcpOrder(ctx context.Context, args MCPArgs) (MCPAnswer, error) {
	r, bad := a.one(ctx, ToolOrder, args, false)
	if bad != nil {
		return *bad, nil
	}
	if !hasCapability(ctx, r.b, orderCapability, OpOrderShow) {
		return problemAnswer(r.need(MCPNeedsOrder, "order of execution")), nil
	}
	var view OrderView
	if err := a.mcpRun(ctx, r.b, ToolOrder, OpOrderShow, nil, &view); err != nil {
		r.fail(ToolOrder, "unreadable", "", fmt.Sprintf("%s: its order could not be read.", r.name))
		return problemAnswer(r), nil
	}
	rows := make([]map[string]any, 0, len(view.Epics))
	skipped := 0
	for _, e := range view.Epics {
		row := map[string]any{"ref": e.Ref, "title": e.Title, "pos": e.Pos, "via": e.Via, "listed": e.Listed, "lane": e.Lane,
			"can_start": e.CanStart, "why_not": e.WhyNot, "next_story": e.NextStory}
		if !e.CanStart {
			skipped++
			row["reason"] = e.Reason
		}
		rows = append(rows, row)
	}
	cut, pg := page(rows, args)
	data := map[string]any{"repo": r.name, "list": view.List, "sha": view.Sha, "decided_by": view.DecidedBy, "decided_at": view.DecidedAt,
		"next": view.Next, "epics": cut, "page": pg}
	if len(view.Dead) > 0 {
		data["dead"] = view.Dead
	}
	var line string
	switch {
	case len(rows) == 0:
		line = tr(r.lang, fmt.Sprintf("%s: no open Epic, nothing to order.", r.name), fmt.Sprintf("%s: no hay Épicas abiertas, nada que ordenar.", r.name))
	case view.Next != nil:
		line = tr(r.lang,
			fmt.Sprintf("%s: %d open Epics, %d in the person's order, %d skipped; next %s in %s.", r.name, len(rows), len(view.List), skipped, view.Next.Story, view.Next.Epic),
			fmt.Sprintf("%s: %d Épicas abiertas, %d en el orden de la persona, %d saltadas; sigue %s en %s.", r.name, len(rows), len(view.List), skipped, view.Next.Story, view.Next.Epic))
	default:
		line = tr(r.lang,
			fmt.Sprintf("%s: %d open Epics, %d in the person's order, %d skipped; nothing can start now.", r.name, len(rows), len(view.List), skipped),
			fmt.Sprintf("%s: %d Épicas abiertas, %d en el orden de la persona, %d saltadas; nada puede empezar ahora.", r.name, len(rows), len(view.List), skipped))
	}
	return MCPAnswer{Summary: line, Data: data}, nil
}

func (a *App) mcpSources(ctx context.Context, args MCPArgs) (MCPAnswer, error) {
	if args.State != "" && !oneOf(args.State, strings.Split(sourceStates, ", ")...) {
		return MCPAnswer{}, errors.New("state must be one of " + sourceStates)
	}
	r, bad := a.one(ctx, ToolSources, args, false)
	if bad != nil {
		return *bad, nil
	}
	if !supports(ctx, r.b, OpSourceMap) {
		return problemAnswer(r.need(MCPNeedsOrder, "document map")), nil
	}
	var m DocsList
	if err := a.mcpRun(ctx, r.b, ToolSources, OpSourceMap, nil, &m); err != nil {
		r.fail(ToolSources, "unreadable", "", fmt.Sprintf("%s: its document map could not be read.", r.name))
		return problemAnswer(r), nil
	}
	epic := strings.ToUpper(strings.TrimSpace(args.Epic))
	rows := make([]map[string]any, 0, len(m.Documents))
	changed, pending, unknown := 0, 0, 0
	for _, d := range m.Documents {
		switch d.State {
		case "pendiente":
			pending++
		case "sin-registrar":
			unknown++
		}
		if d.Changed {
			changed++
		}
		if args.State != "" && !strings.EqualFold(d.State, args.State) {
			continue
		}
		var from []map[string]any
		match := epic == ""
		for _, e := range d.Epics {
			from = append(from, map[string]any{"ref": e.Ref, "via": e.Via})
			match = match || strings.EqualFold(e.Ref, epic)
		}
		if !match {
			continue
		}
		rows = append(rows, map[string]any{"id": d.ID, "path": d.Path, "title": d.Title, "state": d.State, "changed": d.Changed, "kind": d.Kind,
			"bytes": d.Bytes, "use": d.Use, "suggested_id": d.SuggestedID, "epics": from})
	}
	cut, pg := page(rows, args)
	data := map[string]any{"repo": r.name, "documents": cut, "page": pg, "counts": m.Counts}
	line := tr(r.lang,
		fmt.Sprintf("%s: %d documents (%d pending, %d not registered, %d changed).", r.name, len(m.Documents), pending, unknown, changed),
		fmt.Sprintf("%s: %d documentos (%d pendientes, %d sin registrar, %d cambiados).", r.name, len(m.Documents), pending, unknown, changed))
	return MCPAnswer{Summary: line, Data: data}, nil
}
