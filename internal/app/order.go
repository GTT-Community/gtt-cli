package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// Your order (operations order.show and order.set): the list of Epics the person wants worked first, in gtt-domain/order.md.
// One function of the Bootstrap says what comes next and why an Epic is skipped (order.show); only the person writes the list
// (order.set), against the sha of the list they saw, with their proof. The CLI reads, works out the new list for a move and
// asks; the Bootstrap decides what can start and writes. It reads no Bootstrap file.

const (
	// OrderNeeds is the Bootstrap release that brings the order and the document map, as the commands say it.
	OrderNeeds = "1.40"

	orderCapability = "order.v1"

	OpOrderShow = "order.show"
	OpOrderSet  = "order.set"
	OpSourceMap = "source.map"
)

// OrderEpic is one open Epic as order.show gives it: where it stands and, when it cannot start, why.
type OrderEpic struct {
	Ref       string   `json:"ref"`
	Title     string   `json:"title"`
	Pos       int      `json:"pos"`
	Via       string   `json:"via"` // in_progress | list | urgent | backlog
	Listed    bool     `json:"listed"`
	Lane      string   `json:"lane"`
	CanStart  bool     `json:"can_start"`
	WhyNot    []string `json:"why_not"`
	Reason    string   `json:"reason,omitempty"` // the Bootstrap's words; the CLI says it again in the project's language
	NextStory string   `json:"next_story"`
}

// OrderNext is what the agent takes next.
type OrderNext struct {
	Epic  string `json:"epic"`
	Story string `json:"story"`
	Via   string `json:"via"`
}

// OrderView is `gtt order`.
type OrderView struct {
	Schema     int         `json:"schema"`
	Supported  bool        `json:"supported"`
	Message    string      `json:"message,omitempty"`
	Needs      string      `json:"needs_bootstrap,omitempty"`
	List       []string    `json:"list"`
	Sha        string      `json:"sha"`
	DecidedBy  string      `json:"decided_by,omitempty"`
	DecidedAt  string      `json:"decided_at,omitempty"`
	DecidedVia string      `json:"decided_via,omitempty"`
	Next       *OrderNext  `json:"next"`
	Epics      []OrderEpic `json:"epics"`
	Dead       []string    `json:"dead,omitempty"`
}

// OrderEffect is what saving a list would do, worked out by the Bootstrap and written nowhere.
type OrderEffect struct {
	NextBefore *OrderNext `json:"next_before"`
	NextAfter  *OrderNext `json:"next_after"`
	Moves      []struct {
		Epic string `json:"epic"`
		Days int    `json:"days"`
	} `json:"moves"`
	HasDates bool `json:"has_dates"`
	Breaks   []struct {
		Epic      string `json:"epic"`
		DependsOn string `json:"depends_on"`
	} `json:"breaks"`
}

// OrderSaved is the answer of order.set, as a dry run or applied.
type OrderSaved struct {
	OK     bool        `json:"ok"`
	Dry    bool        `json:"dry_run"`
	List   []string    `json:"list"`
	Sha    string      `json:"sha"`
	Effect OrderEffect `json:"effect"`
}

// OrderResult is what `gtt order EPIC-n --first` and `gtt order clear` report.
type OrderResult struct {
	Schema    int        `json:"schema"`
	Supported bool       `json:"supported"`
	Message   string     `json:"message,omitempty"`
	Needs     string     `json:"needs_bootstrap,omitempty"`
	Action    string     `json:"action,omitempty"`
	Applied   bool       `json:"applied"`
	Changed   bool       `json:"changed"`
	List      []string   `json:"list"`
	Next      *OrderNext `json:"next,omitempty"`
}

// OrderMove says where an Epic goes.
type OrderMove struct {
	Ref    string
	Where  string // first | last | before | out
	Anchor string // the Epic it goes before
}

// NeedsMessage is the one line a project whose Bootstrap lacks something gets: what is needed, what it has, what to run. It is a message, never a failure.
func NeedsMessage(what, have string) string {
	return fmt.Sprintf("%s needs a Bootstrap %s or newer (this project has %s): run gtt update", what, OrderNeeds, orUnknown(have))
}

