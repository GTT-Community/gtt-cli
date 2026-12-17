package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/GTT-Community/gtt-cli/internal/app"
	"github.com/GTT-Community/gtt-cli/internal/output"
)

// docsCmd is `gtt docs`: the original documents of the project - which there are, what state each is in and which Epics came
// from it - and what you decide about them. It is not `gtt sources`, which tracks the initial MD. add, use and hide are your
// acts: each shows what it will do and asks; after the freeze they take your proof.
func docsCmd(e *env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "docs",
		Short: "The original documents: which there are, their Epics, register them",
		Long: "gtt docs list                     the documents, their state and the Epics that came from each\n" +
			"gtt docs add <file>               register a document where it is (--copy to copy it to docs/sources/)\n" +
			"gtt docs use <id> build|reference say whether it is for building or only for reference\n" +
			"gtt docs hide <file>              a file that is not a source of the project leaves the map (--undo)\n\n" +
			"Registering, marking and hiding are your acts. This is not `gtt sources`, which tracks the initial MD.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	list := &cobra.Command{Use: "list", Short: "The documents of the project and their Epics", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := e.app.DocsList(cmd.Context())
			return e.emit(res, err, func(p output.Printer) { e.renderDocs(p, res) })
		}}
	var add app.DocsAddOptions
	addCmd := &cobra.Command{Use: "add <file>", Short: "Register a document (your act)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			add.File = args[0]
			res, err := e.app.DocsAdd(cmd.Context(), add)
			return e.emit(res, err, func(p output.Printer) { renderDocsAct(p, res) })
		}}
	addCmd.Flags().StringVar(&add.ID, "id", "", "the ID it is cited by (DISENO-01); without it, the Bootstrap suggests one")
	addCmd.Flags().BoolVar(&add.Reference, "reference", false, "for reference only: no work is expected from it")
	addCmd.Flags().BoolVar(&add.Copy, "copy", false, "copy it to docs/sources/<ID>/ instead of registering it where it is")
	use := &cobra.Command{Use: "use <id|file> build|reference", Short: "Say whether a document is for building or for reference (your act)", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := e.app.DocsUse(cmd.Context(), args[0], strings.ToLower(args[1]))
			return e.emit(res, err, func(p output.Printer) { renderDocsAct(p, res) })
		}}
	var undo bool
	hide := &cobra.Command{Use: "hide <file>", Short: "Take a file that is not a source out of the map (your act)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := e.app.DocsHide(cmd.Context(), args[0], undo)
			return e.emit(res, err, func(p output.Printer) { renderDocsAct(p, res) })
		}}
	hide.Flags().BoolVar(&undo, "undo", false, "show it in the map again")
	cmd.AddCommand(list, addCmd, use, hide)
	return cmd
}

func renderDocsAct(p output.Printer, r app.DocsResult) {
	if r.Message != "" {
		p.Line("%s", r.Message)
		return
	}
	p.Line("%s", strings.TrimSpace(r.Output))
}

func (e *env) renderDocs(p output.Printer, r app.DocsList) {
	if r.Message != "" {
		p.Line("%s", r.Message)
		return
	}
	if len(r.Documents) == 0 {
		p.Line("No document found in the project.")
		return
	}
	p.Line("%d document(s)", len(r.Documents))
	for _, d := range r.Documents {
		label := d.ID
		if label == "" && d.SuggestedID != "" {
			label = "(" + d.SuggestedID + "?)"
		}
		if label == "" {
			label = "-"
		}
		line := "  " + pad(e.app.DocStateLabel(d.State), 22) + pad(label, 16) + d.Path
		if d.Changed {
			line += "  " + e.app.Lang.Sprintf("(changed)")
		}
		if len(d.Epics) > 0 {
			var refs []string
			for i, x := range d.Epics {
				if i == 8 {
					refs = append(refs, "...")
					break
				}
				refs = append(refs, strings.TrimPrefix(x.Ref, "EPIC-"))
			}
			line += "  <- " + e.app.Lang.Sprintf("Epics %s", strings.Join(refs, ", "))
		}
		p.Line("%s", line)
	}
}

func pad(s string, n int) string {
	if k := n - len([]rune(s)); k > 0 {
		return s + strings.Repeat(" ", k)
	}
	return s + " "
}
