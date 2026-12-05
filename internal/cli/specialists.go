package cli

import (
	"github.com/spf13/cobra"

	"github.com/GTT-Community/gtt-cli/internal/output"
)

// specialistCmd is `gtt specialist`: the project's reviewers.
func specialistCmd(e *env) *cobra.Command {
	cmd := &cobra.Command{Use: "specialist", Short: "The project's reviewers: designer, challenger, architecture reviewer, tester, inspector, security", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := e.app.SpecialistList(cmd.Context())
			return e.emit(res, err, func(p output.Printer) { p.Line("%s", res.Output) })
		}}
	cmd.AddCommand(&cobra.Command{Use: "list", Short: "Which reviewers the project has and how each one works", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := e.app.SpecialistList(cmd.Context())
			return e.emit(res, err, func(p output.Printer) { p.Line("%s", res.Output) })
		}},
		&cobra.Command{Use: "apply <role>", Short: "Apply the adjustment your agent drafted for a reviewer (you read it first; it is versioned with the project)", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				res, err := e.app.SpecialistApply(cmd.Context(), args[0])
				return e.emit(res, err, func(p output.Printer) { p.Line("%s", res.Output) })
			}})
	return cmd
}

// verdictCmd is `gtt verdict`: what the reviewers found.
func verdictCmd(e *env) *cobra.Command {
	cmd := &cobra.Command{Use: "verdict", Short: "What the reviewers found", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	var reason, by string
	override := &cobra.Command{Use: "override <STORY-n>", Short: "Let a Story a reviewer stopped go on, with a written reason (yours to decide)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := e.app.VerdictOverride(cmd.Context(), args[0], reason, by)
			return e.emit(res, err, func(p output.Printer) { p.Line("%s", res.Output) })
		}}
	override.Flags().StringVar(&reason, "reason", "", "why, at least 8 characters: it stays written")
	override.Flags().StringVar(&by, "by", "", "who decides")
	_ = override.MarkFlagRequired("reason")
	cmd.AddCommand(override)
	return cmd
}
