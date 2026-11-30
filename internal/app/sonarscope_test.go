package app

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// A person works on several projects at once: each has its own Sonar, on its own port, that holds and says only its
// project, and the same address the next time.

type daemon struct {
	scope SonarScope
	info  SonarServerInfo
	done  chan error
}

func raise(t *testing.T, a *App, scope SonarScope) daemon {
	t.Helper()
	d := daemon{scope: scope, done: make(chan error, 1)}
	go func() { d.done <- a.SonarServe(context.Background(), scope) }()
	for i := 0; i < 300; i++ {
		if cur, ok := a.readServerInfo(scope.Key); ok && serverIs(cur.Port, scope.Key) {
			d.info = cur
			return d
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the Sonar of %s never answered", scope.Name)
	return d
}

func (d daemon) closed(t *testing.T) {
	t.Helper()
	select {
	case err := <-d.done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the Sonar of %s did not close", d.scope.Name)
	}
}

func fourProjects(t *testing.T) (*App, *fakeBootstrap, []SonarScope) {
	t.Helper()
	b := &fakeBootstrap{compatible: true, results: map[string]ports.OperationResult{}}
	a, _ := newApp(t, b)
	var scopes []SonarScope
	for _, name := range []string{"alpha", "beta", "gamma", "delta"} {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, SonarScope{Key: ProjectMark(dir), Name: name, Folder: dir})
	}
	t.Cleanup(func() { _, _ = a.SonarStop(context.Background(), true) })
	return a, b, scopes
}

func hold(t *testing.T, a *App, d daemon) {
	t.Helper()
	secret, err := LoadSonarSecret(a.sonarPortfolioDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adminCall(d.info.Port, secret, "/_admin/open", map[string]any{"repos": []string{d.scope.Folder}}); err != nil {
		t.Fatal(err)
	}
}

func TestFourProjectsHaveFourSonarsEachSayingOnlyItsOwn(t *testing.T) {
	a, _, scopes := fourProjects(t)
	var ds []daemon
	ports := map[int]bool{}
	for _, s := range scopes {
		d := raise(t, a, s)
		hold(t, a, d)
		ds = append(ds, d)
		ports[d.info.Port] = true
	}
	if len(ports) != 4 {
		t.Fatalf("four projects, four ports: %v", ports)
	}
	for _, d := range ds {
		said, ok := pingSonar(d.info.Port)
		if !ok || said.Key != d.scope.Key || len(said.Projects) != 1 || said.Projects[0] != ProjectMark(d.scope.Folder) {
			t.Errorf("%s says it holds only itself: %+v", d.scope.Name, said)
		}
	}
	status, err := a.SonarStatusAll(context.Background())
	if err != nil || len(status.Servers) != 4 {
		t.Fatalf("status lists the four: %+v %v", status, err)
	}
	var names []string
	for _, s := range status.Servers {
		names = append(names, s.Name)
		if s.URL != "http://127.0.0.1:"+strconv.Itoa(s.Port)+"/" {
			t.Errorf("each with its exact address: %+v", s)
		}
	}
	if strings.Join(names, ",") != "alpha,beta,delta,gamma" {
		t.Errorf("by name: %v", names)
	}
}

func TestStopClosesTheSonarOfWhereYouAreAndLeavesTheOthers(t *testing.T) {
	a, b, scopes := fourProjects(t)
	// gtt runs inside a project: the fake factory takes its root as the one installed
	here := SonarScope{Key: ProjectMark(b.root), Name: filepath.Base(b.root), Folder: b.root}
	a.Cwd = b.root
	mine, other := raise(t, a, here), raise(t, a, scopes[1])
	res, err := a.SonarStop(context.Background(), false)
	if err != nil || !strings.Contains(res.Message, here.Name) || !strings.Contains(res.Message, "Still running: beta") || !strings.Contains(res.Message, "--all") {
		t.Fatalf("stop closes this project's and says what still runs: %q %v", res.Message, err)
	}
	mine.closed(t)
	if !serverIs(other.info.Port, other.scope.Key) {
		t.Fatal("the other project's Sonar was closed too")
	}
	res, err = a.SonarStop(context.Background(), false)
	if err != nil || !strings.Contains(res.Message, "No Sonar server is running for "+here.Name) || !strings.Contains(res.Message, "beta") {
		t.Errorf("with none of its own it closes nobody's: %q %v", res.Message, err)
	}
	third := raise(t, a, scopes[2])
	res, err = a.SonarStop(context.Background(), true)
	if err != nil || !strings.Contains(res.Message, "beta") || !strings.Contains(res.Message, "gamma") {
		t.Errorf("--all closes every one: %q %v", res.Message, err)
	}
	other.closed(t)
	third.closed(t)
	if s, _ := a.SonarStatusAll(context.Background()); len(s.Servers) != 0 {
		t.Errorf("none left: %+v", s.Servers)
	}
}

func TestAProjectKeepsItsPortAndNeverTakesAnothersWord(t *testing.T) {
	a, _, scopes := fourProjects(t)
	first := raise(t, a, scopes[0])
	port := first.info.Port
	secret, _ := LoadSonarSecret(a.sonarPortfolioDir())
	if err := closeServer(port, secret); err != nil {
		t.Fatal(err)
	}
	first.closed(t)
	again := raise(t, a, scopes[0])
	if again.info.Port != port {
		t.Errorf("the same address the next time: %d then %d", port, again.info.Port)
	}
	if err := closeServer(again.info.Port, secret); err != nil {
		t.Fatal(err)
	}
	again.closed(t)
	// something else holds the remembered port now
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Skip("the port could not be taken for the test: " + err.Error())
	}
	defer ln.Close()
	moved := raise(t, a, scopes[0])
	if moved.info.Port == port {
		t.Fatal("it cannot be on a taken port")
	}
	if serverIs(moved.info.Port, scopes[1].Key) {
		t.Error("a server never answers for another scope")
	}
}

func TestASecondDaemonOfTheSameProjectLeavesTheFirst(t *testing.T) {
	a, _, scopes := fourProjects(t)
	first := raise(t, a, scopes[0])
	done := make(chan error, 1)
	go func() { done <- a.SonarServe(context.Background(), scopes[0]) }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the second server stayed")
	}
	if cur, ok := a.readServerInfo(scopes[0].Key); !ok || cur.Port != first.info.Port {
		t.Errorf("the first one is still the one: %+v", cur)
	}
}

