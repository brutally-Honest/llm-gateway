package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Attack (data loss, mixed versions): the older-writer check runs before the content
// phase, not during it. An older gateway still running (the user upgraded the binary and
// ran the cleanup before restarting the service) stores a call while the content phase
// runs; its parse names the shared system prompt only in its payload. The prompt is queued
// (the deleted session named it) and nothing the cleanup can see refers to it, so it goes.
func TestPruneAttack_OlderWriterDuringContentPhase(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	defer store.SetPruneBatchesForTest(200, 200, 1)()
	system := []byte(`[{"type":"text","text":"the shared system prompt"}]`)
	h := sum(system)
	old := pruneNow.Add(-40 * 24 * time.Hour)
	for _, id := range []string{"old1", "old2", "old3"} {
		ex := exchange(id, []byte("req "+id), []byte("res "+id))
		ex.SessionKey, ex.Client = "old", "client-a"
		ex.Start, ex.End = old, old
		if err := s.SaveExchange(context.Background(), ex); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveParse(context.Background(), id, ex.PrincipalID, core.ParseOK,
			[]core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"kind":"request","system_hash":"` + h + `"}`)}},
			[]core.Content{{Hash: h, Bytes: system}}); err != nil {
			t.Fatal(err)
		}
	}
	db := rawDB(t, dir)
	wrote := false
	s.SetPruneStepForTest(func(step string) error {
		if step != "content-commit" || wrote {
			return nil
		}
		wrote = true
		// The older gateway's call, as it writes one: exchange, events, parse status; no
		// event_content row (it predates step 7).
		ex := exchange("new1", []byte("new req"), []byte("new res"))
		ex.SessionKey, ex.Client = "new", "client-a"
		ex.Start, ex.End = pruneNow, pruneNow
		if err := s.SaveExchange(context.Background(), ex); err != nil {
			return err
		}
		if _, err := db.Exec(`INSERT INTO events (request_id, seq, kind, schema_version, principal_id, partial, payload)
			VALUES ('new1', 0, 'request', 1, 'local', 0, ?)`, `{"kind":"request","system_hash":"`+h+`"}`); err != nil {
			return err
		}
		_, err := db.Exec(`UPDATE exchanges SET parse = 'ok' WHERE request_id = 'new1'`)
		return err
	})
	res, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
	t.Logf("Prune: %+v, err %v", res, err)
	if !wrote {
		t.Fatal("no content transaction ran")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE hash = ?`, h); n != 1 {
		t.Errorf("the system prompt of a call captured today (by the older gateway, during the content phase) was deleted (run err: %v)", err)
	}
}
