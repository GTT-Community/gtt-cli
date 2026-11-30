package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/core"
)

// One Sonar server per scope: a project, a folder of projects or the portfolio. A person who works on several
// projects at once has one server, and one port, for each; none of them reads or shows another's project.
// Each leaves <home>/sonar/servers/<key>.json while it runs ({pid, port, name, folder}, no secret) and remembers
// its port in <key>.port, so that its address stays the same the next time when that port is free.

// SonarScope is what one server is for.
type SonarScope struct {
	Key    string // the file names and the mark the server answers with
	Name   string // what a person reads
	Folder string // the project or the folder; empty for the portfolio
}

var sonarKey = regexp.MustCompile(`^(all|(f-)?[0-9a-f]{16})$`)

// ValidSonarKey reports whether a key names a scope (it becomes a file name).
func ValidSonarKey(key string) bool { return sonarKey.MatchString(key) }

// ProjectMark is the mark of a folder: a digest of its real path. The Bootstrap's gtt_link.py computes the same
// one, and only gives the link of a server that says it holds the mark of the project it runs in.
func ProjectMark(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(filepath.Clean(path))
	}
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])[:16]
}

// sonarScopeHere is the scope of the folder gtt runs in.
func (a *App) sonarScopeHere(ctx context.Context, all bool) SonarScope {
	if all {
		return SonarScope{Key: "all", Name: "portfolio"}
	}
	if det := a.detect(ctx); a.Factory.Installed(det.Root) {
		return SonarScope{Key: ProjectMark(det.Root), Name: filepath.Base(det.Root), Folder: det.Root}
	}
	return SonarScope{Key: "f-" + ProjectMark(a.Cwd), Name: filepath.Base(a.Cwd), Folder: a.Cwd}
}

// SonarServerInfo is where a server listens. It holds no secret.
type SonarServerInfo struct {
	PID    int    `json:"pid"`
	Port   int    `json:"port"`
	Name   string `json:"name,omitempty"`
	Folder string `json:"folder,omitempty"`
}

func (a *App) sonarServersDir() string { return filepath.Join(a.sonarPortfolioDir(), "servers") }

func (a *App) sonarInfoPath(key string) string {
	return filepath.Join(a.sonarServersDir(), key+".json")
}

func (a *App) sonarPortPath(key string) string {
	return filepath.Join(a.sonarServersDir(), key+".port")
}

// sonarSharedInfoPath is where the single shared server of gtt 1.35 and earlier said where it listened.
func (a *App) sonarSharedInfoPath() string {
	return filepath.Join(a.sonarPortfolioDir(), "server.json")
}

func readInfoFile(path string) (SonarServerInfo, bool) {
	var info SonarServerInfo
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &info) != nil || info.Port <= 0 || info.Port > 65535 {
		return info, false
	}
	return info, true
}

func (a *App) readServerInfo(key string) (SonarServerInfo, bool) {
	return readInfoFile(a.sonarInfoPath(key))
}

type sonarPing struct {
	GTT      string   `json:"gtt"`
	Key      string   `json:"key"`
	Projects []string `json:"projects"`
}