func TestADaemonNeedsAKeyThatIsAFileName(t *testing.T) {
	a, _, _ := fourProjects(t)
	for _, key := range []string{"", "../x", "ALL", "f-123", "0123456789abcdeg", "all/.."} {
		if err := a.SonarServe(context.Background(), SonarScope{Key: key}); err == nil {
			t.Errorf("the key %q was accepted", key)
		}
	}
}

func TestEachServerDrawsInItsOwnFolder(t *testing.T) {
	one := &SonarServer{Dir: "/h/sonar", Key: "0123456789abcdef"}
	two := &SonarServer{Dir: "/h/sonar", Key: "fedcba9876543210"}
	if one.serveDir() == two.serveDir() || filepath.Base(one.serveDir()) != one.Key {
		t.Errorf("two servers must not write over each other's pages: %s %s", one.serveDir(), two.serveDir())
	}
}

// The cookie of the person is shared by every port of 127.0.0.1: a page of one Sonar still cannot write in another.
func TestThePageOfOneSonarCannotWriteInAnother(t *testing.T) {
	s := serveFixture(t, true)
	s.login()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	resp, _ := s.do("POST", "/api/act", `{"repo":`+js(s.root)+`,"op":"backlog.set","args":{}}`, map[string]string{"Origin": other.URL})
	if resp.StatusCode != http.StatusForbidden || len(s.requestsOf("backlog.set")) != 0 {
		t.Errorf("another port is another origin: %d", resp.StatusCode)
	}
}

func TestTheSharedServerOfAnEarlierGttIsClosedAndForgotten(t *testing.T) {
	a, _, _ := fourProjects(t)
	secret, err := LoadSonarSecret(a.sonarPortfolioDir())
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{}, 1)
	var old *httptest.Server
	old = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_ping":
			_, _ = w.Write([]byte(`{"gtt":"sonar"}`)) // an earlier gtt says nothing else
		case "/_admin/stop":
			_, _ = w.Write([]byte(`{"ok":true}`))
			stopped <- struct{}{}
			go old.Close()
		default:
			w.WriteHeader(404)
		}
	}))
	port := old.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(a.sonarSharedInfoPath(), []byte(`{"pid":1,"port":`+strconv.Itoa(port)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !a.closeSharedServer(secret) {
		t.Fatal("it was not closed")
	}
	<-stopped
	if _, err := os.Stat(a.sonarSharedInfoPath()); !os.IsNotExist(err) {
		t.Error("and its file is gone")
	}
	if a.closeSharedServer(secret) {
		t.Error("there is nothing left to close")
	}
}
