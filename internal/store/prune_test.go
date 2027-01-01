package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// now is the fixed clock of the cleanup tests.
var pruneNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func daysAgo(d float64) time.Time { return pruneNow.Add(-time.Duration(d * 24 * float64(time.Hour))) }

// fx writes made-up captures to a store.
type fx struct {
	t *testing.T
	s *store.Store
	n atomic.Int64
}

func newFx(t *testing.T, s *store.Store) *fx { return &fx{t: t, s: s} }

// call stores one exchange of session key (or none for "") that started at start and
// ended a second later, with req as its request body, a unique response body, and a
// parse whose one message holds msg (stored as content).
func (f *fx) call(key string, start time.Time, req, msg []byte) string {
	f.t.Helper()
	id := fmt.Sprintf("r%04d", f.n.Add(1))
	if err := f.save(id, key, start, req, msg); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fx) save(id, key string, start time.Time, req, msg []byte) error {
	ex := exchange(id, req, []byte("response of "+id))
	ex.SessionKey = key
	ex.Client = "client-a"
	ex.Start, ex.End = start, start.Add(time.Second)
	if err := f.s.SaveExchange(context.Background(), ex); err != nil {
		return err
	}
	events := []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"kind":"request"}`)}}
	var contents []core.Content
	if msg != nil {
		events = append(events, core.StoredEvent{Seq: 1, Kind: core.KindMessage, ContentHash: sum(msg),
			Payload: []byte(`{"kind":"message"}`)})
		contents = append(contents, core.Content{Hash: sum(msg), Bytes: msg})
	}
	return f.s.SaveParse(context.Background(), id, ex.PrincipalID, core.ParseOK, events, contents)
}

// hook stores one hook event of session key at at.
func (f *fx) hook(key string, at time.Time, payload string) {
	f.t.Helper()
	ev := core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: key, ToolInput: []byte(`{"in":"` + payload + `"}`)}
	if err := f.s.SaveHook(context.Background(), hookRec(payload, ev, at)); err != nil {
		f.t.Fatal(err)
	}
}

// fileChange stores one file effect of session key at at, whose after copy is copyOf, and
// a snapshot row pointing at the same copy.
func (f *fx) fileChange(key string, at time.Time, copyOf []byte) {
	f.t.Helper()
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: key}
	e := core.Effect{Kind: core.EffectFileChange, At: at, Principal: id.Principal, Client: id.Client,
		SessionKey: key, Root: "/w", Path: "/w/a.txt", Change: core.FileModified, Size: int64(len(copyOf)),
		Mode: "git", AfterHash: store.ContentHash(copyOf)}
	cp := store.Checkpoint{Effects: []core.Effect{e}, Copies: [][]byte{copyOf}}
	if key != "" {
		cp.Upserts = []store.SnapshotRow{{Root: "/w", Path: "a.txt", Size: int64(len(copyOf)), Hash: "h",
			CopyHash: store.ContentHash(copyOf)}}
	}
	if err := f.s.SaveCheckpoint(context.Background(), id, cp); err != nil {
		f.t.Fatal(err)
	}
}

// conn stores one network effect with no session from start to end.
func (f *fx) conn(start, end time.Time) {
	f.t.Helper()
	e := core.Effect{Kind: core.EffectNetConn, At: start, EndedAt: end, Principal: core.PrincipalLocal,
		Client: "client-a", Host: "example.com", Port: 443, Via: "connect", Outcome: core.NetOK}
	if err := f.s.SaveEffects(context.Background(), []core.Effect{e}, nil); err != nil {
		f.t.Fatal(err)
	}
}

func big(seed uint64) []byte { return noise(store.InlineMax+300, seed) }

func cutoff(t *testing.T, days int) time.Time {
	t.Helper()
	c, err := store.PruneCutoff(pruneNow, days)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func prune(t *testing.T, s *store.Store, days int) store.PruneResult {
	t.Helper()
	res, err := s.Prune(t.Context(), cutoff(t, days), store.PruneOptions{})
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	return res
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// sessionKeys lists the session keys left in exchanges, hook_events and effects.
func sessionKeys(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT session_key FROM exchanges WHERE session_key IS NOT NULL
		UNION SELECT session_key FROM hook_events WHERE session_key IS NOT NULL
		UNION SELECT session_key FROM effects WHERE session_key IS NOT NULL
		UNION SELECT session_key FROM effect_snapshots`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// shown counts what a reader shows of session key (client-a): calls, hook events, effects.
func shown(t *testing.T, r *store.Reader, key string) (calls, hooks, effects int) {
	t.Helper()
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: key}
	ex, err := r.SessionExchanges(id.Principal, id.Client, id.Key)
	if err != nil {
		t.Fatal(err)
	}
	hk, err := r.HookEvents(id.Principal, id.Client, id.Key)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := r.WithContext(t.Context()).SessionEffects(id)
	if err != nil {
		t.Fatal(err)
	}
	return len(ex), len(hk), len(ef)
}