// supportsOrder: the Bootstrap declares the order operations the commands use.
func supportsOrder(ctx context.Context, b ports.Bootstrap) bool {
	return supports(ctx, b, OpOrderShow) && supports(ctx, b, OpOrderSet)
}

// orderEpicRef accepts `epic-7` and `EPIC-007` as the reference of an Epic (upper-cased); a bare number is not one.
func orderEpicRef(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !strings.HasPrefix(s, "EPIC-") || len(s) == 5 || len(s) > 14 {
		return "", false
	}
	for _, c := range s[5:] {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return s, true
}

// resolveEpic finds the open Epic a reference names: the same text, or the same number (EPIC-7 is EPIC-007).
func resolveEpic(open []string, ref string) (string, bool) {
	if indexOf(open, ref) >= 0 {
		return ref, true
	}
	n := strings.TrimLeft(strings.TrimPrefix(ref, "EPIC-"), "0")
	for _, o := range open {
		if strings.TrimLeft(strings.TrimPrefix(o, "EPIC-"), "0") == n {
			return o, true
		}
	}
	return "", false
}

func (a *App) openOrder(ctx context.Context) (*Project, bool, error) {
	p, err := a.open(ctx)
	if err != nil {
		return nil, false, err
	}
	return p, supportsOrder(ctx, p.B), nil
}

func (p *Project) bootstrapVersion() string {
	if p == nil {
		return ""
	}
	return p.Release.Bootstrap.Version
}

// Order is `gtt order`: your order, what comes next and why some Epic is skipped.
func (a *App) Order(ctx context.Context) (OrderView, error) {
	res := OrderView{Schema: core.OutputSchema}
	p, ok, err := a.openOrder(ctx)
	if err != nil {
		return res, err
	}
	if !ok {
		res.Message, res.Needs = NeedsMessage("gtt order", p.bootstrapVersion()), OrderNeeds
		return res, nil
	}
	return a.orderShow(ctx, p)
}

func (a *App) orderShow(ctx context.Context, p *Project) (OrderView, error) {
	res := OrderView{Schema: core.OutputSchema}
	if _, err := a.query(ctx, p.B, OpOrderShow, nil, &res); err != nil {
		return res, err
	}
	res.Schema, res.Supported = core.OutputSchema, true
	if res.List == nil {
		res.List = []string{}
	}
	return res, nil
}

// OrderChange is `gtt order EPIC-n --first|--last|--before EPIC-m|--out`: the new list is worked out here from the one the
// Bootstrap shows, and saved as the person's act against the sha they saw.
func (a *App) OrderChange(ctx context.Context, mv OrderMove) (OrderResult, error) {
	res := OrderResult{Schema: core.OutputSchema}
	ref, ok := orderEpicRef(mv.Ref)
	if !ok {
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: fmt.Sprintf("%q is not an Epic.", mv.Ref), Next: "Use: gtt order EPIC-007 --first"}
	}
	switch mv.Where {
	case "first", "last", "out":
	case "before":
		if anchor, ok := orderEpicRef(mv.Anchor); ok {
			mv.Anchor = anchor
		} else {
			return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: fmt.Sprintf("%q is not an Epic.", mv.Anchor), Next: "Use: gtt order EPIC-007 --before EPIC-003"}
		}
		if mv.Anchor == ref {
			return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "An Epic cannot go before itself."}
		}
	default:
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "Say where it goes.", Next: "Use one of: --first, --last, --before EPIC-n, --out"}
	}
	p, supported, err := a.openOrder(ctx)
	if err != nil {
		return res, err
	}
	if !supported {
		res.Message, res.Needs = NeedsMessage("gtt order", p.bootstrapVersion()), OrderNeeds
		return res, nil
	}
	view, err := a.orderShow(ctx, p)
	if err != nil {
		return res, err
	}
	var whole []string
	for _, e := range view.Epics {
		whole = append(whole, e.Ref)
	}
	if found, ok := resolveEpic(whole, ref); ok {
		ref = found
	} else {
		return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: fmt.Sprintf("%s is not an open Epic of this backlog.", ref), Next: "See them with: gtt order"}
	}
	rest := without(view.List, ref)
	var next []string
	switch mv.Where {
	case "first":
		next = append([]string{ref}, rest...)
	case "last":
		next = append(append([]string{}, rest...), ref)
	case "out":
		if len(rest) == len(view.List) {
			res.Supported, res.List, res.Message = true, view.List, a.Lang.Sprintf("%s is not in your order: nothing to take out.", ref)
			return res, nil
		}
		next = rest
	case "before":
		anchor, ok := resolveEpic(whole, mv.Anchor)
		if !ok {
			return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: fmt.Sprintf("%s is not an open Epic of this backlog.", mv.Anchor), Next: "See them with: gtt order"}
		}
		if anchor == ref {
			return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "An Epic cannot go before itself."}
		}
		mv.Anchor = anchor
		base := rest
		if indexOf(rest, mv.Anchor) < 0 { // next to an Epic that is not in the list: the whole order as it is today becomes the list
			base = without(whole, ref)
		}
		at := indexOf(base, mv.Anchor)
		next = append(append(append([]string{}, base[:at]...), ref), base[at:]...)
	}
	res.Action = "order." + mv.Where
	return a.orderSave(ctx, p, view, next, res)
}

