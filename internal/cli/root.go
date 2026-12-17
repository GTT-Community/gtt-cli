// Package cli is the Cobra command tree: it parses flags, calls one use
// case and renders its result. It holds no logic of its own.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/GTT-Community/gtt-cli/internal/app"
	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/output"
)

// Options are the global flags the composition root needs to wire an App.
type Options struct {
	JSON    bool
	Verbose bool
	Yes     bool
	NoInput bool
	Dir     string
	// LogLevel is the least severe internal log level written to stderr.
	LogLevel string
}

// Wire builds the use cases and the renderer for one invocation.
type Wire func(Options) (*app.App, output.Renderer, error)

type env struct {
	opts Options
	wire Wire
	app  *app.App
	out  output.Renderer
}

func (e *env) setup() error {
	if !slices.Contains(output.LogLevels, e.opts.LogLevel) {
		return usage("unknown log level %q: use %s", e.opts.LogLevel, strings.Join(output.LogLevels, ", "))
	}
	a, r, err := e.wire(e.opts)
	e.app, e.out = a, r
	return err
}

// emit renders a result; when the use case also failed, the result is still
// shown (a failed validation carries its report) and the error is returned.
func (e *env) emit(v any, err error, human func(p output.Printer)) error {
	if err == nil || e.opts.JSON {
		if rerr := e.out.Emit(v, human); rerr != nil && err == nil {
			return rerr
		}
	} else if showOnError(err) {
		_ = e.out.Emit(v, human)
	}
	return err
}

func showOnError(err error) bool {
	c := core.CodeOf(err)
	return c == core.ExitFailure
}

// Execute runs the CLI and returns the process exit code.
func Execute(ctx context.Context, wire Wire, args []string, stdout, stderr io.Writer) int {
	e := &env{wire: wire}
	root := newRoot(e)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return int(core.ExitOK)
	}
	var ran *reran
	if errors.As(err, &ran) {
		return ran.code // the upgraded gtt already said everything, including any failure
	}
	var ce *core.Error
	if !errors.As(err, &ce) {
		// Anything Cobra reports is an invalid invocation.
		ce = &core.Error{Code: core.ExitUsage, What: err.Error(), Next: "Run: gtt --help"}
	}
	if e.opts.JSON {
		doc := map[string]any{"schema": core.OutputSchema, "error": map[string]any{
			"exit_code": ce.Code, "what": ce.What, "why": ce.Why, "next": ce.Next, "project_unmodified": ce.Unmodified}}
		data, _ := json.MarshalIndent(doc, "", "  ")
		fmt.Fprintln(stderr, string(data))
	} else {
		fmt.Fprintln(stderr, ce.Render(e.out.Lang))
	}
	return int(ce.Code)
}

func newRoot(e *env) *cobra.Command {
	root := &cobra.Command{
		Use:   "gtt",
		Short: "GTT CLI - the operational doorway into GTT Bootstrap",
		Long: "gtt resolves, installs, selects, invokes, validates, updates, exports and recovers GTT Bootstrap.\n" +
			"It contains no GTT methodology: what GTT means and how it governs belongs to the Bootstrap.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return e.setup()
		},
		PersistentPostRun: func(cmd *cobra.Command, _ []string) {
			e.staleNotice(cmd)
			e.autoUpgrade(cmd)
		},
	}
	pf := root.PersistentFlags()
	pf.BoolVar(&e.opts.JSON, "json", false, "machine-readable JSON output")
	pf.BoolVarP(&e.opts.Verbose, "verbose", "v", false, "show detail")
	pf.BoolVarP(&e.opts.Yes, "yes", "y", false, "answer confirmations with yes (an explicit human pre-authorisation)")
	pf.BoolVar(&e.opts.NoInput, "no-input", false, "never prompt; fail when a human decision is missing")
	pf.StringVar(&e.opts.LogLevel, "log-level", "warn", "internal log level on stderr: error, warn, info, debug")
	pf.StringVarP(&e.opts.Dir, "dir", "C", "", "run as if started in this directory")
	root.AddCommand(
		initCmd(e), statusCmd(e), inspectCmd(e), validateCmd(e), resumeCmd(e), freezeCmd(e), doctorCmd(e), auditCmd(e),
		updateCmd(e), upgradeCmd(e), exportCmd(e), cleanCmd(e), versionCmd(e),
		configCmd(e), methodCmd(e), devMethodCmd(e), deliveryCmd(e), planCmd(e), reportCmd(e), runCmd(e), pendingCmd(e), answerCmd(e), checkCmd(e), changeCmd(e), proposalsCmd(e), promoteCmd(e), approveCmd(e), undoCmd(e), agentsCmd(e), sourcesCmd(e), designCmd(e), syncCmd(e), snapshotCmd(e), artifactCmd(e), orderCmd(e), docsCmd(e), releaseCmd(e), sonarCmd(e), mcpCmd(e), consultCmd(e), ideaCmd(e), inboxCmd(e), adrCmd(e), specialistCmd(e), verdictCmd(e),
	)
	return root
}

// usage builds an invalid-invocation error.
func usage(format string, args ...any) error {
	return &core.Error{Code: core.ExitUsage, Unmodified: true, What: fmt.Sprintf(format, args...)}
}

func addResolveFlags(cmd *cobra.Command, r *app.ResolveOptions) {
	f := cmd.Flags()
	f.StringVar(&r.Path, "bootstrap", "", "path to a local GTT Bootstrap package")
	f.StringVar(&r.Version, "bootstrap-version", "", "exact Bootstrap release to use instead of the one this CLI ships with")
	f.BoolVar(&r.Offline, "offline", false, "use only a local path or the verified cache")
}

// staleNotice tells, on the entry points only, that this binary is old. One line on stderr, never in
// --json, never a failure, no network: it only says what the binary already knows about its own age.
func (e *env) staleNotice(cmd *cobra.Command) {
	switch cmd.Name() {
	case "init", "status", "version":
	default:
		return
	}
	if e.opts.JSON {
		return
	}
	days, stale := core.StaleDays(time.Now())
	if !stale {
		return
	}
	fmt.Fprintf(cmd.ErrOrStderr(),
		"⚠ This gtt (%s) was built %d days ago; newer releases carry a more complete Bootstrap. Update: gtt upgrade (older gtt: npm i -g @gtt-community/gtt-cli)  |  Esta versión de gtt tiene %d días: actualiza con gtt upgrade.\n",
		core.Version, days, days)
}

// autoUpgrade looks for a newer gtt (cached, at most every few hours; see app.AutoUpgrade) and, inside a
// project, says when its Bootstrap is older than the one this gtt ships. One line on stderr each, never in
// --json, never a failure, nothing at all for `upgrade`, `update` and `init`, which are the acts themselves.
func (e *env) autoUpgrade(cmd *cobra.Command) {
	if e.opts.JSON || e.app == nil {
		return
	}
	switch cmd.Name() {
	case "upgrade", "update", "init", "help", "completion", "serve-daemon", "mcp":
		return
	}
	now := time.Now()
	if line := e.app.AutoUpgrade(cmd.Context(), now); line != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), line)
	}
	if line := e.app.ProjectBootstrapNotice(cmd.Context(), now); line != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), line)
	}
}
