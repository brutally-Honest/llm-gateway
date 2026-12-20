package store_test

import (
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Attack (old data kept): snapshot rows are dropped outside the cleanup (the effects
// runner's DeleteSnapshot at session end, SweepSnapshots, a checkpoint's ClearRoots,
// Deletes, or an upsert that replaces a row's copy_hash) without queueing the copy they
// named. The cleanup only checks queued hashes, so such a copy — a baseline copy no
// effect names — is never removed, even after its session is deleted whole.
func TestPruneAttack_SnapshotCopyDroppedOutsideCleanupGoes(t *testing.T) {
	for _, how := range []string{"delete-snapshot", "sweep", "clear-roots", "replaced"} {
		t.Run(how, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := open(t, dir)
			f := newFx(t, s)
			id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "old"}
			at := daysAgo(40)
			f.call("old", at, []byte("req"), []byte("msg"))
			f.hook("old", at, "h")
			baseline := big(901) // a baseline copy: only the snapshot row names it
			if err := s.SaveCheckpoint(t.Context(), id, store.Checkpoint{Copies: [][]byte{baseline},
				Upserts: []store.SnapshotRow{{Root: "/w", Path: "a.txt", Hash: "h", CopyHash: store.ContentHash(baseline)}}}); err != nil {
				t.Fatal(err)
			}
			switch how {
			case "delete-snapshot":
				if err := s.DeleteSnapshot(t.Context(), id); err != nil {
					t.Fatal(err)
				}
			case "sweep":
				if _, err := s.SweepSnapshots(t.Context(), daysAgo(1)); err != nil {
					t.Fatal(err)
				}
			case "clear-roots":
				if err := s.SaveCheckpoint(t.Context(), id, store.Checkpoint{ClearRoots: []string{"/w"}}); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				next := big(902)
				if err := s.SaveCheckpoint(t.Context(), id, store.Checkpoint{Copies: [][]byte{next},
					Upserts: []store.SnapshotRow{{Root: "/w", Path: "a.txt", Hash: "h2", CopyHash: store.ContentHash(next)}}}); err != nil {
					t.Fatal(err)
				}
			}
			prune(t, s, 30)
			db := rawDB(t, dir)
			if n := count(t, db, `SELECT COUNT(*) FROM exchanges`) + count(t, db, `SELECT COUNT(*) FROM hook_events`) +
				count(t, db, `SELECT COUNT(*) FROM effect_snapshots`); n != 0 {
				t.Fatalf("the old session was not deleted whole: %d rows left", n)
			}
			if n := count(t, db, `SELECT COUNT(*) FROM content WHERE hash = ?`, store.ContentHash(baseline)); n != 0 {
				t.Errorf("the session is gone, nothing names its baseline copy, and the cleanup kept it (content row and blob file) forever")
			}
		})
	}
}
