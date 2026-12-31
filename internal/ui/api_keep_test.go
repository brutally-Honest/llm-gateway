package ui

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// keepEnv is pruneEnv with a config file: one session of 40 days, one call of 50 days with no
// session, one recent session.
type keepEnv struct {
	*pruneEnv
	path string
	// stop is the gateway's shutdown, as far as a cleanup from the page sees it.
	stop context.CancelFunc
}

func newKeepEnv(t *testing.T, text string, days int) *keepEnv {
	t.Helper()
	e := &keepEnv{pruneEnv: newPruneEnv(t), path: filepath.Join(t.TempDir(), "config.yaml")}
	e.write(text)
	keep := keepdays.New(keepdays.Options{Path: e.path, Days: days, Load: keepdays.LoaderFor(nil, nil)})
	r, err := store.OpenReader(e.p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	e.stop = stop
	e.h = testHandler(t, Deps{Addr: addr, Ctx: ctx, Reader: r, Now: e.now, Pruner: e.p, Keep: keep, prune: e.state})
	return e
}

func (e *keepEnv) write(text string) {
	e.t.Helper()
	if err := os.WriteFile(e.path, []byte(text), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *keepEnv) file() string {
	b, err := os.ReadFile(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *keepEnv) keep() keepJSON {
	e.t.Helper()
	rec := e.do(req{method: "GET", path: "/api/keep-days"})
	var k keepJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &k); rec.Code != 200 || err != nil {
		e.t.Fatalf("keep-days = %d %s", rec.Code, rec.Body)
	}
	return k
}

func (e *keepEnv) preview(days string) keepPreviewJSON {
	e.t.Helper()
	rec := e.do(req{method: "GET", path: "/api/keep-days/preview?days=" + days + "&rev=" + e.keep().Rev})
	var p keepPreviewJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &p); rec.Code != 200 || err != nil {
		e.t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	return p
}

func (e *keepEnv) post(q keepRequest, header map[string]string) (int, string) {
	e.t.Helper()
	b, _ := json.Marshal(q)
	h := map[string]string{"Origin": "http://" + addr, "Content-Type": "application/json"}
	for k, v := range header {
		h[k] = v
	}
	rec := e.do(req{method: "POST", path: "/api/keep-days", body: string(b), header: h})
	return rec.Code, rec.Body.String()
}

func (e *keepEnv) calls() int {
	e.t.Helper()
	plan, err := e.s.PlanPrune(e.t.Context(), e.now().Add(time.Hour))
	if err != nil {
		e.t.Fatal(err)
	}
	return plan.Exchanges
}

const forever = "capture:\n  workers: 1\n"

// R3, AC8, AC9: "Save and delete" saves the number, then deletes what the preview showed.
func TestKeep_SaveAndDelete(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	p := e.preview("30")
	if !p.Deletes || p.Sessions != 1 || p.Calls != 3 {
		t.Fatalf("preview %+v", p)
	}
	code, body := e.post(keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token, Delete: true}, nil)
	if code != http.StatusAccepted {
		t.Fatalf("%d %s", code, body)
	}
	if st := e.finished(); st.State != PruneDone || st.Result.Calls != 3 {
		t.Errorf("status %+v", st)
	}
	if !strings.Contains(e.file(), "keep_days: 30\n") || e.keep().Days != 30 || e.calls() != 1 {
		t.Errorf("file %q, page %d, calls %d", e.file(), e.keep().Days, e.calls())
	}
}

// R3: a number that deletes is not saved by a request that does not say so.
func TestKeep_DeletingNeedsTheYes(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	p := e.preview("30")
	code, body := e.post(keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token}, nil)
	if code != http.StatusConflict || !strings.Contains(body, "confirmation_required") {
		t.Errorf("%d %s", code, body)
	}
	if e.file() != forever || e.calls() != 4 {
		t.Error("something changed")
	}
}

