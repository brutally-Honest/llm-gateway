package ui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/capture"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

type streamEnv struct {
	*apiEnv
	hub *Hub
	ts  *httptest.Server
	d   Deps
}

// newStreamEnv serves the real handler, store and hub on a real listener.
func newStreamEnv(t *testing.T, tune func(*Hub)) *streamEnv {
	t.Helper()
	return newStreamEnvRules(t, tune, nil)
}

// newStreamEnvRules is newStreamEnv with client rules.
func newStreamEnvRules(t *testing.T, tune func(*Hub), rules map[string]ClientRules) *streamEnv {
	t.Helper()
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
	ts := httptest.NewUnstartedServer(nil)
	d := Deps{Addr: ts.Listener.Addr().String(), Reader: r, Rules: rules, Now: func() time.Time { return baseTime.Add(100 * time.Second) }}
	h := newHub(d, hubQueueSize)
	// The handler shares the hub's caches, as cmd/gateway wires them; their computes run
	// on the hub's context, which Close cancels.
	d.Digests, d.Timelines = h.Digests(), h.Timelines()
	if tune != nil {
		tune(h)
	}
	h.start()
	d.Hub = h
	ts.Config.Handler = newRouter(d)
	ts.Start()
	// Close cancels the hub's computes but does not wait for them: wait here, so none still
	// reads the store while the reader closes and the temp dir is removed.
	t.Cleanup(func() { h.Close(); ts.Close(); settle(t, h.Digests()); settleTimelines(t, h.Timelines()) })
	return &streamEnv{apiEnv: &apiEnv{t: t, s: s, dir: dir, h: ts.Config.Handler}, hub: h, ts: ts, d: d}
}

// open starts a stream whose nextData skips an empty hooks event, so tests that predate the
// hooks event keep counting exchange events; openRaw shows every event.
func (e *streamEnv) open(path string) *sse {
	e.t.Helper()
	s := e.openRaw(path)
	s.skipEmptyHooks = true
	s.skipSession = strings.HasPrefix(path, "/api/sessions/")
	return s
}

func (e *streamEnv) openRaw(path string) *sse {
	e.t.Helper()
	resp, err := http.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	return &sse{t: e.t, resp: resp, sc: bufio.NewScanner(resp.Body)}
}

type sse struct {
	t    *testing.T
	resp *http.Response
	sc   *bufio.Scanner
	// skipEmptyHooks makes nextData pass over a hooks event with an empty list.
	skipEmptyHooks bool
	// skipSession makes nextData pass over a session event, which a session stream now sends.
	skipSession bool
}

type sseEvent struct{ event, id, data, comment string }

// next reads one event or comment block; it fails the test after 5 s.
func (s *sse) next() sseEvent {
	s.t.Helper()
	timer := time.AfterFunc(5*time.Second, func() { _ = s.resp.Body.Close() })
	defer timer.Stop()
	var ev sseEvent
	for s.sc.Scan() {
		line := s.sc.Text()
		switch {
		case line == "":
			return ev
		case strings.HasPrefix(line, ":"):
			ev.comment = strings.TrimSpace(line[1:])
		case strings.HasPrefix(line, "event: "):
			ev.event = line[7:]
		case strings.HasPrefix(line, "id: "):
			ev.id = line[4:]
		case strings.HasPrefix(line, "data: "):
			ev.data = line[6:]
		}
	}
	s.t.Fatalf("stream ended: %v", s.sc.Err())
	return ev
}

// sessionFirst takes the session event a session stream sends before its snapshot, then
// skips later session events so a test can count the exchange events alone.
func (s *sse) sessionFirst() {
	s.t.Helper()
	if ev := s.nextData(); ev.event != "session" {
		s.t.Fatalf("first event = %+v, want session", ev)
	}
	s.skipSession = true
}

// nextData skips comments and returns the next real event.
func (s *sse) nextData() sseEvent {
	s.t.Helper()
	for {
		if ev := s.next(); ev.event != "" && (!s.skipEmptyHooks || ev.event != "hooks" || ev.data != "[]") && (!s.skipSession || ev.event != "session") {
			return ev
		}
	}
}

func (e *streamEnv) commitA() {
	e.save("a", "k", "cc", 10)
	e.parseMsgs("a", "ok", []any{"user", text("hi")})
	e.hub.Publish(capture.Committed{RequestID: "a", PrincipalID: core.PrincipalLocal, Client: "cc", SessionKey: "k"})
}