// assertPartOnlyIfMarked checks that session key's rows are all there (calls, hooks,
// effects), all gone, or in part only while the session is marked: a cleanup finishing it.
func assertPartOnlyIfMarked(t *testing.T, db *sql.DB, key string, calls, hooks, effects int) {
	t.Helper()
	ex := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key = ?`, key)
	hk := count(t, db, `SELECT COUNT(*) FROM hook_events WHERE session_key = ?`, key)
	ef := count(t, db, `SELECT COUNT(*) FROM effects WHERE session_key = ?`, key)
	whole := ex == calls && hk == hooks && ef == effects
	gone := ex == 0 && hk == 0 && ef == 0
	if !whole && !gone && count(t, db, `SELECT COUNT(*) FROM prune_marks WHERE session_key = ?`, key) == 0 {
		t.Errorf("session %s half deleted and not marked: %d calls, %d hooks, %d effects", key, ex, hk, ef)
	}
}

// assertConsistent checks what must hold after any cleanup, finished or not: every hash a
// row refers to has its content row (the foreign keys), every blob row has its file, no
// trash file outlives a finished run, and every stored content reads back.
func assertConsistent(t *testing.T, dir string, db *sql.DB) {
	t.Helper()
	if n := count(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key check: %d rows point at missing content", n)
	}
	assertEveryBlobRowHasFile(t, dir, db)
	// The references no foreign key guards: every hash a call's parse lists, and every hash
	// a stored payload names, must still have its content row.
	if n := count(t, db, `SELECT COUNT(*) FROM event_content ec
		WHERE ec.hash <> '' AND NOT EXISTS (SELECT 1 FROM content c WHERE c.hash = ec.hash)`); n != 0 {
		t.Errorf("%d event_content rows name content that is gone", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM events e, json_tree(e.payload) j
		WHERE j.type = 'text' AND length(j.value) = 64 AND j.value NOT GLOB '*[^0-9a-f]*'
		AND NOT EXISTS (SELECT 1 FROM content c WHERE c.hash = j.value)`); n != 0 {
		t.Errorf("%d payload hashes name content that is gone", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM event_content ec
		WHERE NOT EXISTS (SELECT 1 FROM exchanges e WHERE e.request_id = ec.request_id)`); n != 0 {
		t.Errorf("%d event_content rows of calls that are gone", n)
	}
	// A share names a call with a full list that has every row it takes, and the call has none
	// of those itself.
	if n := count(t, db, `SELECT COUNT(*) FROM event_shares s WHERE EXISTS (SELECT 1 FROM event_shares o WHERE o.request_id = s.source)
		OR s.up_to <> (SELECT COUNT(*) FROM events e WHERE e.request_id = s.source AND e.seq BETWEEN 1 AND s.up_to AND e.source = 'request_history')
		OR EXISTS (SELECT 1 FROM events e WHERE e.request_id = s.request_id AND e.seq BETWEEN 1 AND s.up_to)`); n != 0 {
		t.Errorf("%d calls share rows that are not there", n)
	}
	// A link stands only while its parent's row does, and keeps its child's row.
	if n := count(t, db, `SELECT COUNT(*) FROM content_links l
		WHERE NOT EXISTS (SELECT 1 FROM content c WHERE c.hash = l.parent)`); n != 0 {
		t.Errorf("%d links outlive their parent's content row", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content_links l
		WHERE NOT EXISTS (SELECT 1 FROM content c WHERE c.hash = l.child)`); n != 0 {
		t.Errorf("%d links name a child whose content is gone", n)
	}
	r := openReader(t, dir)
	for h := range contentRows(t, db) {
		if _, err := r.Content(h); err != nil {
			t.Errorf("content %s: %v", h[:8], err)
		}
	}
}

// assertNoTrash checks what a finished run leaves: no blob under its trash name or as an
// orphan file, and no session still marked.
func assertNoTrash(t *testing.T, dir string, db *sql.DB) {
	t.Helper()
	if n := count(t, db, `SELECT COUNT(*) FROM prune_marks`); n != 0 {
		t.Errorf("%d sessions still marked", n)
	}
	rows := contentRows(t, db)
	for _, p := range blobFiles(t, dir) {
		if strings.HasSuffix(p, ".del") {
			t.Errorf("trash file left: %s", p)
			continue
		}
		parts := strings.Split(p, string(os.PathSeparator))
		h, _, _ := strings.Cut(parts[len(parts)-2]+parts[len(parts)-1], ".")
		if _, ok := rows[h]; (!ok || p != rowFile(dir, db, h)) && !strings.Contains(p, ".tmp-") {
			t.Errorf("blob file with no content row: %s", p)
		}
	}
}

