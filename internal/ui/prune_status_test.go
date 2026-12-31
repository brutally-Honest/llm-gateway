package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// gate holds a cleanup at its first report of phase until release is closed, and closes
// at when it gets there.
type gate struct {
	phase       string
	at, release chan struct{}
}

func newGate(phase string) *gate {
	return &gate{phase: phase, at: make(chan struct{}), release: make(chan struct{})}
}

func (g *gate) hook(pr store.PruneProgress) {
	if pr.Phase == g.phase && g.at != nil {
		close(g.at)
		g.at = nil
		<-g.release
	}
}

func cutoff30(t *testing.T, e *pruneEnv) time.Time {
	t.Helper()
	c, err := store.PruneCutoff(e.now(), 30)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Review 2, item 1: the status route reports a run capture.keep_days started, while it runs
// (phase and sessions) and after it ends (its result).
func TestPruneStatusReportsScheduledRun(t *testing.T) {
	e := newPruneEnv(t)
	if st := e.status(); st.State != PruneIdle {
		t.Fatalf("before any run: %+v", st)
	}
	g := newGate(store.PhaseDelete)
	at := g.at
	e.p.onProgress = g.hook
	done := make(chan error, 1)
	go func() {
		_, err := e.p.Run(context.Background(), cutoff30(t, e), SourceSchedule)
		done <- err
	}()
	<-at
	st := e.status()
	if st.State != PruneRunning || st.Source != SourceSchedule || st.Phase != store.PhaseDelete ||
		st.SessionsTotal != 1 || st.SessionsDone != 0 || st.StartedAt == "" {
		t.Errorf("while running: %+v", st)
	}
	// One cleanup at a time: the page is refused and the status stays the schedule's.
	q, _ := e.preview("30")
	if rec := e.post(q.Cutoff, q.Token, okHeader()); rec.Code != 409 {
		t.Errorf("post while the schedule runs = %d %s", rec.Code, rec.Body)
	}
	if st := e.status(); st.State != PruneRunning || st.Source != SourceSchedule {
		t.Errorf("after the refused post: %+v", st)
	}
	close(g.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st = e.status()
	if st.State != PruneDone || st.Source != SourceSchedule || st.Result == nil || st.Result.Sessions != 1 ||
		st.SessionsDone != 1 || st.FinishedAt == "" || st.Phase != "" {
		t.Errorf("after: %+v (result %+v)", st, st.Result)
	}
}

// The result stays until the next preview; a preview while a run goes on leaves it running.
func TestPruneStatusResultStaysUntilPreview(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	if rec := e.post(p.Cutoff, p.Token, okHeader()); rec.Code != 202 {
		t.Fatalf("post = %d", rec.Code)
	}
	if st := e.finished(); st.State != PruneDone {
		t.Fatalf("status = %+v", st)
	}
	if st := e.status(); st.State != PruneDone || st.Result == nil {
		t.Fatalf("a second read (another tab, a reload) = %+v", st)
	}
	e.preview("30")
	if st := e.status(); st.State != PruneIdle || st.Result != nil {
		t.Errorf("after a preview = %+v, want idle", st)
	}

	g := newGate(store.PhaseHide)
	at := g.at
	e.p.onProgress = g.hook
	if _, ok := e.p.begin(SourceSchedule); !ok {
		t.Fatal("reserve")
	}
	go func() { _, _ = e.p.run(context.Background(), cutoff30(t, e)) }()
	<-at
	e.preview("30")
	if st := e.status(); st.State != PruneRunning {
		t.Errorf("a preview during a run = %+v, want still running", st)
	}
	close(g.release)
	e.finished()
}

// Shutdown stops a cleanup the page started, between transactions; the status says it
// stopped, with the message the route gave before, and Wait returns.
func TestPruneShutdownStopsPageRun(t *testing.T) {
	e := newPruneEnv(t)
	base, stop := context.WithCancel(context.Background())
	g := newGate(store.PhaseDelete) // the session is hidden, its rows not yet deleted
	at := g.at
	e.p.onProgress = g.hook
	if err := e.p.Start(base, cutoff30(t, e), time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.p.Start(base, cutoff30(t, e), time.Minute, nil); !errors.Is(err, store.ErrPruneRunning) {
		t.Errorf("a second Start = %v, want ErrPruneRunning", err)
	}
	if _, err := e.p.Run(context.Background(), cutoff30(t, e), SourceSchedule); !errors.Is(err, store.ErrPruneRunning) {
		t.Errorf("Run during a page run = %v, want ErrPruneRunning", err)
	}
	<-at
	stop() // the server shuts down
	close(g.release)
	if !e.p.Wait(30 * time.Second) {
		t.Fatal("the page's cleanup did not stop")
	}
	st := e.status()
	if st.State != PruneFailed || st.Error == nil || st.Error.Code != "prune_failed" ||
		st.Error.Message != "the cleanup stopped before it finished; no session is half deleted; run it again" {
		t.Errorf("status = %+v (error %+v)", st, st.Error)
	}
	// Stopped after it hid the session and before it deleted anything: still hidden, and the
	// next run finishes it.
	if e.exists("old1") {
		t.Error("the hidden session shows again")
	}
	if _, err := e.p.Run(context.Background(), cutoff30(t, e), SourceCLI); err != nil {
		t.Fatal(err)
	}
	if e.exists("old1") || !e.exists("new1") {
		t.Error("the next run did not finish the old session, or deleted the recent one")
	}
}