func TestStream_GlobalSendsLiveSessionEvent(t *testing.T) {
	e := newStreamEnv(t, nil)
	s := e.open("/api/stream")
	if ct := s.resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q", ct)
	}
	e.commitA()
	ev := s.nextData()
	if ev.event != "session" {
		t.Fatalf("event = %q", ev.event)
	}
	var sum sessionSummary
	if err := json.Unmarshal([]byte(ev.data), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.ID != sid() || sum.ExchangeCount != 1 || sum.Client != "cc" {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestStream_SessionSendsEntriesWithRowID(t *testing.T) {
	e := newStreamEnv(t, nil)
	s := e.open("/api/sessions/" + sid() + "/stream")
	e.commitA()
	ev := s.nextData()
	if ev.event != "entries" {
		t.Fatalf("event = %q", ev.event)
	}
	if ev.id != "1" { // the only stored exchange has row id 1
		t.Fatalf("id = %q, want 1", ev.id)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(ev.data), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0]["id"] != "a:0" || entries[1]["kind"] != "user_prompt" {
		t.Fatalf("entries = %v", entries)
	}
}

func TestStream_HeartbeatEveryInterval(t *testing.T) {
	e := newStreamEnv(t, func(h *Hub) { h.heartbeat = 20 * time.Millisecond })
	s := e.open("/api/stream")
	pings := 0
	for pings < 3 {
		if ev := s.next(); ev.comment == "ping" {
			pings++
		}
	}
	if heartbeatEvery > 15*time.Second {
		t.Fatalf("default heartbeat %s exceeds 15s", heartbeatEvery)
	}
}

func TestStream_33rdIs503(t *testing.T) {
	e := newStreamEnv(t, nil)
	for i := 0; i < maxStreams; i++ {
		e.open("/api/stream")
	}
	resp, err := http.Get(e.ts.URL + "/api/sessions/" + sid() + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 503 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil || env.Error.Code != "too_many_streams" {
		t.Fatalf("body = %+v %v", env, err)
	}
	if resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("content-type = %q", resp.Header.Get("Content-Type"))
	}
}

func TestStream_HubCloseEndsStreams(t *testing.T) {
	e := newStreamEnv(t, nil)
	s := e.open("/api/stream")
	s.next()
	e.hub.Close()
	for s.sc.Scan() {
	}
	if err := s.sc.Err(); err != nil {
		t.Fatalf("stream did not end cleanly: %v", err)
	}
}

// openWith opens path with extra request headers.
func (e *streamEnv) openWith(path string, hdr map[string]string) *sse {
	e.t.Helper()
	req, err := http.NewRequest("GET", e.ts.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	return &sse{t: e.t, resp: resp, sc: bufio.NewScanner(resp.Body)}
}

func decodeEntries(t *testing.T, data string) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal([]byte(data), &out); err != nil {
		t.Fatalf("data %q: %v", data, err)
	}
	return out
}

// onlyExchange reports whether every entry in data belongs to exchange id (and there is one).
func onlyExchange(t *testing.T, data, id string) bool {
	t.Helper()
	es := decodeEntries(t, data)
	for _, en := range es {
		if en["exchange_id"] != id {
			return false
		}
	}
	return len(es) > 0
}

// seedThree stores three exchanges of session k with parsed messages.
func (e *streamEnv) seedThree() {
	e.save("b", "k", "cc", 20)
	e.parseMsgs("b", "ok", []any{"user", text("q2")})
	e.save("a", "k", "cc", 10)
	e.parseMsgs("a", "ok", []any{"user", text("q1")}, []any{"assistant", text("r1")})
	e.save("c", "k", "cc", 30)
	e.parseMsgs("c", "ok", []any{"user", text("q3")})
}

// snapshotEntries reads n exchange events and returns their entries joined in order.
func snapshotEntries(t *testing.T, s *sse, n int) []map[string]any {
	t.Helper()
	var all []map[string]any
	for i := 0; i < n; i++ {
		ev := s.nextData()
		if ev.event != "exchange" || ev.id != "" {
			t.Fatalf("event %d = %q id %q, want exchange without id", i, ev.event, ev.id)
		}
		all = append(all, decodeEntries(t, ev.data)...)
	}
	return all
}

func TestStream_SnapshotEqualsFreshTimelineWithAndWithoutResumeInputs(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.seedThree()
	want := e.freshTimeline()
	path := "/api/sessions/" + sid() + "/stream"
	for name, s := range map[string]*sse{
		"none":          e.openRaw(path),
		"last-event-id": e.openWith(path, map[string]string{"Last-Event-ID": "2"}),
		"since":         e.openRaw(path + "?since=2"),
	} {
		s.sessionFirst()
		got := snapshotEntries(t, s, 3)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: snapshot = %v, want %v", name, got, want)
		}
	}
}

func TestStream_LastEventIDAndSinceValidatedNotNarrowing(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.seedThree()
	path := "/api/sessions/" + sid() + "/stream"
	for name, c := range map[string]struct {
		path string
		hdr  map[string]string
	}{
		"header text":     {path, map[string]string{"Last-Event-ID": "x"}},
		"header negative": {path, map[string]string{"Last-Event-ID": "-1"}},
		"since text":      {path + "?since=abc", nil},
		"since empty":     {path + "?since=", nil},
		"global since":    {"/api/stream?since=1.5", nil},
	} {
		s := e.openWith(c.path, c.hdr)
		if s.resp.StatusCode != 400 {
			t.Fatalf("%s: status = %d", name, s.resp.StatusCode)
		}
		var env envelope
		if err := json.NewDecoder(s.resp.Body).Decode(&env); err != nil || env.Error.Code != "bad_request" {
			t.Fatalf("%s: body = %+v %v", name, env, err)
		}
	}
	// A resume position past every row id still gets the whole session.
	s := e.openWith(path+"?since=9999", map[string]string{"Last-Event-ID": "9999"})
	s.sessionFirst()
	if got := snapshotEntries(t, s, 3); !reflect.DeepEqual(got, e.freshTimeline()) {
		t.Fatalf("narrowed snapshot: %v", got)
	}
}

func TestStream_GlobalSnapshotThenSessionEvent(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.save("o", "old", "cc", 1)
	e.save("n", "new", "cc", 5)
	s := e.open("/api/stream")
	var keys []string
	for i := 0; i < 2; i++ {
		ev := s.nextData()
		if ev.event != "session" {
			t.Fatalf("event = %q", ev.event)
		}
		var sum sessionSummary
		if err := json.Unmarshal([]byte(ev.data), &sum); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, sum.SessionKey)
	}
	if !reflect.DeepEqual(keys, []string{"new", "old"}) {
		t.Fatalf("snapshot order = %v", keys)
	}
	e.commitA()
	ev := s.nextData()
	var sum sessionSummary
	if ev.event != "session" || json.Unmarshal([]byte(ev.data), &sum) != nil || sum.ID != sid() {
		t.Fatalf("live event = %+v", ev)
	}
}