// OrderClear is `gtt order clear`: the list goes, and the agent asks again when it needs one.
func (a *App) OrderClear(ctx context.Context) (OrderResult, error) {
	res := OrderResult{Schema: core.OutputSchema, Action: "order.clear"}
	p, supported, err := a.openOrder(ctx)
	if err != nil {
		return res, err
	}
	if !supported {
		res.Message, res.Needs = NeedsMessage("gtt order", p.bootstrapVersion()), OrderNeeds
		return res, nil
	}
	view, err := a.orderShow(ctx, p)
	if err != nil {
		return res, err
	}
	if len(view.List) == 0 {
		res.Supported, res.List, res.Message = true, []string{}, a.Lang.Sprintf("There is no order written: nothing to clear.")
		return res, nil
	}
	return a.orderSave(ctx, p, view, nil, res)
}

func without(list []string, ref string) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		if r != ref {
			out = append(out, r)
		}
	}
	return out
}

func indexOf(list []string, ref string) int {
	for i, r := range list {
		if r == ref {
			return i
		}
	}
	return -1
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// orderArgs are the arguments of order.set for a whole list (empty clears it), against the sha that was seen.
func orderArgs(sha string, list []string) map[string]string {
	args := map[string]string{"sha": sha, "via": "cli"}
	if len(list) == 0 {
		args["clear"] = "true"
	} else {
		args["list"] = strings.Join(list, ",")
	}
	return args
}

// orderSave shows what saving the list would do (the Bootstrap's dry run, in plain words), asks, and saves it with the person's proof.
// A list that changed while the person chose is refused and nothing is written.
func (a *App) orderSave(ctx context.Context, p *Project, view OrderView, next []string, res OrderResult) (OrderResult, error) {
	res.Supported, res.List = true, next
	if next == nil {
		res.List = []string{}
	}
	if sameList(view.List, next) {
		res.Message = a.Lang.Sprintf("Your order stays as it is.")
		return res, nil
	}
	args := orderArgs(view.Sha, next)
	dry, err := p.B.Execute(ctx, ports.OperationRequest{Operation: OpOrderSet, Args: args, ConfirmedByHuman: true})
	if err != nil {
		return res, err
	}
	var shown OrderSaved
	if err := a.orderRefusal(dry, &shown); err != nil {
		return res, err
	}
	a.Report.Info("%s", strings.Join(a.orderPreview(view, shown), "\n"))
	if ok, err := a.confirm(a.Lang.Sprintf("Save this order?"), false); err != nil {
		return res, err
	} else if !ok {
		return res, core.ErrCancelled
	}
	done, err := p.B.Execute(ctx, ports.OperationRequest{Operation: OpOrderSet, Args: args, Apply: true, ConfirmedByHuman: true})
	if err != nil {
		return res, err
	}
	var saved OrderSaved
	if err := a.orderRefusal(done, &saved); err != nil {
		return res, err
	}
	res.Applied, res.Changed, res.List = true, true, saved.List
	if res.List == nil {
		res.List = []string{}
	}
	res.Next = saved.Effect.NextAfter
	a.log(p.Root, OpOrderSet, "success", map[string]any{"list": len(res.List)})
	return res, nil
}

// orderRefusal reads what order.set answered; a list that changed since it was shown (exit 3) or any other refusal is an error that says so.
func (a *App) orderRefusal(out ports.OperationResult, into *OrderSaved) error {
	text := strings.TrimSpace(out.Stdout + "\n" + out.Stderr)
	if out.ExitCode == 3 || strings.Contains(text, "STALE") {
		return &core.Error{Code: core.ExitConflict, Unmodified: true, What: a.Lang.Sprintf("Your order changed while you were choosing. Nothing was written."), Next: a.Lang.Sprintf("Look at it again with: gtt order")}
	}
	if !out.OK() {
		msg := refusalMessage(out)
		return &core.Error{Code: core.ExitConflict, Unmodified: true, What: "The Bootstrap refused order.set.", Why: msg}
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.Stdout)), into); err != nil {
		return &core.Error{Code: core.ExitFailure, What: "The Bootstrap result of order.set is unreadable.", Why: err.Error()}
	}
	return nil
}

