package store_test

import (
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Spec 052 AC20: a checkpoint's ClearRoots drops every saved row of those roots first, in
// the same transaction, so a baseline written in batches starts from nothing.
func TestSaveCheckpoint_ClearRootsDropsOldRows(t *testing.T) {
	s, _ := open(t, t.TempDir())
	id := store.SessionIdent{Principal: "local", Client: "client-a", Key: "s1"}
	save := func(cp store.Checkpoint) {
		t.Helper()
		if err := s.SaveCheckpoint(t.Context(), id, cp); err != nil {
			t.Fatal(err)
		}
	}
	save(store.Checkpoint{Upserts: []store.SnapshotRow{
		{Root: "/a", Path: "old"}, {Root: "/a"}, {Root: "/b", Path: "keep"},
	}})
	save(store.Checkpoint{ClearRoots: []string{"/a"}, Upserts: []store.SnapshotRow{{Root: "/a", Path: "new", Hash: "h"}}})
	rows, err := s.LoadSnapshot(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.Root+"|"+r.Path] = true
	}
	if len(got) != 2 || !got["/a|new"] || !got["/b|keep"] {
		t.Fatalf("rows = %v, want /a|new and /b|keep", got)
	}
}
