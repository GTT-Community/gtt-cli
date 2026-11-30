package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// A large project takes long to read (hundreds of Stories and gaps): opening Sonar must not wait for that read, requests that arrive
// together share one, and what was read is kept.

// slowSnapshot is a Bootstrap whose sonar.snapshot waits until the test lets it go, and counts how often it was asked.
type slowSnapshot struct {
	*fakeBootstrap
	mu    sync.Mutex
	gate  chan struct{} // nil: answers at once
	reads int
}

func (f *slowSnapshot) Execute(ctx context.Context, req ports.OperationRequest) (ports.OperationResult, error) {
	f.mu.Lock()
	gate := f.gate
	if req.Operation == "sonar.snapshot" {
		f.reads++
	}
	f.mu.Unlock()
	if req.Operation == "sonar.snapshot" && gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ports.OperationResult{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fakeBootstrap.Execute(ctx, req)
}

func (f *slowSnapshot) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.reads }

func (f *slowSnapshot) hold() chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gate = make(chan struct{})
	return f.gate
}

func slowFixture(t *testing.T, withServe bool) (*served, *slowSnapshot) {
	t.Helper()
	s := serveFixture(t, withServe)
	slow := &slowSnapshot{fakeBootstrap: s.b}
	s.srv.App.Factory = spyFactory{b: slow}
	return s, slow
}

// open is what `gtt sonar` sends to the server that runs.
func (s *served) open(limit time.Duration) (int, string, error) {
	req, _ := http.NewRequest(http.MethodPost, s.ts.URL+"/_admin/open", strings.NewReader(`{"repos":[`+js(s.root)+`]}`))
	req.Header.Set("Authorization", "Bearer "+mac(s.srv.Secret, "admin"))
	resp, err := (&http.Client{Timeout: limit}).Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), nil
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

func TestOpenDoesNotWaitForTheSnapshot(t *testing.T) {
	s, slow := slowFixture(t, true)
	gate := slow.hold()
	defer close(gate)
	code, body, err := s.open(3 * time.Second)
	if err != nil || code != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("open answers while the project is still being read: %v %d %s", err, code, body)
	}
}

func TestOpenStillSaysWhichRepoIsReadOnlyWithoutReadingIt(t *testing.T) {
	s, slow := slowFixture(t, false)
	gate := slow.hold()
	defer close(gate)
	code, body, err := s.open(3 * time.Second)
	if err != nil || code != 200 || !strings.Contains(body, "1.23.0") || !strings.Contains(body, SonarServeNeeds) {
		t.Fatalf("the note about an older Bootstrap comes with the answer: %v %d %s", err, code, body)
	}
}

func TestRequestsThatArriveTogetherShareOneRead(t *testing.T) {
	s, slow := slowFixture(t, true)
	gate := slow.hold()
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if set := s.srv.snapshots(context.Background()); len(set.repos) != 1 || set.repos[0].entry["snapshot"] == nil {
				t.Errorf("every request gets the snapshot: %v", set.repos[0].entry)
			}
		}()
	}
	waitFor(t, "the first read starts", func() bool { return slow.count() >= 1 })
	time.Sleep(100 * time.Millisecond) // the others arrive while it runs
	close(gate)
	wg.Wait()
	if n := slow.count(); n != 1 {
		t.Errorf("five requests, one read: %d", n)
	}
}

func TestARequestThatGoesAwayDoesNotSpoilTheSharedRead(t *testing.T) {
	s, slow := slowFixture(t, true)
	gate := slow.hold()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *snapSet, 1)
	go func() { done <- s.srv.snapshots(ctx) }()
	waitFor(t, "the read starts", func() bool { return slow.count() == 1 })
	cancel()
	time.Sleep(50 * time.Millisecond)
	close(gate)
	if set := <-done; set.repos[0].entry["snapshot"] == nil {
		t.Errorf("a closed tab must not leave an unreadable project in the cache: %v", set.repos[0].entry)
	}
}

func TestWhatWasReadIsKeptEveryTimeNotOnlyTheFirst(t *testing.T) {
	s, slow := slowFixture(t, true)
	s.srv.snapshots(context.Background())
	for round := 1; round <= 3; round++ {
		s.clk.add(sonarSnapTTL + time.Second)
		s.srv.snapshots(context.Background())
		s.srv.snapshots(context.Background())
		if n := slow.count(); n != round+1 {
			t.Fatalf("round %d: one read when the copy is old, none right after: %d reads", round, n)
		}
	}
}

func TestACopyIsFreshFromWhenTheReadEnded(t *testing.T) {
	s, slow := slowFixture(t, true)
	gate := slow.hold()
	done := make(chan struct{})
	go func() { s.srv.snapshots(context.Background()); close(done) }()
	waitFor(t, "the read starts", func() bool { return slow.count() == 1 })
	s.clk.add(15 * time.Second) // a large project: the read takes longer than the copy lives
	close(gate)
	<-done
	s.srv.snapshots(context.Background())
	if n := slow.count(); n != 1 {
		t.Errorf("right after a slow read the copy is fresh: %d reads", n)
	}
}

func TestAnActDuringAReadIsNotHiddenByIt(t *testing.T) {
	s, slow := slowFixture(t, true)
	gate := slow.hold()
	done := make(chan struct{})
	go func() { s.srv.snapshots(context.Background()); close(done) }()
	waitFor(t, "the read starts", func() bool { return slow.count() == 1 })
	s.srv.invalidate() // an act wrote while the project was being read
	close(gate)
	<-done
	s.srv.snapshots(context.Background())
	if n := slow.count(); n != 2 {
		t.Errorf("what was read before the act is not kept: %d reads", n)
	}
}