// orderPreview is what saving would do, in short lines: the order, what the agent takes first, the dates that move and the
// dependencies the order puts the wrong way round.
func (a *App) orderPreview(view OrderView, s OrderSaved) []string {
	l := a.Lang
	var out []string
	if len(s.List) == 0 {
		out = append(out, l.Sprintf("Your order would be cleared: the agent asks again when it needs one."))
	} else {
		out = append(out, l.Sprintf("Your order would be: %s", strings.Join(s.List, ", ")))
	}
	byRef := map[string]OrderEpic{}
	for _, e := range view.Epics {
		byRef[e.Ref] = e
	}
	skipped := 0
	for _, r := range s.List {
		if e, ok := byRef[r]; ok && !e.CanStart && skipped < 3 {
			skipped++
			out = append(out, "  "+l.Sprintf("%s will be skipped: %s", r, a.OrderReason(e)))
		}
	}
	eff := s.Effect
	if n := eff.NextAfter; n != nil && (eff.NextBefore == nil || eff.NextBefore.Story != n.Story) {
		out = append(out, "  "+l.Sprintf("the agent would take %s (in %s) next", n.Story, n.Epic))
	} else if eff.NextAfter == nil {
		out = append(out, "  "+l.Sprintf("nothing could start with this order"))
	}
	for i, m := range eff.Moves {
		if i == 4 {
			out = append(out, "  "+l.Sprintf("and %d more dates move", len(eff.Moves)-4))
			break
		}
		switch {
		case m.Days < 0:
			out = append(out, "  "+l.Sprintf("%s ends %d day(s) sooner", m.Epic, -m.Days))
		case m.Days > 0:
			out = append(out, "  "+l.Sprintf("%s ends %d day(s) later", m.Epic, m.Days))
		}
	}
	for _, b := range eff.Breaks {
		out = append(out, "  "+l.Sprintf("careful: %s depends on %s, which would come after it", b.Epic, b.DependsOn))
	}
	return out
}

// OrderReason says in the project's language why an Epic cannot start now: what the Bootstrap gave as codes, in short plain words.
func (a *App) OrderReason(e OrderEpic) string {
	l := a.Lang
	var parts []string
	for _, why := range e.WhyNot {
		kind, arg, _ := strings.Cut(why, ":")
		switch kind {
		case "proposed":
			parts = append(parts, l.Sprintf("waits for your approval"))
		case "depends":
			parts = append(parts, l.Sprintf("depends on %s, which is not finished", arg))
		case "blocked":
			parts = append(parts, l.Sprintf("its Stories are blocked"))
		case "no_ready_story":
			parts = append(parts, l.Sprintf("has no Story ready"))
		case "waits_human":
			parts = append(parts, l.Sprintf("%s waits for you", arg))
		case "unknown_dep":
			parts = append(parts, l.Sprintf("it depends on %s, which does not exist", arg))
		default:
			parts = append(parts, why)
		}
	}
	if len(parts) == 0 {
		return e.Reason
	}
	return strings.Join(parts, "; ")
}