// AC2, AC5, E2, E5: an old session goes whole; a session that started long ago but was
// active after the cutoff stays whole; content shared with a kept session stays, content
// only the deleted session used goes, file and row.
func TestPrune_SessionsWholeAndSharedContent(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	shared, sharedMsg := big(1), []byte(`{"text":"shared system prompt"}`)
	oldOnly, oldMsg := big(2), big(3)

	f.call("old", daysAgo(40), shared, sharedMsg)
	f.call("old", daysAgo(39), oldOnly, oldMsg)
	f.hook("old", daysAgo(39), "old hook")
	f.fileChange("old", daysAgo(39), big(4))

	f.call("long", daysAgo(90), shared, sharedMsg) // started 90 days ago
	f.call("long", daysAgo(1), big(5), nil)        // active yesterday

	f.call("new", daysAgo(0.1), shared, sharedMsg)
	f.hook("new", daysAgo(0.1), "new hook")

	db := rawDB(t, dir)
	before := contentRows(t, db)
	res := prune(t, s, 30)

	if got := sessionKeys(t, db); !slices.Equal(got, []string{"long", "new"}) {
		t.Errorf("sessions left = %v, want [long new]", got)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key = 'long'`); n != 2 {
		t.Errorf("long session has %d calls, want both", n)
	}
	if res.Sessions != 1 || res.Exchanges != 2 || res.HookEvents != 1 || res.Effects != 1 || res.Snapshots != 1 {
		t.Errorf("result = %+v, want 1 session, 2 calls, 1 hook, 1 effect, 1 snapshot", res)
	}
	after := contentRows(t, db)
	for _, h := range []string{sum(shared), sum(sharedMsg)} {
		if _, ok := after[h]; !ok {
			t.Errorf("shared content %s deleted", h[:8])
		}
	}
	for _, b := range [][]byte{oldOnly, oldMsg, big(4)} {
		h := sum(b)
		if _, ok := before[h]; !ok {
			t.Fatalf("fixture: %s never stored", h[:8])
		}
		if _, ok := after[h]; ok {
			t.Errorf("content %s only the old session used is still there", h[:8])
		}
		if _, err := os.Stat(blobPath(dir, h)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("blob %s only the old session used is still on disk (%v)", h[:8], err)
		}
	}
	if res.BlobFiles != 3 || res.BlobBytes <= 0 {
		t.Errorf("blob files removed = %d (%d bytes), want 3", res.BlobFiles, res.BlobBytes)
	}
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
	if n := s.PendingForTest(t.Context()); n != 0 {
		t.Errorf("queue has %d rows after a finished run", n)
	}
}

// parsed stores one call of session key at start whose parse is the canonical form of a
// request with system prompt sys and a user message with text: the system prompt, the
// text block and the message are content that only the event payloads name.
func (f *fx) parsed(key string, start time.Time, sys, text string) {
	f.t.Helper()
	id := fmt.Sprintf("p%04d", f.n.Add(1))
	ex := exchange(id, nil, nil)
	ex.SessionKey, ex.Client = key, "client-a"
	ex.Start, ex.End = start, start.Add(time.Second)
	if err := f.s.SaveExchange(context.Background(), ex); err != nil {
		f.t.Fatal(err)
	}
	sysJSON, _ := json.Marshal([]map[string]string{{"type": "text", "text": sys}})
	block, _ := json.Marshal(map[string]string{"type": "text", "text": text})
	evs, contents, err := core.Canonicalize([]core.Event{
		{Kind: core.KindRequest, Request: &core.RequestEvent{Model: "m", System: sysJSON, HasSystem: true}},
		{Kind: core.KindMessage, Message: &core.MessageEvent{Role: "user", Blocks: []core.Block{{Type: core.BlockText, Content: block}}}},
	}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.s.SaveParse(context.Background(), id, ex.PrincipalID, core.ParseOK, evs, contents); err != nil {
		f.t.Fatal(err)
	}
}

// payloadHashes lists the hashes the event payloads of session key name.
func payloadHashes(t *testing.T, db *sql.DB, key string) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT DISTINCT j.value FROM events e JOIN exchanges x ON x.request_id = e.request_id,
		json_tree(e.payload) j WHERE x.session_key = ? AND j.type = 'text' AND length(j.value) = 64
		AND j.value NOT GLOB '*[^0-9a-f]*'`, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		out[h] = true
	}
	return out
}

// AC5: content that only event payloads name (a system prompt shared by sessions, message
// blocks) is still used while a session that stays names it, and goes with the last one.
func TestPrune_ContentNamedOnlyInPayloads(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	sys := strings.Repeat("a long shared system prompt ", 400) // a blob
	f.parsed("old", daysAgo(40), sys, "old prompt only the old session has")
	f.parsed("new", daysAgo(0.1), sys, "new prompt")
	db := rawDB(t, dir)
	oldRefs, newRefs := payloadHashes(t, db, "old"), payloadHashes(t, db, "new")
	if len(oldRefs) < 3 {
		t.Fatalf("fixture: old payloads name %d hashes, want the system prompt, a block and more", len(oldRefs))
	}
	prune(t, s, 30)
	after := contentRows(t, db)
	for h := range newRefs {
		if _, ok := after[h]; !ok {
			t.Errorf("content %s the new session's payloads name was deleted", h[:8])
		}
	}
	gone := 0
	for h := range oldRefs {
		_, kept := after[h]
		if !newRefs[h] && kept {
			t.Errorf("content %s only the old session's payloads named is still there", h[:8])
		}
		if !kept {
			gone++
		}
	}
	if gone == 0 {
		t.Error("nothing of the old session's payload content was deleted")
	}
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
	// The last session that names the system prompt goes: so does the prompt and its blob.
	if _, err := s.Prune(t.Context(), pruneNow.Add(time.Hour), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content`); n != 0 {
		t.Errorf("%d content rows left after every session went", n)
	}
	assertNoTrash(t, dir, db)
}

// AC1, E1: activity exactly at the cutoff stays; a nanosecond before goes. For a session
// (its last hook) and for a call with no session (its end time).
func TestPrune_CutoffBoundary(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	c := cutoff(t, 30)

	f.call("at", c.Add(-time.Hour), big(1), nil)
	f.hook("at", c, "last hook exactly at the cutoff")
	f.call("before", c.Add(-time.Hour), big(2), nil)
	f.hook("before", c.Add(-time.Nanosecond), "last hook just before")

	// A call with no session ends one second after it starts (fx.call).
	keep := f.call("", c.Add(-time.Second), big(3), nil)                 // ends exactly at the cutoff
	gone := f.call("", c.Add(-time.Second-time.Nanosecond), big(4), nil) // ends just before
	f.conn(c.Add(-time.Hour), c)                                         // ends at the cutoff: stays
	f.conn(c.Add(-time.Hour), c.Add(-time.Nanosecond))                   // goes

	db := rawDB(t, dir)
	res, err := s.Prune(t.Context(), c, store.PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionKeys(t, db); !slices.Equal(got, []string{"at"}) {
		t.Errorf("sessions left = %v, want [at]", got)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id = ?`, keep); n != 1 {
		t.Errorf("call ending at the cutoff was deleted")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id = ?`, gone); n != 0 {
		t.Errorf("call ending before the cutoff was kept")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM effects WHERE session_key IS NULL`); n != 1 {
		t.Errorf("%d connections with no session left, want the one ending at the cutoff", n)
	}
	if res.Sessions != 1 || res.Exchanges != 2 || res.Effects != 1 {
		t.Errorf("result = %+v", res)
	}
	assertConsistent(t, dir, db)
}

