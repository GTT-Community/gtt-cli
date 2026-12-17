package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The two halves around a server: the daemon (`gtt sonar serve-daemon`, started detached by `gtt sonar`) and the
// client (`gtt sonar`, `gtt sonar stop`), who talk through the file the daemon of each scope leaves (sonarscope.go)
// and the admin routes, which need the secret.

var sonarHTTP = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// keepWatchers makes sure each open repo has its watcher: the Bootstrap's own `gtt-sonar.sh watch`, which
// does nothing when one already runs. It is quiet and never fails the server.
func (a *App) keepWatchers(paths []string) {
	if a.Spawner == nil || a.Runner == nil {
		return
	}
	bash, err := a.Runner.LookPath("bash")
	if err != nil {
		return
	}
	for _, p := range paths {
		script := filepath.Join(p, ".gtt", "scripts", "gtt-sonar.sh")
		if _, err := os.Stat(script); err != nil {
			continue
		}
		_, _ = a.Spawner.Start(ports.Command{Path: bash, Args: []string{script, "watch"}, Dir: p})
	}
}

// SonarServe is the daemon of one scope: it listens on 127.0.0.1, says where, keeps the watchers, and closes
// after 8 hours without use or when told to. It returns when the server is closed, or at once when the scope
// already has one.
func (a *App) SonarServe(ctx context.Context, scope SonarScope) error {
	if !ValidSonarKey(scope.Key) {
		return &core.Error{Code: core.ExitUsage, What: "serve-daemon needs the key of its scope: it is started by `gtt sonar`."}
	}
	dir := a.sonarPortfolioDir()
	secret, err := LoadSonarSecret(dir)
	if err != nil {
		return &core.Error{Code: core.ExitFailure, What: "The Sonar secret could not be read or created in " + dir, Why: err.Error()}
	}
	if err := os.MkdirAll(a.sonarServersDir(), 0o700); err != nil {
		return err
	}
	if cur, ok := a.readServerInfo(scope.Key); ok && serverIs(cur.Port, scope.Key) {
		return nil // two `gtt sonar` at once: the first server is the one
	}
	ln, err := a.sonarListen(scope.Key)
	if err != nil {
		return err
	}
	srv := &SonarServer{App: a, Dir: dir, Secret: secret, Key: scope.Key}
	srv.SetPort(ln.Addr().(*net.TCPAddr).Port)
	srv.touch()
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	done := make(chan struct{})
	var once = make(chan struct{}, 1)
	stop := func() {
		select {
		case once <- struct{}{}:
			sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = hs.Shutdown(sctx)
			close(done)
		default:
		}
	}
	srv.Stop = stop
	info, _ := json.Marshal(SonarServerInfo{PID: os.Getpid(), Port: srv.port, Name: scope.Name, Folder: scope.Folder})
	if err := os.WriteFile(a.sonarInfoPath(scope.Key), append(info, '\n'), 0o600); err != nil {
		return err
	}
	defer func() {
		if cur, ok := a.readServerInfo(scope.Key); ok && cur.PID == os.Getpid() {
			_ = os.Remove(a.sonarInfoPath(scope.Key))
		}
	}()
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		n := 0
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				stop()
				return
			case <-tick.C:
				if srv.idleExpired() {
					stop()
					return
				}
				if n++; n%15 == 0 { // the watcher ends on its own after a while: bring it back while the server lives
					a.keepWatchers(srv.paths())
				}
			}
		}
	}()
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}

// SonarOpenOptions are the flags of `gtt sonar`.
type SonarOpenOptions struct {
	All    bool
	Log    bool
	NoOpen bool
	At     string // a reference (PROP-042, EPIC-003...) or a place of the page (`view=inbox&card=PROP-042`): open on it
}

// sonarServePaths are the repos this invocation shows: the project it is in, the portfolio (--all), or the
// projects found under the folder it is in.
func (a *App) sonarServePaths(ctx context.Context, all bool) ([]string, error) {
	if all {
		c, err := readSonarConfig()
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, r := range c.Repos {
			paths = append(paths, r.Path)
		}
		if len(paths) > 0 {
			return paths, nil
		}
		return a.FindProjects(a.Cwd), nil
	}
	if det := a.detect(ctx); a.Factory.Installed(det.Root) {
		return []string{det.Root}, nil
	}
	return a.FindProjects(a.Cwd), nil
}