// AC8: a number that deletes nothing now, and forever, are saved at once; no cleanup runs.
func TestKeep_SaveWithoutDeleting(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	for _, days := range []string{"365", "forever"} {
		p := e.preview(days)
		if p.Deletes {
			t.Fatalf("%s: %+v", days, p)
		}
		if code, body := e.post(keepRequest{Days: days, Cutoff: p.Cutoff, Token: p.Token}, nil); code != 200 {
			t.Fatalf("%s: %d %s", days, code, body)
		}
	}
	if e.keep().Days != 0 || e.status().State != PruneIdle || e.calls() != 4 {
		t.Errorf("keep %+v, calls %d", e.keep(), e.calls())
	}
}

// AC13: every guard of POST /api/prune, and the token's own ties. Each refusal changes nothing.
func TestKeep_Guards(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	other := e.preview("35")
	good := func() keepRequest {
		p := e.preview("30")
		return keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token, Delete: true}
	}
	for name, c := range map[string]struct {
		change func(*keepRequest)
		header map[string]string
		code   int
	}{
		"other origin":   {nil, map[string]string{"Origin": "http://evil.example"}, 403},
		"no origin":      {nil, map[string]string{"Origin": ""}, 403},
		"form":           {nil, map[string]string{"Content-Type": "text/plain"}, 400},
		"no token":       {func(q *keepRequest) { q.Token = "" }, nil, 400},
		"unknown token":  {func(q *keepRequest) { q.Token = "x" }, nil, 403},
		"smaller number": {func(q *keepRequest) { q.Days = "1" }, nil, 403},
		"forever":        {func(q *keepRequest) { q.Days = "forever" }, nil, 403},
		"zero":           {func(q *keepRequest) { q.Days = "0" }, nil, 400},
		"later cutoff":   {func(q *keepRequest) { q.Cutoff += "0" }, nil, 403},
		"token of 35":    {func(q *keepRequest) { q.Token = other.Token }, nil, 403},
		"large body":     {func(q *keepRequest) { q.Token = strings.Repeat("x", 5000) }, nil, 400},
	} {
		q := good()
		if c.change != nil {
			c.change(&q)
		}
		if code, body := e.post(q, c.header); code != c.code {
			t.Errorf("%s: %d %s, want %d", name, code, body, c.code)
		}
	}
	// used once
	q := good()
	q.Delete = false
	e.post(q, nil)
	if code, _ := e.post(q, nil); code != 403 {
		t.Errorf("second use: %d", code)
	}
	// expired
	q = good()
	e.advance(pruneTokenTTL)
	if code, _ := e.post(q, nil); code != 403 {
		t.Errorf("expired: %d", code)
	}
	// a cleanup's token does not save a number, and a number's token does not clean up
	var pp previewJSON
	_ = json.Unmarshal(e.do(req{method: "GET", path: "/api/prune/preview?days=30"}).Body.Bytes(), &pp)
	if code, _ := e.post(keepRequest{Days: "30", Cutoff: pp.Cutoff, Token: pp.Token, Delete: true}, nil); code != 403 {
		t.Errorf("a cleanup's token saved a number: %d", code)
	}
	q = good()
	rec := e.do(req{method: "POST", path: "/api/prune", body: `{"cutoff":"` + q.Cutoff + `","token":"` + q.Token + `"}`,
		header: map[string]string{"Origin": "http://" + addr, "Content-Type": "application/json"}})
	if rec.Code != 403 {
		t.Errorf("a number's token cleaned up: %d", rec.Code)
	}
	if e.file() != forever || e.calls() != 4 {
		t.Error("something changed")
	}
}

// AC14: a file changed after the page read it, before or after the preview, is not written,
// and nothing is deleted.
func TestKeep_FileChangedMeanwhile(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	rev := e.keep().Rev
	p := e.preview("30")
	mine := forever + "# a person's line\n"
	e.write(mine)
	code, body := e.post(keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token, Delete: true}, nil)
	if code != 409 || !strings.Contains(body, "config_changed") {
		t.Errorf("save: %d %s", code, body)
	}
	if rec := e.do(req{method: "GET", path: "/api/keep-days/preview?days=30&rev=" + rev}); rec.Code != 409 {
		t.Errorf("preview: %d %s", rec.Code, rec.Body)
	}
	if e.file() != mine || e.calls() != 4 || e.status().State != PruneIdle {
		t.Errorf("file %q, calls %d, status %+v", e.file(), e.calls(), e.status())
	}
}