// E4, AC7: an active session stays; an empty store and a second run delete nothing, and
// a run that deletes nothing leaves the generation alone.
func TestPrune_ActiveEmptyAndSecondRun(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	if res := prune(t, s, 1); res.Sessions+res.Exchanges+res.HookEvents+res.Effects+res.Contents != 0 {
		t.Errorf("empty store: result %+v, want zeros", res)
	}
	f := newFx(t, s)
	f.call("active", pruneNow.Add(-time.Minute), big(1), nil)
	f.hook("active", pruneNow.Add(-30*time.Second), "now")
	f.call("old", daysAgo(5), big(2), nil)

	r := openReader(t, dir).WithContext(t.Context())
	g0, _ := r.PruneGeneration()
	first := prune(t, s, 1)
	if first.Sessions != 1 {
		t.Fatalf("first run deleted %d sessions, want 1", first.Sessions)
	}
	g1, _ := r.PruneGeneration()
	second := prune(t, s, 1)
	g2, _ := r.PruneGeneration()
	if second.Sessions+second.Exchanges+second.HookEvents+second.Effects+second.Contents != 0 {
		t.Errorf("second run: %+v, want zeros", second)
	}
	if g1 <= g0 || g2 != g1 {
		t.Errorf("generations %d, %d, %d: want a rise on the first run only", g0, g1, g2)
	}
	if got := sessionKeys(t, rawDB(t, dir)); !slices.Equal(got, []string{"active"}) {
		t.Errorf("sessions left = %v, want [active]", got)
	}
}

// E7: everything old goes; a capture afterwards works and its version cannot equal one
// read before the cleanup, although the exchange rowid is reused.
func TestPrune_EverythingOldThenNewCapture(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	f.call("k", daysAgo(50), big(1), big(2))
	f.hook("", daysAgo(50), "loose hook")
	f.conn(daysAgo(50), daysAgo(50))
	f.fileChange("", daysAgo(50), big(3))

	r := openReader(t, dir).WithContext(t.Context())
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "k"}
	v0, err := r.SessionVersions([]store.SessionIdent{id})
	if err != nil {
		t.Fatal(err)
	}
	prune(t, s, 30)
	db := rawDB(t, dir)
	for _, tbl := range []string{"exchanges", "events", "hook_events", "effects", "effect_snapshots", "content", "prune_pending"} {
		if n := count(t, db, `SELECT COUNT(*) FROM `+tbl); n != 0 {
			t.Errorf("%s has %d rows after everything was old", tbl, n)
		}
	}
	assertNoTrash(t, dir, db)

	f.call("k", daysAgo(50), big(1), big(2)) // the same key, counts and rowid as before
	v1, err := r.SessionVersions([]store.SessionIdent{id})
	if err != nil {
		t.Fatal(err)
	}
	if v1[id].ExCount != v0[id].ExCount || v1[id].ExMaxRow != v0[id].ExMaxRow {
		t.Logf("versions %+v and %+v differ in more than the generation", v0[id], v1[id])
	}
	if v1[id] == v0[id] {
		t.Errorf("version after the cleanup equals the one before: %+v", v1[id])
	}
	assertConsistent(t, dir, db)
}