func TestStream_CommitOutOfRowIDOrderStillReachesPage(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.save("a", "k", "cc", 10) // row 1, commits last
	e.save("b", "k", "cc", 20) // row 2, commits first
	s := e.open("/api/sessions/" + sid() + "/stream")
	snapshotEntries(t, s, 2)
	pub := func(id string) {
		e.hub.Publish(capture.Committed{RequestID: id, PrincipalID: core.PrincipalLocal, Client: "cc", SessionKey: "k"})
	}
	e.parseMsgs("b", "ok", []any{"user", text("second")})
	pub("b")
	if ev := s.nextData(); ev.event != "entries" || ev.id != "2" {
		t.Fatalf("first live = %+v", ev)
	}
	e.parseMsgs("a", "ok", []any{"user", text("first")})
	pub("a")
	ev := s.nextData()
	if ev.event != "entries" || ev.id != "1" {
		t.Fatalf("late commit with lower row id = %+v", ev)
	}
	if es := decodeEntries(t, ev.data); es[0]["exchange_id"] != "a" {
		t.Fatalf("entries = %v", es)
	}
}

// A late commit sends its own exchange and each call that directly continues it, since
// prev_id changes on all of them: 1 + the direct children. A grandchild and a call of
// another thread keep their bytes, so they are not resent.
func TestStream_LateCommitResendsItsDirectChildrenOnly(t *testing.T) {
	for children := range 4 {
		t.Run(fmt.Sprintf("%d_children", children), func(t *testing.T) {
			e := newStreamEnv(t, nil)
			e.save("late", "k", "cc", 10)
			shared := [][]any{{"user", text("q1")}, {"assistant", text("r1")}}
			want := []string{"late"}
			saved := 1
			for i := range children {
				id := fmt.Sprintf("child%d", i)
				e.save(id, "k", "cc", 20+i)
				e.parseMsgs(id, "ok", append(shared[:2:2], []any{"user", text(id)})...)
				want = append(want, id)
				saved++
			}
			if children > 0 {
				e.save("grandchild", "k", "cc", 30)
				e.parseMsgs("grandchild", "ok", append(shared[:2:2], []any{"user", text("child0")},
					[]any{"assistant", text("r2")}, []any{"user", text("q3")})...)
				saved++
			}
			e.save("other", "k", "cc", 40)
			e.parseMsgs("other", "ok", []any{"user", text("another thread")})
			e.save("marker", "k", "cc", 50)
			saved += 2
			s := e.open(e.sessionPath())
			s.take(saved)

			e.parseMsgs("late", "ok", shared...)
			e.publish("late")
			first := s.nextData()
			if id := decodeEntries(t, first.data)[0]["exchange_id"]; first.event != "entries" || id != "late" {
				t.Fatalf("the late commit's first event = %+v", first)
			}
			// A later commit closes the count: whatever came before its entries is the late one's.
			got := []string{"late"}
			e.parseMsgs("marker", "ok", []any{"user", text("marker")})
			e.publish("marker")
			for {
				id := decodeEntries(t, s.nextData().data)[0]["exchange_id"].(string)
				if id == "marker" {
					break
				}
				got = append(got, id)
			}
			sort.Strings(got)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("late commit sent %v, want %v", got, want)
			}
		})
	}
}

func TestStream_CommitDuringSnapshotNotMissed(t *testing.T) {
	var e *streamEnv
	e = newStreamEnv(t, func(h *Hub) {
		orig := h.snap
		h.snap = func(ctx context.Context, session string) (snapshot, error) {
			// The stream has subscribed: this commit lands between subscribe and read.
			e.commitA()
			return orig(ctx, session)
		}
	})
	s := e.open("/api/sessions/" + sid() + "/stream")
	if ev := s.nextData(); ev.event != "exchange" {
		t.Fatalf("first = %+v", ev)
	}
	if ev := s.nextData(); ev.event != "entries" {
		t.Fatalf("live copy = %+v", ev)
	}
}

func TestStream_BackfilledExchangesAppearOnReconnectSnapshot(t *testing.T) {
	e := newStreamEnv(t, func(h *Hub) { h.heartbeat = 20 * time.Millisecond })
	e.save("u", "", "cc", 5) // ungrouped: no key
	path := "/api/sessions/" + sid() + "/stream"
	s := e.openRaw(path)
	s.skipSession = true // no row yet, so no session event; later ones are not under test
	if ev := s.nextData(); ev.event != "hooks" || ev.data != "[]" {
		t.Fatalf("connect snapshot = %+v, want an empty hooks event", ev)
	}
	e.save("u2", "k", "cc", 6) // stored beside the stream, not committed through the hub; nothing is published
	e.parseMsgs("u2", "ok", []any{"user", text("old")})
	for i := 0; i < 3; i++ {
		if ev := s.next(); ev.event != "" {
			t.Fatalf("event at backfill: %+v", ev)
		}
	}
	got := e.open(path).nextData()
	if got.event != "exchange" || decodeEntries(t, got.data)[0]["exchange_id"] != "u2" {
		t.Fatalf("reconnect snapshot = %+v", got)
	}
}

