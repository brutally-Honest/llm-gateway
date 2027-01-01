package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// pruneEnv is a UI over a temp store with one old call and one recent call, a clock the
// test moves, and a Pruner on the same store.
type pruneEnv struct {
	t     *testing.T
	s     *store.Store
	h     http.Handler
	mu    sync.Mutex
	clock time.Time
	state *pruneState
	p     *Pruner
}

func (e *pruneEnv) now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.clock
}

func (e *pruneEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.clock = e.clock.Add(d)
	e.mu.Unlock()
}

func newPruneEnv(t *testing.T) *pruneEnv {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	e := &pruneEnv{t: t, s: s, clock: baseTime.Add(100 * 24 * time.Hour), state: newPruneState()}
	save := func(id, key string, daysAgo int) {
		ex := &core.Exchange{
			RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "c",
			Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: key,
			Start: e.clock.Add(-time.Duration(daysAgo) * 24 * time.Hour),
		}
		ex.End = ex.Start.Add(time.Second)
		if err := s.SaveExchange(t.Context(), ex); err != nil {
			t.Fatal(err)
		}
	}
	save("old1", "sess-old", 40)
	save("old2", "sess-old", 39)
	save("new1", "sess-new", 2)
	save("loose-old", "", 50)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	e.p = &Pruner{Store: s, Dir: dir}
	// Registered after the store's Close, so it runs first: a cleanup the test started ends
	// before the store closes under it.
	t.Cleanup(func() {
		if !e.p.Wait(time.Minute) {
			t.Error("a cleanup started from the page did not end")
		}
	})
	e.h = testHandler(t, Deps{Addr: addr, Reader: r, Now: e.now, Pruner: e.p, prune: e.state})
	return e
}

// status reads GET /api/prune/status.
func (e *pruneEnv) status() PruneStatus {
	e.t.Helper()
	rec := e.do(req{method: "GET", path: "/api/prune/status"})
	if rec.Code != 200 {
		e.t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var st PruneStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		e.t.Fatal(err)
	}
	return st
}

// finished waits for the running cleanup to end and returns its status.
func (e *pruneEnv) finished() PruneStatus {
	e.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if st := e.status(); st.State != PruneRunning {
			return st
		}
		if time.Now().After(deadline) {
			e.t.Fatal("the cleanup did not end")
		}
	}
}

type req struct {
	method, path, body string
	header             map[string]string
}

func (e *pruneEnv) do(q req) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(q.method, q.path, strings.NewReader(q.body))
	r.Host = addr
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func (e *pruneEnv) preview(days string) (previewJSON, int) {
	e.t.Helper()
	rec := e.do(req{method: "GET", path: "/api/prune/preview?days=" + url.QueryEscape(days)})
	var p previewJSON
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			e.t.Fatal(err)
		}
	}
	return p, rec.Code
}

func okHeader() map[string]string {
	return map[string]string{"Origin": "http://" + addr, "Content-Type": "application/json"}
}

func (e *pruneEnv) post(cutoff, token string, h map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	body, _ := json.Marshal(map[string]string{"cutoff": cutoff, "token": token})
	return e.do(req{method: "POST", path: "/api/prune", body: string(body), header: h})
}

// exists reports whether the exchange is still in the store.
func (e *pruneEnv) exists(id string) bool {
	e.t.Helper()
	return e.do(req{method: "GET", path: "/api/exchanges/" + id}).Code == 200
}

func (e *pruneEnv) allKept(msg string) {
	e.t.Helper()
	for _, id := range []string{"old1", "old2", "new1", "loose-old"} {
		if !e.exists(id) {
			e.t.Fatalf("%s: %s was deleted", msg, id)
		}
	}
}

func TestPrunePreviewShape(t *testing.T) {
	e := newPruneEnv(t)
	p, code := e.preview("30")
	if code != 200 {
		t.Fatalf("preview = %d", code)
	}
	if p.Days != 30 || p.Sessions != 1 || p.Calls != 3 {
		t.Fatalf("preview = %+v, want 1 session and 3 calls (2 in it, 1 loose)", p)
	}
	want := e.now().Add(-30 * 24 * time.Hour)
	if p.Cutoff != strconv.FormatInt(want.UnixNano(), 10) {
		t.Fatalf("cutoff %q, want %d", p.Cutoff, want.UnixNano())
	}
	if p.CutoffTime != want.UTC().Format(time.RFC3339) {
		t.Fatalf("cutoff_time %q", p.CutoffTime)
	}
	if len(p.Token) < 40 || p.ExpiresAt != e.now().Add(10*time.Minute).UTC().Format(time.RFC3339) {
		t.Fatalf("token %q expires %q", p.Token, p.ExpiresAt)
	}
	rec := e.do(req{method: "GET", path: "/api/prune/preview?days=30"})
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	e.allKept("preview")
}