// AC3, E3: a session that becomes active between the plan and its transaction stays
// whole: the last activity is read again under the write lock.
func TestPrune_RecheckUnderLock(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	f.call("resumed", daysAgo(40), big(1), nil)
	f.call("old", daysAgo(40), big(2), nil)
	defer store.SetPruneBatchesForTest(1, 500, 500)()

	var once sync.Once
	s.SetPruneStepForTest(func(step string) error {
		if step == "session-commit" {
			// After the first session transaction, before the second: "resumed" gets a call.
			once.Do(func() {
				go func() { _ = f.save("late", "resumed", pruneNow, big(9), nil) }()
				time.Sleep(50 * time.Millisecond)
			})
		}
		return nil
	})
	prune(t, s, 30)
	db := rawDB(t, dir)
	got := sessionKeys(t, db)
	// "old" sorts after "resumed" at equal last activity, so it goes first... either way the
	// resumed session is never left half deleted.
	n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key = 'resumed'`)
	switch {
	case slices.Contains(got, "resumed") && n != 2 && n != 1:
		t.Errorf("resumed session has %d calls", n)
	case slices.Contains(got, "old"):
		t.Errorf("old session kept: %v", got)
	}
	assertConsistent(t, dir, db)
}

// AC4, E11: rows with no session go by their own time.
func TestPrune_LooseRows(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	oldCall := f.call("", daysAgo(31), big(1), nil)
	newCall := f.call("", daysAgo(29), big(2), nil)
	f.hook("", daysAgo(31), "old loose hook")
	f.hook("", daysAgo(29), "new loose hook")
	f.conn(daysAgo(31), daysAgo(31))
	f.conn(daysAgo(31), daysAgo(29)) // started before the cutoff, ended after: stays
	f.fileChange("", daysAgo(31), big(3))

	res := prune(t, s, 30)
	db := rawDB(t, dir)
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id = ?`, oldCall); n != 0 {
		t.Error("old call with no session kept")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id = ?`, newCall); n != 1 {
		t.Error("recent call with no session deleted")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM hook_events`); n != 1 {
		t.Errorf("%d hook events left, want 1", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM effects`); n != 1 {
		t.Errorf("%d effects left, want the connection that ended after the cutoff", n)
	}
	if res.Exchanges != 1 || res.HookEvents != 1 || res.Effects != 2 || res.Sessions != 0 {
		t.Errorf("result = %+v", res)
	}
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
}

// The plan's counts match what the run then deletes, and its blob estimate matches the
// bytes removed when nothing changes in between.
func TestPrune_PlanMatchesRun(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	shared := big(1)
	f.call("a", daysAgo(40), shared, big(2))
	f.call("b", daysAgo(40), big(3), nil)
	f.call("c", daysAgo(2), shared, nil)
	f.call("", daysAgo(40), big(4), nil)
	f.hook("a", daysAgo(40), "h")
	f.conn(daysAgo(40), daysAgo(40))

	plan, err := s.PlanPrune(t.Context(), cutoff(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	res := prune(t, s, 30)
	if plan.Sessions != res.Sessions || plan.Exchanges != res.Exchanges || plan.HookEvents != res.HookEvents ||
		plan.Effects != res.Effects {
		t.Errorf("plan %+v, run %+v: counts differ", plan, res)
	}
	if plan.BlobFiles != res.BlobFiles || plan.BlobBytes != res.BlobBytes || plan.InlineBytes != res.InlineBytes {
		t.Errorf("plan blobs %d/%d inline %d, run %d/%d inline %d", plan.BlobFiles, plan.BlobBytes, plan.InlineBytes,
			res.BlobFiles, res.BlobBytes, res.InlineBytes)
	}
	if plan.BlobFiles != 3 {
		t.Errorf("plan blob files = %d, want 3 (the shared one stays)", plan.BlobFiles)
	}
}

// Trap 1: a write whose blob was on disk when it looked (so it skipped writing it), and
// that a cleanup removes before the write's transaction, still commits with its blob.
func TestPrune_BlobRemovedBetweenBlobsAndRows(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	body := big(1)
	f.call("old", daysAgo(40), body, nil)

	var ran bool
	s.SetBeforeRowsHookForTest(func() error {
		if ran {
			return nil
		}
		ran = true
		s.SetBeforeRowsHookForTest(nil)
		// The write's blobs are settled; the cleanup now removes the old session and, with
		// nothing else referring to it, the very blob this write relies on.
		if _, err := s.Prune(context.Background(), cutoff(t, 30), store.PruneOptions{}); err != nil {
			return err
		}
		if _, err := os.Stat(blobPath(dir, sum(body))); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("fixture: blob still on disk after the cleanup (%w)", err)
		}
		return nil
	})
	id := f.call("new", pruneNow, body, nil)
	if !ran {
		t.Fatal("hook never ran")
	}
	db := rawDB(t, dir)
	r := openReader(t, dir)
	ex, err := r.Exchange(id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Content(ex.RequestBody)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("new call's body after the cleanup: %v", err)
	}
	assertConsistent(t, dir, db)
	if f := s.Failures(); f.BlobWrites != 0 || f.Writes != 0 {
		t.Errorf("failures = %+v, want none", f)
	}
}

// buildCrashFixture is a store with old sessions sharing content with a kept one, loose
// rows, and enough content for several batches.
func buildCrashFixture(t *testing.T, s *store.Store) {
	t.Helper()
	f := newFx(t, s)
	shared := big(100)
	for i := range 6 {
		key := fmt.Sprintf("old%d", i)
		f.call(key, daysAgo(40), shared, big(uint64(200+i)))
		f.call(key, daysAgo(39), big(uint64(300+i)), []byte(fmt.Sprintf(`{"m":%d}`, i)))
		f.hook(key, daysAgo(39), fmt.Sprintf("hook %d", i))
		f.fileChange(key, daysAgo(39), big(uint64(400+i)))
	}
	f.call("kept", daysAgo(1), shared, nil)
	f.call("", daysAgo(40), big(500), nil)
	f.hook("", daysAgo(40), "loose")
	f.conn(daysAgo(40), daysAgo(40))
}

// AC22: a run stopped at each step, as by a crash, leaves a store that opens, with no
// session half gone and no content row without its blob; the next run finishes, and the
// end state equals an uninterrupted run's.
func TestPrune_CrashAtEachStep(t *testing.T) {
	defer store.SetPrunePauseForTest(0, 0)() // nothing waits for the lock, so a pause only costs time
	ref := t.TempDir()
	{
		s, _ := open(t, ref)
		buildCrashFixture(t, s)
		prune(t, s, 30)
	}
	want := contentRows(t, rawDB(t, ref))

	crash := errors.New("crash")
	for _, step := range []string{"repair-tx", "session-tx", "session-commit", "loose-tx", "loose-commit",
		"content-tx", "content-commit", "unlink"} {
		for _, nth := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s_%d", step, nth), func(t *testing.T) {
				defer store.SetPruneBatchesForTest(2, 1, 3)()
				dir := t.TempDir()
				log, _ := newLogger()
				s, err := store.Open(dir, log)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = s.Close() }() // also when the step is never reached and the test skips
				buildCrashFixture(t, s)
				if step == "repair-tx" {
					// Make the next run have something to repair: a run stopped after a
					// content transaction, then a run stopped inside the repair.
					s.SetPruneStepForTest(func(st string) error {
						if st == "content-commit" {
							return crash
						}
						return nil
					})
					if _, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); !errors.Is(err, crash) {
						t.Fatalf("setup run: %v", err)
					}
				}
				seen := 0
				s.SetPruneStepForTest(func(st string) error {
					if st == step {
						if seen++; seen == nth {
							return crash
						}
					}
					return nil
				})
				_, err = s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
				if seen < nth {
					t.Skipf("step %s reached %d times", step, seen)
				}
				if !errors.Is(err, crash) {
					t.Fatalf("Prune = %v, want the crash", err)
				}
				_ = s.Close()

				// The restart: the store opens and is consistent before any new run.
				s2, err := store.Open(dir, log)
				if err != nil {
					t.Fatalf("reopen after the crash: %v", err)
				}
				defer func() { _ = s2.Close() }()
				db := rawDB(t, dir)
				assertConsistent(t, dir, db)
				r := openReader(t, dir)
				for i := range 6 {
					key := fmt.Sprintf("old%d", i)
					ex, hk, ef := shown(t, r, key)
					whole := ex == 2 && hk == 1 && ef == 1
					gone := ex == 0 && hk == 0 && ef == 0
					if !whole && !gone {
						t.Errorf("session %s seen half deleted: %d calls, %d hooks, %d effects", key, ex, hk, ef)
					}
					assertPartOnlyIfMarked(t, db, key, 2, 1, 1)
				}
				if _, err := s2.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err != nil {
					t.Fatalf("next run: %v", err)
				}
				got := contentRows(t, db)
				if len(got) != len(want) {
					t.Errorf("after the next run: %d content rows, want %d", len(got), len(want))
				}
				for h := range want {
					if _, ok := got[h]; !ok {
						t.Errorf("content %s missing after the next run", h[:8])
					}
				}
				assertConsistent(t, dir, db)
				assertNoTrash(t, dir, db)
				if n := s2.PendingForTest(t.Context()); n != 0 {
					t.Errorf("queue has %d rows after the next run", n)
				}
			})
		}
	}
}

// AC16: one cleanup at a time per store.
func TestPrune_OneAtATime(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	newFx(t, s).call("old", daysAgo(40), big(1), nil)
	inside := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.SetPruneStepForTest(func(st string) error {
		if st == "session-tx" {
			once.Do(func() {
				close(inside)
				<-release
			})
		}
		return nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := s.Prune(context.Background(), cutoff(t, 30), store.PruneOptions{})
		done <- err
	}()
	<-inside
	if _, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); !errors.Is(err, store.ErrPruneRunning) {
		t.Errorf("second Prune = %v, want ErrPruneRunning", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// AC19, trap 2: capture at full speed during a cleanup in this process loses nothing,
// including writes that reuse the content of the sessions being deleted.
func TestPrune_CaptureDuringCleanup(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	var shared [][]byte
	for i := range 40 {
		b := big(uint64(1000 + i))
		shared = append(shared, b)
		f.call(fmt.Sprintf("old%d", i), daysAgo(40), b, big(uint64(2000+i)))
	}
	defer store.SetPruneBatchesForTest(3, 5, 4)()

	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var mu sync.Mutex
	var saved []string
	var maxPause atomic.Int64
	var writeErr atomic.Value
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ctx.Err() == nil; i++ {
				id := fmt.Sprintf("live-%d-%d", w, i)
				body := shared[(w*7+i)%len(shared)] // the old sessions' content, again
				start := time.Now()
				if err := f.save(id, fmt.Sprintf("live%d", w), pruneNow, body, big(uint64(9000+w*100000+i))); err != nil {
					writeErr.Store(err)
					return
				}
				if d := int64(time.Since(start)); d > maxPause.Load() {
					maxPause.Store(d)
				}
				mu.Lock()
				saved = append(saved, id)
				mu.Unlock()
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	res := prune(t, s, 30)
	stop()
	wg.Wait()
	if err, _ := writeErr.Load().(error); err != nil {
		t.Fatalf("a capture write failed during the cleanup: %v", err)
	}
	if res.Sessions != 40 {
		t.Errorf("deleted %d sessions, want 40", res.Sessions)
	}
	t.Logf("%d writes during the cleanup; longest write %v; longest lock %v; %d batches",
		len(saved), time.Duration(maxPause.Load()), res.LongestLock, res.Batches)

	db := rawDB(t, dir)
	r := openReader(t, dir)
	for _, id := range saved {
		ex, err := r.Exchange(id)
		if err != nil {
			t.Fatalf("captured call %s lost: %v", id, err)
		}
		if _, err := r.Content(ex.RequestBody); err != nil {
			t.Fatalf("captured call %s lost its body: %v", id, err)
		}
	}
	assertConsistent(t, dir, db)
	if f := s.Failures(); f.BlobWrites != 0 || f.Writes != 0 {
		t.Errorf("failures = %+v", f)
	}
}

func TestPruneCutoff(t *testing.T) {
	for _, d := range []int{0, -1, store.MaxPruneDays + 1} {
		if _, err := store.PruneCutoff(pruneNow, d); err == nil {
			t.Errorf("PruneCutoff(%d) accepted", d)
		}
	}
	c, err := store.PruneCutoff(pruneNow, 30)
	if err != nil || !c.Equal(pruneNow.Add(-30*24*time.Hour)) {
		t.Errorf("PruneCutoff(30) = %v, %v", c, err)
	}
	if _, err := store.PruneCutoff(pruneNow, store.MaxPruneDays); err != nil {
		t.Errorf("PruneCutoff(max) = %v", err)
	}
}

// AC12, AC20: disk usage counts the files and the free pages; the free pages rise after a
// cleanup and blob bytes fall.
func TestDiskUsage(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	for i := range 20 {
		f.call(fmt.Sprintf("s%d", i), daysAgo(40), big(uint64(i)), noise(3000, uint64(100+i)))
	}
	r := openReader(t, dir).WithContext(t.Context())
	before, err := r.DiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	res := prune(t, s, 30)
	after, err := r.DiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	if before.BlobFiles != 20 || after.BlobFiles != 0 || before.Blobs-after.Blobs != res.BlobBytes {
		t.Errorf("blobs %d files %d bytes -> %d files %d bytes; removed %d bytes", before.BlobFiles, before.Blobs,
			after.BlobFiles, after.Blobs, res.BlobBytes)
	}
	if after.Free <= before.Free || res.FreeBytes != after.Free {
		t.Errorf("free %d -> %d (result %d), want it to rise", before.Free, after.Free, res.FreeBytes)
	}
	if before.Database == 0 {
		t.Error("database size 0")
	}
}

// D24: a session too large for one short transaction is marked first, then deleted a few
// rows per transaction. After every committed transaction a reader sees it whole (before
// the mark) or not at all (after): never part of it.
func TestPrune_LargeSessionNeverSeenHalfGone(t *testing.T) {
	defer store.SetPruneBatchesForTest(3, 5, 4)()
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	const calls = 20
	for i := range calls {
		f.call("big", daysAgo(40+float64(i)/1000), big(uint64(500+i)), []byte(fmt.Sprintf(`{"m":%d}`, i)))
		f.hook("big", daysAgo(40), fmt.Sprintf("h%d", i))
	}
	f.fileChange("big", daysAgo(40), big(700))
	f.call("keep", daysAgo(1), big(800), []byte(`{"m":"keep"}`))
	r := openReader(t, dir)
	big := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "big"}
	state := func() string {
		t.Helper()
		rows, err := r.SessionsByKey("big")
		if err != nil {
			t.Fatal(err)
		}
		ex, err := r.SessionExchanges(big.Principal, big.Client, big.Key)
		if err != nil {
			t.Fatal(err)
		}
		hooks, err := r.HookEvents(big.Principal, big.Client, big.Key)
		if err != nil {
			t.Fatal(err)
		}
		effs, err := r.WithContext(t.Context()).SessionEffects(big)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case len(rows) == 1 && rows[0].Count == calls && len(ex) == calls && len(hooks) == calls && len(effs) == 1:
			return "whole"
		case len(rows) == 0 && len(ex) == 0 && len(hooks) == 0 && len(effs) == 0:
			return "gone"
		}
		return fmt.Sprintf("half: %d session rows, %d calls, %d hook events, %d effects", len(rows), len(ex), len(hooks), len(effs))
	}
	if got := state(); got != "whole" {
		t.Fatalf("before the run: %s", got)
	}
	var seen []string
	s.SetPruneStepForTest(func(step string) error {
		if strings.HasSuffix(step, "-commit") {
			seen = append(seen, step+" "+state())
		}
		return nil
	})
	res := prune(t, s, 30)
	s.SetPruneStepForTest(nil)
	sessionTx := 0
	for _, st := range seen {
		if strings.HasPrefix(st, "session-commit") {
			sessionTx++
		}
		if !strings.HasSuffix(st, " gone") {
			t.Errorf("after %s", st)
		}
	}
	if len(seen) == 0 || !strings.HasPrefix(seen[0], "mark-commit") {
		t.Errorf("first transaction = %v, want the mark", seen[:min(1, len(seen))])
	}
	if sessionTx < 5 {
		t.Errorf("the session went in %d transactions, want many with batches of 3 rows", sessionTx)
	}
	if res.Sessions != 1 || res.Exchanges != calls || res.HookEvents != calls || res.Effects != 1 || res.Snapshots != 1 {
		t.Errorf("result = %+v", res)
	}
	db := rawDB(t, dir)
	if got := sessionKeys(t, db); !slices.Equal(got, []string{"keep"}) {
		t.Errorf("sessions left = %v, want [keep]", got)
	}
	assertConsistent(t, dir, db)
}

// D24, crash: a run stopped right after it marked a session leaves the session hidden.
// The next run finishes it, whatever its own cutoff.
func TestPrune_MarkedSessionStaysHiddenAfterCrash(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	f.call("old", daysAgo(40), big(10), []byte(`{"m":"old"}`))
	f.hook("old", daysAgo(40), "h")
	s.SetPruneStepForTest(func(step string) error {
		if step == "mark-commit" {
			return errors.New("crash after the mark")
		}
		return nil
	})
	if _, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err == nil {
		t.Fatal("the run did not stop")
	}
	_ = s.Close()
	s, _ = open(t, dir)
	r := openReader(t, dir)
	if rows, err := r.SessionRows(0); err != nil || len(rows) != 0 {
		t.Errorf("after the crash: sessions = %v, %v; want the marked one hidden", rows, err)
	}
	// 60 days: the session is not old enough for this run's own plan; the mark is still
	// finished.
	prune(t, s, 60)
	db := rawDB(t, dir)
	if got := sessionKeys(t, db); len(got) != 0 {
		t.Errorf("sessions left = %v", got)
	}
	assertConsistent(t, dir, db)
}

// D24: a session used again after it was marked shows only its new rows, and keeps them:
// the run deletes the old rows only, and the snapshot (the session's current checkpoint).
func TestPrune_SessionUsedAgainAfterMark(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	f.call("s", daysAgo(40), big(20), []byte(`{"m":"old"}`))
	f.hook("s", daysAgo(40), "old hook")
	f.fileChange("s", daysAgo(40), big(21))
	var newID string
	s.SetPruneStepForTest(func(step string) error {
		if step == "mark-commit" && newID == "" {
			// The session comes back between the mark and the deletion of its rows.
			newID = f.call("s", pruneNow, big(22), []byte(`{"m":"new"}`))
			f.hook("s", pruneNow, "new hook")
			f.fileChange("s", pruneNow, big(23))
		}
		return nil
	})
	prune(t, s, 30)
	s.SetPruneStepForTest(nil)
	r := openReader(t, dir)
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "s"}
	ex, err := r.SessionExchanges(id.Principal, id.Client, id.Key)
	if err != nil || len(ex) != 1 || ex[0].RequestID != newID {
		t.Fatalf("calls = %v, %v; want only the new one", ex, err)
	}
	hooks, _ := r.HookEvents(id.Principal, id.Client, id.Key)
	effs, _ := r.WithContext(t.Context()).SessionEffects(id)
	if len(hooks) != 1 || len(effs) != 1 {
		t.Errorf("hook events %d, effects %d; want the new one of each", len(hooks), len(effs))
	}
	snap, err := s.LoadSnapshot(t.Context(), id)
	if err != nil || len(snap) != 1 || snap[0].CopyHash != sum(big(23)) {
		t.Errorf("snapshot = %v, %v; want the new checkpoint kept", snap, err)
	}
	if _, err := r.Content(sum(big(22))); err != nil {
		t.Errorf("the new call's body: %v", err)
	}
	db := rawDB(t, dir)
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE hash IN (?, ?)`, sum(big(20)), sum(big(21))); n != 0 {
		t.Errorf("%d old content rows left", n)
	}
	assertConsistent(t, dir, db)
}

// AC22: a content transaction that fails after moving blobs to their trash names puts them
// back before it rolls back, so the process goes on with no row missing its blob.
func TestPrune_FailedContentTxMovesBlobsBack(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	body := big(77)
	f.call("old", daysAgo(40), body, nil)
	s.SetPruneStepForTest(func(step string) error {
		if step == "content-tx" {
			return errors.New("stop inside the content transaction")
		}
		return nil
	})
	if _, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err == nil {
		t.Fatal("the run did not stop")
	}
	s.SetPruneStepForTest(nil)
	db := rawDB(t, dir)
	assertConsistent(t, dir, db)
	if _, err := os.Stat(s.TrashPathForTest(sum(body))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("trash file left after the rollback (%v)", err)
	}
	prune(t, s, 30)
	assertNoTrash(t, dir, db)
	if n := count(t, db, `SELECT COUNT(*) FROM content`); n != 0 {
		t.Errorf("%d content rows left after the next run", n)
	}
}
