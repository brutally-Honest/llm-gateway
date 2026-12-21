package store_test

import (
	"errors"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Attack (mark edge cases): a session marked at a 30-day cutoff is used again 20 days ago
// (after its mark, before its finish), then, while the first run is finishing it, a second
// cleanup in another store handle (another process) with a 10-day cutoff raises the mark.
// The whole session must go (its last activity is older than 10 days), snapshots too, no
// mark may be left, and no reader may show part of it at any commit.
func TestPruneAttack_MarkRaisedMidRunByOtherProcess(t *testing.T) {
	defer store.SetPruneBatchesForTest(1, 1, 1)()
	dir := t.TempDir()
	s1, _ := open(t, dir)
	f := newFx(t, s1)
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "s"}
	for i := range 4 {
		f.call("s", daysAgo(40+float64(i)/100), []byte("req"), big(uint64(700+i)))
		f.hook("s", daysAgo(40), "h")
	}
	f.fileChange("s", daysAgo(40), big(777))
	f.call("keep", daysAgo(1), []byte("req"), big(700)) // shares the first message blob

	s1.SetPruneStepForTest(func(step string) error {
		if step == "mark-commit" {
			return errors.New("crash after the mark")
		}
		return nil
	})
	if _, err := s1.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err == nil {
		t.Fatal("no crash")
	}
	// Used again after the mark, 20 days ago (newer than the mark's cutoff).
	f.call("s", daysAgo(20), []byte("req again"), big(720))
	f.hook("s", daysAgo(20), "h again")

	r := openReader(t, dir)
	visible := func(when string) {
		t.Helper()
		exs, err := r.SessionExchanges(id.Principal, id.Client, id.Key)
		if err != nil {
			t.Fatal(err)
		}
		hs, err := r.HookEvents(id.Principal, id.Client, id.Key)
		if err != nil {
			t.Fatal(err)
		}
		// Either only the reuse rows (1 call, 1 hook) or nothing at all.
		onlyNew := len(exs) == 1 && len(hs) == 1
		nothing := len(exs) == 0 && len(hs) == 0
		if !onlyNew && !nothing {
			t.Errorf("%s: a reader shows %d calls and %d hooks of the session", when, len(exs), len(hs))
		}
	}
	visible("after reuse")

	s2, _ := open(t, dir)
	raised := false
	s1.SetPruneStepForTest(func(step string) error {
		visible("s1 " + step)
		if step == "session-commit" && !raised {
			raised = true
			if _, err := s2.Prune(t.Context(), cutoff(t, 10), store.PruneOptions{}); err != nil {
				return err
			}
			visible("after s2")
		}
		return nil
	})
	if _, err := s1.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	visible("end")
	db := rawDB(t, dir)
	for _, q := range []string{
		`SELECT COUNT(*) FROM exchanges WHERE session_key = 's'`,
		`SELECT COUNT(*) FROM hook_events WHERE session_key = 's'`,
		`SELECT COUNT(*) FROM effects WHERE session_key = 's'`,
		`SELECT COUNT(*) FROM effect_snapshots WHERE session_key = 's'`,
		`SELECT COUNT(*) FROM prune_marks`,
	} {
		if n := count(t, db, q); n != 0 {
			t.Errorf("%s = %d after both runs", q, n)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key = 'keep'`); n != 1 {
		t.Errorf("the kept session lost its call")
	}
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
}