func TestPrunePreviewValidation(t *testing.T) {
	e := newPruneEnv(t)
	for _, days := range []string{"0", "36501", "x", "1.5", "", "-3", "+3", "03", " 3", "1e1"} {
		if _, code := e.preview(days); code != 400 {
			t.Errorf("days=%q = %d, want 400", days, code)
		}
	}
	for _, days := range []string{"1", "36500"} {
		if _, code := e.preview(days); code != 200 {
			t.Errorf("days=%q = %d, want 200", days, code)
		}
	}
}

func TestPrunePostDeletesOldKeepsRecent(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	rec := e.post(p.Cutoff, p.Token, okHeader())
	if rec.Code != 202 {
		t.Fatalf("post = %d %s", rec.Code, rec.Body)
	}
	// The answer is at once: the run's status, which the page follows.
	var started PruneStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if started.Source != SourcePage || started.StartedAt == "" {
		t.Fatalf("202 body = %+v", started)
	}
	st := e.finished()
	if st.State != PruneDone || st.Result == nil || st.Source != SourcePage {
		t.Fatalf("status = %+v", st)
	}
	if res := *st.Result; res.Sessions != 1 || res.Calls != 3 {
		t.Fatalf("result = %+v", res)
	}
	if e.exists("old1") || e.exists("old2") || e.exists("loose-old") {
		t.Fatal("old data still shows")
	}
	if !e.exists("new1") {
		t.Fatal("recent call was deleted")
	}
	// the same token again deletes nothing and is refused
	if rec := e.post(p.Cutoff, p.Token, okHeader()); rec.Code != 403 {
		t.Fatalf("reused token = %d", rec.Code)
	}
	// a second preview now finds nothing
	if q, _ := e.preview("30"); q.Sessions != 0 || q.Calls != 0 {
		t.Fatalf("second preview = %+v", q)
	}
}

func TestPruneRefusalsDeleteNothing(t *testing.T) {
	cases := []struct {
		name   string
		header func() map[string]string
		code   int
		errc   string
	}{
		{"missing origin", func() map[string]string { return map[string]string{"Content-Type": "application/json"} }, 403, "bad_origin"},
		{"origin null", func() map[string]string {
			return map[string]string{"Origin": "null", "Content-Type": "application/json"}
		}, 403, "bad_origin"},
		{"cross-site origin", func() map[string]string {
			return map[string]string{"Origin": "http://evil.example", "Content-Type": "application/json"}
		}, 403, "bad_origin"},
		{"other port", func() map[string]string {
			return map[string]string{"Origin": "http://127.0.0.1:1", "Content-Type": "application/json"}
		}, 403, "bad_origin"},
		{"https origin", func() map[string]string {
			return map[string]string{"Origin": "https://" + addr, "Content-Type": "application/json"}
		}, 403, "bad_origin"},
		{"text/plain", func() map[string]string {
			return map[string]string{"Origin": "http://" + addr, "Content-Type": "text/plain"}
		}, 400, "bad_content_type"},
		{"form", func() map[string]string {
			return map[string]string{"Origin": "http://" + addr, "Content-Type": "application/x-www-form-urlencoded"}
		}, 400, "bad_content_type"},
		{"no content type", func() map[string]string { return map[string]string{"Origin": "http://" + addr} }, 400, "bad_content_type"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newPruneEnv(t)
			p, _ := e.preview("30")
			rec := e.post(p.Cutoff, p.Token, c.header())
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.errc) {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, c.code, c.errc)
			}
			e.allKept(c.name)
			// a refusal before the token is looked at leaves the token usable
			if rec := e.post(p.Cutoff, p.Token, okHeader()); rec.Code != 202 {
				t.Fatalf("token after %s = %d, want it still valid", c.name, rec.Code)
			}
		})
	}
}

func TestPruneOriginCaseInsensitive(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	h := map[string]string{"Origin": "HTTP://" + strings.ToUpper(addr), "Content-Type": "application/json; charset=utf-8"}
	if rec := e.post(p.Cutoff, p.Token, h); rec.Code != 202 {
		t.Fatalf("post = %d %s", rec.Code, rec.Body)
	}
}