// pingSonar asks a port what answers there.
func pingSonar(port int) (sonarPing, bool) {
	var said sonarPing
	c := &http.Client{Timeout: time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/_ping", port))
	if err != nil {
		return said, false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 || json.Unmarshal(body, &said) != nil || said.GTT != "sonar" {
		return said, false
	}
	return said, true
}

// serverAlive asks the port whether a Sonar server answers there.
func serverAlive(port int) bool {
	_, ok := pingSonar(port)
	return ok
}

// serverIs reports whether the server of this scope answers on the port: a remembered port that another Sonar took
// is not this one's.
func serverIs(port int, key string) bool {
	said, ok := pingSonar(port)
	return ok && said.Key == key
}

// sonarListen takes the port the scope used last time when it is free, else any free one, and remembers it.
func (a *App) sonarListen(key string) (net.Listener, error) {
	if data, err := os.ReadFile(a.sonarPortPath(key)); err == nil {
		if port, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && port > 1023 && port <= 65535 {
			if ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
				return ln, nil
			}
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	_ = os.WriteFile(a.sonarPortPath(key), []byte(strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)+"\n"), 0o600)
	return ln, nil
}

// SonarRunning is one server that answers.
type SonarRunning struct {
	Name   string `json:"name"`
	Folder string `json:"folder,omitempty"`
	URL    string `json:"url"`
	Port   int    `json:"port"`
	key    string
}

// SonarStatus is `gtt sonar status`.
type SonarStatus struct {
	Schema  int            `json:"schema"`
	Servers []SonarRunning `json:"servers"`
}

// running lists the servers that answer, by name; what a server that died left behind is removed.
func (a *App) running() []SonarRunning {
	entries, err := os.ReadDir(a.sonarServersDir())
	if err != nil {
		return nil
	}
	var out []SonarRunning
	for _, e := range entries {
		key, isInfo := strings.CutSuffix(e.Name(), ".json")
		if !isInfo || !ValidSonarKey(key) {
			continue
		}
		info, ok := a.readServerInfo(key)
		if !ok || !serverIs(info.Port, key) {
			_ = os.Remove(a.sonarInfoPath(key))
			continue
		}
		name := info.Name
		if name == "" {
			name = key
		}
		out = append(out, SonarRunning{Name: name, Folder: info.Folder, Port: info.Port, URL: fmt.Sprintf("http://127.0.0.1:%d/", info.Port), key: key})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Folder < out[j].Folder
	})
	return out
}

// SonarStatusAll is every Sonar server that runs for this person.
func (a *App) SonarStatusAll(_ context.Context) (SonarStatus, error) {
	return SonarStatus{Schema: core.OutputSchema, Servers: a.running()}, nil
}

// closeServer asks the server on the port to close and waits until it stops answering.
func closeServer(port int, secret []byte) error {
	if _, err := adminCall(port, secret, "/_admin/stop", map[string]any{}); err != nil {
		return err
	}
	for i := 0; i < 60 && serverAlive(port); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// closeSharedServer closes the single shared server an earlier gtt left running, if any: it held every project on one
// address and nothing talks to it any more.
func (a *App) closeSharedServer(secret []byte) bool {
	info, ok := readInfoFile(a.sonarSharedInfoPath())
	if !ok {
		return false
	}
	closed := serverAlive(info.Port) && closeServer(info.Port, secret) == nil
	_ = os.Remove(a.sonarSharedInfoPath())
	return closed
}

// SonarStop closes the server of the project (or folder) gtt runs in; with all, every one.
func (a *App) SonarStop(ctx context.Context, all bool) (SonarResult, error) {
	res := SonarResult{Schema: core.OutputSchema}
	secret, err := LoadSonarSecret(a.sonarPortfolioDir())
	if err != nil {
		return res, err
	}
	shared := a.closeSharedServer(secret)
	scope := a.sonarScopeHere(ctx, false)
	var closed, others []string
	for _, s := range a.running() {
		if !all && s.key != scope.Key {
			others = append(others, fmt.Sprintf("%s %s", s.Name, s.URL))
			continue
		}
		if err := closeServer(s.Port, secret); err != nil {
			return res, &core.Error{Code: core.ExitFailure, What: "The Sonar server of " + s.Name + " did not close.", Why: err.Error()}
		}
		_ = os.Remove(a.sonarInfoPath(s.key))
		closed = append(closed, s.Name)
	}
	if shared {
		closed = append(closed, "the shared server of an earlier gtt")
	}
	switch {
	case len(closed) > 0:
		res.Message = "Sonar closed: " + strings.Join(closed, ", ") + "."
	case all:
		res.Message = "No Sonar server is running."
	default:
		res.Message = "No Sonar server is running for " + scope.Name + "."
	}
	if len(others) > 0 {
		res.Message += " Still running: " + strings.Join(others, " · ") + " (all of them: gtt sonar stop --all)."
	}
	return res, nil
}