func TestStream_SnapshotLargerThan64DoesNotDropSubscriber(t *testing.T) {
	e := newStreamEnv(t, nil)
	const n = 3 * subscriberBuffer
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("x%03d", i)
		e.save(id, "k", "cc", i)
		e.parseMsgs(id, "ok", []any{"user", text("q")})
	}
	s := e.open("/api/sessions/" + sid() + "/stream")
	snapshotEntries(t, s, n)
	e.commitA()
	if ev := s.nextData(); ev.event != "entries" {
		t.Fatalf("live after big snapshot = %+v", ev)
	}
}

func TestStream_SnapshotFailureSendsErrorAndLongRetry(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		code string
	}{
		"store error": {errors.New("disk /secret/path: select prompt-text-xyz"), "store_error"},
		"timeout":     {fmt.Errorf("query: %w", context.DeadlineExceeded), "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newStreamEnv(t, func(h *Hub) {
				h.snap = func(context.Context, string) (snapshot, error) { return snapshot{}, c.err }
			})
			e.seedThree()
			s := e.open("/api/sessions/" + sid() + "/stream")
			raw, err := io.ReadAll(s.resp.Body) // returns only because the stream is closed
			if err != nil {
				t.Fatal(err)
			}
			body := string(raw)
			if !strings.Contains(body, "retry: 30000\n") || !strings.Contains(body, "event: snapshot_error\n") {
				t.Fatalf("body = %q", body)
			}
			if strings.Contains(body, "event: exchange") {
				t.Fatalf("exchange sent after failure: %q", body)
			}
			if strings.Contains(body, "secret") || strings.Contains(body, "prompt-text") {
				t.Fatalf("message leaks detail: %q", body)
			}
			var env envelope
			for _, l := range strings.Split(body, "\n") {
				if d, ok := strings.CutPrefix(l, "data: "); ok {
					if err := json.Unmarshal([]byte(d), &env); err != nil {
						t.Fatal(err)
					}
				}
			}
			if env.Error.Code != c.code || env.Error.Message == "" {
				t.Fatalf("envelope = %+v", env)
			}
		})
	}
}

// freshTimeline is the session's timeline API entries, fetched over the test listener.
func (e *streamEnv) freshTimeline() []map[string]any {
	e.t.Helper()
	resp, err := http.Get(e.ts.URL + "/api/sessions/" + sid() + "/timeline")
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var p tlPage
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		e.t.Fatal(err)
	}
	return p.Entries
}