func TestPruneTwoOriginsRefused(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	body, _ := json.Marshal(map[string]string{"cutoff": p.Cutoff, "token": p.Token})
	r := httptest.NewRequest("POST", "/api/prune", strings.NewReader(string(body)))
	r.Host = addr
	r.Header.Add("Origin", "http://"+addr)
	r.Header.Add("Origin", "http://"+addr)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatalf("two Origin headers = %d", rec.Code)
	}
	e.allKept("two origins")
}

func TestPruneBadHostRefused(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	body, _ := json.Marshal(map[string]string{"cutoff": p.Cutoff, "token": p.Token})
	r := httptest.NewRequest("POST", "/api/prune", strings.NewReader(string(body)))
	r.Host = "evil.example:80"
	r.Header.Set("Origin", "http://evil.example:80")
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("bad host = %d", rec.Code)
	}
	e.allKept("bad host")
}

func TestPruneTokenRefusals(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	ns, _ := strconv.ParseInt(p.Cutoff, 10, 64)

	// unknown token
	if rec := e.post(p.Cutoff, "nope", okHeader()); rec.Code != 403 {
		t.Fatalf("unknown token = %d", rec.Code)
	}
	// a changed cutoff, either way by one nanosecond, burns the token
	for _, d := range []int64{1, -1} {
		q, _ := e.preview("30")
		qn, _ := strconv.ParseInt(q.Cutoff, 10, 64)
		if rec := e.post(strconv.FormatInt(qn+d, 10), q.Token, okHeader()); rec.Code != 403 || !strings.Contains(rec.Body.String(), "bad_token") {
			t.Fatalf("cutoff %+d ns = %d %s", d, rec.Code, rec.Body)
		}
		if rec := e.post(q.Cutoff, q.Token, okHeader()); rec.Code != 403 {
			t.Fatalf("token after a wrong cutoff = %d, want burnt", rec.Code)
		}
	}
	// a cutoff from another preview with this token
	other, _ := e.preview("2")
	if rec := e.post(other.Cutoff, p.Token, okHeader()); rec.Code != 403 {
		t.Fatalf("token of another cutoff = %d", rec.Code)
	}
	_ = ns
	e.allKept("token refusals")

	// an expired token
	x, _ := e.preview("30")
	e.advance(10*time.Minute + time.Second)
	if rec := e.post(x.Cutoff, x.Token, okHeader()); rec.Code != 403 {
		t.Fatalf("expired token = %d", rec.Code)
	}
	e.allKept("expired")
}

func TestPruneTokenExactExpiry(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	e.advance(10*time.Minute - time.Nanosecond)
	// the cutoff was fixed at preview time, so the post still names it
	if rec := e.post(p.Cutoff, p.Token, okHeader()); rec.Code != 202 {
		t.Fatalf("token just before expiry = %d %s", rec.Code, rec.Body)
	}
}

func TestPruneMalformedBody(t *testing.T) {
	e := newPruneEnv(t)
	for _, body := range []string{"", "{", "[]", `{"cutoff":5,"token":"x"}`, `{"cutoff":"1"}`, `{"token":"x"}`, strings.Repeat("a", 5000)} {
		rec := e.do(req{method: "POST", path: "/api/prune", body: body, header: okHeader()})
		if rec.Code != 400 {
			t.Errorf("body %.20q = %d, want 400", body, rec.Code)
		}
	}
	// a cutoff that is not a number still burns a valid token and deletes nothing
	p, _ := e.preview("30")
	if rec := e.post("abc", p.Token, okHeader()); rec.Code != 403 {
		t.Fatalf("non-numeric cutoff = %d", rec.Code)
	}
	if rec := e.post(p.Cutoff, p.Token, okHeader()); rec.Code != 403 {
		t.Fatalf("token after non-numeric cutoff = %d", rec.Code)
	}
	e.allKept("malformed")
}

func TestPruneTokenLimit(t *testing.T) {
	e := newPruneEnv(t)
	first, _ := e.preview("30")
	for range pruneTokenMax {
		e.preview("30")
	}
	if rec := e.post(first.Cutoff, first.Token, okHeader()); rec.Code != 403 {
		t.Fatalf("oldest token after %d more previews = %d, want evicted", pruneTokenMax, rec.Code)
	}
	e.allKept("token limit")
}

