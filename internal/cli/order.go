package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/GTT-Community/gtt-cli/internal/app"
	"github.com/GTT-Community/gtt-cli/internal/output"
)

// orderCmd is `gtt order`: your order of execution. Alone it shows what the agent takes next and why an Epic is skipped (it only reads);
// with an Epic and where it goes, or `clear`, it is your act: it shows what it would change, asks, and saves with your proof.
func orderCmd(e *env) *cobra.Command {
	var first, last, out bool
	var before string
	cmd := &cobra.Command{
		Use:   "order [EPIC-n]",
		Short: "Your order of execution: what comes next, and move an Epic in it",
		Long: "gtt order                      shows your order, what the agent takes next and why an Epic is skipped\n" +
			"gtt order EPIC-n --first       puts the Epic first in your order (--last, --before EPIC-m, --out take it out)\n" +
			"gtt order clear                writes no order: the agent asks again when it needs one\n\n" +
			"What is in your list is followed; what is not, is asked. The order is yours: the agent reads it and never changes it.\n" +
			"Moving an Epic and clearing are your acts: they show the effect and ask.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			where, n := "", 0
			for name, on := range map[string]bool{"first": first, "last": last, "out": out, "before": before != ""} {
				if on {
					where, n = name, n+1
				}
			}
			if len(args) == 0 {
				if n > 0 {
					return usage("Name the Epic to move: gtt order EPIC-007 --first")
				}
				res, err := e.app.Order(cmd.Context())
				return e.emit(res, err, func(p output.Printer) { e.renderOrder(p, res) })
			}
			if n != 1 {
				return usage("Say where %s goes: --first, --last, --before EPIC-n or --out", args[0])
			}
			res, err := e.app.OrderChange(cmd.Context(), app.OrderMove{Ref: args[0], Where: where, Anchor: before})
			return e.emit(res, err, func(p output.Printer) { renderOrderResult(p, res) })
		},
	}
	f := cmd.Flags()
	f.BoolVar(&first, "first", false, "put the Epic first in your order")
	f.BoolVar(&last, "last", false, "put the Epic last in your order")
	f.StringVar(&before, "before", "", "put the Epic right before this one (EPIC-n)")
	f.BoolVar(&out, "out", false, "take the Epic out of your order")
	cmd.AddCommand(&cobra.Command{Use: "clear", Short: "Write no order (your act)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := e.app.OrderClear(cmd.Context())
			return e.emit(res, err, func(p output.Printer) { renderOrderResult(p, res) })
		}})
	return cmd
}

func (e *env) renderOrder(p output.Printer, r app.OrderView) {
	if r.Message != "" {
		p.Line("%s", r.Message)
		return
	}
	if len(r.Epics) == 0 {
		p.Line("There is no open Epic: nothing to order.")
		return
	}
	if len(r.List) > 0 {
		by := ""
		if r.DecidedBy != "" {
			by = " (" + strings.TrimSpace(r.DecidedBy+" "+r.DecidedAt) + ")"
		}
		p.Line("Your order%s: %s", by, strings.Join(r.List, ", "))
	} else {
		p.Line("No order written: the agent goes by what is under way, then what is urgent, then the backlog.")
	}
	for _, x := range r.Epics {
		line := "  " + fmt.Sprintf("%3d", x.Pos) + "  " + x.Ref + "  " + cut(x.Title, 34)
		line += strings.Repeat(" ", max(0, 36-len([]rune(cut(x.Title, 34)))))
		if x.CanStart {
			if x.NextStory != "" {
				line += "  " + e.app.Lang.Sprintf("next: %s", x.NextStory)
			}
		} else {
			line += "  " + e.app.Lang.Sprintf("skipped: %s", e.app.OrderReason(x))
		}
		p.Line("%s", line+viaTag(e, x))
	}
	if r.Next != nil {
		p.Line("Next: %s (in %s)", r.Next.Story, r.Next.Epic)
	} else {
		p.Line("Next: nothing can start now")
	}
	for _, d := range r.Dead {
		p.Line("%s is in your list but it is closed or gone: it leaves at the next save", d)
	}
}

func viaTag(e *env, x app.OrderEpic) string {
	say := func(en, es string) string {
		if e.app.Lang.Code() == "es" {
			return "  [" + es + "]"
		}
		return "  [" + en + "]"
	}
	switch x.Via {
	case "in_progress":
		return say("under way", "en curso")
	case "urgent":
		return say("urgent", "urgente")
	case "list":
		return say("yours", "tuya")
	}
	return ""
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func renderOrderResult(p output.Printer, r app.OrderResult) {
	switch {
	case r.Message != "":
		p.Line("%s", r.Message)
	case r.Applied && len(r.List) == 0:
		p.Line("Your order is cleared: the agent asks again when it needs one.")
	case r.Applied:
		p.Line("Your order is saved: %s", strings.Join(r.List, ", "))
		if r.Next != nil {
			p.Line("The agent takes next: %s (in %s)", r.Next.Story, r.Next.Epic)
		}
	}
}