// applyEvents mirrors the page: entries and exchange events alike replace every entry of
// their exchange id, and the view is ordered by (exchange start, exchange id, index). An
// entry is never kept because its id is known.
func applyEvents(evs []sseEvent) []map[string]any {
	byEx := map[string][]map[string]any{}
	for _, ev := range evs {
		if ev.event != "entries" && ev.event != "exchange" {
			continue
		}
		var es []map[string]any
		if err := json.Unmarshal([]byte(ev.data), &es); err != nil || len(es) == 0 {
			continue
		}
		byEx[es[0]["exchange_id"].(string)] = es
	}
	ids := make([]string, 0, len(byEx))
	for id := range byEx {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := byEx[ids[i]][0]["start"].(string), byEx[ids[j]][0]["start"].(string)
		if a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	var out []map[string]any
	for _, id := range ids {
		out = append(out, byEx[id]...)
	}
	return out
}

// take reads n real events.
func (s *sse) take(n int) []sseEvent {
	s.t.Helper()
	var out []sseEvent
	for len(out) < n {
		out = append(out, s.nextData())
	}
	return out
}

func (e *streamEnv) publish(ids ...string) {
	for _, id := range ids {
		e.hub.Publish(capture.Committed{RequestID: id, PrincipalID: core.PrincipalLocal, Client: "cc", SessionKey: "k"})
	}
}

func (e *streamEnv) sessionPath() string { return "/api/sessions/" + sid() + "/stream" }

// twoThreads stores A (start 10) and B (start 20) unparsed, with B's thread parsed and
// published; A's parse is still to come. B then shows all of q1, r1, q2.
func (e *streamEnv) twoThreads() {
	e.save("A", "k", "cc", 10)
	e.save("B", "k", "cc", 20)
	e.parseMsgs("B", "ok", []any{"user", text("q1")}, []any{"assistant", text("r1")}, []any{"user", text("q2")})
}

func (e *streamEnv) commitAParse() {
	e.parseMsgs("A", "ok", []any{"user", text("q1")}, []any{"assistant", text("r1")})
	e.publish("A")
}

func TestStream_LaterStartedExchangeResentWhole(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.twoThreads()
	s := e.open(e.sessionPath())
	snap := s.take(2)
	e.commitAParse()
	batch := s.take(2)
	if batch[0].event != "entries" || batch[0].id != "" {
		t.Fatalf("first = %+v", batch[0])
	}
	if batch[1].event != "exchange" || batch[1].id != "1" {
		t.Fatalf("second = %+v, want exchange carrying the batch id 1", batch[1])
	}
	b := decodeEntries(t, batch[1].data)
	if b[0]["exchange_id"] != "B" || len(b) != 2 { // model_call + q2 only
		t.Fatalf("B resent = %v", b)
	}
	if got := applyEvents(append(snap, batch...)); !reflect.DeepEqual(got, e.freshTimeline()) {
		t.Fatalf("view = %v", got)
	}
}

func TestStream_ReceivedEntryUpdatedAfterLaterCommit(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.twoThreads()
	s := e.open(e.sessionPath())
	snap := s.take(2)
	e.publish("B") // B's own entries are sent live
	live := s.take(1)
	had := string(live[0].data)
	e.commitAParse()
	rest := s.take(2)
	if rest[1].event != "exchange" || rest[1].data == had {
		t.Fatalf("B not re-sent with changed entries: %+v", rest)
	}
	for _, en := range applyEvents(append(append(snap, live...), rest...)) {
		if en["id"] == "B:2" || en["text"] == "r1" && en["exchange_id"] == "B" {
			t.Fatalf("stale entry kept: %v", en)
		}
	}
}

func TestStream_RecordPerStreamNotPerSession(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.twoThreads()
	first := e.open(e.sessionPath())
	first.take(2)
	e.commitAParse()
	first.take(2)
	// A stream opened now is seeded from its own snapshot, which already has the new B;
	// the next commit that leaves B alone sends B on neither stream.
	second := e.open(e.sessionPath())
	second.take(2)
	e.save("C", "k", "cc", 30)
	e.parseMsgs("C", "ok", []any{"user", text("q1")}, []any{"assistant", text("r1")}, []any{"user", text("q2")}, []any{"user", text("q3")})
	e.publish("C")
	for name, s := range map[string]*sse{"first": first, "second": second} {
		evs := s.take(1)
		if evs[0].event != "entries" || evs[0].id != "3" {
			t.Fatalf("%s: %+v", name, evs[0])
		}
	}
	// Both streams now hold C; a third that never saw A's change gets all of it from its snapshot.
	third := e.open(e.sessionPath())
	if got := applyEvents(third.take(3)); !reflect.DeepEqual(got, e.freshTimeline()) {
		t.Fatalf("third = %v", got)
	}
}

func TestStream_RecordDroppedWhenInactive(t *testing.T) {
	var inactive atomic.Bool
	e := newStreamEnv(t, func(h *Hub) {
		orig := h.read
		h.read = func(ctx context.Context, who sessIdent, ids []string, summary, entries bool) (liveMsg, error) {
			m, err := orig(ctx, who, ids, summary, entries)
			m.Inactive = inactive.Load()
			return m, err
		}
	})
	e.twoThreads()
	s := e.open(e.sessionPath())
	s.take(2)
	e.commitAParse() // active: B re-sent because its list changed
	s.take(2)
	e.publish("A") // active, nothing changed: entries only
	if ev := s.nextData(); ev.event != "entries" {
		t.Fatalf("active repeat = %+v", ev)
	}
	inactive.Store(true)
	e.publish("A")
	evs := s.take(2)
	if evs[0].event != "entries" || evs[1].event != "exchange" || decodeEntries(t, evs[1].data)[0]["exchange_id"] != "B" {
		t.Fatalf("inactive must resend every later-started exchange: %+v", evs)
	}
	e.publish("A") // the record stayed dropped, so B goes out again
	if evs := s.take(2); evs[1].event != "exchange" {
		t.Fatalf("record not dropped: %+v", evs)
	}
}

func TestStream_ResendBatchAfterDropIsHarmless(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.twoThreads()
	s := e.open(e.sessionPath())
	s.take(2)
	e.commitAParse()
	s.take(1) // the connection dies after the entries event only
	_ = s.resp.Body.Close()
	re := e.open(e.sessionPath())
	got := applyEvents(re.take(2))
	if !reflect.DeepEqual(got, e.freshTimeline()) {
		t.Fatalf("reconnect view = %v", got)
	}
}

func TestStream_ExchangeCommittedBeforeOpenSentOnce(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.save("A", "k", "cc", 10)
	e.parseMsgs("A", "ok", []any{"user", text("q1")})
	e.publish("A") // committed before the stream opens
	s := e.open(e.sessionPath())
	evs := s.take(1)
	e.publish("A") // the late live copy of the same commit
	evs = append(evs, s.take(1)...)
	got := applyEvents(evs)
	if !reflect.DeepEqual(got, e.freshTimeline()) || len(got) != 2 {
		t.Fatalf("view = %v", got)
	}
}

func TestLive_OutOfOrderInsertsAtSortedPosition(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.save("B", "k", "cc", 20)
	e.save("C", "k", "cc", 30)
	e.save("A", "k", "cc", 10)
	s := e.open(e.sessionPath())
	evs := s.take(3)
	e.parseMsgs("C", "ok", []any{"user", text("c")})
	e.publish("C")
	evs = append(evs, s.take(1)...)
	e.parseMsgs("A", "ok", []any{"user", text("a")}) // started first, committed last
	e.publish("A")
	evs = append(evs, s.take(1)...)
	got := applyEvents(evs)
	var order []string
	for _, en := range got {
		if n := len(order); n == 0 || order[n-1] != en["exchange_id"] {
			order = append(order, en["exchange_id"].(string))
		}
	}
	if !reflect.DeepEqual(order, []string{"A", "B", "C"}) {
		t.Fatalf("order = %v", order)
	}
	if !reflect.DeepEqual(got, e.freshTimeline()) {
		t.Fatalf("live != reload:\n%v\n%v", got, e.freshTimeline())
	}
}

func TestLive_ConvergesWithReloadAndCLI(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.twoThreads()
	e.save("C", "k", "cc", 30)
	s := e.open(e.sessionPath())
	evs := s.take(3)
	e.parseMsgs("C", "ok", []any{"user", text("q1")}, []any{"assistant", text("r1")}, []any{"user", text("q2")}, []any{"assistant", text("r2")})
	e.publish("C")
	evs = append(evs, s.take(1)...)
	e.commitAParse()
	evs = append(evs, s.take(2)...)
	live := applyEvents(evs)
	if !reflect.DeepEqual(live, e.freshTimeline()) {
		t.Fatalf("live != reload:\n%v\n%v", live, e.freshTimeline())
	}
	// The CLI viewer's timeline for the same store: same exchanges, order and text.
	if got, want := textsOf(live), cliTexts(t, e); !reflect.DeepEqual(got, want) {
		t.Fatalf("live != cli:\n%v\n%v", got, want)
	}
}

// textsOf lists (exchange id, text) of the live entries that carry text, in order.
func textsOf(es []map[string]any) [][2]string {
	var out [][2]string
	for _, en := range es {
		if t, _ := en["text"].(string); t != "" {
			out = append(out, [2]string{en["exchange_id"].(string), t})
		}
	}
	return out
}

// cliTexts builds the timeline the way the CLI viewer does: timeline.Build straight on the reader.
func cliTexts(t *testing.T, e *streamEnv) [][2]string {
	t.Helper()
	r, err := store.OpenReader(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	row, err := r.WithContext(t.Context()).SessionByKey(core.PrincipalLocal, "cc", "k")
	if err != nil {
		t.Fatal(err)
	}
	built, err := timeline.Build(r, row, timeline.Options{Cut: entryCut})
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	for _, en := range built {
		if en.Text != "" && en.Kind == timeline.KindMessage {
			out = append(out, [2]string{en.RequestID, en.Text})
		}
	}
	return out
}

func TestLive_ReconnectSnapshotReplacesEverything(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.twoThreads()
	s := e.open(e.sessionPath())
	evs := s.take(2)
	_ = s.resp.Body.Close() // dropped; commits go on unseen
	e.commitAParse()
	e.save("C", "k", "cc", 30)
	e.parseMsgs("C", "ok", []any{"user", text("q1")}, []any{"assistant", text("r1")}, []any{"user", text("q2")}, []any{"user", text("q3")})
	e.publish("C")
	re := e.open(e.sessionPath())
	// The new snapshot replaces whatever the old view held. It may come from the build
	// cached before the commits, and then the stream catches up once the rebuild lands, so
	// the view reaches the reload with no further commit; one that never does fails on the
	// read timeout.
	want := e.freshTimeline()
	for {
		evs = append(evs, re.nextData())
		if reflect.DeepEqual(applyEvents(evs), want) {
			return
		}
	}
}

// AC33: both streams, and a stream whose snapshot failed, carry the standard CSP and the
// other security headers on their response.
func TestStream_ResponsesSendStandardCSP(t *testing.T) {
	check := func(t *testing.T, name string, s *sse) {
		t.Helper()
		h := s.resp.Header
		if ct := h.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
			t.Errorf("%s: content-type = %q, want an event stream", name, ct)
		}
		if got := h.Get("Content-Security-Policy"); got != csp {
			t.Errorf("%s: CSP = %q, want standard", name, got)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: lost nosniff/referrer headers", name)
		}
	}
	e := newStreamEnv(t, nil)
	e.seedThree()
	check(t, "global stream", e.open("/api/stream"))
	check(t, "session stream", e.open("/api/sessions/"+sid()+"/stream"))

	f := newStreamEnv(t, func(h *Hub) {
		h.snap = func(context.Context, string) (snapshot, error) { return snapshot{}, errors.New("boom") }
	})
	f.seedThree()
	check(t, "failed snapshot", f.open("/api/sessions/"+sid()+"/stream"))
}

func TestStream_CommitResendsEarlierExchangeWhoseStateChanged(t *testing.T) {
	// A later exchange's commit changes an earlier exchange's entries (a call's state).
	early := liveExchange{RequestID: "a", Hash: "new", Entries: []entryJSON{{ID: "a:1"}}}
	late := liveExchange{RequestID: "b", RowID: 7, Hash: "b1", Entries: []entryJSON{{ID: "b:0"}}}
	sent := map[string]string{"a": "old"}
	w := httptest.NewRecorder()
	m := liveMsg{All: []liveExchange{early, late}, Exchanges: []liveExchange{late}}
	if err := writeLive(w, m, sent, eventPositionJSON{}); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	if !strings.Contains(body, "a:1") || !strings.Contains(body, "b:0") || strings.Count(body, "event: exchange") != 1 {
		t.Fatalf("body = %q", body)
	}
	if sent["a"] != "new" || sent["b"] != "b1" {
		t.Fatalf("sent = %v", sent)
	}
}

// sessionSummaries decodes the data of session events.
func sessionSummaries(t *testing.T, evs []sseEvent) []sessionSummary {
	t.Helper()
	var out []sessionSummary
	for _, ev := range evs {
		var sum sessionSummary
		if err := json.Unmarshal([]byte(ev.data), &sum); err != nil {
			t.Fatal(err)
		}
		out = append(out, sum)
	}
	return out
}

func TestStream_SessionSnapshotStartsWithSummary(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.commitA()
	s := e.openRaw(e.sessionPath())
	first := s.nextData()
	if first.event != "session" {
		t.Fatalf("first = %q, want session", first.event)
	}
	if sum := sessionSummaries(t, []sseEvent{first})[0]; sum.ID != sid() || sum.ExchangeCount != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if ev := s.nextData(); ev.event != "exchange" {
		t.Fatalf("second = %q, want exchange", ev.event)
	}
}

func TestStream_SessionSnapshotWithoutRowSendsNoSummary(t *testing.T) {
	e := newStreamEnv(t, nil)
	s := e.openRaw(e.sessionPath())
	if ev := s.nextData(); ev.event != "hooks" || ev.data != "[]" {
		t.Fatalf("first = %+v, want the empty hooks event", ev)
	}
}

// saveToolExchange stores an exchange with a tool call and usage at base+at seconds. Its
// message hash is unique per exchange, as a real tool call's id makes it: a shared hash
// would make a later exchange look like a resend of this one (003 AC13).
func (e *streamEnv) saveToolExchange(id string, at int) {
	e.t.Helper()
	e.save(id, "k", "cc", at)
	mp, _ := json.Marshal(map[string]any{"role": "assistant", "blocks": []map[string]string{{"hash": sha("msg"), "type": "text"}}})
	evs := []core.StoredEvent{
		{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"m1"}`)},
		{Seq: 1, Kind: core.KindMessage, ContentHash: sha("m" + id), Payload: mp},
		{Seq: 2, Kind: core.KindToolCall, ToolCallID: "call_" + id, ContentHash: sha("in"),
			Payload: []byte(`{"name":"bash","id":"call_` + id + `"}`)},
		{Seq: 3, Kind: core.KindUsage, Payload: []byte(`{"input_tokens":10,"output_tokens":5}`)},
	}
	contents := []core.Content{{Hash: sha("msg"), Bytes: []byte(`{"type":"text","text":"run"}`)},
		{Hash: sha("m" + id), Bytes: []byte(sha("m" + id))}, {Hash: sha("in"), Bytes: []byte(`{}`)}}
	if err := e.s.SaveParse(e.t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
		e.t.Fatal(err)
	}
}

func TestLive_SessionHeaderMatchesReloadAfterCommits(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.commitA()
	s := e.openRaw(e.sessionPath())
	s.sessionFirst()
	s.take(2) // exchange a, empty hooks
	s.skipSession = false
	e.saveToolExchange("b", 20)
	e.saveToolExchange("c", 30)
	e.publish("b", "c")
	ev := s.nextData()
	if ev.event != "session" {
		t.Fatalf("first live event = %q, want session before entries", ev.event)
	}
	var want sessionSummary
	if err := json.Unmarshal([]byte(e.reload()), &want); err != nil {
		t.Fatal(err)
	}
	got := s.summaryUntil(ev, want)
	if got.ToolCalls != 2 || got.ExchangeCount != 3 || !reflect.DeepEqual(got, want) {
		t.Fatalf("live header %+v != reload %+v", got, want)
	}
	var calls []any
	for _, en := range e.freshTimeline() {
		if en["kind"] == "tool_call" {
			calls = append(calls, en["tool_call_id"])
		}
	}
	if !reflect.DeepEqual(calls, []any{"call_b", "call_c"}) {
		t.Fatalf("timeline tool calls = %v, want call_b and call_c", calls)
	}
}

// summaryUntil reads session events from first on, skipping other events, until one
// equals want, and returns it. A live summary served from an older digest is followed by
// a catch-up once the recompute lands, with no further commit; a stream that never gets
// there fails on the read timeout.
func (s *sse) summaryUntil(first sseEvent, want sessionSummary) sessionSummary {
	s.t.Helper()
	ev := first
	for {
		if ev.event == "session" {
			got := sessionSummaries(s.t, []sseEvent{ev})[0]
			if reflect.DeepEqual(got, want) {
				return got
			}
		}
		ev = s.nextData()
	}
}

// reload fetches the session summary over HTTP, as a page reload does, once the digest
// recompute a first read may ask for has landed, so it is at the store's version.
func (e *streamEnv) reload() string {
	e.t.Helper()
	e.getSummary()
	settle(e.t, e.hub.Digests())
	return e.getSummary()
}

func (e *streamEnv) getSummary() string {
	e.t.Helper()
	resp, err := http.Get(e.ts.URL + "/api/sessions/" + sid())
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// Only a missing row means "no summary"; any other read error is a failed read.
func TestReadLive_NotFoundIsNoSummaryOtherErrorsFail(t *testing.T) {
	e := newStreamEnv(t, nil)
	r, err := store.OpenReader(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	d := Deps{Reader: r, Now: time.Now}
	who := sessIdent{core.PrincipalLocal, "cc", "k"}
	m, err := readLive(t.Context(), d, who, nil, true, false)
	if err != nil || m.Summary != nil {
		t.Fatalf("no row: summary = %+v, err = %v, want no summary and no error", m.Summary, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readLive(ctx, d, who, nil, true, false); err == nil {
		t.Fatal("a failed read returned no error")
	}
}

// A failed read ends the stream, so the page resyncs by snapshot.
func TestHub_ReadErrorDropsSessionStream(t *testing.T) {
	e := newStreamEnv(t, func(h *Hub) {
		h.read = func(context.Context, sessIdent, []string, bool, bool) (liveMsg, error) {
			return liveMsg{}, context.DeadlineExceeded
		}
	})
	s := e.openRaw(e.sessionPath())
	s.nextData() // the empty hooks event
	e.commitA()
	timer := time.AfterFunc(5*time.Second, func() { t.Error("the stream stayed open"); _ = s.resp.Body.Close() })
	defer timer.Stop()
	for s.sc.Scan() {
	}
}

// saveReplayCall stores call i (1-based) of one thread: the whole history so far as
// request messages (user_k and assistant_k, the user messages from 2 on carrying the
// tool_result of call_{k-1}), and a reply that asks for call_i.
func (e *streamEnv) saveReplayCall(i int) string {
	e.t.Helper()
	id := fmt.Sprintf("c%02d", i)
	e.save(id, "k", "cc", 10*i)
	evs := []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"m1"}`)}}
	var contents []core.Content
	msg := func(role, txt string, src core.Source) {
		bh := sha(fmt.Sprintf("%s-%d", id, len(evs)))
		raw, _ := json.Marshal(map[string]string{"type": "text", "text": txt})
		mh := sha("replay-" + role + txt)
		contents = append(contents, core.Content{Hash: bh, Bytes: raw}, core.Content{Hash: mh, Bytes: []byte(mh)})
		p, _ := json.Marshal(map[string]any{"role": role, "blocks": []map[string]string{{"hash": bh, "type": "text"}}})
		evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindMessage, ContentHash: mh, Source: src, Payload: p})
	}
	for k := 1; k <= i; k++ {
		msg("user", fmt.Sprintf("user %d", k), "request_history")
		if k >= 2 {
			h := sha(fmt.Sprintf("out-%d", k-1))
			contents = append(contents, core.Content{Hash: h, Bytes: []byte("output")})
			evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindToolResult, ToolCallID: fmt.Sprintf("call_%d", k-1),
				Source: "request_history", ContentHash: h, Payload: []byte(`{"is_error":false}`)})
		}
		if k < i {
			msg("assistant", fmt.Sprintf("assistant %d", k), "request_history")
		}
	}
	msg("assistant", fmt.Sprintf("assistant %d", i), core.SourceResponse)
	h := sha(fmt.Sprintf("tc-%d", i))
	contents = append(contents, core.Content{Hash: h, Bytes: []byte(`{}`)})
	evs = append(evs, core.StoredEvent{Seq: len(evs), Kind: core.KindToolCall, ToolCallID: fmt.Sprintf("call_%d", i),
		Source: core.SourceResponse, ContentHash: h, Payload: []byte(`{"name":"Bash"}`)},
		core.StoredEvent{Seq: len(evs) + 1, Kind: core.KindUsage, Payload: []byte(`{"input_tokens":10,"output_tokens":5}`)})
	if err := e.s.SaveParse(e.t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// A commit sends its own exchange and may resend at most the previous call of the
// same thread, whose tool result it carries: never every earlier call. Each commit is
// followed by the next one, so the events read before the next commit's own exchange are
// exactly the resends of the one before; call 21 only closes the count for call 20.
func TestStream_ReplayOf20CallsResendsAtMostThePreviousCall(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.saveReplayCall(1)
	e.publish("c01")
	s := e.open(e.sessionPath())
	if snap := s.take(1); snap[0].event != "exchange" {
		t.Fatalf("snapshot = %+v", snap[0])
	}
	total := 0
	c01Live := false
	for i := 2; i <= 21; i++ {
		id := e.saveReplayCall(i)
		e.publish(id)
		var resent []string
		for {
			ev := s.nextData()
			if ev.event == "entries" && strings.Contains(ev.data, `"exchange_id":"`+id+`"`) {
				break
			}
			// Publish only queues c01: the hub may read it after the stream subscribed, and
			// then sends it live as well as in the snapshot, where it is replaced (AC24, E18).
			// That is allowed once, for c01 alone, and it may land after later commits too.
			if ev.event == "entries" && !c01Live && onlyExchange(t, ev.data, "c01") {
				c01Live = true
				continue
			}
			if ev.event != "exchange" {
				t.Fatalf("commit before %s: unexpected %s event", id, ev.event)
			}
			resent = append(resent, decodeEntries(t, ev.data)[0]["exchange_id"].(string))
		}
		total += len(resent)
		if i == 2 {
			continue // commit 1 happened before the stream opened
		}
		prev := fmt.Sprintf("c%02d", i-2) // the call before commit i-1 in the same thread
		if len(resent) > 1 || len(resent) == 1 && resent[0] != prev {
			t.Fatalf("commit c%02d resent %v, want at most [%s]", i-1, resent, prev)
		}
	}
	t.Logf("20 commits resent %d exchanges", total)
	if total > 19 {
		t.Fatalf("20 commits resent %d exchanges", total)
	}
}

// One call of 21 commits last, after every call that started later. Its commit sends that
// exchange and at most the next call of its thread, whose previous call it now is: the
// calls after that keep their bytes, because no call carries its position.
func TestStream_LateCommitOf21CallsResendsAtMostTheNextCall(t *testing.T) {
	e := newStreamEnv(t, nil)
	e.saveReplayCall(1)
	e.publish("c01")
	s := e.open(e.sessionPath())
	if snap := s.take(1); snap[0].event != "exchange" {
		t.Fatalf("snapshot = %+v", snap[0])
	}
	const late = 5
	last := ""
	for i := 2; i <= 21; i++ {
		if i != late {
			last = e.saveReplayCall(i)
			e.publish(last)
		}
	}
	for {
		ev := s.nextData()
		if ev.event == "entries" && strings.Contains(ev.data, `"exchange_id":"`+last+`"`) {
			break
		}
	}
	e.drain(s) // the last batch's resends, and any catch-up, may still follow its entries
	e.saveReplayCall(late)
	e.publish("c05")
	first := s.nextData()
	if id := decodeEntries(t, first.data)[0]["exchange_id"]; first.event != "entries" || id != "c05" {
		t.Fatalf("the late commit's first event = %+v", first)
	}
	// A later commit closes the count: whatever came before its entries is the late one's.
	sent := []string{"c05"}
	last = e.saveReplayCall(22)
	e.publish(last)
	for {
		ev := s.nextData()
		id := decodeEntries(t, ev.data)[0]["exchange_id"].(string)
		if id == last {
			break
		}
		sent = append(sent, id)
	}
	t.Logf("late commit sent %v", sent)
	if len(sent) > 2 || len(sent) == 2 && sent[1] != "c06" {
		t.Fatalf("late commit sent %v, want c05 and at most c06", sent)
	}
}