func TestPruneSecondPostWhileRunning409(t *testing.T) {
	e := newPruneEnv(t)
	p, _ := e.preview("30")
	q, _ := e.preview("30")
	// a run the schedule started holds the one cleanup
	if _, ok := e.p.begin(SourceSchedule); !ok {
		t.Fatal("could not reserve the run")
	}
	rec := e.post(q.Cutoff, q.Token, okHeader())
	e.p.end(store.PruneResult{}, nil)
	if rec.Code != 409 {
		t.Fatalf("post while running = %d %s", rec.Code, rec.Body)
	}
	e.allKept("409")
	if rec := e.post(p.Cutoff, p.Token, okHeader()); rec.Code != 202 {
		t.Fatalf("post after = %d %s", rec.Code, rec.Body)
	}
}

func TestStorageShape(t *testing.T) {
	e := newPruneEnv(t)
	rec := e.do(req{method: "GET", path: "/api/storage"})
	if rec.Code != 200 {
		t.Fatalf("storage = %d %s", rec.Code, rec.Body)
	}
	var m map[string]json.Number
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"database", "wal", "blobs", "blob_files", "free", "total"} {
		if _, ok := m[k]; !ok {
			t.Errorf("storage has no %q: %s", k, rec.Body)
		}
	}
	if v, _ := m["database"].Int64(); v <= 0 {
		t.Errorf("database = %s", m["database"])
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestStorageNotMountedWithoutReader(t *testing.T) {
	h := testHandler(t, Deps{Addr: addr})
	rec := do(t, h, "GET", "/api/storage", nil)
	if rec.Code != 404 {
		t.Fatalf("storage without a reader = %d", rec.Code)
	}
}

func TestPruneRoutesNotMountedWithoutPruner(t *testing.T) {
	h := testHandler(t, Deps{Addr: addr})
	if rec := do(t, h, "GET", "/api/prune/preview?days=3", nil); rec.Code != 404 {
		t.Fatalf("preview without a pruner = %d", rec.Code)
	}
	r := httptest.NewRequest("POST", "/api/prune", strings.NewReader("{}"))
	r.Host = addr
	r.Header.Set("Origin", "http://"+addr)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code == 200 {
		t.Fatalf("post without a pruner = %d", rec.Code)
	}
}

// TestMethodGateEveryRoute walks every registered route (ADR 0028): POST, PUT, DELETE,
// PATCH and HEAD answer 405 on all of them but POST /api/prune, and GET answers 405 on it.
func TestMethodGateEveryRoute(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	d := Deps{Addr: addr, Reader: r, Pruner: &Pruner{Store: s, Dir: dir}, Keep: keepdays.New(keepdays.Options{}), Hub: nil, Ctx: t.Context()}
	router := newRouter(d)
	routes := 0
	writes := 0
	walkErr := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path := strings.NewReplacer("/*", "/x").Replace(route)
		for strings.Contains(path, "{") {
			i, j := strings.Index(path, "{"), strings.Index(path, "}")
			path = path[:i] + "x" + path[j+1:]
		}
		routes++
		write := route == "/api/prune" || route == "/api/keep-days" && method == "POST"
		if write {
			writes++
		}
		for _, m := range []string{"POST", "PUT", "DELETE", "PATCH", "HEAD"} {
			if (route == "/api/prune" || route == "/api/keep-days") && m == "POST" {
				continue
			}
			rq := httptest.NewRequest(m, path, strings.NewReader("{}"))
			rq.Host = addr
			rq.Header.Set("Origin", "http://"+addr)
			rq.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, rq)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d, want 405", m, path, rec.Code)
			}
			if rec.Header().Get("Allow") != "GET" {
				t.Errorf("%s %s: Allow = %q", m, path, rec.Header().Get("Allow"))
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	if routes < 10 || writes != 2 {
		t.Fatalf("walked %d routes, write routes seen: %d, want 2", routes, writes)
	}
	// GET on the write route is not a route
	rq := httptest.NewRequest("GET", "/api/prune", nil)
	rq.Host = addr
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, rq)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/prune = %d, want 405", rec.Code)
	}
	// routes that are not registered are GET-only too, and a near miss of the path is not the route
	for _, p := range []string{"/api/nothing", "/api/prune/", "/api/prune/preview", "/api/prune%2F", "/api/keep-days/", "/api/keep-days/preview", "/index.html", "/"} {
		rq := httptest.NewRequest("POST", p, strings.NewReader("{}"))
		rq.Host = addr
		rq.Header.Set("Origin", "http://"+addr)
		rq.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, rq)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", p, rec.Code)
		}
	}
}