// SonarOpen starts the server of this scope (or finds it running), tells it which repos to show, and opens the
// browser with a one-time code that the page exchanges for the human's cookie.
func (a *App) SonarOpen(ctx context.Context, o SonarOpenOptions) (SonarResult, error) {
	res := SonarResult{Schema: core.OutputSchema}
	paths, err := a.sonarServePaths(ctx, o.All)
	if err != nil {
		return res, err
	}
	if len(paths) == 0 {
		res.Message = "No GTT project in " + a.Cwd + " or the folders under it. Go to a folder with your projects, or to a project."
		return res, nil
	}
	dir := a.sonarPortfolioDir()
	secret, err := LoadSonarSecret(dir)
	if err != nil {
		return res, &core.Error{Code: core.ExitFailure, What: "The Sonar secret could not be read or created in " + dir, Why: err.Error(), Unmodified: true}
	}
	shared := a.closeSharedServer(secret)
	scope := a.sonarScopeHere(ctx, o.All)
	info, ok := a.readServerInfo(scope.Key)
	if !ok || !serverIs(info.Port, scope.Key) {
		if info, err = a.startServer(scope); err != nil {
			return res, err
		}
	}
	notes, err := adminCall(info.Port, secret, "/_admin/open", map[string]any{"repos": paths})
	if err != nil {
		return res, &core.Error{Code: core.ExitFailure, What: "The Sonar server did not accept the repos.", Why: err.Error(), Unmodified: true,
			Next: "Close it with `gtt sonar stop` and run `gtt sonar` again."}
	}
	view := "plan"
	switch {
	case len(paths) > 1:
		view = "portfolio"
	case o.Log:
		view = "activity"
	}
	query := url.Values{"code": {MintSonarCode(secret, time.Now())}, "view": {view}}
	if o.At != "" {
		where, ok := a.sonarPlaceOf(o.At, paths)
		if !ok {
			return res, &core.Error{Code: core.ExitUsage, Unmodified: true, What: "`" + o.At + "` is not a place Sonar has.",
				Next: "Give a reference (EPIC-001, STORY-004, PROP-042, IDEA-003, REV-065, ASK-7, DEC-2, ADR-005, GAP-3) or `gtt sonar` for the page."}
		}
		query.Set("at", where)
	}
	target := (&url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", info.Port), Path: "/enter", RawQuery: query.Encode()}).String()
	if shared {
		notes = append(notes, "The shared server of an earlier gtt was closed: each project now has its own Sonar, on its own port.")
	}
	res.Supported, res.Served, res.Port, res.Name, res.Notes = true, true, info.Port, scope.Name, notes
	res.Message = fmt.Sprintf("Sonar · %s is served at http://127.0.0.1:%d/ (running: gtt sonar status · close this one: gtt sonar stop; it closes by itself after 8 hours without use).", scope.Name, info.Port)
	if o.NoOpen {
		res.URL = target // valid 60 seconds, once
		return res, nil
	}
	if oerr := a.OpenPage(ctx, target); oerr != nil {
		res.Message += " The browser could not be opened (" + oerr.Error() + "): run `gtt sonar --no-open` and open the address it gives."
	}
	return res, nil
}

// startServer re-executes this binary in the background as the daemon of the scope and waits until it answers.
func (a *App) startServer(scope SonarScope) (SonarServerInfo, error) {
	var info SonarServerInfo
	if a.Spawner == nil {
		return info, &core.Error{Code: core.ExitUnavailable, Unmodified: true, What: "This gtt cannot start the Sonar server here.", Next: "Use: gtt sonar --static"}
	}
	exe, err := os.Executable()
	if err != nil {
		return info, err
	}
	_ = os.Remove(a.sonarInfoPath(scope.Key))
	args := []string{"sonar", "serve-daemon", "--key", scope.Key, "--name", scope.Name, "--folder", scope.Folder}
	if _, err := a.Spawner.Start(ports.Command{Path: exe, Args: args, Env: []string{"GTT_HOME=" + a.Home}}); err != nil {
		return info, &core.Error{Code: core.ExitFailure, Unmodified: true, What: "The Sonar server could not be started.", Why: err.Error(), Next: "Use: gtt sonar --static"}
	}
	for i := 0; i < 200; i++ {
		if cur, ok := a.readServerInfo(scope.Key); ok && serverIs(cur.Port, scope.Key) {
			return cur, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return info, &core.Error{Code: core.ExitUnavailable, Unmodified: true, What: "The Sonar server did not answer in time.", Next: "Try again, or use: gtt sonar --static"}
}

func adminCall(port int, secret []byte, path string, body any) ([]string, error) {
	data, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+mac(secret, "admin"))
	resp, err := sonarHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		OK    bool     `json:"ok"`
		Error string   `json:"error"`
		Notes []string `json:"notes"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	if resp.StatusCode != 200 || !out.OK {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, out.Error)
	}
	return out.Notes, nil
}

// idleExpired: 8 hours without use. Polling the snapshot is not use: a forgotten tab must not keep the server alive.
func (s *SonarServer) idleExpired() bool { return s.now().Sub(s.IdleSince()) > sonarIdleLimit }

var (
	atEpicStory = regexp.MustCompile(`^(?:EPIC|STORY)-[A-Za-z0-9]+$`)
	atInbox     = regexp.MustCompile(`^(?:PROP|IDEA)-\d+$`)
	atReview    = regexp.MustCompile(`^REV-(\d+)$`)
	atEvent     = regexp.MustCompile(`^(?:ASK|DEC)-\d+$`)
	atADR       = regexp.MustCompile(`^ADR-\d+$`)
	atHealth    = regexp.MustCompile(`^(?:(?:GAP|OBS)-\d+|(?:GOV|DEF|DLV|GTT|CODE)-[A-Z0-9-]+)$`)
	revAttended = regexp.MustCompile(`(?m)^(?:Atendida|Attended):`)
	revHeading  = regexp.MustCompile(`(?m)^# REV-\d+ · [^·\n]+ · ((?:PROP|IDEA)-\d+)`)
)

// sonarPlaceOf is the place in the page of what a person (or an agent's message) names: the same places gtt-link.sh gives
// (.gtt/scripts/gtt_link.py, route), so a link from the chat and `gtt sonar --at` arrive on the same card. A place already
// written as `view=...` is taken as it is. With several projects shown, the one this command runs in is named.
func (a *App) sonarPlaceOf(at string, paths []string) (string, bool) {
	at = strings.Trim(strings.TrimSpace(at), ".,;:()[]")
	where := ""
	switch {
	case strings.HasPrefix(at, "view="):
		return trimRoute(at)
	case atEpicStory.MatchString(at):
		// Always the Backlog, whatever the project's Bootstrap: a page that does not know that view takes the same filter in the Plan.
		where = "view=backlog&q=" + quoteAt(at)
	case atInbox.MatchString(at):
		where = "view=inbox&card=" + quoteAt(at)
	case atReview.MatchString(at):
		where = "view=inbox"
		if len(paths) == 1 {
			if n, err := strconv.Atoi(atReview.FindStringSubmatch(at)[1]); err == nil {
				name := fmt.Sprintf("REV-%03d", n)
				if data, err := os.ReadFile(filepath.Join(paths[0], "gtt-domain", "pending", name+".md")); err == nil {
					if !revAttended.Match(data) { // still waiting: its card in the Plan holds the options (the entry's page only parks or rejects)
						where = "view=plan&n=" + name + "&at=need-" + name
					} else if m := revHeading.FindSubmatch(data); m != nil {
						where = "view=inbox&card=" + string(m[1])
					}
				}
			}
		}
	case atEvent.MatchString(at):
		where = "view=plan&n=" + at + "&at=need-" + at
	case atADR.MatchString(at):
		where = "view=design&dt=adr"
	case atHealth.MatchString(at):
		where = "view=health&hq=" + quoteAt(at)
	default:
		return "", false
	}
	if len(paths) > 1 {
		where += "&repo=" + quoteAt(a.Cwd)
	}
	return where, sonarRouteOK.MatchString(where)
}

// routeTrimOrder is what a long route gives up first. The page remembers what is open and shut in its address; a route that goes
// through `gtt sonar --at` is one the server accepts only up to 6 parameters and 600 characters, and the place (view, q, card) matters more
// than which groups were open.
var routeTrimOrder = []string{"open", "shut", "qe"}

// trimRoute takes a place already written as `view=...` as it is when the server would accept it, and otherwise without `open`, `shut`
// and `qe`, in that order, until it does. A route that still does not fit is not a place.
func trimRoute(at string) (string, bool) {
	if sonarRouteOK.MatchString(at) {
		return at, true
	}
	parts := strings.Split(at, "&")
	for _, drop := range routeTrimOrder {
		kept := parts[:0:0]
		for _, part := range parts {
			if k, _, _ := strings.Cut(part, "="); k != drop {
				kept = append(kept, part)
			}
		}
		parts = kept
		if route := strings.Join(parts, "&"); sonarRouteOK.MatchString(route) {
			return route, true
		}
	}
	return "", false
}

// quoteAt escapes a value of the page's address the way the page reads it (a space is %20, never +).
func quoteAt(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "+", "%20") }