// AC15, E4: when the number cannot be saved nothing is deleted.
func TestKeep_SaveFailsDeletesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	e := newKeepEnv(t, forever, 0)
	p := e.preview("30")
	dir := filepath.Dir(e.path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	code, body := e.post(keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token, Delete: true}, nil)
	if code != 409 || !strings.Contains(body, keepdays.CodeUnsafe) {
		t.Errorf("%d %s", code, body)
	}
	if e.calls() != 4 || e.status().State != PruneIdle || e.keep().Days != 0 {
		t.Errorf("calls %d, status %+v", e.calls(), e.status())
	}
}

// D11: with a cleanup running, "Save and delete" saves nothing.
func TestKeep_CleanupRunning(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	p := e.preview("30")
	held, err := e.p.Reserve(SourceSchedule)
	if err != nil {
		t.Fatal(err)
	}
	code, body := e.post(keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token, Delete: true}, nil)
	held.Release()
	if code != 409 || !strings.Contains(body, "prune_running") || e.file() != forever {
		t.Errorf("%d %s, file %q", code, body, e.file())
	}
	if e.status().State != PruneIdle {
		t.Errorf("after the release: %+v", e.status())
	}
}

// E5: the gateway stops in the middle of "Save and delete": the number is saved, each session
// is whole or gone, and the next start's own cleanup finishes the rest.
func TestKeep_StoppedInTheMiddle(t *testing.T) {
	e := newKeepEnv(t, forever, 0)
	for i := range 20 {
		for n := range 2 {
			ex := &core.Exchange{RequestID: fmt.Sprintf("m%d-%d", i, n), PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "c",
				Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: fmt.Sprintf("sess-m%d", i),
				Start: e.now().Add(-60*24*time.Hour + time.Duration(i)*time.Minute)}
			ex.End = ex.Start.Add(time.Second)
			if err := e.s.SaveExchange(t.Context(), ex); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.p.onProgress = func(p store.PruneProgress) {
		if p.Phase == store.PhaseDelete && p.SessionsDone >= 1 {
			e.stop()
		}
	}
	p := e.preview("30")
	if code, body := e.post(keepRequest{Days: "30", Cutoff: p.Cutoff, Token: p.Token, Delete: true}, nil); code != http.StatusAccepted {
		t.Fatalf("%d %s", code, body)
	}
	if st := e.finished(); st.State != PruneFailed {
		t.Fatalf("the stop came too late: %+v", st)
	}
	if !strings.Contains(e.file(), "keep_days: 30") {
		t.Fatalf("file %q", e.file())
	}
	db, err := sql.Open("sqlite", filepath.Join(e.p.Dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var left, half int
	if err := db.QueryRow(`SELECT COUNT(*), COUNT(CASE WHEN n <> 2 THEN 1 END) FROM
		(SELECT COUNT(*) AS n FROM exchanges WHERE session_key LIKE 'sess-m%' GROUP BY session_key)`).Scan(&left, &half); err != nil {
		t.Fatal(err)
	}
	if left == 0 || left == 20 || half != 0 {
		t.Errorf("%d sessions left, %d of them half", left, half)
	}

	e.p.onProgress = nil
	again := keepdays.New(keepdays.Options{Path: e.path, Days: 30, Load: keepdays.LoaderFor(nil, nil)})
	again.BeforeRun(func(days int) {
		cutoff, _ := store.PruneCutoff(e.now(), days)
		if _, err := e.p.Run(t.Context(), cutoff, SourceSchedule); err != nil {
			t.Error(err)
		}
	})
	if e.calls() != 1 {
		t.Errorf("%d calls after the next start, want the recent one", e.calls())
	}
}
