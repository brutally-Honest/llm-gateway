package store_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// openAt makes a store file at schema n by hand, with the rows given.
func openAt(t *testing.T, dir string, n int, rows ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		if _, err := db.Exec(store.MigrationForTest(i)); err != nil {
			t.Fatalf("migration %d: %v", i, err)
		}
	}
	for _, q := range rows {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// AC16: a 1.2.0 store (schema 8) opens with every old call's origin "proxy", nothing else about
// it changed, and no session taken for one of the app.
func TestOpen_MigratesStoreFrom120AddingOrigin(t *testing.T) {
	dir := t.TempDir()
	openAt(t, dir, 8, `PRAGMA user_version = 8`,
		`INSERT INTO content (hash, size, location, data) VALUES ('h', 2, 'inline', '{}')`,
		`INSERT INTO exchanges (request_id, principal_id, protocol, client, auth, method, path, query, request_headers,
			response_headers, status, started_at, ttfb_ns, ended_at, stream, request_truncated, response_truncated, request_incomplete,
			client_disconnected, upstream_aborted, gateway_error, request_body, response_body, session_key, parse)
			VALUES ('old', 'local', 'p', 'cc', 'bearer', 'POST', '/v1/messages', 'q=1', '{"A":["b"]}', '{}', 200, 5, 7, 9, 1, 0, 1, 0, 0, 0, NULL, 'h', 'h', 'k', 'ok')`,
		`INSERT INTO hook_events (seq, principal_id, client, session_key, tool_use_id, phase, source_name,
			tool_name, agent_id, agent_type, payload_hash, received_at)
			VALUES (1, 'local', 'cc', 'k', 't', 'post_tool', 'P', 'Bash', '', '', 'h', 5)`)
	open(t, dir)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	exs, err := r.SessionExchanges("local", "cc", "k")
	if err != nil || len(exs) != 1 {
		t.Fatalf("calls = %d, %v", len(exs), err)
	}
	ex := exs[0]
	if ex.Origin != string(core.OriginProxy) || ex.CallerAgent != "" || ex.RequestMissing != "" {
		t.Errorf("new fields = %q, %q, %q", ex.Origin, ex.CallerAgent, ex.RequestMissing)
	}
	if ex.Status != 200 || ex.TTFBNS == nil || *ex.TTFBNS != 7 || ex.Method != "POST" || ex.Query != "q=1" || !ex.ResponseTruncated ||
		ex.RequestHeaders.Get("A") != "b" || ex.StartedAt != 5 || ex.EndedAt != 9 || ex.Parse != "ok" || ex.RequestBody != "h" || !ex.Stream {
		t.Errorf("old row changed: %+v", ex)
	}
	src, err := r.WithContext(t.Context()).SessionSources()
	if err != nil || len(src) != 0 {
		t.Errorf("sources = %v, %v", src, err)
	}
}

func openBoth(t *testing.T, dir string) (*store.Store, *store.Reader) {
	t.Helper()
	s, _ := open(t, dir)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return s, r
}

func appHook(key string, at time.Time, phase core.HarnessPhase) *store.HookRecord {
	h := hookRec(`{}`, core.HarnessEvent{Phase: phase, SessionKey: key}, at)
	h.PrincipalID, h.Client, h.Source = "local", "cc", core.SourceApp
	return h
}

func fileCall(key, id string, start time.Time) store.FileCall {
	return store.FileCall{Status: core.ParseOK, Exchange: &core.Exchange{RequestID: id, PrincipalID: "local", Protocol: "p", Client: "cc",
		SessionKey: key, Start: start, End: start.Add(time.Second), Origin: core.OriginSessionFile, Caller: core.CallAgent{ID: "a1"}}}
}

// AC9, AC12: the calls and the place are stored together; a call from before the session's
// since, or one stored already, is left out; a session no hook announced is refused.
func TestSaveFileRead(t *testing.T) {
	dir := t.TempDir()
	s, r := openBoth(t, dir)
	at := time.Unix(1_700_000_000, 0)
	id := store.SessionIdent{Principal: "local", Client: "cc", Key: "k"}
	if _, err := s.SaveFileRead(t.Context(), store.FileRead{Session: id}); err == nil {
		t.Error("a session without a source was accepted")
	}
	if err := s.SaveHook(t.Context(), appHook("k", at, core.PhasePrompt)); err != nil {
		t.Fatal(err)
	}
	c := r.WithContext(t.Context())
	before, err := c.SessionVersions([]store.SessionIdent{id})
	if err != nil {
		t.Fatal(err)
	}
	read := store.FileRead{Session: id, Agent: "a1", Place: store.FilePlace{ReadTo: 70, Mark: "m"}, State: store.ReadOK, ClientVersion: "1.2.3",
		Calls: []store.FileCall{fileCall("k", "early", at.Add(-time.Minute)), fileCall("k", "one", at)}}
	for i, want := range []int{1, 0} {
		saved, err := s.SaveFileRead(t.Context(), read)
		if err != nil || len(saved) != want {
			t.Fatalf("read %d saved %v, %v; want %d", i, saved, err, want)
		}
	}
	if p, err := s.FilePlaceOf(t.Context(), id, "a1"); err != nil || p != read.Place {
		t.Errorf("place = %+v, %v", p, err)
	}
	if p, err := s.FilePlaceOf(t.Context(), id, ""); err != nil || p != (store.FilePlace{}) {
		t.Errorf("place of the main file = %+v, %v", p, err)
	}
	src, ok, err := c.SessionSource(id)
	if err != nil || !ok || src.ClientVersion != "1.2.3" || src.ReadState != store.ReadOK || src.Source != core.SourceApp {
		t.Errorf("source = %+v, %v, %v", src, ok, err)
	}
	after, err := c.SessionVersions([]store.SessionIdent{id})
	if err != nil || after[id].SourceRev != before[id].SourceRev+1 {
		t.Errorf("revision went from %d to %d, %v", before[id].SourceRev, after[id].SourceRev, err)
	}
	if v, err := c.LastClientVersion("cc"); err != nil || v != "1.2.3" {
		t.Errorf("last version = %q, %v", v, err)
	}
	exs, err := r.SessionExchanges("local", "cc", "k")
	if err != nil || len(exs) != 1 || exs[0].CallerAgent != "a1" || exs[0].Origin != "session_file" {
		t.Errorf("rows = %+v, %v", exs, err)
	}
	last, err := s.LastSourceHooks(t.Context(), at.Add(-time.Second))
	if err != nil || len(last) != 1 || last[0].Session != id || last[0].Phase != string(core.PhasePrompt) || string(last[0].Payload) != `{}` {
		t.Errorf("last hooks = %+v, %v", last, err)
	}
	if last, err := s.LastSourceHooks(t.Context(), at.Add(time.Second)); err != nil || len(last) != 0 {
		t.Errorf("hooks after the last = %+v, %v", last, err)
	}
}

// AC12: a cleanup takes a removed session out of what readers see and keeps its row, without
// content, so that its calls stay away; a session it does not remove keeps its since.
func TestPrune_KeepsRemovedCallsAway(t *testing.T) {
	s, r := openBoth(t, t.TempDir())
	old, now := time.Unix(1_700_000_000, 0), time.Unix(1_700_900_000, 0)
	cutoff := time.Unix(1_700_500_000, 0)
	for _, h := range []*store.HookRecord{appHook("gone", old, core.PhasePrompt), appHook("stays", old, core.PhasePrompt), appHook("stays", now, core.PhasePrompt)} {
		if err := s.SaveHook(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Prune(t.Context(), cutoff, store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	c := r.WithContext(t.Context())
	src, err := c.SessionSources()
	if err != nil || len(src) != 1 {
		t.Fatalf("sources = %+v, %v", src, err)
	}
	for key, want := range map[string]time.Time{"gone": cutoff, "stays": old} {
		v, ok, err := c.SessionSource(store.SessionIdent{Principal: "local", Client: "cc", Key: key})
		if err != nil || !ok || v.Since != want.UnixNano() {
			t.Errorf("%s: since = %d, %v, %v; want %d", key, v.Since, ok, err, want.UnixNano())
		}
	}
	// One the store never knew as the app's, after the cleanup.
	if err := s.SaveHook(t.Context(), appHook("new", now, core.PhasePrompt)); err != nil {
		t.Fatal(err)
	}
	if v, _, err := c.SessionSource(store.SessionIdent{Principal: "local", Client: "cc", Key: "new"}); err != nil || v.Since != cutoff.UnixNano() {
		t.Errorf("new: since = %d, %v; want the cutoff %d", v.Since, err, cutoff.UnixNano())
	}
}

// AC12: the content of a call that is left out never reaches the store, and a file read again
// from its start brings back nothing a cleanup was asked to remove.
func TestSaveFileRead_LeavesNothingOfASkippedCall(t *testing.T) {
	dir := t.TempDir()
	s, r := openBoth(t, dir)
	at := time.Unix(1_700_000_000, 0)
	id := store.SessionIdent{Principal: "local", Client: "cc", Key: "k"}
	if err := s.SaveHook(t.Context(), appHook("k", at, core.PhasePrompt)); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"secret":"from before"}`)
	call := fileCall("k", "early", at.Add(-time.Minute))
	call.Exchange.Response = core.Body{Chunks: [][]byte{body}, Size: int64(len(body))}
	if saved, err := s.SaveFileRead(t.Context(), store.FileRead{Session: id, Calls: []store.FileCall{call}}); err != nil || len(saved) != 0 {
		t.Fatalf("saved %v, %v", saved, err)
	}
	sum := sha256.Sum256(body)
	if b, err := r.Content(hex.EncodeToString(sum[:])); err == nil {
		t.Errorf("the content is stored: %s", b)
	}
	// A cleanup of another session, which is older.
	if err := s.SaveHook(t.Context(), appHook("old", at.Add(-time.Hour), core.PhasePrompt)); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHook(t.Context(), appHook("k", at.Add(time.Hour), core.PhasePrompt)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(t.Context(), at.Add(time.Minute), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	read := store.FileRead{Session: id, Again: true, Calls: []store.FileCall{fileCall("k", "one", at), fileCall("k", "two", at.Add(time.Hour))}}
	if saved, err := s.SaveFileRead(t.Context(), read); err != nil || len(saved) != 1 || saved[0] != "two" {
		t.Errorf("saved %v, %v", saved, err)
	}
}
